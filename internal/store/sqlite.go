package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"hosts-configure/internal/crypto"
	"hosts-configure/internal/model"
)

const settingsKey = "global_settings"

// Store manages SQLite persistence for hosts-configure.
type Store struct {
	db     *sql.DB
	cipher *crypto.Cipher
}

// Open opens (or creates) the SQLite database and runs schema migrations.
func Open(dbPath string, cipher *crypto.Cipher) (*Store, error) {
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite works best with a single writer connection.
	db.SetMaxOpenConns(1)

	s := &Store{db: db, cipher: cipher}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`PRAGMA foreign_keys = ON;`,
		`PRAGMA journal_mode = WAL;`,
		`CREATE TABLE IF NOT EXISTS credentials (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			username TEXT NOT NULL,
			auth_type TEXT NOT NULL,
			secret_enc TEXT NOT NULL DEFAULT '',
			passphrase_enc TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS hosts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			address TEXT NOT NULL,
			port INTEGER NOT NULL DEFAULT 22,
			os_type TEXT NOT NULL,
			hosts_path TEXT NOT NULL DEFAULT '',
			sync_method TEXT NOT NULL DEFAULT 'ssh',
			client_id TEXT NOT NULL DEFAULT '',
			agent_sync_pending INTEGER NOT NULL DEFAULT 0,
			credential_id INTEGER,
			group_name TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			incremental INTEGER NOT NULL DEFAULT 1,
			flush_dns INTEGER NOT NULL DEFAULT 1,
			status TEXT NOT NULL DEFAULT 'unknown',
			latency_ms INTEGER NOT NULL DEFAULT 0,
			last_check_at DATETIME,
			last_check_error TEXT NOT NULL DEFAULT '',
			last_sync_at DATETIME,
			last_sync_status TEXT NOT NULL DEFAULT 'never',
			last_sync_error TEXT NOT NULL DEFAULT '',
			last_sync_hash TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL,
			FOREIGN KEY (credential_id) REFERENCES credentials(id) ON DELETE SET NULL
		);`,
		`CREATE TABLE IF NOT EXISTS host_entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ip TEXT NOT NULL,
			hostnames TEXT NOT NULL,
			comment TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			sort_order INTEGER NOT NULL DEFAULT 0,
			client_id TEXT NOT NULL DEFAULT '',
			interface_name TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS clients (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			client_id TEXT NOT NULL UNIQUE,
			hostname TEXT NOT NULL,
			os_type TEXT NOT NULL DEFAULT '',
			interfaces_json TEXT NOT NULL DEFAULT '[]',
			public_ip TEXT NOT NULL DEFAULT '',
			public_ip_updated_at DATETIME,
			remote_addr TEXT NOT NULL DEFAULT '',
			agent_version TEXT NOT NULL DEFAULT '',
			last_seen_at DATETIME NOT NULL,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS sync_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			host_id INTEGER NOT NULL,
			host_name TEXT NOT NULL,
			host_address TEXT NOT NULL,
			action TEXT NOT NULL,
			trigger TEXT NOT NULL,
			mode TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			message TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_sync_logs_created_at ON sync_logs(created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_sync_logs_host_id ON sync_logs(host_id);`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS client_tokens (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			token TEXT NOT NULL UNIQUE,
			note TEXT NOT NULL DEFAULT '',
			used INTEGER NOT NULL DEFAULT 0,
			bound_client_id TEXT NOT NULL DEFAULT '',
			bound_hostname TEXT NOT NULL DEFAULT '',
			bound_host_id INTEGER NOT NULL DEFAULT 0,
			used_at DATETIME,
			created_at DATETIME NOT NULL
		);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate error: %w", err)
		}
	}
	// Backfill new columns on existing host_entries tables (ignore if already present).
	_, _ = s.db.Exec(`ALTER TABLE host_entries ADD COLUMN client_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE host_entries ADD COLUMN interface_name TEXT NOT NULL DEFAULT ''`)
	// Backfill public IP columns on existing clients tables (ignore if already present).
	_, _ = s.db.Exec(`ALTER TABLE clients ADD COLUMN public_ip TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE clients ADD COLUMN public_ip_updated_at DATETIME`)
	// Backfill new columns on existing hosts tables & relax credential_id NOT NULL if legacy schema.
	if err := s.migrateHostsTableForAgent(); err != nil {
		return err
	}
	return nil
}

