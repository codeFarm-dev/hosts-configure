package crypto

import (
	"path/filepath"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "master.key")
	c, err := NewCipher(keyPath)
	if err != nil {
		t.Fatalf("NewCipher failed: %v", err)
	}

	plain := "super-secret-password-或私钥内容"
	enc, err := c.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	if enc == plain {
		t.Fatal("ciphertext must not equal plaintext")
	}

	// Reload from the same key file and verify decryption succeeds.
	c2, err := NewCipher(keyPath)
	if err != nil {
		t.Fatalf("reload NewCipher failed: %v", err)
	}
	got, err := c2.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if got != plain {
		t.Fatalf("round-trip mismatch: got %q, want %q", got, plain)
	}
}

func TestEmptySecret(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "master.key")
	c, err := NewCipher(keyPath)
	if err != nil {
		t.Fatalf("NewCipher failed: %v", err)
	}
	enc, err := c.Encrypt("")
	if err != nil || enc != "" {
		t.Fatalf("expected empty enc, got %q, err=%v", enc, err)
	}
	dec, err := c.Decrypt("")
	if err != nil || dec != "" {
		t.Fatalf("expected empty dec, got %q, err=%v", dec, err)
	}
}
