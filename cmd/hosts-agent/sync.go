package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"hosts-configure/internal/hosts"
	"hosts-configure/internal/model"
)

func localHostsPath(custom string) string {
	if p := strings.TrimSpace(custom); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		return `C:\Windows\System32\drivers\etc\hosts`
	}
	return `/etc/hosts`
}

func applyHostsSync(clientID string, task model.AgentHostsSync) model.ClientSyncResult {
	start := time.Now()
	targetPath := localHostsPath(task.HostsPath)

	modeLabel := "增量"
	if !task.Incremental {
		modeLabel = "全量"
	}

	existingBytes, err := os.ReadFile(targetPath)
	if err != nil {
		return model.ClientSyncResult{
			ClientID:    clientID,
			Status:      model.SyncFailed,
			Hash:        task.Hash,
			Message:     fmt.Sprintf("读取本地 hosts (%s) 失败: %v", targetPath, err),
			DurationMs:  time.Since(start).Milliseconds(),
			Incremental: task.Incremental,
		}
	}

	merged, changed := hosts.Merge(string(existingBytes), task.Entries, runtime.GOOS, task.Incremental)
	if !changed {
		return model.ClientSyncResult{
			ClientID:    clientID,
			Status:      model.SyncSkipped,
			Hash:        task.Hash,
			Message:     fmt.Sprintf("客户端同步完成：内容无变化，已跳过写入（%s模式）", modeLabel),
			DurationMs:  time.Since(start).Milliseconds(),
			Incremental: task.Incremental,
		}
	}

	// Best-effort backup before modifying.
	backupPath := targetPath + ".hosts-configure.bak"
	_ = os.WriteFile(backupPath, existingBytes, 0o644)

	mergedBytes := []byte(merged)
	if err := writeFileWithRetry(targetPath, mergedBytes, 3); err != nil {
		return model.ClientSyncResult{
			ClientID:    clientID,
			Status:      model.SyncFailed,
			Hash:        task.Hash,
			Message:     fmt.Sprintf("写入本地 hosts (%s) 失败（请确认权限/以管理员运行）: %v", targetPath, err),
			DurationMs:  time.Since(start).Milliseconds(),
			Incremental: task.Incremental,
		}
	}

	msg := fmt.Sprintf("客户端同步成功（%s模式，写入 %d 字节）", modeLabel, len(mergedBytes))
	if task.FlushDNS {
		if flushErr := flushLocalDNS(); flushErr != nil {
			msg += fmt.Sprintf("；刷新 DNS 提示: %v", flushErr)
		} else {
			msg += "；已刷新 DNS 缓存"
		}
	}

	return model.ClientSyncResult{
		ClientID:    clientID,
		Status:      model.SyncSuccess,
		Hash:        task.Hash,
		Message:     msg,
		DurationMs:  time.Since(start).Milliseconds(),
		Incremental: task.Incremental,
	}
}

func writeFileWithRetry(path string, data []byte, maxAttempts int) error {
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			lastErr = err
		} else {
			_, writeErr := f.Write(data)
			closeErr := f.Close()
			if writeErr == nil && closeErr == nil {
				return nil
			}
			if writeErr != nil {
				lastErr = writeErr
			} else {
				lastErr = closeErr
			}
		}
		if attempt < maxAttempts {
			time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
		}
	}
	return lastErr
}

func flushLocalDNS() error {
	if runtime.GOOS == "windows" {
		out, err := exec.Command("ipconfig", "/flushdns").CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	_ = exec.Command("sh", "-c", "command -v resolvectl >/dev/null 2>&1 && resolvectl flush-caches || true").Run()
	return nil
}
