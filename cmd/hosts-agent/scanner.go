package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hosts-configure/internal/model"
)

type localSubnet struct {
	Subnet    string // e.g. 192.168.1.0/24
	Prefix    string // e.g. 192.168.1.
	Interface string
	LocalIP   string
}

func collectIPv4Subnets() []localSubnet {
	sysIfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []localSubnet

	for _, iface := range sysIfaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsMulticast() {
				continue
			}
			prefix := fmt.Sprintf("%d.%d.%d.", ip4[0], ip4[1], ip4[2])
			subnet := prefix + "0/24"
			if seen[subnet] {
				continue
			}
			seen[subnet] = true
			out = append(out, localSubnet{
				Subnet:    subnet,
				Prefix:    prefix,
				Interface: iface.Name,
				LocalIP:   ip4.String(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Subnet < out[j].Subnet
	})
	return out
}

type rawHost struct {
	ip     string
	oct    int
	mac    string
	pingOK bool
	isLoc  bool
	ptr    string
	nbns   string
}

func scanSingleSubnet(ctx context.Context, sub localSubnet, localHostname string) []model.LANDevice {
	hosts := make(map[string]*rawHost)
	var mu sync.Mutex
	getOrCreate := func(ip string) *rawHost {
		mu.Lock()
		defer mu.Unlock()
		h, ok := hosts[ip]
		if !ok {
			parts := strings.Split(ip, ".")
			oct, _ := strconv.Atoi(parts[len(parts)-1])
			h = &rawHost{ip: ip, oct: oct}
			hosts[ip] = h
		}
		return h
	}

	loc := getOrCreate(sub.LocalIP)
	loc.isLoc = true
	loc.pingOK = true

	// Step 1: Concurrent ping + NBNS probe across .1 - .254 to wake up ARP & catch NetBIOS names.
	sem := make(chan struct{}, 64)
	var wg sync.WaitGroup
	for i := 1; i <= 254; i++ {
		if ctx.Err() != nil {
			break
		}
		ip := fmt.Sprintf("%s%d", sub.Prefix, i)
		if ip == sub.LocalIP {
			continue
		}
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			if pingOnce(ip) {
				getOrCreate(ip).pingOK = true
			}
			if name := queryNBNS(ip, 450*time.Millisecond); name != "" {
				getOrCreate(ip).nbns = name
			}
		}(ip)
	}
	wg.Wait()

	// Step 2: Read OS ARP table to catch devices that drop ICMP.
	for ip, mac := range readARPTable(sub.Prefix) {
		h := getOrCreate(ip)
		h.mac = mac
	}

	// Step 3: Reverse DNS (PTR) + NBNS retry for ARP-only hosts.
	var list []*rawHost
	for _, h := range hosts {
		list = append(list, h)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].oct < list[j].oct })

	sem2 := make(chan struct{}, 32)
	var wg2 sync.WaitGroup
	for _, h := range list {
		if h.isLoc || ctx.Err() != nil {
			continue
		}
		wg2.Add(1)
		go func(h *rawHost) {
			defer wg2.Done()
			sem2 <- struct{}{}
			defer func() { <-sem2 }()

			lctx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
			defer cancel()
			if names, err := net.DefaultResolver.LookupAddr(lctx, h.ip); err == nil && len(names) > 0 {
				for _, raw := range names {
					if cleaned := cleanHostname(raw); cleaned != "" {
						h.ptr = cleaned
						break
					}
				}
			}
			if h.nbns == "" && ctx.Err() == nil {
				if name := queryNBNS(h.ip, 500*time.Millisecond); name != "" {
					h.nbns = name
				}
			}
		}(h)
	}
	wg2.Wait()

	devices := make([]model.LANDevice, 0, len(list))
	for _, h := range list {
		dev := model.LANDevice{
			IP:      h.ip,
			MAC:     h.mac,
			PingOK:  h.pingOK,
			IsLocal: h.isLoc,
		}
		switch {
		case h.isLoc:
			dev.Hostname = localHostname
			dev.Source = "local"
		case h.ptr != "":
			dev.Hostname = h.ptr
			dev.Source = "ptr"
		case h.nbns != "":
			dev.Hostname = cleanHostname(h.nbns)
			dev.Source = "nbns"
		case h.mac != "":
			dev.Source = "arp"
		default:
			dev.Source = "ping"
		}
		devices = append(devices, dev)
	}
	return devices
}

