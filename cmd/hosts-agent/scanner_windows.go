//go:build windows

package main

import (
	"os/exec"
	"regexp"
	"strings"
	"syscall"
)

const createNoWindow = 0x08000000

var winARPRegex = regexp.MustCompile(`(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})\s+([0-9a-fA-F]{2}(?:-[0-9a-fA-F]{2}){5})`)

func pingOnce(ip string) bool {
	cmd := exec.Command("ping", "-n", "1", "-w", "400", ip)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Run() == nil
}

func readARPTable(prefix string) map[string]string {
	cmd := exec.Command("arp", "-a")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	res := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		m := winARPRegex.FindStringSubmatch(line)
		if len(m) != 3 {
			continue
		}
		ip, mac := m[1], strings.ToLower(m[2])
		if !strings.HasPrefix(ip, prefix) {
			continue
		}
		if ip == prefix+"255" || ip == prefix+"0" || mac == "ff-ff-ff-ff-ff-ff" || mac == "00-00-00-00-00-00" {
			continue
		}
		res[ip] = mac
	}
	return res
}
