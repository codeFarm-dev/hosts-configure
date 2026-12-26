package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"hosts-configure/internal/auth"
	"hosts-configure/internal/hosts"
	"hosts-configure/internal/model"
	"hosts-configure/internal/remote"
	"hosts-configure/internal/scheduler"
	"hosts-configure/internal/store"
)

// Server serves the REST API and embedded web UI.
type Server struct {
	store     *store.Store
	remote    *remote.Client
	scheduler *scheduler.Runner
	auth      *auth.Manager
	scan      *scanManager
	staticFS  fs.FS
	mux       *http.ServeMux
}

// NewServer creates a new HTTP Server.
func NewServer(st *store.Store, rem *remote.Client, sched *scheduler.Runner, authMgr *auth.Manager, staticFS fs.FS) *Server {
	s := &Server{
		store:     st,
		remote:    rem,
		scheduler: sched,
		auth:      authMgr,
		scan:      newScanManager(),
		staticFS:  staticFS,
		mux:       http.NewServeMux(),
	}
	s.routes()
	return s
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	// Admin auth (public endpoints)
	s.mux.HandleFunc("GET /api/auth/status", s.authStatus)
	s.mux.HandleFunc("POST /api/auth/setup", s.authSetup)
	s.mux.HandleFunc("POST /api/auth/login", s.authLogin)

	// Credentials (protected)
	s.mux.HandleFunc("GET /api/credentials", s.requireAuth(s.listCredentials))
	s.mux.HandleFunc("POST /api/credentials", s.requireAuth(s.createCredential))
	s.mux.HandleFunc("PUT /api/credentials/{id}", s.requireAuth(s.updateCredential))
	s.mux.HandleFunc("DELETE /api/credentials/{id}", s.requireAuth(s.deleteCredential))

	// Hosts (protected)
	s.mux.HandleFunc("GET /api/hosts", s.requireAuth(s.listHosts))
	s.mux.HandleFunc("POST /api/hosts", s.requireAuth(s.createHost))
	s.mux.HandleFunc("PUT /api/hosts/{id}", s.requireAuth(s.updateHost))
	s.mux.HandleFunc("DELETE /api/hosts/{id}", s.requireAuth(s.deleteHost))
	s.mux.HandleFunc("POST /api/hosts/{id}/check", s.requireAuth(s.checkHost))
	s.mux.HandleFunc("POST /api/hosts/{id}/sync", s.requireAuth(s.syncHost))
	s.mux.HandleFunc("GET /api/hosts/{id}/remote-hosts", s.requireAuth(s.readRemoteHosts))
	s.mux.HandleFunc("POST /api/hosts/check-all", s.requireAuth(s.checkAllHosts))
	s.mux.HandleFunc("POST /api/hosts/sync-all", s.requireAuth(s.syncAllHosts))

	// Managed host entries (protected)
	s.mux.HandleFunc("GET /api/entries", s.requireAuth(s.listEntries))
	s.mux.HandleFunc("POST /api/entries", s.requireAuth(s.createEntry))
	s.mux.HandleFunc("PUT /api/entries/{id}", s.requireAuth(s.updateEntry))
	s.mux.HandleFunc("DELETE /api/entries/{id}", s.requireAuth(s.deleteEntry))
	s.mux.HandleFunc("GET /api/entries/preview", s.requireAuth(s.previewEntries))

	// Client download (public endpoints — detect OS/arch and redirect to GitHub Release)
	s.mux.HandleFunc("GET /api/client/latest", s.getLatestClient)
	s.mux.HandleFunc("GET /api/client/download", s.downloadClient)

	// Clients (agent endpoints use one-time client Token; management endpoints use admin auth)
	s.mux.HandleFunc("POST /api/clients/report", s.reportClient)
	s.mux.HandleFunc("POST /api/clients/heartbeat", s.clientHeartbeat)
	s.mux.HandleFunc("POST /api/clients/offline", s.reportClientOffline)
	s.mux.HandleFunc("POST /api/clients/sync-result", s.reportClientSyncResult)
	s.mux.HandleFunc("GET /api/clients/scan-poll", s.clientScanPoll)
	s.mux.HandleFunc("POST /api/clients/scan-result", s.reportClientScanResult)
	s.mux.HandleFunc("GET /api/clients", s.requireAuth(s.listClients))
	s.mux.HandleFunc("DELETE /api/clients/{id}", s.requireAuth(s.deleteClient))
	s.mux.HandleFunc("POST /api/clients/{id}/add-entry", s.requireAuth(s.addEntryFromClient))
	s.mux.HandleFunc("POST /api/clients/{id}/bind-public-ip", s.requireAuth(s.bindPublicIPFromClient))

	// LAN Scan (protected)
	s.mux.HandleFunc("POST /api/scan/start", s.requireAuth(s.startLANScan))
	s.mux.HandleFunc("GET /api/scan/status", s.requireAuth(s.getLANScanStatus))

	// One-time client authorization tokens (protected)
	s.mux.HandleFunc("GET /api/tokens", s.requireAuth(s.listTokens))
	s.mux.HandleFunc("POST /api/tokens", s.requireAuth(s.generateToken))
	s.mux.HandleFunc("DELETE /api/tokens/{id}", s.requireAuth(s.deleteToken))

	// Logs & Settings (protected)
	s.mux.HandleFunc("GET /api/logs", s.requireAuth(s.listLogs))
	s.mux.HandleFunc("GET /api/settings", s.requireAuth(s.getSettings))
	s.mux.HandleFunc("PUT /api/settings", s.requireAuth(s.saveSettings))

	// Static Web UI
	if s.staticFS != nil {
		fileServer := http.FileServer(http.FS(s.staticFS))
		s.mux.Handle("/", fileServer)
	}
}

