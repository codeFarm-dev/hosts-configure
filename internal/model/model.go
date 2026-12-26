package model

import "time"

// OSType represents the target host operating system.
const (
	OSLinux   = "linux"
	OSWindows = "windows"
)

// AuthType represents the SSH authentication method.
const (
	AuthPassword   = "password"
	AuthPrivateKey = "private_key"
)

// SyncMethod represents how hosts configuration is delivered to a target host.
const (
	SyncMethodSSH   = "ssh"
	SyncMethodAgent = "agent"
)

// Connectivity statuses.
const (
	StatusUnknown = "unknown"
	StatusOnline  = "online"
	StatusOffline = "offline"
)

// Sync statuses.
const (
	SyncNever   = "never"
	SyncPending = "pending"
	SyncSuccess = "success"
	SyncSkipped = "skipped"
	SyncFailed  = "failed"
)

// PublicIPInterfaceName is the reserved interface_name used in host_entries to bind a client's reported public IP.
const PublicIPInterfaceName = "__public__"

// Credential stores SSH login credentials (secrets encrypted in DB).
type Credential struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	Username      string    `json:"username"`
	AuthType      string    `json:"auth_type"` // password | private_key
	HasSecret     bool      `json:"has_secret"`
	HasPassphrase bool      `json:"has_passphrase"`
	Description   string    `json:"description"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`

	// Decrypted fields used internally only (never serialized to JSON).
	Secret     string `json:"-"`
	Passphrase string `json:"-"`
}

// CredentialInput is used for creating or updating credentials via API.
type CredentialInput struct {
	Name        string `json:"name"`
	Username    string `json:"username"`
	AuthType    string `json:"auth_type"`
	Secret      string `json:"secret"`
	Passphrase  string `json:"passphrase"`
	Description string `json:"description"`
}

