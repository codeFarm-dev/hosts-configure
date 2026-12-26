//go:build linux

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
)

const systemdUnitPath = "/etc/systemd/system/hosts-agent.service"

func runAgent(cfgPath string, cfg Config) {
	rep := newReporter(cfgPath, cfg, func(ok bool, status string) {
		if ok {
			log.Printf("[hosts-agent] OK: %s", status)
		} else {
			log.Printf("[hosts-agent] ERR: %s", status)
		}
	})
	log.Printf("[hosts-agent] 启动，服务端: %s，间隔: %ds，配置文件: %s", cfg.ServerURL, cfg.IntervalSeconds, cfgPath)
	checkForUpdateAsync()
	rep.Start()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("[hosts-agent] 正在退出...")
	rep.Stop()
}

func installService(cfgPath string, cfg Config) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("请使用 root 或 sudo 运行 -install")
	}
	if normalizeServerURL(cfg.ServerURL) == "" {
		return fmt.Errorf("安装前请使用 -server 指定服务端地址，例如: -server http://192.168.200.5:58081")
	}
	if cfg.Token == "" {
		return fmt.Errorf("安装前请使用 -token 指定服务端生成的一次性授权 Token，例如: -token hc_xxx")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}

	// Copy binary into /opt/hosts-agent if not already there.
	destDir := "/opt/hosts-agent"
	destBin := filepath.Join(destDir, "hosts-agent")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	if exe != destBin {
		data, err := os.ReadFile(exe)
		if err != nil {
			return err
		}
		if err := os.WriteFile(destBin, data, 0o755); err != nil {
			return err
		}
	}

	// Ensure config is saved to /etc/hosts-agent/config.json.
	etcCfg := "/etc/hosts-agent/config.json"
	if err := saveConfig(etcCfg, cfg); err != nil {
		return err
	}

	unit := fmt.Sprintf(`[Unit]
Description=Hosts Configure Agent - Client IP Reporter
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s -config %s
Restart=always
RestartSec=10s

[Install]
WantedBy=multi-user.target
`, destBin, etcCfg)

	if err := os.WriteFile(systemdUnitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"daemon-reload"},
		{"enable", "--now", "hosts-agent.service"},
	} {
		cmd := exec.Command("systemctl", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("systemctl %v failed: %w", args, err)
		}
	}
	fmt.Printf("hosts-agent systemd 服务已安装并启动！\n服务端地址: %s\n配置文件: %s\n查看状态: systemctl status hosts-agent.service\n", cfg.ServerURL, etcCfg)
	return nil
}

func uninstallService() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("请使用 root 或 sudo 运行 -uninstall")
	}
	_ = exec.Command("systemctl", "disable", "--now", "hosts-agent.service").Run()
	_ = os.Remove(systemdUnitPath)
	_ = exec.Command("systemctl", "daemon-reload").Run()
	fmt.Println("hosts-agent systemd 服务已卸载。")
	return nil
}