// --- Admin Auth ---

func extractAuthToken(r *http.Request) string {
	if h := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return strings.TrimSpace(r.Header.Get("X-Auth-Token"))
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			next(w, r)
			return
		}
		if !s.auth.IsConfigured() {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":      "尚未设置管理密码",
				"configured": false,
			})
			return
		}
		if !s.auth.ValidateToken(extractAuthToken(r)) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":      "请先登录管理后台",
				"configured": true,
			})
			return
		}
		next(w, r)
	}
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	configured := s.auth != nil && s.auth.IsConfigured()
	authenticated := configured && s.auth.ValidateToken(extractAuthToken(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":    configured,
		"authenticated": authenticated,
		"auth_file":     "data/admin.auth",
	})
}

func (s *Server) authSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	token, err := s.auth.Setup(in.Password)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"token": token,
	})
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	token, err := s.auth.Login(in.Password)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"token": token,
	})
}

// --- Credentials ---

func (s *Server) listCredentials(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListCredentials()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) createCredential(w http.ResponseWriter, r *http.Request) {
	var in model.CredentialInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Username = strings.TrimSpace(in.Username)
	in.AuthType = strings.TrimSpace(in.AuthType)
	if in.Name == "" || in.Username == "" {
		writeErr(w, http.StatusBadRequest, "凭据名称和用户名不能为空")
		return
	}
	if in.AuthType != model.AuthPassword && in.AuthType != model.AuthPrivateKey {
		writeErr(w, http.StatusBadRequest, "认证方式必须为 password 或 private_key")
		return
	}
	if in.Secret == "" {
		writeErr(w, http.StatusBadRequest, "密码或私钥内容不能为空")
		return
	}

	cred, err := s.store.CreateCredential(in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, cred)
}

func (s *Server) updateCredential(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var in model.CredentialInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Username = strings.TrimSpace(in.Username)
	if in.Name == "" || in.Username == "" {
		writeErr(w, http.StatusBadRequest, "凭据名称和用户名不能为空")
		return
	}
	if in.AuthType != model.AuthPassword && in.AuthType != model.AuthPrivateKey {
		writeErr(w, http.StatusBadRequest, "认证方式必须为 password 或 private_key")
		return
	}

	cred, err := s.store.UpdateCredential(id, in)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "凭据不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cred)
}

