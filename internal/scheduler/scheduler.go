package scheduler

import (
	"context"
	"log"
	"sync"
	"time"

	"hosts-configure/internal/model"
	"hosts-configure/internal/remote"
	"hosts-configure/internal/store"
)

// Runner executes host connectivity checks and hosts sync jobs, both on schedule and manually.
type Runner struct {
	store  *store.Store
	remote *remote.Client

	mu       sync.Mutex
	reloadCh chan struct{}
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

// NewRunner creates a new Runner.
func NewRunner(st *store.Store, rem *remote.Client) *Runner {
	return &Runner{
		store:    st,
		remote:   rem,
		reloadCh: make(chan struct{}, 1),
		stopCh:   make(chan struct{}),
	}
}

// Start launches the background scheduler loops.
func (r *Runner) Start() {
	r.wg.Add(1)
	go r.loop()
}

// Stop gracefully stops the background scheduler.
func (r *Runner) Stop() {
	close(r.stopCh)
	r.wg.Wait()
}

// Reload notifies the scheduler that global settings were updated.
func (r *Runner) Reload() {
	select {
	case r.reloadCh <- struct{}{}:
	default:
	}
}

func (r *Runner) loop() {
	defer r.wg.Done()

	var checkTicker *time.Ticker
	var syncTicker *time.Ticker
	var checkC <-chan time.Time
	var syncC <-chan time.Time

	resetTimers := func() {
		if checkTicker != nil {
			checkTicker.Stop()
			checkTicker = nil
			checkC = nil
		}
		if syncTicker != nil {
			syncTicker.Stop()
			syncTicker = nil
			syncC = nil
		}

		st, err := r.store.GetSettings()
		if err != nil {
			log.Printf("[scheduler] 读取配置失败: %v", err)
			return
		}
		if st.CheckEnabled && st.CheckIntervalSeconds >= 10 {
			checkTicker = time.NewTicker(time.Duration(st.CheckIntervalSeconds) * time.Second)
			checkC = checkTicker.C
			log.Printf("[scheduler] 定时连通性检测已开启，间隔 %ds", st.CheckIntervalSeconds)
		} else {
			log.Printf("[scheduler] 定时连通性检测已关闭")
		}
		if st.SyncEnabled && st.SyncIntervalSeconds >= 10 {
			syncTicker = time.NewTicker(time.Duration(st.SyncIntervalSeconds) * time.Second)
			syncC = syncTicker.C
			log.Printf("[scheduler] 定时 hosts 同步已开启，间隔 %ds", st.SyncIntervalSeconds)
		} else {
			log.Printf("[scheduler] 定时 hosts 同步已关闭")
		}
	}

	resetTimers()
	defer func() {
		if checkTicker != nil {
			checkTicker.Stop()
		}
		if syncTicker != nil {
			syncTicker.Stop()
		}
	}()

	for {
		select {
		case <-r.stopCh:
			return
		case <-r.reloadCh:
			resetTimers()
		case <-checkC:
			go r.CheckAll(context.Background(), "schedule")
		case <-syncC:
			go r.SyncAll(context.Background(), "schedule")
		}
	}
}

// CheckHost checks a single host's connectivity (SSH + SFTP or Agent heartbeat) and records status + log.
func (r *Runner) CheckHost(ctx context.Context, hostID int64, trigger string) (model.SyncLog, error) {
	host, err := r.store.GetHost(hostID)
	if err != nil {
		return model.SyncLog{}, err
	}

	if host.SyncMethod == model.SyncMethodAgent {
		client, cErr := r.store.GetClientByClientID(host.ClientID)
		status := model.StatusOffline
		msg := "客户端尚未上报或已离线"
		checkErr := msg
		if cErr == nil && client.Online {
			status = model.StatusOnline
			msg = "客户端在线（最后上报：" + client.LastSeenAt.Local().Format("15:04:05") + "）"
			checkErr = ""
		} else if cErr == nil {
			msg = "客户端离线（最后上报：" + client.LastSeenAt.Local().Format("01-02 15:04:05") + "）"
			checkErr = msg
		}
		_ = r.store.UpdateHostCheckStatus(host.ID, status, 0, checkErr)
		entry := model.SyncLog{
			HostID:      host.ID,
			HostName:    host.Name,
			HostAddress: host.Address,
			Action:      "check",
			Trigger:     trigger,
			Mode:        "agent",
			Status:      status,
			Message:     msg,
			DurationMs:  0,
			CreatedAt:   time.Now().UTC(),
		}
		_ = r.store.AddLog(entry)
		return entry, nil
	}

	cred, err := r.store.GetCredential(host.CredentialID, true)
	if err != nil {
		return model.SyncLog{}, err
	}
	st, _ := r.store.GetSettings()
	timeout := time.Duration(st.SSHTimeoutSeconds) * time.Second

	res := r.remote.Check(ctx, *host, *cred, timeout)
	status := model.StatusOffline
	checkErr := res.Message
	if res.Online {
		status = model.StatusOnline
		checkErr = ""
	}
	_ = r.store.UpdateHostCheckStatus(host.ID, status, res.LatencyMs, checkErr)

	entry := model.SyncLog{
		HostID:      host.ID,
		HostName:    host.Name,
		HostAddress: host.Address,
		Action:      "check",
		Trigger:     trigger,
		Status:      status,
		Message:     res.Message,
		DurationMs:  res.LatencyMs,
		CreatedAt:   time.Now().UTC(),
	}
	_ = r.store.AddLog(entry)
	return entry, nil
}

// SyncHost syncs managed hosts entries to a single host (via SSH/SFTP or queued for Agent) and records status + log.
func (r *Runner) SyncHost(ctx context.Context, hostID int64, trigger string) (model.SyncLog, error) {
	start := time.Now()
	host, err := r.store.GetHost(hostID)
	if err != nil {
		return model.SyncLog{}, err
	}

	mode := "incremental"
	if !host.Incremental {
		mode = "full"
	}

	if host.SyncMethod == model.SyncMethodAgent {
		_ = r.store.SetHostAgentSyncPending(host.ID, true)
		modeLabel := "增量"
		if !host.Incremental {
			modeLabel = "全量"
		}
		entry := model.SyncLog{
			HostID:      host.ID,
			HostName:    host.Name,
			HostAddress: host.Address,
			Action:      "sync",
			Trigger:     trigger,
			Mode:        mode,
			Status:      model.SyncPending,
			Message:     "已下发到客户端队列（" + modeLabel + "模式），等待客户端拉取执行",
			DurationMs:  0,
			CreatedAt:   time.Now().UTC(),
		}
		_ = r.store.AddLog(entry)
		return entry, nil
	}

	cred, err := r.store.GetCredential(host.CredentialID, true)
	if err != nil {
		return model.SyncLog{}, err
	}
	entries, err := r.store.ListEntries()
	if err != nil {
		return model.SyncLog{}, err
	}
	st, _ := r.store.GetSettings()
	timeout := time.Duration(st.SSHTimeoutSeconds) * time.Second

	res, syncErr := r.remote.Sync(ctx, *host, *cred, entries, timeout)
	dur := time.Since(start).Milliseconds()

	var logEntry model.SyncLog
	logEntry.HostID = host.ID
	logEntry.HostName = host.Name
	logEntry.HostAddress = host.Address
	logEntry.Action = "sync"
	logEntry.Trigger = trigger
	logEntry.Mode = mode
	logEntry.DurationMs = dur
	logEntry.CreatedAt = time.Now().UTC()

	if syncErr != nil {
		logEntry.Status = model.SyncFailed
		logEntry.Message = syncErr.Error()
		_ = r.store.UpdateHostSyncStatus(host.ID, model.SyncFailed, syncErr.Error(), host.LastSyncHash)
		_ = r.store.AddLog(logEntry)
		return logEntry, syncErr
	}

	if res.Skipped {
		logEntry.Status = model.SyncSkipped
	} else {
		logEntry.Status = model.SyncSuccess
	}
	logEntry.Message = res.Message
	_ = r.store.UpdateHostSyncStatus(host.ID, logEntry.Status, "", res.Hash)
	_ = r.store.AddLog(logEntry)
	return logEntry, nil
}

// CheckAll checks all enabled hosts concurrently.
func (r *Runner) CheckAll(ctx context.Context, trigger string) []model.SyncLog {
	return r.runAll(ctx, func(id int64) (model.SyncLog, error) {
		return r.CheckHost(ctx, id, trigger)
	})
}

// SyncAll syncs all enabled hosts concurrently.
func (r *Runner) SyncAll(ctx context.Context, trigger string) []model.SyncLog {
	return r.runAll(ctx, func(id int64) (model.SyncLog, error) {
		return r.SyncHost(ctx, id, trigger)
	})
}

func (r *Runner) runAll(ctx context.Context, fn func(id int64) (model.SyncLog, error)) []model.SyncLog {
	hostsList, err := r.store.ListHosts()
	if err != nil {
		log.Printf("[scheduler] 获取主机列表失败: %v", err)
		return nil
	}
	st, _ := r.store.GetSettings()
	concurrency := st.MaxConcurrency
	if concurrency <= 0 {
		concurrency = 5
	}

	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var results []model.SyncLog

	for _, h := range hostsList {
		if !h.Enabled {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(hostID int64) {
			defer wg.Done()
			defer func() { <-sem }()
			entry, err := fn(hostID)
			if err == nil || entry.HostID != 0 {
				mu.Lock()
				results = append(results, entry)
				mu.Unlock()
			}
		}(h.ID)
	}
	wg.Wait()
	return results
}
