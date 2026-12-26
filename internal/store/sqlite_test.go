package store

import (
	"path/filepath"
	"testing"

	"hosts-configure/internal/crypto"
	"hosts-configure/internal/model"
)

func TestClientReportAutoUpdatesBoundEntryIP(t *testing.T) {
	dir := t.TempDir()
	cipher, err := crypto.NewCipher(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	st, err := Open(filepath.Join(dir, "test.db"), cipher)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Initial report
	rep1 := model.ClientReport{
		ClientID: "client-abc-123",
		Hostname: "dev-box",
		OSType:   "linux",
		Interfaces: []model.NetworkInterface{
			{Name: "eth0", MAC: "aa:bb:cc:dd:ee:01", IPs: []string{"192.168.1.10", "fe80::1"}, IsUp: true},
			{Name: "wlan0", MAC: "aa:bb:cc:dd:ee:02", IPs: []string{"10.0.0.5"}, IsUp: true},
		},
	}
	client, updated, err := st.UpsertClientReport(rep1, "192.168.1.10:5555")
	if err != nil {
		t.Fatalf("UpsertClientReport 1: %v", err)
	}
	if len(updated) != 0 {
		t.Fatalf("expected no updates on first report, got %v", updated)
	}
	if !client.Online {
		t.Fatal("expected client to be online")
	}

	// Bind eth0 to host_entries
	enabled := true
	entry, err := st.CreateEntry(model.HostEntryInput{
		IP:            "192.168.1.10",
		Hostnames:     "dev-box.internal",
		Enabled:       &enabled,
		ClientID:      client.ClientID,
		InterfaceName: "eth0",
	})
	if err != nil {
		t.Fatalf("CreateEntry: %v", err)
	}

	// Report IP change on eth0 (wlan0 unchanged)
	rep2 := rep1
	rep2.Interfaces = []model.NetworkInterface{
		{Name: "eth0", MAC: "aa:bb:cc:dd:ee:01", IPs: []string{"192.168.1.99", "2001:db8::99"}, IsUp: true},
		{Name: "wlan0", MAC: "aa:bb:cc:dd:ee:02", IPs: []string{"10.0.0.5"}, IsUp: true},
	}
	_, updated2, err := st.UpsertClientReport(rep2, "192.168.1.99:5556")
	if err != nil {
		t.Fatalf("UpsertClientReport 2: %v", err)
	}
	if len(updated2) != 1 {
		t.Fatalf("expected 1 auto-update, got %v", updated2)
	}

	entries, err := st.ListEntries()
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != entry.ID {
		t.Fatalf("unexpected entries: %+v", entries)
	}
	if entries[0].IP != "192.168.1.99" {
		t.Fatalf("expected IP auto-updated to 192.168.1.99 (matching IPv4 family), got %s", entries[0].IP)
	}

	// Verify client was automatically added to hosts table with sync_method = agent and no credential required.
	hostsList, err := st.ListHosts()
	if err != nil {
		t.Fatalf("ListHosts: %v", err)
	}
	if len(hostsList) != 1 {
		t.Fatalf("expected 1 auto-added host, got %d", len(hostsList))
	}
	h := hostsList[0]
	if h.SyncMethod != model.SyncMethodAgent || h.ClientID != client.ClientID || h.CredentialID != 0 {
		t.Fatalf("unexpected auto-added host: %+v", h)
	}
	if h.Status != model.StatusOnline {
		t.Fatalf("expected auto-added host status online, got %s", h.Status)
	}

	// Editing the auto-added host preserves client_id and allows custom name/group.
	updatedHost, err := st.UpdateHost(h.ID, model.HostInput{
		Name:       "renamed-dev-box",
		Address:    h.Address,
		Port:       h.Port,
		OSType:     h.OSType,
		SyncMethod: model.SyncMethodAgent,
		GroupName:  "办公区",
	})
	if err != nil {
		t.Fatalf("UpdateHost: %v", err)
	}
	if updatedHost.Name != "renamed-dev-box" || updatedHost.ClientID != client.ClientID || updatedHost.GroupName != "办公区" {
		t.Fatalf("unexpected updated host: %+v", updatedHost)
	}
}

func TestOneTimeClientTokenBindingAndRejection(t *testing.T) {
	dir := t.TempDir()
	cipher, err := crypto.NewCipher(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	st, err := Open(filepath.Join(dir, "test.db"), cipher)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Empty or unknown token rejected.
	if _, err := st.AuthorizeClient("", "client-a", "host-a"); err == nil {
		t.Fatal("expected empty token to fail")
	}
	if _, err := st.AuthorizeClient("hc_invalid", "client-a", "host-a"); err == nil {
		t.Fatal("expected invalid token to fail")
	}

	// Generate one-time token.
	tok, err := st.GenerateClientToken("test pc")
	if err != nil {
		t.Fatalf("GenerateClientToken: %v", err)
	}
	if tok.Used {
		t.Fatal("expected new token unused")
	}

	// First use binds to client-a and succeeds.
	isNew, err := st.AuthorizeClient(tok.Token, "client-a", "host-a")
	if err != nil || !isNew {
		t.Fatalf("expected first authorize success (isNew=true), got isNew=%v err=%v", isNew, err)
	}

	// Same client-a continues to be allowed.
	isNew2, err := st.AuthorizeClient(tok.Token, "client-a", "host-a")
	if err != nil || isNew2 {
		t.Fatalf("expected bound client re-auth success (isNew=false), got isNew=%v err=%v", isNew2, err)
	}

	// Different client-b trying to reuse the SAME token MUST be rejected.
	if _, err := st.AuthorizeClient(tok.Token, "client-b", "host-b"); err == nil {
		t.Fatal("expected token reuse by another client to be rejected")
	}
}

func TestAgentHostStatusFollowsClientRunning(t *testing.T) {
	dir := t.TempDir()
	cipher, err := crypto.NewCipher(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	st, err := Open(filepath.Join(dir, "test.db"), cipher)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	client, _, err := st.UpsertClientReport(model.ClientReport{
		ClientID: "agent-run-1",
		Hostname: "win-pc",
		OSType:   "windows",
		Interfaces: []model.NetworkInterface{
			{Name: "Ethernet", IPs: []string{"192.168.1.50"}, IsUp: true},
		},
	}, "192.168.1.50:12345")
	if err != nil {
		t.Fatalf("UpsertClientReport: %v", err)
	}

	h, err := st.GetHostByClientID(client.ClientID)
	if err != nil {
		t.Fatalf("GetHostByClientID: %v", err)
	}
	if h.Status != model.StatusOnline {
		t.Fatalf("expected online while client running, got %s", h.Status)
	}

	// Graceful exit marks client & host offline immediately (regardless of IP ping).
	if err := st.MarkClientOffline(client.ClientID); err != nil {
		t.Fatalf("MarkClientOffline: %v", err)
	}
	h2, err := st.GetHostByClientID(client.ClientID)
	if err != nil {
		t.Fatalf("GetHostByClientID after offline: %v", err)
	}
	if h2.Status != model.StatusOffline {
		t.Fatalf("expected offline when client stopped, got %s", h2.Status)
	}
}

func TestPickMatchingIPNoCrossFamilyAndPrefixMatch(t *testing.T) {
	// 1. IPv6 entry must NOT fall back to IPv4 when IPv6 temporarily disappears.
	got := pickMatchingIP("2408:8207:1234::a", []string{"192.168.1.10"})
	if got != "2408:8207:1234::a" {
		t.Fatalf("expected IPv6 kept when only IPv4 available, got %s", got)
	}

	// 2. IPv4 entry must NOT fall back to IPv6 when IPv4 temporarily disappears.
	got = pickMatchingIP("192.168.1.10", []string{"2408:8207:1234::a"})
	if got != "192.168.1.10" {
		t.Fatalf("expected IPv4 kept when only IPv6 available, got %s", got)
	}

	// 3. Multiple IPv6 addresses: match global scope & longest common prefix over ULA fd00::.
	got = pickMatchingIP("2408:8207:1234::a", []string{"fd00::1", "2408:8207:5678::9", "2408:8207:1234::b"})
	if got != "2408:8207:1234::b" {
		t.Fatalf("expected longest-prefix global IPv6 2408:8207:1234::b, got %s", got)
	}

	// 4. Multiple IPv4 addresses: match same subnet/prefix.
	got = pickMatchingIP("192.168.200.10", []string{"10.0.0.5", "192.168.200.25"})
	if got != "192.168.200.25" {
		t.Fatalf("expected same-subnet IPv4 192.168.200.25, got %s", got)
	}
}

func TestClientPublicIPAutoUpdatesBoundEntry(t *testing.T) {
	dir := t.TempDir()
	cipher, err := crypto.NewCipher(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	st, err := Open(filepath.Join(dir, "test.db"), cipher)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	rep1 := model.ClientReport{
		ClientID: "client-pub-1",
		Hostname: "home-node",
		OSType:   "linux",
		PublicIP: "198.51.100.10",
		Interfaces: []model.NetworkInterface{
			{Name: "eth0", MAC: "aa:bb:cc:dd:ee:01", IPs: []string{"192.0.2.10"}, IsUp: true},
		},
	}
	client, _, err := st.UpsertClientReport(rep1, "198.51.100.10:1234")
	if err != nil {
		t.Fatalf("UpsertClientReport 1: %v", err)
	}
	if client.PublicIP != "198.51.100.10" {
		t.Fatalf("expected public_ip 198.51.100.10, got %s", client.PublicIP)
	}
	if client.PublicIPUpdatedAt == nil {
		t.Fatal("expected public_ip_updated_at set")
	}

	// Empty public_ip on subsequent report should preserve existing value.
	repEmpty := rep1
	repEmpty.PublicIP = ""
	clientEmpty, _, err := st.UpsertClientReport(repEmpty, "198.51.100.10:1234")
	if err != nil {
		t.Fatalf("UpsertClientReport empty: %v", err)
	}
	if clientEmpty.PublicIP != "198.51.100.10" {
		t.Fatalf("expected preserved public_ip 198.51.100.10, got %s", clientEmpty.PublicIP)
	}

	// Bind public IP to a domain.
	enabled := true
	entry, err := st.CreateEntry(model.HostEntryInput{
		IP:            client.PublicIP,
		Hostnames:     "home.example.com",
		Enabled:       &enabled,
		ClientID:      client.ClientID,
		InterfaceName: model.PublicIPInterfaceName,
	})
	if err != nil {
		t.Fatalf("CreateEntry: %v", err)
	}

	// Report new public IP.
	rep2 := rep1
	rep2.PublicIP = "203.0.113.42"
	client2, updated, err := st.UpsertClientReport(rep2, "203.0.113.42:5678")
	if err != nil {
		t.Fatalf("UpsertClientReport 2: %v", err)
	}
	if client2.PublicIP != "203.0.113.42" {
		t.Fatalf("expected updated public_ip 203.0.113.42, got %s", client2.PublicIP)
	}
	if len(updated) != 1 {
		t.Fatalf("expected 1 auto-update message, got %v", updated)
	}

	entries, err := st.ListEntries()
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != entry.ID || entries[0].IP != "203.0.113.42" {
		t.Fatalf("expected bound entry auto-updated to 203.0.113.42, got %+v", entries)
	}
}