func (s *Store) migrateHostsTableForAgent() error {
	rows, err := s.db.Query(`PRAGMA table_info(hosts)`)
	if err != nil {
		return err
	}
	credNotNull := false
	hasSyncMethod := false
	hasClientID := false
	hasPending := false
	hasAuthToken := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
			switch name {
			case "credential_id":
				credNotNull = notnull != 0
			case "sync_method":
				hasSyncMethod = true
			case "client_id":
				hasClientID = true
			case "agent_sync_pending":
				hasPending = true
			case "auth_token":
				hasAuthToken = true
			}
		}
	}
	rows.Close()

	if !hasSyncMethod {
		_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN sync_method TEXT NOT NULL DEFAULT 'ssh'`)
	}
	if !hasClientID {
		_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN client_id TEXT NOT NULL DEFAULT ''`)
	}
	if !hasPending {
		_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN agent_sync_pending INTEGER NOT NULL DEFAULT 0`)
	}
	if !hasAuthToken {
		_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN auth_token TEXT NOT NULL DEFAULT ''`)
	}

	if credNotNull {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()

		stmts := []string{
			`PRAGMA foreign_keys = OFF;`,
			`CREATE TABLE hosts_new (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL,
				address TEXT NOT NULL,
				port INTEGER NOT NULL DEFAULT 22,
				os_type TEXT NOT NULL,
				hosts_path TEXT NOT NULL DEFAULT '',
				sync_method TEXT NOT NULL DEFAULT 'ssh',
				client_id TEXT NOT NULL DEFAULT '',
				agent_sync_pending INTEGER NOT NULL DEFAULT 0,
				credential_id INTEGER,
				group_name TEXT NOT NULL DEFAULT '',
				enabled INTEGER NOT NULL DEFAULT 1,
				incremental INTEGER NOT NULL DEFAULT 1,
				flush_dns INTEGER NOT NULL DEFAULT 1,
				status TEXT NOT NULL DEFAULT 'unknown',
				latency_ms INTEGER NOT NULL DEFAULT 0,
				last_check_at DATETIME,
				last_check_error TEXT NOT NULL DEFAULT '',
				last_sync_at DATETIME,
				last_sync_status TEXT NOT NULL DEFAULT 'never',
				last_sync_error TEXT NOT NULL DEFAULT '',
				last_sync_hash TEXT NOT NULL DEFAULT '',
				created_at DATETIME NOT NULL,
				updated_at DATETIME NOT NULL,
				FOREIGN KEY (credential_id) REFERENCES credentials(id) ON DELETE SET NULL
			);`,
			`INSERT INTO hosts_new (id, name, address, port, os_type, hosts_path, sync_method, client_id, agent_sync_pending, credential_id, group_name, enabled, incremental, flush_dns, status, latency_ms, last_check_at, last_check_error, last_sync_at, last_sync_status, last_sync_error, last_sync_hash, created_at, updated_at)
			 SELECT id, name, address, port, os_type, hosts_path, sync_method, client_id, agent_sync_pending, credential_id, group_name, enabled, incremental, flush_dns, status, latency_ms, last_check_at, last_check_error, last_sync_at, last_sync_status, last_sync_error, last_sync_hash, created_at, updated_at FROM hosts;`,
			`DROP TABLE hosts;`,
			`ALTER TABLE hosts_new RENAME TO hosts;`,
			`PRAGMA foreign_keys = ON;`,
		}
		for _, stmt := range stmts {
			if _, err := tx.Exec(stmt); err != nil {
				return fmt.Errorf("migrate hosts table: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// --- Credentials ---

func (s *Store) ListCredentials() ([]model.Credential, error) {
	rows, err := s.db.Query(`
		SELECT id, name, username, auth_type, secret_enc, passphrase_enc, description, created_at, updated_at
		FROM credentials ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []model.Credential
	for rows.Next() {
		var c model.Credential
		var secretEnc, passEnc string
		if err := rows.Scan(&c.ID, &c.Name, &c.Username, &c.AuthType, &secretEnc, &passEnc, &c.Description, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.HasSecret = secretEnc != ""
		c.HasPassphrase = passEnc != ""
		result = append(result, c)
	}
	if result == nil {
		result = []model.Credential{}
	}
	return result, rows.Err()
}

func (s *Store) GetCredential(id int64, includeSecrets bool) (*model.Credential, error) {
	var c model.Credential
	var secretEnc, passEnc string
	err := s.db.QueryRow(`
		SELECT id, name, username, auth_type, secret_enc, passphrase_enc, description, created_at, updated_at
		FROM credentials WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Username, &c.AuthType, &secretEnc, &passEnc, &c.Description, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	c.HasSecret = secretEnc != ""
	c.HasPassphrase = passEnc != ""
	if includeSecrets {
		if c.Secret, err = s.cipher.Decrypt(secretEnc); err != nil {
			return nil, fmt.Errorf("decrypt secret: %w", err)
		}
		if c.Passphrase, err = s.cipher.Decrypt(passEnc); err != nil {
			return nil, fmt.Errorf("decrypt passphrase: %w", err)
		}
	}
	return &c, nil
}

func (s *Store) CreateCredential(in model.CredentialInput) (*model.Credential, error) {
	secretEnc, err := s.cipher.Encrypt(in.Secret)
	if err != nil {
		return nil, err
	}
	passEnc, err := s.cipher.Encrypt(in.Passphrase)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	res, err := s.db.Exec(`
		INSERT INTO credentials (name, username, auth_type, secret_enc, passphrase_enc, description, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.Username, in.AuthType, secretEnc, passEnc, in.Description, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetCredential(id, false)
}

func (s *Store) UpdateCredential(id int64, in model.CredentialInput) (*model.Credential, error) {
	var existingSecretEnc, existingPassEnc string
	if err := s.db.QueryRow(`SELECT secret_enc, passphrase_enc FROM credentials WHERE id = ?`, id).
		Scan(&existingSecretEnc, &existingPassEnc); err != nil {
		return nil, err
	}

	secretEnc := existingSecretEnc
	if in.Secret != "" {
		var err error
		if secretEnc, err = s.cipher.Encrypt(in.Secret); err != nil {
			return nil, err
		}
	}
	passEnc := existingPassEnc
	if in.Passphrase != "" {
		var err error
		if passEnc, err = s.cipher.Encrypt(in.Passphrase); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	_, err := s.db.Exec(`
		UPDATE credentials
		SET name = ?, username = ?, auth_type = ?, secret_enc = ?, passphrase_enc = ?, description = ?, updated_at = ?
		WHERE id = ?`,
		in.Name, in.Username, in.AuthType, secretEnc, passEnc, in.Description, now, id)
	if err != nil {
		return nil, err
	}
	return s.GetCredential(id, false)
}

func (s *Store) DeleteCredential(id int64) error {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM hosts WHERE credential_id = ?`, id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("该凭据正被 %d 台主机使用，请先解除关联", count)
	}
	res, err := s.db.Exec(`DELETE FROM credentials WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// --- Hosts ---

const clientOnlineTimeout = 90 * time.Second

func (s *Store) ListHosts() ([]model.Host, error) {
	rows, err := s.db.Query(`
		SELECT h.id, h.name, h.address, h.port, h.os_type, h.hosts_path, h.sync_method, h.client_id,
		       COALESCE(h.auth_token, ''), h.agent_sync_pending, COALESCE(h.credential_id, 0),
		       COALESCE(c.name, ''), h.group_name, h.enabled, h.incremental, h.flush_dns,
		       h.status, h.latency_ms, h.last_check_at, h.last_check_error,
		       h.last_sync_at, h.last_sync_status, h.last_sync_error, h.last_sync_hash,
		       h.created_at, h.updated_at, cl.last_seen_at
		FROM hosts h
		LEFT JOIN credentials c ON c.id = h.credential_id
		LEFT JOIN clients cl ON cl.client_id = h.client_id AND h.client_id != ''
		ORDER BY h.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []model.Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *h)
	}
	if result == nil {
		result = []model.Host{}
	}
	return result, rows.Err()
}

func (s *Store) GetHost(id int64) (*model.Host, error) {
	row := s.db.QueryRow(`
		SELECT h.id, h.name, h.address, h.port, h.os_type, h.hosts_path, h.sync_method, h.client_id,
		       COALESCE(h.auth_token, ''), h.agent_sync_pending, COALESCE(h.credential_id, 0),
		       COALESCE(c.name, ''), h.group_name, h.enabled, h.incremental, h.flush_dns,
		       h.status, h.latency_ms, h.last_check_at, h.last_check_error,
		       h.last_sync_at, h.last_sync_status, h.last_sync_error, h.last_sync_hash,
		       h.created_at, h.updated_at, cl.last_seen_at
		FROM hosts h
		LEFT JOIN credentials c ON c.id = h.credential_id
		LEFT JOIN clients cl ON cl.client_id = h.client_id AND h.client_id != ''
		WHERE h.id = ?`, id)
	return scanHost(row)
}

func (s *Store) GetHostByClientID(clientID string) (*model.Host, error) {
	row := s.db.QueryRow(`
		SELECT h.id, h.name, h.address, h.port, h.os_type, h.hosts_path, h.sync_method, h.client_id,
		       COALESCE(h.auth_token, ''), h.agent_sync_pending, COALESCE(h.credential_id, 0),
		       COALESCE(c.name, ''), h.group_name, h.enabled, h.incremental, h.flush_dns,
		       h.status, h.latency_ms, h.last_check_at, h.last_check_error,
		       h.last_sync_at, h.last_sync_status, h.last_sync_error, h.last_sync_hash,
		       h.created_at, h.updated_at, cl.last_seen_at
		FROM hosts h
		LEFT JOIN credentials c ON c.id = h.credential_id
		LEFT JOIN clients cl ON cl.client_id = h.client_id AND h.client_id != ''
		WHERE h.client_id = ? LIMIT 1`, clientID)
	return scanHost(row)
}

type scanner interface {
	Scan(dest ...any) error
}

func scanHost(sc scanner) (*model.Host, error) {
	var h model.Host
	var enabled, incremental, flushDNS, pending int
	var lastCheckAt, lastSyncAt, clientLastSeen sql.NullTime
	err := sc.Scan(
		&h.ID, &h.Name, &h.Address, &h.Port, &h.OSType, &h.HostsPath, &h.SyncMethod, &h.ClientID,
		&h.AuthToken, &pending, &h.CredentialID,
		&h.CredentialName, &h.GroupName, &enabled, &incremental, &flushDNS,
		&h.Status, &h.LatencyMs, &lastCheckAt, &h.LastCheckError,
		&lastSyncAt, &h.LastSyncStatus, &h.LastSyncError, &h.LastSyncHash,
		&h.CreatedAt, &h.UpdatedAt, &clientLastSeen,
	)
	if err != nil {
		return nil, err
	}
	h.AgentSyncPending = pending != 0
	h.Enabled = enabled != 0
	h.Incremental = incremental != 0
	h.FlushDNS = flushDNS != 0
	if h.SyncMethod == "" {
		h.SyncMethod = model.SyncMethodSSH
	}
	if lastCheckAt.Valid {
		t := lastCheckAt.Time
		h.LastCheckAt = &t
	}
	if lastSyncAt.Valid {
		t := lastSyncAt.Time
		h.LastSyncAt = &t
	}
	// For agent-mode hosts, online/offline status is strictly derived from client heartbeat (never IP ping).
	if h.SyncMethod == model.SyncMethodAgent {
		if clientLastSeen.Valid && time.Since(clientLastSeen.Time) <= clientOnlineTimeout {
			h.Status = model.StatusOnline
			h.LastCheckError = ""
			t := clientLastSeen.Time
			h.LastCheckAt = &t
		} else if clientLastSeen.Valid {
			h.Status = model.StatusOffline
			h.LastCheckError = "客户端已停止运行或心跳超时"
			t := clientLastSeen.Time
			h.LastCheckAt = &t
		} else {
			h.Status = model.StatusOffline
			h.LastCheckError = "客户端尚未连接"
		}
	}
	return &h, nil
}

func nullableID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func (s *Store) CreateHost(in model.HostInput, defaultIncremental bool) (*model.Host, error) {
	port := in.Port
	if port <= 0 {
		port = 22
	}
	syncMethod := in.SyncMethod
	if syncMethod == "" {
		syncMethod = model.SyncMethodSSH
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	incremental := defaultIncremental
	if in.Incremental != nil {
		incremental = *in.Incremental
	}
	flushDNS := true
	if in.FlushDNS != nil {
		flushDNS = *in.FlushDNS
	}
	now := time.Now().UTC()
	res, err := s.db.Exec(`
		INSERT INTO hosts (name, address, port, os_type, hosts_path, sync_method, client_id, credential_id, group_name, enabled, incremental, flush_dns, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.Address, port, in.OSType, in.HostsPath, syncMethod, in.ClientID, nullableID(in.CredentialID), in.GroupName,
		boolToInt(enabled), boolToInt(incremental), boolToInt(flushDNS), now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetHost(id)
}

func (s *Store) UpdateHost(id int64, in model.HostInput) (*model.Host, error) {
	existing, err := s.GetHost(id)
	if err != nil {
		return nil, err
	}
	port := in.Port
	if port <= 0 {
		port = 22
	}
	syncMethod := existing.SyncMethod
	if in.SyncMethod != "" {
		syncMethod = in.SyncMethod
	}
	clientID := existing.ClientID
	if in.ClientID != "" {
		clientID = in.ClientID
	}
	enabled := existing.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	incremental := existing.Incremental
	if in.Incremental != nil {
		incremental = *in.Incremental
	}
	flushDNS := existing.FlushDNS
	if in.FlushDNS != nil {
		flushDNS = *in.FlushDNS
	}
	now := time.Now().UTC()
	_, err = s.db.Exec(`
		UPDATE hosts
		SET name = ?, address = ?, port = ?, os_type = ?, hosts_path = ?, sync_method = ?, client_id = ?,
		    credential_id = ?, group_name = ?, enabled = ?, incremental = ?, flush_dns = ?, updated_at = ?
		WHERE id = ?`,
		in.Name, in.Address, port, in.OSType, in.HostsPath, syncMethod, clientID,
		nullableID(in.CredentialID), in.GroupName, boolToInt(enabled), boolToInt(incremental), boolToInt(flushDNS), now, id)
	if err != nil {
		return nil, err
	}
	return s.GetHost(id)
}

func (s *Store) SetHostAgentSyncPending(id int64, pending bool) error {
	now := time.Now().UTC()
	if pending {
		_, err := s.db.Exec(`
			UPDATE hosts SET agent_sync_pending = 1, last_sync_status = ?, last_sync_error = '', updated_at = ?
			WHERE id = ?`, model.SyncPending, now, id)
		return err
	}
	_, err := s.db.Exec(`UPDATE hosts SET agent_sync_pending = 0, updated_at = ? WHERE id = ?`, now, id)
	return err
}

func (s *Store) DeleteHost(id int64) error {
	res, err := s.db.Exec(`DELETE FROM hosts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) UpdateHostCheckStatus(id int64, status string, latencyMs int64, checkErr string) error {
	now := time.Now().UTC()
	_, err := s.db.Exec(`
		UPDATE hosts SET status = ?, latency_ms = ?, last_check_at = ?, last_check_error = ?, updated_at = ?
		WHERE id = ?`, status, latencyMs, now, checkErr, now, id)
	return err
}

func (s *Store) UpdateHostSyncStatus(id int64, status, syncErr, hash string) error {
	now := time.Now().UTC()
	_, err := s.db.Exec(`
		UPDATE hosts SET last_sync_at = ?, last_sync_status = ?, last_sync_error = ?, last_sync_hash = ?, updated_at = ?
		WHERE id = ?`, now, status, syncErr, hash, now, id)
	return err
}

// --- Host Entries ---

func (s *Store) ListEntries() ([]model.HostEntry, error) {
	rows, err := s.db.Query(`
		SELECT id, ip, hostnames, comment, enabled, sort_order, client_id, interface_name, created_at, updated_at
		FROM host_entries ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []model.HostEntry
	for rows.Next() {
		var e model.HostEntry
		var enabled int
		if err := rows.Scan(&e.ID, &e.IP, &e.Hostnames, &e.Comment, &enabled, &e.SortOrder, &e.ClientID, &e.InterfaceName, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.Enabled = enabled != 0
		result = append(result, e)
	}
	if result == nil {
		result = []model.HostEntry{}
	}
	return result, rows.Err()
}

func (s *Store) CreateEntry(in model.HostEntryInput) (*model.HostEntry, error) {
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now().UTC()
	res, err := s.db.Exec(`
		INSERT INTO host_entries (ip, hostnames, comment, enabled, sort_order, client_id, interface_name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.IP, in.Hostnames, in.Comment, boolToInt(enabled), in.SortOrder, in.ClientID, in.InterfaceName, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &model.HostEntry{
		ID: id, IP: in.IP, Hostnames: in.Hostnames, Comment: in.Comment,
		Enabled: enabled, SortOrder: in.SortOrder, ClientID: in.ClientID, InterfaceName: in.InterfaceName,
		CreatedAt: now, UpdatedAt: now,
	}, nil
}

func (s *Store) UpdateEntry(id int64, in model.HostEntryInput) (*model.HostEntry, error) {
	var existingEnabled int
	var existingClientID, existingIface string
	err := s.db.QueryRow(`SELECT enabled, client_id, interface_name FROM host_entries WHERE id = ?`, id).
		Scan(&existingEnabled, &existingClientID, &existingIface)
	if err != nil {
		return nil, err
	}
	enabled := existingEnabled != 0
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	clientID := existingClientID
	if in.ClientID != "" {
		clientID = in.ClientID
	}
	iface := existingIface
	if in.InterfaceName != "" {
		iface = in.InterfaceName
	}
	now := time.Now().UTC()
	_, err = s.db.Exec(`
		UPDATE host_entries SET ip = ?, hostnames = ?, comment = ?, enabled = ?, sort_order = ?, client_id = ?, interface_name = ?, updated_at = ?
		WHERE id = ?`,
		in.IP, in.Hostnames, in.Comment, boolToInt(enabled), in.SortOrder, clientID, iface, now, id)
	if err != nil {
		return nil, err
	}
	return &model.HostEntry{
		ID: id, IP: in.IP, Hostnames: in.Hostnames, Comment: in.Comment,
		Enabled: enabled, SortOrder: in.SortOrder, ClientID: clientID, InterfaceName: iface, UpdatedAt: now,
	}, nil
}

// --- Clients ---

// UpsertClientReport saves/updates a reported client and automatically updates any
// host_entries bound to (client_id, interface_name) whose IP changed on that interface.
func (s *Store) UpsertClientReport(rep model.ClientReport, remoteAddr string) (*model.Client, []string, error) {
	ifacesJSON, err := json.Marshal(rep.Interfaces)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	publicIP := strings.TrimSpace(rep.PublicIP)
	var publicIPUpdatedAt sql.NullTime
	if publicIP != "" {
		publicIPUpdatedAt = sql.NullTime{Time: now, Valid: true}
	}
	_, err = s.db.Exec(`
		INSERT INTO clients (client_id, hostname, os_type, interfaces_json, public_ip, public_ip_updated_at, remote_addr, agent_version, last_seen_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(client_id) DO UPDATE SET
			hostname = excluded.hostname,
			os_type = excluded.os_type,
			interfaces_json = excluded.interfaces_json,
			public_ip_updated_at = CASE
				WHEN excluded.public_ip != '' AND excluded.public_ip != clients.public_ip THEN excluded.public_ip_updated_at
				ELSE clients.public_ip_updated_at
			END,
			public_ip = CASE
				WHEN excluded.public_ip != '' THEN excluded.public_ip
				ELSE clients.public_ip
			END,
			remote_addr = excluded.remote_addr,
			agent_version = excluded.agent_version,
			last_seen_at = excluded.last_seen_at,
			updated_at = excluded.updated_at`,
		rep.ClientID, rep.Hostname, rep.OSType, string(ifacesJSON), publicIP, publicIPUpdatedAt, remoteAddr, rep.AgentVersion, now, now, now)
	if err != nil {
		return nil, nil, err
	}

	// Build interface -> IPs lookup for auto-updating bound host_entries.
	ifaceMap := make(map[string][]string, len(rep.Interfaces))
	for _, ni := range rep.Interfaces {
		ifaceMap[ni.Name] = ni.IPs
	}

	var updatedMsgs []string
	rows, err := s.db.Query(`
		SELECT id, ip, hostnames, interface_name
		FROM host_entries
		WHERE client_id = ? AND interface_name != ''`, rep.ClientID)
	if err == nil {
		type boundRow struct {
			id        int64
			ip        string
			hostnames string
			iface     string
		}
		var bound []boundRow
		for rows.Next() {
			var b boundRow
			if scanErr := rows.Scan(&b.id, &b.ip, &b.hostnames, &b.iface); scanErr == nil {
				bound = append(bound, b)
			}
		}
		rows.Close()

		for _, b := range bound {
			if b.iface == model.PublicIPInterfaceName {
				if publicIP == "" || publicIP == b.ip {
					continue
				}
				if _, updErr := s.db.Exec(`UPDATE host_entries SET ip = ?, updated_at = ? WHERE id = ?`, publicIP, now, b.id); updErr == nil {
					msg := fmt.Sprintf("客户端 %s 公网 IP 变更: %s → %s (%s)", rep.Hostname, b.ip, publicIP, b.hostnames)
					updatedMsgs = append(updatedMsgs, msg)
					_ = s.AddLog(model.SyncLog{
						HostID:      0,
						HostName:    rep.Hostname,
						HostAddress: publicIP,
						Action:      "ip-update",
						Trigger:     "client",
						Mode:        "公网IP",
						Status:      model.SyncSuccess,
						Message:     msg,
						CreatedAt:   now,
					})
				}
				continue
			}
			ips, ok := ifaceMap[b.iface]
			if !ok || len(ips) == 0 {
				continue
			}
			newIP := pickMatchingIP(b.ip, ips)
			if newIP == "" || newIP == b.ip {
				continue
			}
			if _, updErr := s.db.Exec(`UPDATE host_entries SET ip = ?, updated_at = ? WHERE id = ?`, newIP, now, b.id); updErr == nil {
				msg := fmt.Sprintf("客户端 %s 网卡 %s IP 变更: %s → %s (%s)", rep.Hostname, b.iface, b.ip, newIP, b.hostnames)
				updatedMsgs = append(updatedMsgs, msg)
				_ = s.AddLog(model.SyncLog{
					HostID:      0,
					HostName:    rep.Hostname,
					HostAddress: newIP,
					Action:      "ip-update",
					Trigger:     "client",
					Mode:        b.iface,
					Status:      model.SyncSuccess,
					Message:     msg,
					CreatedAt:   now,
				})
			}
		}
	}

	// Ensure a host record exists for this client (default added as agent delivery).
	host, err := s.GetHostByClientID(rep.ClientID)
	if errors.Is(err, sql.ErrNoRows) {
		primaryIP := firstPreferredIP(rep.Interfaces)
		if primaryIP == "" {
			primaryIP = strings.Split(remoteAddr, ":")[0]
		}
		osType := rep.OSType
		if osType != model.OSWindows && osType != model.OSLinux {
			osType = model.OSLinux
		}
		st, _ := s.GetSettings()
		enabled := true
		flushDNS := true
		inc := st.DefaultIncremental
		newHost, createErr := s.CreateHost(model.HostInput{
			Name:        rep.Hostname,
			Address:     primaryIP,
			Port:        22,
			OSType:      osType,
			SyncMethod:  model.SyncMethodAgent,
			ClientID:    rep.ClientID,
			GroupName:   "客户端自动接入",
			Enabled:     &enabled,
			Incremental: &inc,
			FlushDNS:    &flushDNS,
		}, inc)
		if createErr == nil {
			host = newHost
			_ = s.UpdateHostCheckStatus(host.ID, model.StatusOnline, 0, "")
		}
	} else if err == nil && host.SyncMethod == model.SyncMethodAgent {
		_ = s.UpdateHostCheckStatus(host.ID, model.StatusOnline, 0, "")
	}

	client, err := s.GetClientByClientID(rep.ClientID)
	return client, updatedMsgs, err
}

func firstPreferredIP(ifaces []model.NetworkInterface) string {
	for _, ni := range ifaces {
		for _, ip := range ni.IPs {
			addr, err := netip.ParseAddr(strings.TrimSpace(ip))
			if err == nil && addr.Is4() {
				return addr.String()
			}
		}
	}
	for _, ni := range ifaces {
		if len(ni.IPs) > 0 {
			return strings.TrimSpace(ni.IPs[0])
		}
	}
	return ""
}

func pickMatchingIP(oldIP string, candidates []string) string {
	oldStr := strings.TrimSpace(oldIP)
	oldAddr, oldErr := netip.ParseAddr(oldStr)
	if oldErr != nil {
		if len(candidates) > 0 {
			return strings.TrimSpace(candidates[0])
		}
		return oldStr
	}

	// 1. If old IP is still present on this interface, keep it (no churn).
	for _, c := range candidates {
		if strings.TrimSpace(c) == oldStr {
			return oldStr
		}
	}

	// 2. Collect same-family candidates only (never cross-family fallback between IPv4 and IPv6).
	wantV4 := oldAddr.Is4()
	var sameFamily []netip.Addr
	for _, c := range candidates {
		addr, err := netip.ParseAddr(strings.TrimSpace(c))
		if err != nil {
			continue
		}
		if addr.Is4() == wantV4 {
			sameFamily = append(sameFamily, addr)
		}
	}
	if len(sameFamily) == 0 {
		// Keep old IP unchanged until an address of the same family returns.
		return oldStr
	}

	// 3. Score same-family candidates by matching scope (private/ULA vs global) and longest common prefix bits.
	oldPrivate := oldAddr.IsPrivate()
	best := sameFamily[0]
	bestScopeMatch := best.IsPrivate() == oldPrivate
	bestPrefix := commonPrefixBits(oldAddr, best)

	for _, cand := range sameFamily[1:] {
		scopeMatch := cand.IsPrivate() == oldPrivate
		prefix := commonPrefixBits(oldAddr, cand)
		better := false
		if scopeMatch != bestScopeMatch {
			better = scopeMatch
		} else if prefix != bestPrefix {
			better = prefix > bestPrefix
		} else if cand.String() < best.String() {
			better = true
		}
		if better {
			best = cand
			bestScopeMatch = scopeMatch
			bestPrefix = prefix
		}
	}
	return best.String()
}

func commonPrefixBits(a, b netip.Addr) int {
	ab := a.AsSlice()
	bb := b.AsSlice()
	if len(ab) != len(bb) {
		return 0
	}
	bits := 0
	for i := range ab {
		x := ab[i] ^ bb[i]
		if x == 0 {
			bits += 8
			continue
		}
		for bit := 7; bit >= 0; bit-- {
			if (x>>bit)&1 == 0 {
				bits++
			} else {
				return bits
			}
		}
	}
	return bits
}

func (s *Store) ListClients() ([]model.Client, error) {
	rows, err := s.db.Query(`
		SELECT id, client_id, hostname, os_type, interfaces_json, COALESCE(public_ip, ''), public_ip_updated_at, remote_addr, agent_version, last_seen_at, created_at, updated_at
		FROM clients ORDER BY last_seen_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []model.Client
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *c)
	}
	if result == nil {
		result = []model.Client{}
	}
	return result, rows.Err()
}

func (s *Store) GetClient(id int64) (*model.Client, error) {
	row := s.db.QueryRow(`
		SELECT id, client_id, hostname, os_type, interfaces_json, COALESCE(public_ip, ''), public_ip_updated_at, remote_addr, agent_version, last_seen_at, created_at, updated_at
		FROM clients WHERE id = ?`, id)
	return scanClient(row)
}

func (s *Store) GetClientByClientID(clientID string) (*model.Client, error) {
	row := s.db.QueryRow(`
		SELECT id, client_id, hostname, os_type, interfaces_json, COALESCE(public_ip, ''), public_ip_updated_at, remote_addr, agent_version, last_seen_at, created_at, updated_at
		FROM clients WHERE client_id = ?`, clientID)
	return scanClient(row)
}

func scanClient(sc scanner) (*model.Client, error) {
	var c model.Client
	var ifacesJSON string
	var pubUpdatedAt sql.NullTime
	err := sc.Scan(&c.ID, &c.ClientID, &c.Hostname, &c.OSType, &ifacesJSON, &c.PublicIP, &pubUpdatedAt, &c.RemoteAddr, &c.AgentVersion, &c.LastSeenAt, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if pubUpdatedAt.Valid {
		t := pubUpdatedAt.Time
		c.PublicIPUpdatedAt = &t
	}
	_ = json.Unmarshal([]byte(ifacesJSON), &c.Interfaces)
	if c.Interfaces == nil {
		c.Interfaces = []model.NetworkInterface{}
	}
	c.Online = time.Since(c.LastSeenAt) <= clientOnlineTimeout
	return &c, nil
}

// TouchClientHeartbeat refreshes a client's last_seen_at timestamp without modifying NIC/IP data.
func (s *Store) TouchClientHeartbeat(clientID string) error {
	now := time.Now().UTC()
	res, err := s.db.Exec(`UPDATE clients SET last_seen_at = ? WHERE client_id = ?`, now, clientID)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	_, _ = s.db.Exec(`
		UPDATE hosts SET status = ?, last_check_at = ?, last_check_error = '', updated_at = ?
		WHERE client_id = ? AND sync_method = ?`,
		model.StatusOnline, now, now, clientID, model.SyncMethodAgent)
	return nil
}

// MarkClientOffline immediately marks a client offline when it exits gracefully.
func (s *Store) MarkClientOffline(clientID string) error {
	expired := time.Now().UTC().Add(-(clientOnlineTimeout + time.Minute))
	_, err := s.db.Exec(`UPDATE clients SET last_seen_at = ? WHERE client_id = ?`, expired, clientID)
	if err != nil {
		return err
	}
	_, _ = s.db.Exec(`
		UPDATE hosts SET status = ?, last_check_error = '客户端已退出', updated_at = ?
		WHERE client_id = ? AND sync_method = ?`,
		model.StatusOffline, time.Now().UTC(), clientID, model.SyncMethodAgent)
	return nil
}

func (s *Store) DeleteClient(id int64) error {
	res, err := s.db.Exec(`DELETE FROM clients WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteEntry(id int64) error {
	res, err := s.db.Exec(`DELETE FROM host_entries WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// --- Sync Logs ---

func (s *Store) AddLog(l model.SyncLog) error {
	if l.CreatedAt.IsZero() {
		l.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.Exec(`
		INSERT INTO sync_logs (host_id, host_name, host_address, action, trigger, mode, status, message, duration_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.HostID, l.HostName, l.HostAddress, l.Action, l.Trigger, l.Mode, l.Status, l.Message, l.DurationMs, l.CreatedAt)
	if err != nil {
		return err
	}
	// Keep log table bounded (latest 1000 rows).
	_, _ = s.db.Exec(`DELETE FROM sync_logs WHERE id NOT IN (SELECT id FROM sync_logs ORDER BY id DESC LIMIT 1000)`)
	return nil
}

func (s *Store) ListLogs(limit int) ([]model.SyncLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`
		SELECT id, host_id, host_name, host_address, action, trigger, mode, status, message, duration_ms, created_at
		FROM sync_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []model.SyncLog
	for rows.Next() {
		var l model.SyncLog
		if err := rows.Scan(&l.ID, &l.HostID, &l.HostName, &l.HostAddress, &l.Action, &l.Trigger, &l.Mode, &l.Status, &l.Message, &l.DurationMs, &l.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, l)
	}
	if result == nil {
		result = []model.SyncLog{}
	}
	return result, rows.Err()
}

// --- Client One-Time Auth Tokens ---

// ErrTokenUnauthorized indicates missing, invalid, or already-used token.
var ErrTokenUnauthorized = errors.New("未授权：请提供有效的一次性 Token")

func (s *Store) GenerateClientToken(note string) (*model.ClientToken, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	token := "hc_" + hex.EncodeToString(buf)
	now := time.Now().UTC()
	res, err := s.db.Exec(`
		INSERT INTO client_tokens (token, note, used, created_at)
		VALUES (?, ?, 0, ?)`, token, strings.TrimSpace(note), now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &model.ClientToken{
		ID:        id,
		Token:     token,
		Note:      strings.TrimSpace(note),
		Used:      false,
		CreatedAt: now,
	}, nil
}

func (s *Store) ListClientTokens() ([]model.ClientToken, error) {
	rows, err := s.db.Query(`
		SELECT id, token, note, used, bound_client_id, bound_hostname, bound_host_id, used_at, created_at
		FROM client_tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []model.ClientToken
	for rows.Next() {
		var t model.ClientToken
		var used int
		var usedAt sql.NullTime
		if err := rows.Scan(&t.ID, &t.Token, &t.Note, &used, &t.BoundClientID, &t.BoundHostname, &t.BoundHostID, &usedAt, &t.CreatedAt); err != nil {
			return nil, err
		}
		t.Used = used != 0
		if usedAt.Valid {
			tm := usedAt.Time
			t.UsedAt = &tm
		}
		result = append(result, t)
	}
	if result == nil {
		result = []model.ClientToken{}
	}
	return result, rows.Err()
}

func (s *Store) DeleteClientToken(id int64) error {
	res, err := s.db.Exec(`DELETE FROM client_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// AuthorizeClient validates a one-time token for client_id.
// - If token is unused: marks it as used and binds it to (clientID, hostname) immediately.
// - If token is already used: allows ONLY the exact same bound clientID to continue connecting.
// - Otherwise: rejects with a descriptive unauthorized error.
func (s *Store) AuthorizeClient(token, clientID, hostname string) (isNewBinding bool, err error) {
	token = strings.TrimSpace(token)
	clientID = strings.TrimSpace(clientID)
	if token == "" {
		return false, ErrTokenUnauthorized
	}

	var id int64
	var used int
	var boundClientID string
	err = s.db.QueryRow(`SELECT id, used, bound_client_id FROM client_tokens WHERE token = ?`, token).
		Scan(&id, &used, &boundClientID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("%w: Token 不存在", ErrTokenUnauthorized)
	}
	if err != nil {
		return false, err
	}

	if used != 0 {
		if boundClientID != "" && boundClientID == clientID {
			return false, nil
		}
		return false, fmt.Errorf("%w: 该 Token 已被其他主机使用并失效，请重新生成", ErrTokenUnauthorized)
	}

	// Atomically consume the one-time token and bind it to this client_id.
	now := time.Now().UTC()
	res, err := s.db.Exec(`
		UPDATE client_tokens
		SET used = 1, bound_client_id = ?, bound_hostname = ?, used_at = ?
		WHERE id = ? AND used = 0`, clientID, hostname, now, id)
	if err != nil {
		return false, err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return false, fmt.Errorf("%w: 该 Token 已被使用并失效，请重新生成", ErrTokenUnauthorized)
	}
	return true, nil
}

func (s *Store) BindTokenHost(token string, hostID int64, hostname string) {
	_, _ = s.db.Exec(`UPDATE hosts SET auth_token = ? WHERE id = ?`, token, hostID)
	_, _ = s.db.Exec(`UPDATE client_tokens SET bound_host_id = ?, bound_hostname = ? WHERE token = ?`, hostID, hostname, token)
}

// --- Settings ---

func (s *Store) GetSettings() (model.Settings, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DefaultSettings(), nil
	}
	if err != nil {
		return model.DefaultSettings(), err
	}
	st := model.DefaultSettings()
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return model.DefaultSettings(), err
	}
	return st, nil
}

func (s *Store) SaveSettings(st model.Settings) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, settingsKey, string(raw))
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
