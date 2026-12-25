package hosts

import (
	"strings"
	"testing"

	"hosts-configure/internal/model"
)

func TestValidateEntry(t *testing.T) {
	valid := []struct {
		ip    string
		hosts string
	}{
		{"127.0.0.1", "localhost"},
		{"10.0.0.10", "api.internal api"},
		{"::1", "ip6-localhost"},
		{"192.168.1.5", "my_app-01.local"},
	}
	for _, tc := range valid {
		if err := ValidateEntry(tc.ip, tc.hosts); err != nil {
			t.Errorf("expected valid (%s, %s), got error: %v", tc.ip, tc.hosts, err)
		}
	}

	invalid := []struct {
		ip    string
		hosts string
	}{
		{"", "localhost"},
		{"999.1.1.1", "localhost"},
		{"10.0.0.1", ""},
		{"10.0.0.1", "bad host;rm -rf /"},
		{"10.0.0.1", ".leadingdot"},
		{"10.0.0.1", "double..dot"},
	}
	for _, tc := range invalid {
		if err := ValidateEntry(tc.ip, tc.hosts); err == nil {
			t.Errorf("expected invalid (%s, %s), got nil", tc.ip, tc.hosts)
		}
	}
}

func TestMergeIncrementalPreservesOriginal(t *testing.T) {
	existing := "127.0.0.1 localhost\n10.1.1.1 custom.local # keep me\n"
	entries := []model.HostEntry{
		{IP: "10.0.0.10", Hostnames: "api.internal", Comment: "prod api", Enabled: true},
		{IP: "10.0.0.99", Hostnames: "disabled.internal", Enabled: false},
	}

	got, changed := Merge(existing, entries, model.OSLinux, true)
	if !changed {
		t.Fatal("expected changed=true")
	}
	if !strings.Contains(got, "10.1.1.1 custom.local # keep me") {
		t.Fatalf("original line lost:\n%s", got)
	}
	if !strings.Contains(got, "10.0.0.10 api.internal # prod api") {
		t.Fatalf("managed entry missing:\n%s", got)
	}
	if strings.Contains(got, "disabled.internal") {
		t.Fatalf("disabled entry should not be rendered:\n%s", got)
	}

	// Re-applying same content should be idempotent (changed=false).
	got2, changed2 := Merge(got, entries, model.OSLinux, true)
	if changed2 {
		t.Fatalf("expected changed=false on idempotent merge\ngot1:\n%q\ngot2:\n%q", got, got2)
	}
}

func TestMergeIncrementalReplacesOnlyManagedBlock(t *testing.T) {
	existing := "127.0.0.1 localhost\n\n" +
		StartMarker + "\n" +
		"10.0.0.1 old.internal\n" +
		EndMarker + "\n\n" +
		"192.168.0.2 tail.local\n"

	entries := []model.HostEntry{
		{IP: "10.0.0.2", Hostnames: "new.internal", Enabled: true},
	}

	got, changed := Merge(existing, entries, model.OSLinux, true)
	if !changed {
		t.Fatal("expected changed=true")
	}
	if strings.Contains(got, "old.internal") {
		t.Fatalf("old managed entry should be replaced:\n%s", got)
	}
	if !strings.Contains(got, "new.internal") {
		t.Fatalf("new managed entry missing:\n%s", got)
	}
	if !strings.Contains(got, "127.0.0.1 localhost") || !strings.Contains(got, "192.168.0.2 tail.local") {
		t.Fatalf("surrounding unmanaged lines must be preserved:\n%s", got)
	}
}

func TestMergeWindowsCRLFAndStripBOM(t *testing.T) {
	existing := "\xef\xbb\xbf127.0.0.1 localhost\r\n"
	entries := []model.HostEntry{
		{IP: "10.0.0.5", Hostnames: "win.internal", Enabled: true},
	}

	got, changed := Merge(existing, entries, model.OSWindows, true)
	if !changed {
		t.Fatal("expected changed=true")
	}
	if strings.HasPrefix(got, "\xef\xbb\xbf") {
		t.Fatal("expected BOM to be stripped")
	}
	if !strings.Contains(got, "\r\n") {
		t.Fatalf("expected CRLF line endings for Windows:\n%q", got)
	}
}

func TestMergeFullOverwrite(t *testing.T) {
	existing := "127.0.0.1 localhost\n10.1.1.1 custom.local\n"
	entries := []model.HostEntry{
		{IP: "10.0.0.5", Hostnames: "only.internal", Enabled: true},
	}

	got, changed := Merge(existing, entries, model.OSLinux, false)
	if !changed {
		t.Fatal("expected changed=true")
	}
	if strings.Contains(got, "custom.local") {
		t.Fatalf("full mode should overwrite unmanaged lines:\n%s", got)
	}
	if !strings.Contains(got, "10.0.0.5 only.internal") {
		t.Fatalf("managed entry missing:\n%s", got)
	}
}

func TestMergeIncrementalRemovesBlockWhenEmpty(t *testing.T) {
	existing := "127.0.0.1 localhost\n\n" +
		StartMarker + "\n" +
		"10.0.0.1 old.internal\n" +
		EndMarker + "\n"

	got, changed := Merge(existing, nil, model.OSLinux, true)
	if !changed {
		t.Fatal("expected changed=true")
	}
	if strings.Contains(got, StartMarker) || strings.Contains(got, "old.internal") {
		t.Fatalf("expected managed block to be removed:\n%q", got)
	}
	if !strings.Contains(got, "127.0.0.1 localhost") {
		t.Fatalf("expected original line preserved:\n%q", got)
	}
}
