package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type fileData struct {
	PasswordHash  string `json:"password_hash"`
	SessionSecret string `json:"session_secret"`
	UpdatedAt     string `json:"updated_at"`
}

// Manager manages the server admin password persisted in a local file.
// Deleting the file resets the password and invalidates all browser sessions immediately.
type Manager struct {
	mu       sync.RWMutex
	filePath string
}

// NewManager creates a Manager backed by filePath (e.g. ./data/admin.auth).
func NewManager(filePath string) *Manager {
	return &Manager{filePath: filePath}
}

// FilePath returns the path to the password file.
func (m *Manager) FilePath() string {
	return m.filePath
}

func (m *Manager) readFile() (*fileData, error) {
	data, err := os.ReadFile(m.filePath)
	if err != nil {
		return nil, err
	}
	var fd fileData
	if err := json.Unmarshal(data, &fd); err != nil {
		return nil, fmt.Errorf("corrupt auth file: %w", err)
	}
	if fd.PasswordHash == "" || fd.SessionSecret == "" {
		return nil, errors.New("incomplete auth file")
	}
	return &fd, nil
}

// IsConfigured reports whether an admin password file currently exists and is valid.
func (m *Manager) IsConfigured() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, err := m.readFile()
	return err == nil
}

// Setup sets the initial admin password (only allowed when not yet configured)
// and returns a session token for the browser.
func (m *Manager) Setup(password string) (string, error) {
	password = strings.TrimSpace(password)
	if len(password) < 4 {
		return "", errors.New("密码长度至少为 4 位")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := m.readFile(); err == nil {
		return "", errors.New("管理密码已设置，如需重置请删除服务器上的 admin.auth 文件")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	secretBuf := make([]byte, 32)
	if _, err := rand.Read(secretBuf); err != nil {
		return "", fmt.Errorf("generate secret: %w", err)
	}
	fd := &fileData{
		PasswordHash:  string(hash),
		SessionSecret: hex.EncodeToString(secretBuf),
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
	}

	if dir := filepath.Dir(m.filePath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("create auth dir: %w", err)
		}
	}
	raw, err := json.MarshalIndent(fd, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(m.filePath, append(raw, '\n'), 0o600); err != nil {
		return "", fmt.Errorf("write auth file: %w", err)
	}
	return m.issueToken(fd.SessionSecret)
}

// Login verifies the password against the local auth file and returns a session token.
func (m *Manager) Login(password string) (string, error) {
	m.mu.RLock()
	fd, err := m.readFile()
	m.mu.RUnlock()
	if err != nil {
		return "", errors.New("尚未设置管理密码")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(fd.PasswordHash), []byte(strings.TrimSpace(password))); err != nil {
		return "", errors.New("密码错误")
	}
	return m.issueToken(fd.SessionSecret)
}

// ValidateToken verifies a browser session token against the current auth file's secret.
func (m *Manager) ValidateToken(token string) bool {
	token = strings.TrimSpace(token)
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}

	m.mu.RLock()
	fd, err := m.readFile()
	m.mu.RUnlock()
	if err != nil {
		return false
	}

	expectedSig := computeMAC(parts[0], fd.SessionSecret)
	return hmac.Equal([]byte(parts[1]), []byte(expectedSig))
}

func (m *Manager) issueToken(secret string) (string, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	id := hex.EncodeToString(nonce)
	sig := computeMAC(id, secret)
	return id + "." + sig, nil
}

func computeMAC(payload, secretHex string) string {
	mac := hmac.New(sha256.New, []byte(secretHex))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}
