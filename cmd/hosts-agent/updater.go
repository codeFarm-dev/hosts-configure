package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type versionManifest struct {
	Version string            `json:"version"`
	Notes   string            `json:"notes"`
	Proxies []string          `json:"proxies"`
	Assets  map[string]string `json:"assets"`
}

var manifestURLs = []string{
	"https://cdn.jsdelivr.net/gh/codeFarm-dev/hosts-configure@main/version.json",
	"https://testingcf.jsdelivr.net/gh/codeFarm-dev/hosts-configure@main/version.json",
	"https://raw.githubusercontent.com/codeFarm-dev/hosts-configure/main/version.json",
}

var defaultGitHubProxies = []string{
	"https://ghfast.top/",
	"https://ghproxy.net/",
	"https://gh-proxy.com/",
}

// checkForUpdateAsync checks the remote version.json manifest on startup without blocking the agent.
func checkForUpdateAsync() {
	go func() {
		manifest, err := fetchLatestManifest()
		if err != nil || manifest == nil {
			return
		}
		latest := strings.TrimSpace(manifest.Version)
		if latest == "" || compareVersions(latest, agentVersion) <= 0 {
			return
		}
		rawAsset := selectAssetURL(manifest.Assets, runtime.GOOS, runtime.GOARCH)
		if rawAsset == "" {
			return
		}
		downloadURL := resolveFastestDownloadURL(rawAsset, manifest.Proxies)
		notifyUpdateAvailable(latest, downloadURL, strings.TrimSpace(manifest.Notes))
	}()
}

func fetchLatestManifest() (*versionManifest, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	var lastErr error
	for _, u := range manifestURLs {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "hosts-agent/"+agentVersion)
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
		var m versionManifest
		if err := json.Unmarshal(body, &m); err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(m.Version) == "" {
			lastErr = fmt.Errorf("empty version in manifest")
			continue
		}
		return &m, nil
	}
	return nil, lastErr
}

func selectAssetURL(assets map[string]string, goos, goarch string) string {
	if len(assets) == 0 {
		return ""
	}
	if u := strings.TrimSpace(assets[goos+"_"+goarch]); u != "" {
		return u
	}
	return ""
}

func buildCandidateDownloadURLs(rawURL string, proxies []string) []string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	list := proxies
	if len(list) == 0 {
		list = defaultGitHubProxies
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

// resolveFastestDownloadURL probes candidate proxy/direct URLs with a quick HEAD request
// and returns the first reachable URL, falling back to the first candidate if none respond.
func resolveFastestDownloadURL(rawURL string, proxies []string) string {
	candidates := buildCandidateDownloadURLs(rawURL, proxies)
	if len(candidates) == 0 {
		return ""
	}
	client := &http.Client{Timeout: 3 * time.Second}
	for _, u := range candidates {
		req, err := http.NewRequest(http.MethodHead, u, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "hosts-agent/"+agentVersion)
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

// compareVersions compares two dot-separated versions (e.g. "v1.0.10" vs "1.0.2").
// Returns 1 if a > b, -1 if a < b, 0 if equal.
func compareVersions(a, b string) int {
	pa := parseVersionParts(a)
	pb := parseVersionParts(b)
	maxLen := len(pa)
	if len(pb) > maxLen {
		maxLen = len(pb)
	}
	for i := 0; i < maxLen; i++ {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va > vb {
			return 1
		}
		if va < vb {
			return -1
		}
	}
	return 0
}

func parseVersionParts(v string) []int {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	segs := strings.Split(v, ".")
	parts := make([]int, 0, len(segs))
	for _, s := range segs {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			n = 0
		}
		parts = append(parts, n)
	}
	return parts
}
