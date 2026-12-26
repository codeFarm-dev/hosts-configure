package api

import (
	"net/http/httptest"
	"testing"
)

func TestDetectClientPlatform(t *testing.T) {
	cases := []struct {
		name     string
		target   string
		ua       string
		wantOS   string
		wantArch string
	}{
		{
			name:     "windows user agent",
			target:   "/api/client/download",
			ua:       "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36",
			wantOS:   "windows",
			wantArch: "amd64",
		},
		{
			name:     "linux arm64 user agent",
			target:   "/api/client/download",
			ua:       "Mozilla/5.0 (X11; Linux aarch64) AppleWebKit/537.36",
			wantOS:   "linux",
			wantArch: "arm64",
		},
		{
			name:     "explicit query overrides ua",
			target:   "/api/client/download?os=linux&arch=amd64",
			ua:       "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
			wantOS:   "linux",
			wantArch: "amd64",
		},
		{
			name:     "explicit win alias",
			target:   "/api/client/download?os=win&arch=x86_64",
			ua:       "curl/8.0.0",
			wantOS:   "windows",
			wantArch: "amd64",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tc.target, nil)
			req.Header.Set("User-Agent", tc.ua)
			gotOS, gotArch := detectClientPlatform(req)
			if gotOS != tc.wantOS || gotArch != tc.wantArch {
				t.Fatalf("got %s_%s, want %s_%s", gotOS, gotArch, tc.wantOS, tc.wantArch)
			}
		})
	}
}

func TestBuildClientDownloadCandidates(t *testing.T) {
	raw := "https://github.com/example/repo/releases/download/v1.0.2/hosts-agent.exe"
	got := buildClientDownloadCandidates(raw, []string{"https://proxy1.example", "https://proxy2.example/"})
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
		t.Fatalf("unexpected direct fallback: %s", got[2])
	}
}
