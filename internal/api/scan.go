package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hosts-configure/internal/model"
	"hosts-configure/internal/store"
)

type scanSubnetAgg struct {
	subnet    string
	devices   map[string]*model.LANDevice
	scannedBy map[string]struct{}
}

type scanManager struct {
	mu       sync.RWMutex
	scanID   string
	status   string // idle | running | done
	started  time.Time
	finished time.Time
	clients  map[string]*model.LANScanClientState
	subnets  map[string]*scanSubnetAgg
	notifyCh chan struct{}
}

func newScanManager() *scanManager {
	return &scanManager{
		status:   "idle",
		clients:  make(map[string]*model.LANScanClientState),
		subnets:  make(map[string]*scanSubnetAgg),
		notifyCh: make(chan struct{}),
	}
}

func generateScanID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "scan-" + hex.EncodeToString(b)
}

// Start resets scan state for the given online clients and wakes all long-polling agents.
func (m *scanManager) Start(onlineClients []model.Client) model.LANScanSnapshot {
	m.mu.Lock()
	m.scanID = generateScanID()
	m.started = time.Now().UTC()
	m.finished = time.Time{}
	m.clients = make(map[string]*model.LANScanClientState, len(onlineClients))
	m.subnets = make(map[string]*scanSubnetAgg)

	for _, c := range onlineClients {
		m.clients[c.ClientID] = &model.LANScanClientState{
			ClientID: c.ClientID,
			Hostname: c.Hostname,
			OSType:   c.OSType,
			Status:   "pending",
		}
	}
	if len(onlineClients) == 0 {
		m.status = "done"
		m.finished = m.started
	} else {
		m.status = "running"
	}

	// Broadcast wake-up to all waiting long-poll requests.
	close(m.notifyCh)
	m.notifyCh = make(chan struct{})
	m.mu.Unlock()

	return m.Snapshot()
}

// PendingScanIDFor returns the active scan ID if this client still needs to run it.
func (m *scanManager) PendingScanIDFor(clientID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.status != "running" || m.scanID == "" {
		return ""
	}
	cs, ok := m.clients[clientID]
	if !ok || cs.Status == "pending" {
		if ok {
			return m.scanID
		}
	}
	return ""
}

// WaitChannel returns the current broadcast channel for long-polling.
func (m *scanManager) WaitChannel() <-chan struct{} {
	m.mu.RLock()
	ch := m.notifyCh
	m.mu.RUnlock()
	return ch
}

// ApplyReport merges a streaming subnet report from a client.
func (m *scanManager) ApplyReport(rep model.LANScanReport) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.scanID == "" || rep.ScanID != m.scanID {
		return
	}

	cs, ok := m.clients[rep.ClientID]
	if !ok {
		cs = &model.LANScanClientState{
			ClientID: rep.ClientID,
			Hostname: rep.Hostname,
		}
		m.clients[rep.ClientID] = cs
	}
	if rep.Hostname != "" {
		cs.Hostname = rep.Hostname
	}
	if rep.TotalSubnets > 0 {
		cs.TotalSubnets = rep.TotalSubnets
	}
	if rep.DoneSubnets > cs.DoneSubnets {
		cs.DoneSubnets = rep.DoneSubnets
	}
	if rep.DurationMs > cs.DurationMs {
		cs.DurationMs = rep.DurationMs
	}
	if rep.Error != "" {
		cs.Error = rep.Error
	}

	if rep.Done {
		if rep.Error != "" && cs.DoneSubnets == 0 {
			cs.Status = "error"
		} else {
			cs.Status = "done"
		}
	} else {
		cs.Status = "scanning"
	}

	// Merge devices into subnet bucket with IP + hostname deduplication.
	if rep.Subnet != "" && len(rep.Devices) > 0 {
		agg, exists := m.subnets[rep.Subnet]
		if !exists {
			agg = &scanSubnetAgg{
				subnet:    rep.Subnet,
				devices:   make(map[string]*model.LANDevice),
				scannedBy: make(map[string]struct{}),
			}
			m.subnets[rep.Subnet] = agg
		}
		sourceName := rep.Hostname
		if sourceName == "" {
			sourceName = rep.ClientID[:min(8, len(rep.ClientID))]
		}
		agg.scannedBy[sourceName] = struct{}{}

		for _, d := range rep.Devices {
			ip := strings.TrimSpace(d.IP)
			if ip == "" {
				continue
			}
			existing, found := agg.devices[ip]
			if !found {
				cp := d
				cp.IP = ip
				cp.MAC = strings.ToLower(strings.TrimSpace(d.MAC))
				cp.Hostname = strings.TrimSpace(d.Hostname)
				cp.FoundBy = []string{sourceName}
				agg.devices[ip] = &cp
				continue
			}

			// Deduplicate / merge fields for the same IP.
			if d.PingOK {
				existing.PingOK = true
			}
			if d.IsLocal {
				existing.IsLocal = true
			}
			if existing.MAC == "" && d.MAC != "" {
				existing.MAC = strings.ToLower(strings.TrimSpace(d.MAC))
			}
			newHost := strings.TrimSpace(d.Hostname)
			if newHost != "" {
				if existing.Hostname == "" {
					existing.Hostname = newHost
					existing.Source = d.Source
				} else if !strings.EqualFold(existing.Hostname, newHost) {
					// Prefer local or ptr hostname over nbns/fallback when both are valid.
					if d.IsLocal || (d.Source == "ptr" && existing.Source != "local" && existing.Source != "ptr") {
						existing.Hostname = newHost
						existing.Source = d.Source
					}
				} else if existing.Source == "nbns" && (d.Source == "ptr" || d.Source == "local") {
					// Same name ignoring case: prefer mixed-case PTR/local over all-caps NBNS.
					existing.Hostname = newHost
					existing.Source = d.Source
				}
			}

			hasSrc := false
			for _, f := range existing.FoundBy {
				if f == sourceName {
					hasSrc = true
					break
				}
			}
			if !hasSrc {
				existing.FoundBy = append(existing.FoundBy, sourceName)
			}
		}
	}

	// Mark overall scan done when all target clients finish.
	allDone := true
	for _, c := range m.clients {
		if c.Status != "done" && c.Status != "error" {
			allDone = false
			break
		}
	}
	if allDone {
		m.status = "done"
		if m.finished.IsZero() {
			m.finished = time.Now().UTC()
		}
	}
}

