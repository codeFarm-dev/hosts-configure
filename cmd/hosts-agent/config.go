package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	defaultServerURL = ""
	defaultInterval  = 30
	agentVersion     = "1.0.1"
)

// Config holds persistent client configuration.
type Config struct {
	ServerURL       string `json:"server_url"`
	Token           string `json:"token"`
	ClientID        string `json:"client_id"`
	IntervalSeconds int    `json:"interval_seconds"`
}

func defaultConfigPath() string {
	if runtime.GOOS == "windows" {
		// Use ProgramData so the config is cleanly shared between the tray UI and the SYSTEM Windows Service.
		if progData := os.Getenv("ProgramData"); progData != "" {
			shared := filepath.Join(progData, "hosts-agent", "config.json")
			// Migrate legacy per-user %APPDATA% config automatically if present.
			if _, err := os.Stat(shared); errors.Is(err, os.ErrNotExist) {
				if appData := os.Getenv("APPDATA"); appData != "" {
					legacy := filepath.Join(appData, "hosts-agent", "config.json")
					if data, rErr := os.ReadFile(legacy); rErr == nil {
						_ = os.MkdirAll(filepath.Dir(shared), 0o755)
						_ = os.WriteFile(shared, data, 0o644)
					}
				}
			}
			return shared
		}
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "hosts-agent", "config.json")
		}
		if exe, err := os.Executable(); err == nil {
			return filepath.Join(filepath.Dir(exe), "hosts-agent.json")
		}
		return "hosts-agent.json"
	}
	if os.Geteuid() == 0 {
		return "/etc/hosts-agent/config.json"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "hosts-agent", "config.json")
	}
	return "hosts-agent.json"
}

func loadOrCreateConfig(path string) (Config, error) {
	cfg := Config{
		ServerURL:       defaultServerURL,
		IntervalSeconds: defaultInterval,
	}
	data, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(data, &cfg)
	} else if !errors.Is(err, os.ErrNotExist) {
		return cfg, err
	}
	cfg.ServerURL = normalizeServerURL(cfg.ServerURL)
	if cfg.IntervalSeconds < 5 {
		cfg.IntervalSeconds = defaultInterval
	}
	if cfg.ClientID == "" {
		cfg.ClientID = generateClientID()
		_ = saveConfig(path, cfg)
	}
	return cfg, nil
}

func saveConfig(path string, cfg Config) error {
	cfg.ServerURL = normalizeServerURL(cfg.ServerURL)
	if cfg.IntervalSeconds < 5 {
		cfg.IntervalSeconds = defaultInterval
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func normalizeServerURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		s = "http://" + s
	}
	return strings.TrimRight(s, "/")
}

func generateClientID() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
