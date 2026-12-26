package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"hosts-configure/internal/model"
)

// Reporter sends hostname & NIC IPs ONLY on startup, manual/config triggers,
// or when an OS network-change notification reports an actual IP change.
// A tiny heartbeat keeps online status fresh and delivers queued hosts syncs.
type Reporter struct {
	mu             sync.RWMutex
	cfgPath        string
	cfg            Config
	lastStatus     string
	lastTime       time.Time
	lastOK         bool
	lastSyncHash   string
	lastReportHash string
	lastPublicIP   string
	activeScanID   string
	triggerCh      chan struct{}
	ipChangeCh     chan struct{}
	stopCh         chan struct{}
	stopWatcher    func()
	client         *http.Client
	onStatus       func(ok bool, status string)
}

func newReporter(cfgPath string, cfg Config, onStatus func(ok bool, status string)) *Reporter {
	return &Reporter{
		cfgPath:    cfgPath,
		cfg:        cfg,
		lastStatus: "等待首次上报...",
		triggerCh:  make(chan struct{}, 1),
		ipChangeCh: make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
		client:     &http.Client{Timeout: 10 * time.Second},
		onStatus:   onStatus,
	}
}

func (r *Reporter) GetConfig() Config {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

func (r *Reporter) UpdateSettings(url, token string) error {
	r.mu.Lock()
	r.cfg.ServerURL = normalizeServerURL(url)
	r.cfg.Token = token
	r.lastReportHash = "" // Force fresh report when server/token changes.
	cfg := r.cfg
	r.mu.Unlock()
	if err := saveConfig(r.cfgPath, cfg); err != nil {
		return err
	}
	r.TriggerNow()
	return nil
}

func (r *Reporter) Status() (ok bool, msg string, at time.Time) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.lastOK, r.lastStatus, r.lastTime
}

func (r *Reporter) TriggerNow() {
	select {
	case r.triggerCh <- struct{}{}:
	default:
	}
}

func (r *Reporter) Start() {
	// Register native OS IP-address-change notification (zero polling).
	r.stopWatcher = startIPChangeWatcher(func() {
		select {
		case r.ipChangeCh <- struct{}{}:
		default:
		}
	})
	go r.loop()
	go r.scanPollLoop()
}

func (r *Reporter) Stop() {
	if r.stopWatcher != nil {
		r.stopWatcher()
	}
	r.notifyOffline()
	close(r.stopCh)
}

func (r *Reporter) loop() {
	// Always report full IP snapshot once on startup.
	r.reportIfChanged(true)

	interval := time.Duration(r.GetConfig().IntervalSeconds) * time.Second
	heartbeatTicker := time.NewTicker(interval)
	defer heartbeatTicker.Stop()

	// Periodically refresh public IP since WAN IP changes do not trigger local NIC events.
	publicIPTicker := time.NewTicker(15 * time.Minute)
	defer publicIPTicker.Stop()

	var debounce *time.Timer
	var debounceC <-chan time.Time

	for {
		select {
		case <-r.stopCh:
			if debounce != nil {
				debounce.Stop()
			}
			return
		case <-r.triggerCh:
			// Manual trigger or settings update forces a fresh IP report.
			r.reportIfChanged(true)
		case <-r.ipChangeCh:
			// Coalesce bursty DHCP/interface events into a single check after 1.5s.
			if debounce == nil {
				debounce = time.NewTimer(1500 * time.Millisecond)
				debounceC = debounce.C
			} else {
				debounce.Reset(1500 * time.Millisecond)
			}
		case <-debounceC:
			debounce = nil
			debounceC = nil
			r.reportIfChanged(false)
		case <-publicIPTicker.C:
			r.checkPublicIPChange()
		case <-heartbeatTicker.C:
			// Lightweight heartbeat only (does NOT scan or re-upload IPs).
			r.sendHeartbeat()
		}
	}
}

func (r *Reporter) checkPublicIPChange() {
	cfg := r.GetConfig()
	if normalizeServerURL(cfg.ServerURL) == "" || cfg.Token == "" {
		return
	}
	pubIP := fetchPublicIP()
	if pubIP == "" {
		return
	}
	r.mu.RLock()
	prev := r.lastPublicIP
	r.mu.RUnlock()
	if pubIP != prev {
		r.reportIfChanged(true)
	}
}

func (r *Reporter) reportIfChanged(force bool) {
	cfg := r.GetConfig()
	if normalizeServerURL(cfg.ServerURL) == "" {
		r.setStatus(false, "未配置服务端地址，请先设置")
		return
	}
	if cfg.Token == "" {
		r.setStatus(false, "未配置授权 Token，请先设置")
		return
	}

	rep := collectReport(cfg.ClientID)
	rep.Token = cfg.Token
	rep.PublicIP = fetchPublicIP()

	snapHash := snapshotHash(rep)
	r.mu.RLock()
	prevSnap := r.lastReportHash
	r.mu.RUnlock()

	if !force && snapHash == prevSnap {
		return
	}

	body, err := json.Marshal(rep)
	if err != nil {
		r.setStatus(false, fmt.Sprintf("序列化失败: %v", err))
		return
	}

	endpoint := normalizeServerURL(cfg.ServerURL) + "/api/clients/report"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		r.setStatus(false, fmt.Sprintf("请求构造失败: %v", err))
		return
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := r.client.Do(req)
	if err != nil {
		r.setStatus(false, fmt.Sprintf("上报失败: %v", err))
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		r.setStatus(false, fmt.Sprintf("服务端返回 %d: %s", resp.StatusCode, string(respBody)))
		return
	}

	r.mu.Lock()
	r.lastReportHash = snapHash
	if rep.PublicIP != "" {
		r.lastPublicIP = rep.PublicIP
	}
	r.mu.Unlock()

	statusMsg := fmt.Sprintf("已上报 %d 张网卡 (%s)", len(rep.Interfaces), time.Now().Format("15:04:05"))
	if rep.PublicIP != "" {
		statusMsg = fmt.Sprintf("已上报 %d 张网卡 / 公网 %s (%s)", len(rep.Interfaces), rep.PublicIP, time.Now().Format("15:04:05"))
	}
	var reply struct {
		OK        bool                  `json:"ok"`
		HostsSync *model.AgentHostsSync `json:"hosts_sync"`
	}
	_ = json.Unmarshal(respBody, &reply)
	if reply.HostsSync != nil {
		if syncMsg := r.handleHostsSync(cfg, reply.HostsSync); syncMsg != "" {
			statusMsg = syncMsg
		}
	}

	r.setStatus(true, statusMsg)
}

