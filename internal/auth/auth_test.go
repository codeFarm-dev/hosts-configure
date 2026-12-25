package auth

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAuthLifecycleAndReset(t *testing.T) {
	authPath := filepath.Join(t.TempDir(), "admin.auth")
	m := NewManager(authPath)

	if m.IsConfigured() {
		t.Fatal("expected unconfigured initially")
	}

	// Setup password
	tok, err := m.Setup("mySecret123")
	if err != nil {
		t.Fatalf("Setup failed: %v", err)
	}
	if !m.IsConfigured() {
		t.Fatal("expected configured after Setup")
	}
	if !m.ValidateToken(tok) {
		t.Fatal("expected issued token valid")
	}

	// Second setup must fail
	if _, err := m.Setup("another123"); err == nil {
		t.Fatal("expected duplicate Setup to fail")
	}

	// Wrong password fails
	if _, err := m.Login("wrong"); err == nil {
		t.Fatal("expected wrong password to fail")
	}

	// Correct password succeeds and returns valid token
	tok2, err := m.Login("mySecret123")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if !m.ValidateToken(tok2) {
		t.Fatal("expected login token valid")
	}

	// Deleting admin.auth resets password immediately and invalidates old tokens
	if err := os.Remove(authPath); err != nil {
		t.Fatalf("remove auth file: %v", err)
	}
	if m.IsConfigured() {
		t.Fatal("expected unconfigured after deleting auth file")
	}
	if m.ValidateToken(tok) || m.ValidateToken(tok2) {
		t.Fatal("expected old tokens invalid after deleting auth file")
	}

	// Can set up a new password again
	if _, err := m.Setup("newPass456"); err != nil {
		t.Fatalf("re-Setup after reset failed: %v", err)
	}
}