// Snapshot builds the filtered, sorted snapshot for the Web UI.
// Subnets containing only 1 IP (e.g. isolated VM/tunnel NICs) are hidden.
func (m *scanManager) Snapshot() model.LANScanSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()

	snap := model.LANScanSnapshot{
		ScanID: m.scanID,
		Status: m.status,
	}
	if !m.started.IsZero() {
		t := m.started
		snap.StartedAt = &t
	}
	if !m.finished.IsZero() {
		t := m.finished
		snap.FinishedAt = &t
	}

	for _, cs := range m.clients {
		snap.Clients = append(snap.Clients, *cs)
	}
	sort.Slice(snap.Clients, func(i, j int) bool {
		return snap.Clients[i].Hostname < snap.Clients[j].Hostname
	})

	for _, agg := range m.subnets {
		var devs []model.LANDevice
		for _, d := range agg.devices {
			// Skip records that have neither hostname nor MAC address (unless it is the client itself).
			if !d.IsLocal && strings.TrimSpace(d.Hostname) == "" && strings.TrimSpace(d.MAC) == "" {
				continue
			}
			devs = append(devs, *d)
		}
		if len(devs) <= 1 {
			snap.HiddenSingleIPs++
			continue
		}
		sort.Slice(devs, func(i, j int) bool {
			return ipLastOctet(devs[i].IP) < ipLastOctet(devs[j].IP)
		})
		var scanners []string
		for s := range agg.scannedBy {
			scanners = append(scanners, s)
		}
		sort.Strings(scanners)

		snap.TotalDevices += len(devs)
		snap.Subnets = append(snap.Subnets, model.LANSubnetSnapshot{
			Subnet:    agg.subnet,
			Devices:   devs,
			ScannedBy: scanners,
		})
	}
	sort.Slice(snap.Subnets, func(i, j int) bool {
		return snap.Subnets[i].Subnet < snap.Subnets[j].Subnet
	})

	return snap
}

func ipLastOctet(ip string) int {
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return 0
	}
	v, _ := strconv.Atoi(parts[3])
	return v
}

// --- HTTP Handlers ---

func (s *Server) startLANScan(w http.ResponseWriter, r *http.Request) {
	allClients, err := s.store.ListClients()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var online []model.Client
	for _, c := range allClients {
		if c.Online {
			online = append(online, c)
		}
	}
	snap := s.scan.Start(online)
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) getLANScanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.scan.Snapshot())
}

func (s *Server) clientScanPoll(w http.ResponseWriter, r *http.Request) {
	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if clientID == "" {
		writeErr(w, http.StatusBadRequest, "client_id 不能为空")
		return
	}
	if _, authErr := s.store.AuthorizeClient(token, clientID, ""); authErr != nil {
		if errors.Is(authErr, store.ErrTokenUnauthorized) {
			writeErr(w, http.StatusForbidden, authErr.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, authErr.Error())
		return
	}

	// Fast path: if a scan is already pending for this client, return immediately.
	if scanID := s.scan.PendingScanIDFor(clientID); scanID != "" {
		writeJSON(w, http.StatusOK, map[string]string{"scan_id": scanID})
		return
	}

	waitCh := s.scan.WaitChannel()
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()

	select {
	case <-r.Context().Done():
		return
	case <-waitCh:
		scanID := s.scan.PendingScanIDFor(clientID)
		writeJSON(w, http.StatusOK, map[string]string{"scan_id": scanID})
	case <-timer.C:
		writeJSON(w, http.StatusOK, map[string]string{"scan_id": ""})
	}
}

func (s *Server) reportClientScanResult(w http.ResponseWriter, r *http.Request) {
	var rep model.LANScanReport
	if err := decodeJSON(r, &rep); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rep.ClientID = strings.TrimSpace(rep.ClientID)
	rep.Token = strings.TrimSpace(rep.Token)
	rep.ScanID = strings.TrimSpace(rep.ScanID)
	if rep.ClientID == "" || rep.ScanID == "" {
		writeErr(w, http.StatusBadRequest, "client_id 和 scan_id 不能为空")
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
	s.scan.ApplyReport(rep)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
