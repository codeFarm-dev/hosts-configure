package api

import (
	"testing"

	"hosts-configure/internal/model"
)

func TestScanManagerDedupAndFilterSingleIP(t *testing.T) {
	m := newScanManager()
	m.Start([]model.Client{
		{ClientID: "c1", Hostname: "Veronica", OSType: "windows", Online: true},
		{ClientID: "c2", Hostname: "nas-01", OSType: "linux", Online: true},
	})

	// c1 reports an isolated VM subnet with only 1 IP -> must be hidden.
	m.ApplyReport(model.LANScanReport{
		ScanID:       m.scanID,
		ClientID:     "c1",
		Hostname:     "Veronica",
		Subnet:       "192.168.174.0/24",
		TotalSubnets: 2,
		DoneSubnets:  1,
		Devices: []model.LANDevice{
			{IP: "192.168.174.1", Hostname: "Veronica", Source: "local", IsLocal: true, PingOK: true},
		},
	})

	// c1 reports 192.168.1.0/24 with 2 devices (NBNS uppercase name).
	m.ApplyReport(model.LANScanReport{
		ScanID:       m.scanID,
		ClientID:     "c1",
		Hostname:     "Veronica",
		Subnet:       "192.168.1.0/24",
		TotalSubnets: 2,
		DoneSubnets:  2,
		Done:         true,
		Devices: []model.LANDevice{
			{IP: "192.168.1.13", Hostname: "Veronica", Source: "local", IsLocal: true, PingOK: true},
			{IP: "192.168.1.201", Hostname: "MARK5", Source: "nbns", PingOK: true},
		},
	})

	// Mid-scan snapshot should already stream c1's results and hide the single-IP subnet.
	mid := m.Snapshot()
	if mid.Status != "running" {
		t.Fatalf("expected running while c2 pending, got %s", mid.Status)
	}
	if mid.HiddenSingleIPs != 1 {
		t.Fatalf("expected 1 hidden single-IP subnet, got %d", mid.HiddenSingleIPs)
	}
	if len(mid.Subnets) != 1 || mid.Subnets[0].Subnet != "192.168.1.0/24" {
		t.Fatalf("unexpected mid subnets: %+v", mid.Subnets)
	}

	// c2 reports same subnet with overlapping IP and PTR mixed-case hostname.
	m.ApplyReport(model.LANScanReport{
		ScanID:       m.scanID,
		ClientID:     "c2",
		Hostname:     "nas-01",
		Subnet:       "192.168.1.0/24",
		TotalSubnets: 1,
		DoneSubnets:  1,
		Done:         true,
		Devices: []model.LANDevice{
			{IP: "192.168.1.201", Hostname: "Mark5", MAC: "52-e9-46-3b-b6-4d", Source: "ptr", PingOK: true},
			{IP: "192.168.1.25", Hostname: "Stark", Source: "ptr", PingOK: true},
			{IP: "192.168.1.99", Source: "ping", PingOK: true}, // no hostname and no MAC -> must be hidden
		},
	})

	final := m.Snapshot()
	if final.Status != "done" {
		t.Fatalf("expected done, got %s", final.Status)
	}
	if final.FinishedAt == nil {
		t.Fatalf("expected finished_at to be set when done")
	}
	if len(final.Subnets) != 1 {
		t.Fatalf("expected 1 visible subnet, got %d", len(final.Subnets))
	}
	devs := final.Subnets[0].Devices
	if len(devs) != 3 {
		t.Fatalf("expected 3 deduplicated devices, got %d: %+v", len(devs), devs)
	}
	// Check merged device .201
	var d201 *model.LANDevice
	for i := range devs {
		if devs[i].IP == "192.168.1.201" {
			d201 = &devs[i]
			break
		}
	}
	if d201 == nil {
		t.Fatalf("missing 192.168.1.201")
	}
	if d201.Hostname != "Mark5" || d201.MAC != "52-e9-46-3b-b6-4d" || len(d201.FoundBy) != 2 {
		t.Fatalf("unexpected merged .201: %+v", *d201)
	}
}
