package main

import (
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

var publicIPEndpoints = []string{
	"https://api4.ipify.org",
	"https://ipv4.icanhazip.com",
	"https://api.ipify.org",
	"https://ifconfig.me/ip",
	"https://checkip.amazonaws.com",
}

// fetchPublicIP queries public IP echo services and returns a valid non-private IP string,
// preferring IPv4. Returns empty string if all endpoints fail or are unreachable.
func fetchPublicIP() string {
	client := &http.Client{Timeout: 4 * time.Second}
	var fallbackV6 string
	for _, ep := range publicIPEndpoints {
		req, err := http.NewRequest(http.MethodGet, ep, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "hosts-agent/"+agentVersion)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 128))
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		addr, err := netip.ParseAddr(strings.TrimSpace(string(body)))
		if err != nil || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified() {
			continue
		}
		if addr.Is4() {
			return addr.String()
		}
		if fallbackV6 == "" {
			fallbackV6 = addr.String()
		}
	}
	return fallbackV6
}