func (r *Reporter) sendHeartbeat() {
	cfg := r.GetConfig()
	if normalizeServerURL(cfg.ServerURL) == "" || cfg.Token == "" {
		return
	}
	body, err := json.Marshal(map[string]string{
		"client_id": cfg.ClientID,
		"token":     cfg.Token,
	})
	if err != nil {
		return
	}
	endpoint := normalizeServerURL(cfg.ServerURL) + "/api/clients/heartbeat"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := r.client.Do(req)
	if err != nil {
		r.setStatus(false, fmt.Sprintf("心跳失败: %v", err))
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		r.setStatus(false, fmt.Sprintf("心跳异常 %d: %s", resp.StatusCode, string(respBody)))
		return
	}

	var reply struct {
		OK         bool                  `json:"ok"`
		NeedReport bool                  `json:"need_report"`
		HostsSync  *model.AgentHostsSync `json:"hosts_sync"`
		ScanID     string                `json:"scan_id"`
	}
	_ = json.Unmarshal(respBody, &reply)
	if reply.ScanID != "" {
		go r.runLANScan(reply.ScanID)
	}
	if reply.NeedReport {
		r.reportIfChanged(true)
		return
	}
	if reply.HostsSync != nil {
		if syncMsg := r.handleHostsSync(cfg, reply.HostsSync); syncMsg != "" {
			r.setStatus(true, syncMsg)
		}
	}
}

func (r *Reporter) handleHostsSync(cfg Config, task *model.AgentHostsSync) string {
	if !task.Enabled {
		return ""
	}
	r.mu.RLock()
	prevHash := r.lastSyncHash
	r.mu.RUnlock()

	if !task.Force && task.Hash == prevHash {
		return ""
	}
	syncRes := applyHostsSync(cfg.ClientID, *task)
	syncRes.Token = cfg.Token
	if syncRes.Status == model.SyncSuccess || syncRes.Status == model.SyncSkipped {
		r.mu.Lock()
		r.lastSyncHash = task.Hash
		r.mu.Unlock()
	}
	r.postSyncResult(cfg.ServerURL, syncRes)
	return syncRes.Message
}

func (r *Reporter) notifyOffline() {
	cfg := r.GetConfig()
	if normalizeServerURL(cfg.ServerURL) == "" || cfg.Token == "" {
		return
	}
	body, err := json.Marshal(map[string]string{
		"client_id": cfg.ClientID,
		"token":     cfg.Token,
	})
	if err != nil {
		return
	}
	endpoint := normalizeServerURL(cfg.ServerURL) + "/api/clients/offline"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 2 * time.Second}
	if resp, err := client.Do(req); err == nil {
		resp.Body.Close()
	}
}

func (r *Reporter) postSyncResult(serverURL string, res model.ClientSyncResult) {
	body, err := json.Marshal(res)
	if err != nil {
		return
	}
	endpoint := normalizeServerURL(serverURL) + "/api/clients/sync-result"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

func (r *Reporter) scanPollLoop() {
	pollClient := &http.Client{Timeout: 35 * time.Second}
	for {
		select {
		case <-r.stopCh:
			return
		default:
		}

		cfg := r.GetConfig()
		serverURL := normalizeServerURL(cfg.ServerURL)
		if serverURL == "" || cfg.Token == "" {
			select {
			case <-r.stopCh:
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}

		u := fmt.Sprintf("%s/api/clients/scan-poll?client_id=%s&token=%s",
			serverURL, url.QueryEscape(cfg.ClientID), url.QueryEscape(cfg.Token))
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			time.Sleep(3 * time.Second)
			continue
		}
		resp, err := pollClient.Do(req)
		if err != nil {
			select {
			case <-r.stopCh:
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		respBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			select {
			case <-r.stopCh:
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}

		var reply struct {
			ScanID string `json:"scan_id"`
		}
		if json.Unmarshal(respBody, &reply) == nil && reply.ScanID != "" {
			go r.runLANScan(reply.ScanID)
		}
	}
}

func (r *Reporter) postScanReport(serverURL string, rep model.LANScanReport) {
	body, err := json.Marshal(rep)
	if err != nil {
		return
	}
	endpoint := normalizeServerURL(serverURL) + "/api/clients/scan-result"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

func snapshotHash(rep model.ClientReport) string {
	data, _ := json.Marshal(struct {
		Hostname   string                   `json:"hostname"`
		Interfaces []model.NetworkInterface `json:"interfaces"`
		PublicIP   string                   `json:"public_ip,omitempty"`
	}{
		Hostname:   rep.Hostname,
		Interfaces: rep.Interfaces,
		PublicIP:   rep.PublicIP,
	})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (r *Reporter) setStatus(ok bool, msg string) {
	r.mu.Lock()
	r.lastOK = ok
	r.lastStatus = msg
	r.lastTime = time.Now()
	cb := r.onStatus
	r.mu.Unlock()
	if cb != nil {
		cb(ok, msg)
	}
}