// Host represents a managed Linux or Windows machine.
type Host struct {
	ID               int64      `json:"id"`
	Name             string     `json:"name"`
	Address          string     `json:"address"`
	Port             int        `json:"port"`
	OSType           string     `json:"os_type"` // linux | windows
	HostsPath        string     `json:"hosts_path"`
	SyncMethod       string     `json:"sync_method"` // ssh | agent
	ClientID         string     `json:"client_id"`
	AuthToken        string     `json:"auth_token"`
	AgentSyncPending bool       `json:"agent_sync_pending"`
	CredentialID     int64      `json:"credential_id"`
	CredentialName   string     `json:"credential_name,omitempty"`
	GroupName        string     `json:"group_name"`
	Enabled          bool       `json:"enabled"`
	Incremental      bool       `json:"incremental"` // true = managed block only, false = overwrite full file
	FlushDNS         bool       `json:"flush_dns"`
	Status           string     `json:"status"`
	LatencyMs        int64      `json:"latency_ms"`
	LastCheckAt      *time.Time `json:"last_check_at"`
	LastCheckError   string     `json:"last_check_error"`
	LastSyncAt       *time.Time `json:"last_sync_at"`
	LastSyncStatus   string     `json:"last_sync_status"`
	LastSyncError    string     `json:"last_sync_error"`
	LastSyncHash     string     `json:"last_sync_hash"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// HostInput is used for creating or updating hosts via API.
type HostInput struct {
	Name         string `json:"name"`
	Address      string `json:"address"`
	Port         int    `json:"port"`
	OSType       string `json:"os_type"`
	HostsPath    string `json:"hosts_path"`
	SyncMethod   string `json:"sync_method"`
	ClientID     string `json:"client_id"`
	CredentialID int64  `json:"credential_id"`
	GroupName    string `json:"group_name"`
	Enabled      *bool  `json:"enabled"`
	Incremental  *bool  `json:"incremental"`
	FlushDNS     *bool  `json:"flush_dns"`
}

// HostEntry represents a single managed IP -> hostnames mapping.
type HostEntry struct {
	ID            int64     `json:"id"`
	IP            string    `json:"ip"`
	Hostnames     string    `json:"hostnames"`
	Comment       string    `json:"comment"`
	Enabled       bool      `json:"enabled"`
	SortOrder     int       `json:"sort_order"`
	ClientID      string    `json:"client_id"`
	InterfaceName string    `json:"interface_name"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// HostEntryInput is used for creating or updating a hosts entry.
type HostEntryInput struct {
	IP            string `json:"ip"`
	Hostnames     string `json:"hostnames"`
	Comment       string `json:"comment"`
	Enabled       *bool  `json:"enabled"`
	SortOrder     int    `json:"sort_order"`
	ClientID      string `json:"client_id"`
	InterfaceName string `json:"interface_name"`
}

// NetworkInterface represents a reported network interface on a client machine.
type NetworkInterface struct {
	Name       string   `json:"name"`
	MAC        string   `json:"mac"`
	IPs        []string `json:"ips"`
	IsUp       bool     `json:"is_up"`
	IsLoopback bool     `json:"is_loopback"`
}

// Client represents a reporting hosts-agent instance (Linux or Windows).
type Client struct {
	ID                int64              `json:"id"`
	ClientID          string             `json:"client_id"`
	Hostname          string             `json:"hostname"`
	OSType            string             `json:"os_type"`
	Interfaces        []NetworkInterface `json:"interfaces"`
	PublicIP          string             `json:"public_ip"`
	PublicIPUpdatedAt *time.Time         `json:"public_ip_updated_at,omitempty"`
	RemoteAddr        string             `json:"remote_addr"`
	AgentVersion      string             `json:"agent_version"`
	Online            bool               `json:"online"`
	LastSeenAt        time.Time          `json:"last_seen_at"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
}

// ClientReport is the JSON payload sent by hosts-agent periodically.
type ClientReport struct {
	ClientID     string             `json:"client_id"`
	Token        string             `json:"token"`
	Hostname     string             `json:"hostname"`
	OSType       string             `json:"os_type"`
	Interfaces   []NetworkInterface `json:"interfaces"`
	PublicIP     string             `json:"public_ip,omitempty"`
	AgentVersion string             `json:"agent_version"`
}

// ClientToken represents a one-time client enrollment/authorization token.
type ClientToken struct {
	ID            int64      `json:"id"`
	Token         string     `json:"token"`
	Note          string     `json:"note"`
	Used          bool       `json:"used"`
	BoundClientID string     `json:"bound_client_id"`
	BoundHostname string     `json:"bound_hostname"`
	BoundHostID   int64      `json:"bound_host_id"`
	UsedAt        *time.Time `json:"used_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

// AgentHostsSync is returned to hosts-agent when the host is configured for agent delivery.
type AgentHostsSync struct {
	Enabled     bool        `json:"enabled"`
	Force       bool        `json:"force"`
	Incremental bool        `json:"incremental"`
	FlushDNS    bool        `json:"flush_dns"`
	HostsPath   string      `json:"hosts_path"`
	Entries     []HostEntry `json:"entries"`
	Hash        string      `json:"hash"`
}

// ClientSyncResult is reported back by hosts-agent after applying hosts locally.
type ClientSyncResult struct {
	ClientID    string `json:"client_id"`
	Token       string `json:"token"`
	Status      string `json:"status"` // success | skipped | failed
	Hash        string `json:"hash"`
	Message     string `json:"message"`
	DurationMs  int64  `json:"duration_ms"`
	Incremental bool   `json:"incremental"`
}

// ClientAddEntryInput binds a client's specific interface IP + edited hostname to host_entries.
type ClientAddEntryInput struct {
	InterfaceName string `json:"interface_name"`
	IP            string `json:"ip"`
	Hostnames     string `json:"hostnames"`
	Comment       string `json:"comment"`
}

// ClientBindPublicIPInput binds a client's reported public IP to one or more hostnames in host_entries.
type ClientBindPublicIPInput struct {
	IP        string `json:"ip"`
	Hostnames string `json:"hostnames"`
	Comment   string `json:"comment"`
}

// LANDevice represents a single discovered host inside a LAN subnet.
type LANDevice struct {
	IP       string   `json:"ip"`
	MAC      string   `json:"mac,omitempty"`
	Hostname string   `json:"hostname,omitempty"`
	Source   string   `json:"source,omitempty"` // local | ptr | nbns | arp | ping
	PingOK   bool     `json:"ping_ok"`
	IsLocal  bool     `json:"is_local,omitempty"`
	FoundBy  []string `json:"found_by,omitempty"`
}

// LANScanReport is sent by hosts-agent for each completed subnet scan (and once with Done=true).
type LANScanReport struct {
	ScanID       string      `json:"scan_id"`
	ClientID     string      `json:"client_id"`
	Token        string      `json:"token"`
	Hostname     string      `json:"hostname"`
	Subnet       string      `json:"subnet"`
	Interface    string      `json:"interface"`
	LocalIP      string      `json:"local_ip"`
	Devices      []LANDevice `json:"devices"`
	Done         bool        `json:"done"`
	TotalSubnets int         `json:"total_subnets"`
	DoneSubnets  int         `json:"done_subnets"`
	DurationMs   int64       `json:"duration_ms"`
	Error        string      `json:"error,omitempty"`
}

// LANSubnetSnapshot is the deduplicated, aggregated view of a single subnet returned to the UI.
type LANSubnetSnapshot struct {
	Subnet    string      `json:"subnet"`
	Devices   []LANDevice `json:"devices"`
	ScannedBy []string    `json:"scanned_by"`
}

// LANScanClientState tracks per-client progress during a scan.
type LANScanClientState struct {
	ClientID     string `json:"client_id"`
	Hostname     string `json:"hostname"`
	OSType       string `json:"os_type"`
	Status       string `json:"status"` // pending | scanning | done | error
	TotalSubnets int    `json:"total_subnets"`
	DoneSubnets  int    `json:"done_subnets"`
	DurationMs   int64  `json:"duration_ms"`
	Error        string `json:"error,omitempty"`
}

// LANScanSnapshot is the full scan status response for the Web UI.
type LANScanSnapshot struct {
	ScanID          string               `json:"scan_id"`
	Status          string               `json:"status"` // idle | running | done
	StartedAt       *time.Time           `json:"started_at,omitempty"`
	FinishedAt      *time.Time           `json:"finished_at,omitempty"`
	Clients         []LANScanClientState `json:"clients"`
	Subnets         []LANSubnetSnapshot  `json:"subnets"`
	TotalDevices    int                  `json:"total_devices"`
	HiddenSingleIPs int                  `json:"hidden_single_ips"`
}

// SyncLog records connectivity checks and hosts sync operations.
type SyncLog struct {
	ID          int64     `json:"id"`
	HostID      int64     `json:"host_id"`
	HostName    string    `json:"host_name"`
	HostAddress string    `json:"host_address"`
	Action      string    `json:"action"`  // check | sync
	Trigger     string    `json:"trigger"` // manual | schedule
	Mode        string    `json:"mode"`    // incremental | full | ""
	Status      string    `json:"status"`  // online | offline | success | skipped | failed
	Message     string    `json:"message"`
	DurationMs  int64     `json:"duration_ms"`
	CreatedAt   time.Time `json:"created_at"`
}

// Settings holds global scheduler and sync configuration.
type Settings struct {
	CheckEnabled         bool `json:"check_enabled"`
	CheckIntervalSeconds int  `json:"check_interval_seconds"`
	SyncEnabled          bool `json:"sync_enabled"`
	SyncIntervalSeconds  int  `json:"sync_interval_seconds"`
	DefaultIncremental   bool `json:"default_incremental"`
	SSHTimeoutSeconds    int  `json:"ssh_timeout_seconds"`
	MaxConcurrency       int  `json:"max_concurrency"`
}

// EffectiveHostsPath returns the configured hosts path or the OS default.
func (h *Host) EffectiveHostsPath() string {
	if h.HostsPath != "" {
		return h.HostsPath
	}
	if h.OSType == OSWindows {
		return `C:/Windows/System32/drivers/etc/hosts`
	}
	return `/etc/hosts`
}

// DefaultSettings returns sensible default scheduler/connection settings.
func DefaultSettings() Settings {
	return Settings{
		CheckEnabled:         true,
		CheckIntervalSeconds: 300,
		SyncEnabled:          false,
		SyncIntervalSeconds:  600,
		DefaultIncremental:   true,
		SSHTimeoutSeconds:    10,
		MaxConcurrency:       10,
	}
}
