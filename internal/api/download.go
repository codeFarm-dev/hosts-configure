package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const clientManifestTTL = 5 * time.Minute

type clientVersionManifest struct {
	Version string            `json:"version"`
	Notes   string            `json:"notes"`
	Proxies []string          `json:"proxies"`
	Assets  map[string]string `json:"assets"`
}

var clientManifestURLs = []string{
	"https://cdn.jsdelivr.net/gh/codeFarm-dev/hosts-configure@main/version.json",
	"https://testingcf.jsdelivr.net/gh/codeFarm-dev/hosts-configure@main/version.json",
	"https://raw.githubusercontent.com/codeFarm-dev/hosts-configure/main/version.json",
}

var defaultDownloadProxies = []string{
	"https://ghfast.top/",
	"https://ghproxy.net/",
	"https://gh-proxy.com/",
}

// fallbackManifest is used only if all remote manifest endpoints are unreachable.
var fallbackManifest = clientVersionManifest{
	Version: "1.0.2",
	Notes:   "新增服务端一键检测系统并下载客户端功能",
	Proxies: defaultDownloadProxies,
	Assets: map[string]string{
		"windows_amd64": "https://github.com/codeFarm-dev/hosts-configure/releases/download/v1.0.2/hosts-agent.exe",
		"linux_amd64":   "https://github.com/codeFarm-dev/hosts-configure/releases/download/v1.0.2/hosts-agent-linux-amd64",
		"linux_arm64":   "https://github.com/codeFarm-dev/hosts-configure/releases/download/v1.0.2/hosts-agent-linux-arm64",
	},
}

type manifestCache struct {
	mu        sync.Mutex
	manifest  *clientVersionManifest
	fetchedAt time.Time
}

var cachedManifest manifestCache

func getLatestClientManifest() *clientVersionManifest {
	cachedManifest.mu.Lock()
	if cachedManifest.manifest != nil && time.Since(cachedManifest.fetchedAt) < clientManifestTTL {
		m := cachedManifest.manifest
		cachedManifest.mu.Unlock()
		return m
	}
	cachedManifest.mu.Unlock()

	m, err := fetchRemoteClientManifest()
	if err != nil || m == nil {
		cp := fallbackManifest
		return &cp
	}

	cachedManifest.mu.Lock()
	cachedManifest.manifest = m
	cachedManifest.fetchedAt = time.Now()
	cachedManifest.mu.Unlock()
	return m
}

func fetchRemoteClientManifest() (*clientVersionManifest, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	var lastErr error
	for _, u := range clientManifestURLs {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "hosts-configure-server")
		req.Header.Set("Cache-Control", "no-cache")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
		resp.Body.Close()
		if readErr != nil || resp.StatusCode != http.StatusOK {
			if readErr != nil {
				lastErr = readErr
			} else {
				lastErr = fmt.Errorf("status %d", resp.StatusCode)
			}
			continue
		}
		var m clientVersionManifest
		if err := json.Unmarshal(body, &m); err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(m.Version) == "" || len(m.Assets) == 0 {
			lastErr = fmt.Errorf("invalid manifest")
			continue
		}
		return &m, nil
	}
	return nil, lastErr
}

func detectClientPlatform(r *http.Request) (goos, goarch string) {
	qOS := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("os")))
	qArch := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("arch")))

	ua := strings.ToLower(r.UserAgent())
	chPlatform := strings.ToLower(strings.Trim(r.Header.Get("Sec-CH-UA-Platform"), `"`))
	chArch := strings.ToLower(strings.Trim(r.Header.Get("Sec-CH-UA-Arch"), `"`))

	switch qOS {
	case "windows", "win", "win32", "win64":
		goos = "windows"
	case "linux":
		goos = "linux"
	default:
		switch {
		case strings.Contains(chPlatform, "win") || strings.Contains(ua, "windows"):
			goos = "windows"
		case strings.Contains(chPlatform, "linux") || strings.Contains(ua, "linux") || strings.Contains(ua, "x11"):
			goos = "linux"
		default:
			goos = "windows"
		}
	}

	switch qArch {
	case "amd64", "x86_64", "x64":
		goarch = "amd64"
	case "arm64", "aarch64":
		goarch = "arm64"
	default:
		switch {
		case strings.Contains(chArch, "arm") || strings.Contains(ua, "aarch64") || strings.Contains(ua, "arm64"):
			goarch = "arm64"
		default:
			goarch = "amd64"
		}
	}
	return goos, goarch
}

func buildClientDownloadCandidates(rawURL string, proxies []string) []string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	list := proxies
	if len(list) == 0 {
		list = defaultDownloadProxies
	}
	candidates := make([]string, 0, len(list)+1)
	seen := make(map[string]struct{}, len(list)+1)
	for _, p := range list {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.HasSuffix(p, "/") {
			p += "/"
		}
		u := p + rawURL
		if _, ok := seen[u]; !ok {
			seen[u] = struct{}{}
			candidates = append(candidates, u)
		}
	}
	if _, ok := seen[rawURL]; !ok {
		candidates = append(candidates, rawURL)
	}
	return candidates
}

func resolveReachableDownloadURL(rawURL string, proxies []string) string {
	candidates := buildClientDownloadCandidates(rawURL, proxies)
	if len(candidates) == 0 {
		return ""
	}
	client := &http.Client{Timeout: 3 * time.Second}
	for _, u := range candidates {
		req, err := http.NewRequest(http.MethodHead, u, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "hosts-configure-server")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 400 {
			return u
		}
	}
	return candidates[0]
}

func (s *Server) getLatestClient(w http.ResponseWriter, r *http.Request) {
	m := getLatestClientManifest()
	goos, goarch := detectClientPlatform(r)
	key := goos + "_" + goarch
	rawAsset := strings.TrimSpace(m.Assets[key])
	if rawAsset == "" && goos == "windows" {
		key = "windows_amd64"
		rawAsset = strings.TrimSpace(m.Assets[key])
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":       m.Version,
		"notes":         m.Notes,
		"detected_os":   goos,
		"detected_arch": goarch,
		"detected_key":  key,
		"raw_url":       rawAsset,
		"download_url":  "/api/client/download?os=" + goos + "&arch=" + goarch,
		"assets":        m.Assets,
	})
}

func (s *Server) downloadClient(w http.ResponseWriter, r *http.Request) {
	m := getLatestClientManifest()
	goos, goarch := detectClientPlatform(r)
	key := goos + "_" + goarch
	rawAsset := strings.TrimSpace(m.Assets[key])
	if rawAsset == "" && goos == "windows" {
		key = "windows_amd64"
		rawAsset = strings.TrimSpace(m.Assets[key])
	}
	if rawAsset == "" {
		writeErr(w, http.StatusNotFound, "暂无适用于 "+key+" 的客户端安装包")
		return
	}
	target := resolveReachableDownloadURL(rawAsset, m.Proxies)
	if target == "" {
		writeErr(w, http.StatusBadGateway, "无法解析客户端下载地址")
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}