func cleanHostname(raw string) string {
	s := strings.TrimSpace(strings.TrimSuffix(raw, "."))
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	for _, suffix := range []string{".bbrouter", ".localdomain", ".home.arpa", ".lan"} {
		if strings.HasSuffix(lower, suffix) {
			s = s[:len(s)-len(suffix)]
			lower = strings.ToLower(s)
		}
	}
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "", "bogon", "localhost", "unknown":
		return ""
	}
	return s
}

// queryNBNS sends a NetBIOS Node Status (NBSTAT) UDP request to port 137.
func queryNBNS(ip string, timeout time.Duration) string {
	conn, err := net.DialTimeout("udp", ip+":137", timeout)
	if err != nil {
		return ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	pkt := []byte{
		0x82, 0x28, // Transaction ID
		0x00, 0x00, // Flags
		0x00, 0x01, // Questions: 1
		0x00, 0x00, // Answer RRs
		0x00, 0x00, // Authority RRs
		0x00, 0x00, // Additional RRs
		0x20,
		0x43, 0x4b, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41,
		0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41,
		0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41,
		0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41,
		0x00,
		0x00, 0x21, // Type: NBSTAT
		0x00, 0x01, // Class: IN
	}
	if _, err := conn.Write(pkt); err != nil {
		return ""
	}
	buf := make([]byte, 1500)
	n, err := conn.Read(buf)
	if err != nil || n < 57 {
		return ""
	}
	idx := 12
	for idx < n && buf[idx] != 0 {
		idx += int(buf[idx]) + 1
	}
	idx += 1 + 4 + 4 + 2
	if idx >= n {
		return ""
	}
	numNames := int(buf[idx])
	idx++
	var fallback string
	for i := 0; i < numNames && idx+18 <= n; i++ {
		name := strings.TrimSpace(string(buf[idx : idx+15]))
		suffix := buf[idx+15]
		flags := binary.BigEndian.Uint16(buf[idx+16 : idx+18])
		idx += 18
		isGroup := (flags & 0x8000) != 0
		if !isGroup && suffix == 0x00 && name != "" {
			return name
		}
		if !isGroup && fallback == "" && name != "" {
			fallback = name
		}
	}
	return fallback
}

// runLANScan scans every local IPv4 /24 concurrently and streams each subnet result back immediately.
func (r *Reporter) runLANScan(scanID string) {
	r.mu.Lock()
	if r.activeScanID == scanID {
		r.mu.Unlock()
		return
	}
	r.activeScanID = scanID
	cfg := r.cfg
	r.mu.Unlock()

	start := time.Now()
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "unknown-host"
	}

	subnets := collectIPv4Subnets()
	total := len(subnets)
	if total == 0 {
		r.postScanReport(cfg.ServerURL, model.LANScanReport{
			ScanID:       scanID,
			ClientID:     cfg.ClientID,
			Token:        cfg.Token,
			Hostname:     hostname,
			Done:         true,
			TotalSubnets: 0,
			DoneSubnets:  0,
			DurationMs:   time.Since(start).Milliseconds(),
		})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Scan up to 3 subnets concurrently to keep network load polite while staying fast.
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	var doneMu sync.Mutex
	doneCount := 0

	for _, sub := range subnets {
		wg.Add(1)
		go func(sub localSubnet) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			devices := scanSingleSubnet(ctx, sub, hostname)

			doneMu.Lock()
			doneCount++
			curDone := doneCount
			isLast := curDone == total
			doneMu.Unlock()

			r.postScanReport(cfg.ServerURL, model.LANScanReport{
				ScanID:       scanID,
				ClientID:     cfg.ClientID,
				Token:        cfg.Token,
				Hostname:     hostname,
				Subnet:       sub.Subnet,
				Interface:    sub.Interface,
				LocalIP:      sub.LocalIP,
				Devices:      devices,
				Done:         isLast,
				TotalSubnets: total,
				DoneSubnets:  curDone,
				DurationMs:   time.Since(start).Milliseconds(),
			})
		}(sub)
	}
	wg.Wait()
}
