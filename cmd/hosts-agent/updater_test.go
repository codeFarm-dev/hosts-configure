package main

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.1", "1.0.1", 0},
		{"v1.0.2", "1.0.1", 1},
		{"1.0.10", "1.0.2", 1},
		{"1.0.1", "1.1.0", -1},
		{"2.0", "1.9.9", 1},
		{"1.0.1-beta.1", "1.0.1", 0},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestBuildCandidateDownloadURLs(t *testing.T) {
	raw := "https://github.com/example/repo/releases/download/v1.0.2/hosts-agent.exe"
	got := buildCandidateDownloadURLs(raw, []string{"https://proxy1.example", "https://proxy2.example/"})
	if len(got) != 3 {
		t.Fatalf("expected 3 candidates, got %d: %v", len(got), got)
	}
	if got[0] != "https://proxy1.example/"+raw {
		t.Fatalf("unexpected candidate 0: %s", got[0])
	}
	if got[1] != "https://proxy2.example/"+raw {
		t.Fatalf("unexpected candidate 1: %s", got[1])
	}
	if got[2] != raw {
		t.Fatalf("unexpected candidate 2 (direct fallback): %s", got[2])
	}
}

func TestSelectAssetURL(t *testing.T) {
	assets := map[string]string{
		"windows_amd64": "https://example.com/win",
		"linux_amd64":   "https://example.com/linux",
	}
	if got := selectAssetURL(assets, "windows", "amd64"); got != "https://example.com/win" {
		t.Fatalf("unexpected asset: %s", got)
	}
	if got := selectAssetURL(assets, "darwin", "arm64"); got != "" {
		t.Fatalf("expected empty for missing platform, got %s", got)
	}
}
