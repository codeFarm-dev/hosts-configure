package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	defaultCfg := defaultConfigPath()
	cfgPath := flag.String("config", defaultCfg, "Path to config.json")
	serverURL := flag.String("server", "", "Server URL (e.g. http://192.168.200.5:58081)")
	token := flag.String("token", "", "One-time authorization token from server")
	interval := flag.Int("interval", 0, "Report interval in seconds (default 30)")
	install := flag.Bool("install", false, "Install as systemd service (Linux)")
	uninstall := flag.Bool("uninstall", false, "Uninstall systemd service (Linux)")
	flag.Parse()

	cfg, err := loadOrCreateConfig(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config failed: %v\n", err)
		os.Exit(1)
	}
	changed := false
	if *serverURL != "" {
		cfg.ServerURL = normalizeServerURL(*serverURL)
		changed = true
	}
	if *token != "" {
		cfg.Token = *token
		changed = true
	}
	if *interval >= 5 {
		cfg.IntervalSeconds = *interval
		changed = true
	}
	if changed {
		if err := saveConfig(*cfgPath, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "save config failed: %v\n", err)
			os.Exit(1)
		}
	}

	if *install {
		if err := installService(*cfgPath, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if *uninstall {
		if err := uninstallService(); err != nil {
			fmt.Fprintf(os.Stderr, "uninstall failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	runAgent(*cfgPath, cfg)
}
