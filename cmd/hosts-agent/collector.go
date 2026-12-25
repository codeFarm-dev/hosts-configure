package main

import (
	"net"
	"os"
	"runtime"
	"sort"

	"hosts-configure/internal/model"
)

func collectReport(clientID string) model.ClientReport {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "unknown-host"
	}

	var ifaces []model.NetworkInterface
	sysIfaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range sysIfaces {
			isLoopback := iface.Flags&net.FlagLoopback != 0
			isUp := iface.Flags&net.FlagUp != 0
			// Skip loopback interfaces so the server list stays focused on real NICs.
			if isLoopback {
				continue
			}

			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			var ips []string
			for _, a := range addrs {
				var ip net.IP
				switch v := a.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
					continue
				}
				ips = append(ips, ip.String())
			}
			if len(ips) == 0 {
				continue
			}
			sort.Slice(ips, func(i, j int) bool {
				// Prefer IPv4 before IPv6.
				vi := net.ParseIP(ips[i]).To4() != nil
				vj := net.ParseIP(ips[j]).To4() != nil
				if vi != vj {
					return vi
				}
				return ips[i] < ips[j]
			})

			ifaces = append(ifaces, model.NetworkInterface{
				Name:       iface.Name,
				MAC:        iface.HardwareAddr.String(),
				IPs:        ips,
				IsUp:       isUp,
				IsLoopback: isLoopback,
			})
		}
	}

	sort.Slice(ifaces, func(i, j int) bool {
		return ifaces[i].Name < ifaces[j].Name
	})

	return model.ClientReport{
		ClientID:     clientID,
		Hostname:     hostname,
		OSType:       runtime.GOOS,
		Interfaces:   ifaces,
		AgentVersion: agentVersion,
	}
}
