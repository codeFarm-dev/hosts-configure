//go:build !windows

package main

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var (
	pingChecked bool
	pingPath    string
	pingOnceMu  sync.Mutex
)

func hasPingBinary() bool {
	pingOnceMu.Lock()
	defer pingOnceMu.Unlock()
	if !pingChecked {
		pingChecked = true
		if p, err := exec.LookPath("ping"); err == nil {
			pingPath = p
		}
	}
	return pingPath != ""
}

func pingOnce(ip string) bool {
	if hasPingBinary() {
		cmd := exec.Command(pingPath, "-c", "1", "-W", "1", ip)
		return cmd.Run() == nil
	}
	// Fallback when minimal Linux container/device has no ping binary: probe a couple of TCP ports to trigger ARP.
	for _, port := range []string{"80", "445", "22"} {
		if c, err := net.DialTimeout("tcp", ip+":"+port, 200*time.Millisecond); err == nil {
			c.Close()
			return true
		}
	}
	return false
}

func readARPTable(prefix string) map[string]string {
	f, err := os.Open("/proc/net/arp")
	if err != nil {
		return nil
	}
	defer f.Close()

	res := make(map[string]string)
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		ip := fields[0]
		mac := strings.ToLower(fields[3])
		if !strings.HasPrefix(ip, prefix) {
			continue
		}
		if ip == prefix+"255" || ip == prefix+"0" || mac == "00:00:00:00:00:00" || mac == "ff:ff:ff:ff:ff:ff" {
			continue
		}
		res[ip] = strings.ReplaceAll(mac, ":", "-")
	}
	return res
}