func (s *Server) deleteCredential(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.store.DeleteCredential(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "凭据不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Hosts ---

func (s *Server) listHosts(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListHosts()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) createHost(w http.ResponseWriter, r *http.Request) {
	var in model.HostInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateHostInput(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	st, _ := s.store.GetSettings()
	host, err := s.store.CreateHost(in, st.DefaultIncremental)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, host)
}

func (s *Server) updateHost(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var in model.HostInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateHostInput(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	host, err := s.store.UpdateHost(id, in)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "主机不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, host)
}

func (s *Server) deleteHost(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.store.DeleteHost(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "主机不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) checkHost(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	logEntry, err := s.scheduler.CheckHost(r.Context(), id, "manual")
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "主机或凭据不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, logEntry)
}

func (s *Server) syncHost(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	logEntry, err := s.scheduler.SyncHost(r.Context(), id, "manual")
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "主机或凭据不存在")
		return
	}
	if err != nil && logEntry.HostID == 0 {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, logEntry)
}

func (s *Server) readRemoteHosts(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	host, err := s.store.GetHost(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "主机不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cred, err := s.store.GetCredential(host.CredentialID, true)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	st, _ := s.store.GetSettings()
	content, err := s.remote.ReadHosts(r.Context(), *host, *cred, time.Duration(st.SSHTimeoutSeconds)*time.Second)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"path":    host.EffectiveHostsPath(),
		"content": content,
	})
}

func (s *Server) checkAllHosts(w http.ResponseWriter, r *http.Request) {
	results := s.scheduler.CheckAll(r.Context(), "manual")
	writeJSON(w, http.StatusOK, results)
}

func (s *Server) syncAllHosts(w http.ResponseWriter, r *http.Request) {
	results := s.scheduler.SyncAll(r.Context(), "manual")
	writeJSON(w, http.StatusOK, results)
}

// --- Entries ---

func (s *Server) listEntries(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListEntries()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) createEntry(w http.ResponseWriter, r *http.Request) {
	var in model.HostEntryInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.IP = strings.TrimSpace(in.IP)
	in.Hostnames = strings.Join(strings.Fields(in.Hostnames), " ")
	if err := hosts.ValidateEntry(in.IP, in.Hostnames); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	entry, err := s.store.CreateEntry(in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) updateEntry(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var in model.HostEntryInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.IP = strings.TrimSpace(in.IP)
	in.Hostnames = strings.Join(strings.Fields(in.Hostnames), " ")
	if err := hosts.ValidateEntry(in.IP, in.Hostnames); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	entry, err := s.store.UpdateEntry(id, in)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "条目不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) deleteEntry(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.store.DeleteEntry(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "条目不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) previewEntries(w http.ResponseWriter, r *http.Request) {
	entries, err := s.store.ListEntries()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	rendered := hosts.RenderEntries(entries)
	block := hosts.BuildManagedBlock(rendered)
	writeJSON(w, http.StatusOK, map[string]string{
		"block": block,
	})
}

// --- Clients ---

func (s *Server) reportClient(w http.ResponseWriter, r *http.Request) {
	var rep model.ClientReport
	if err := decodeJSON(r, &rep); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rep.ClientID = strings.TrimSpace(rep.ClientID)
	rep.Token = strings.TrimSpace(rep.Token)
	rep.Hostname = strings.TrimSpace(rep.Hostname)
	rep.OSType = strings.ToLower(strings.TrimSpace(rep.OSType))
	rep.PublicIP = strings.TrimSpace(rep.PublicIP)
	if rep.PublicIP != "" {
		addr, err := netip.ParseAddr(rep.PublicIP)
		if err != nil {
			rep.PublicIP = ""
		} else {
			rep.PublicIP = addr.String()
		}
	}
	if rep.ClientID == "" || rep.Hostname == "" {
		writeErr(w, http.StatusBadRequest, "client_id 和 hostname 不能为空")
		return
	}
	if _, authErr := s.store.AuthorizeClient(rep.Token, rep.ClientID, rep.Hostname); authErr != nil {
		if errors.Is(authErr, store.ErrTokenUnauthorized) {
			writeErr(w, http.StatusForbidden, authErr.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, authErr.Error())
		return
	}
	remoteAddr := r.RemoteAddr
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		remoteAddr = strings.Split(xff, ",")[0]
	}
	client, updated, err := s.store.UpsertClientReport(rep, remoteAddr)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	var hostsSync *model.AgentHostsSync
	if host, hErr := s.store.GetHostByClientID(rep.ClientID); hErr == nil {
		s.store.BindTokenHost(rep.Token, host.ID, rep.Hostname)
		if host.Enabled && host.SyncMethod == model.SyncMethodAgent {
			entries, eErr := s.store.ListEntries()
			if eErr == nil {
				rendered := hosts.RenderEntries(entries)
				hostsSync = &model.AgentHostsSync{
					Enabled:     true,
					Force:       host.AgentSyncPending,
					Incremental: host.Incremental,
					FlushDNS:    host.FlushDNS,
					HostsPath:   host.HostsPath,
					Entries:     entries,
					Hash:        hosts.Hash(rendered + "|inc=" + strconv.FormatBool(host.Incremental)),
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"client":     client,
		"updated":    updated,
		"hosts_sync": hostsSync,
	})
}

func (s *Server) clientHeartbeat(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ClientID string `json:"client_id"`
		Token    string `json:"token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.ClientID = strings.TrimSpace(in.ClientID)
	in.Token = strings.TrimSpace(in.Token)
	if in.ClientID == "" {
		writeErr(w, http.StatusBadRequest, "client_id 不能为空")
		return
	}
	if _, authErr := s.store.AuthorizeClient(in.Token, in.ClientID, ""); authErr != nil {
		if errors.Is(authErr, store.ErrTokenUnauthorized) {
			writeErr(w, http.StatusForbidden, authErr.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, authErr.Error())
		return
	}
	if err := s.store.TouchClientHeartbeat(in.ClientID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Client record not yet created; ask agent to send a full IP report once.
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "need_report": true})
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	var hostsSync *model.AgentHostsSync
	if host, hErr := s.store.GetHostByClientID(in.ClientID); hErr == nil && host.Enabled && host.SyncMethod == model.SyncMethodAgent {
		entries, eErr := s.store.ListEntries()
		if eErr == nil {
			rendered := hosts.RenderEntries(entries)
			hostsSync = &model.AgentHostsSync{
				Enabled:     true,
				Force:       host.AgentSyncPending,
				Incremental: host.Incremental,
				FlushDNS:    host.FlushDNS,
				HostsPath:   host.HostsPath,
				Entries:     entries,
				Hash:        hosts.Hash(rendered + "|inc=" + strconv.FormatBool(host.Incremental)),
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"hosts_sync": hostsSync,
		"scan_id":    s.scan.PendingScanIDFor(in.ClientID),
	})
}

func (s *Server) reportClientOffline(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ClientID string `json:"client_id"`
		Token    string `json:"token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.ClientID = strings.TrimSpace(in.ClientID)
	in.Token = strings.TrimSpace(in.Token)
	if in.ClientID == "" {
		writeErr(w, http.StatusBadRequest, "client_id 不能为空")
		return
	}
	if host, err := s.store.GetHostByClientID(in.ClientID); err == nil {
		if host.AuthToken != "" && in.Token != host.AuthToken {
			writeErr(w, http.StatusForbidden, "未授权：Token 不匹配")
			return
		}
	}
	if err := s.store.MarkClientOffline(in.ClientID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) reportClientSyncResult(w http.ResponseWriter, r *http.Request) {
	var res model.ClientSyncResult
	if err := decodeJSON(r, &res); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res.ClientID = strings.TrimSpace(res.ClientID)
	res.Token = strings.TrimSpace(res.Token)
	if res.ClientID == "" {
		writeErr(w, http.StatusBadRequest, "client_id 不能为空")
		return
	}
	host, err := s.store.GetHostByClientID(res.ClientID)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "未找到对应主机")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if host.AuthToken == "" || res.Token != host.AuthToken {
		writeErr(w, http.StatusForbidden, "未授权：Token 不匹配")
		return
	}

	status := res.Status
	if status != model.SyncSuccess && status != model.SyncSkipped && status != model.SyncFailed {
		status = model.SyncFailed
	}
	syncErr := ""
	if status == model.SyncFailed {
		syncErr = res.Message
	}
	_ = s.store.SetHostAgentSyncPending(host.ID, false)
	_ = s.store.UpdateHostSyncStatus(host.ID, status, syncErr, res.Hash)

	mode := "incremental"
	if !res.Incremental {
		mode = "full"
	}
	_ = s.store.AddLog(model.SyncLog{
		HostID:      host.ID,
		HostName:    host.Name,
		HostAddress: host.Address,
		Action:      "sync",
		Trigger:     "agent",
		Mode:        mode,
		Status:      status,
		Message:     res.Message,
		DurationMs:  res.DurationMs,
		CreatedAt:   time.Now().UTC(),
	})

	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) listClients(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListClients()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.store.DeleteClient(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "客户端不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) addEntryFromClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	client, err := s.store.GetClient(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "客户端不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	var in model.ClientAddEntryInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.InterfaceName = strings.TrimSpace(in.InterfaceName)
	in.IP = strings.TrimSpace(in.IP)
	in.Hostnames = strings.Join(strings.Fields(in.Hostnames), " ")
	if in.InterfaceName == "" {
		writeErr(w, http.StatusBadRequest, "网卡名称不能为空")
		return
	}
	if err := hosts.ValidateEntry(in.IP, in.Hostnames); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	comment := strings.TrimSpace(in.Comment)
	if comment == "" {
		comment = "client:" + client.Hostname + "/" + in.InterfaceName
	}

	enabled := true
	entry, err := s.store.CreateEntry(model.HostEntryInput{
		IP:            in.IP,
		Hostnames:     in.Hostnames,
		Comment:       comment,
		Enabled:       &enabled,
		ClientID:      client.ClientID,
		InterfaceName: in.InterfaceName,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) bindPublicIPFromClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	client, err := s.store.GetClient(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "客户端不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	var in model.ClientBindPublicIPInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ip := strings.TrimSpace(in.IP)
	if ip == "" {
		ip = strings.TrimSpace(client.PublicIP)
	}
	hostnames := strings.Join(strings.Fields(in.Hostnames), " ")
	if ip == "" {
		writeErr(w, http.StatusBadRequest, "该客户端尚未上报公网 IP")
		return
	}
	if err := hosts.ValidateEntry(ip, hostnames); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	comment := strings.TrimSpace(in.Comment)
	if comment == "" {
		comment = "public-ip:" + client.Hostname
	}

	enabled := true
	entry, err := s.store.CreateEntry(model.HostEntryInput{
		IP:            ip,
		Hostnames:     hostnames,
		Comment:       comment,
		Enabled:       &enabled,
		ClientID:      client.ClientID,
		InterfaceName: model.PublicIPInterfaceName,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

// --- Tokens ---

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListClientTokens()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) generateToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Note string `json:"note"`
	}
	_ = decodeJSON(r, &in)
	tok, err := s.store.GenerateClientToken(in.Note)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, tok)
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.store.DeleteClientToken(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "Token 不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Logs & Settings ---

func (s *Server) listLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	logs, err := s.store.ListLogs(limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var st model.Settings
	if err := decodeJSON(r, &st); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if st.CheckIntervalSeconds < 10 {
		st.CheckIntervalSeconds = 10
	}
	if st.SyncIntervalSeconds < 10 {
		st.SyncIntervalSeconds = 10
	}
	if st.SSHTimeoutSeconds < 3 {
		st.SSHTimeoutSeconds = 3
	}
	if st.MaxConcurrency < 1 {
		st.MaxConcurrency = 1
	}
	if err := s.store.SaveSettings(st); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.scheduler.Reload()
	writeJSON(w, http.StatusOK, st)
}

// --- Helpers ---

func validateHostInput(in *model.HostInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Address = strings.TrimSpace(in.Address)
	in.OSType = strings.ToLower(strings.TrimSpace(in.OSType))
	in.SyncMethod = strings.ToLower(strings.TrimSpace(in.SyncMethod))
	if in.SyncMethod == "" {
		in.SyncMethod = model.SyncMethodSSH
	}
	in.HostsPath = strings.TrimSpace(in.HostsPath)
	in.GroupName = strings.TrimSpace(in.GroupName)

	if in.Name == "" || in.Address == "" {
		return errors.New("主机名称和地址不能为空")
	}
	if in.OSType != model.OSLinux && in.OSType != model.OSWindows {
		return errors.New("系统类型必须为 linux 或 windows")
	}
	if in.SyncMethod != model.SyncMethodSSH && in.SyncMethod != model.SyncMethodAgent {
		return errors.New("下发方式必须为 ssh 或 agent")
	}
	if in.SyncMethod == model.SyncMethodSSH && in.CredentialID <= 0 {
		return errors.New("SSH 下发方式必须选择凭据")
	}
	if in.Port <= 0 {
		in.Port = 22
	}
	if in.Port > 65535 {
		return errors.New("端口号无效")
	}
	return nil
}

func parseID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("无效的 ID")
	}
	return id, nil
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
