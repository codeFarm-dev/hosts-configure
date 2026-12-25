package remote

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"hosts-configure/internal/hosts"
	"hosts-configure/internal/model"
)

// Client manages unified OpenSSH/SFTP operations against Windows and Linux hosts.
type Client struct{}

// NewClient creates a new SSH/SFTP Client.
func NewClient() *Client {
	return &Client{}
}

// CheckResult holds the result of a host connectivity check.
type CheckResult struct {
	Online    bool
	LatencyMs int64
	Message   string
}

// SyncResult holds the result of syncing hosts to a target machine.
type SyncResult struct {
	Changed   bool
	Skipped   bool
	Hash      string
	Message   string
	BytesSent int
}

// Check tests SSH connectivity and verifies access to the target hosts file via SFTP.
func (c *Client) Check(ctx context.Context, host model.Host, cred model.Credential, timeout time.Duration) CheckResult {
	start := time.Now()
	sshClient, err := c.dial(ctx, host, cred, timeout)
	if err != nil {
		return CheckResult{
			Online:    false,
			LatencyMs: time.Since(start).Milliseconds(),
			Message:   err.Error(),
		}
	}
	defer sshClient.Close()

	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return CheckResult{
			Online:    false,
			LatencyMs: time.Since(start).Milliseconds(),
			Message:   fmt.Sprintf("SFTP 初始化失败: %v", err),
		}
	}
	defer sftpClient.Close()

	hostsPath := normalizeSFTPPath(host.EffectiveHostsPath(), host.OSType)
	if _, err := sftpClient.Stat(hostsPath); err != nil {
		return CheckResult{
			Online:    true,
			LatencyMs: time.Since(start).Milliseconds(),
			Message:   fmt.Sprintf("SSH 连通成功，但无法访问 hosts 文件 (%s): %v", hostsPath, err),
		}
	}

	return CheckResult{
		Online:    true,
		LatencyMs: time.Since(start).Milliseconds(),
		Message:   fmt.Sprintf("SSH + SFTP 连通正常 (%s)", hostsPath),
	}
}

// Sync reads the remote hosts file via SFTP, merges managed entries, writes back if changed
// (creating a backup first), and optionally flushes DNS cache.
func (c *Client) Sync(ctx context.Context, host model.Host, cred model.Credential, entries []model.HostEntry, timeout time.Duration) (SyncResult, error) {
	sshClient, err := c.dial(ctx, host, cred, timeout)
	if err != nil {
		return SyncResult{}, err
	}
	defer sshClient.Close()

	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return SyncResult{}, fmt.Errorf("SFTP 初始化失败: %w", err)
	}
	defer sftpClient.Close()

	hostsPath := normalizeSFTPPath(host.EffectiveHostsPath(), host.OSType)

	existingBytes, err := readRemoteFile(sftpClient, hostsPath)
	if err != nil {
		return SyncResult{}, fmt.Errorf("读取远端 hosts (%s) 失败: %w", hostsPath, err)
	}
	existing := string(existingBytes)

	merged, changed := hosts.Merge(existing, entries, host.OSType, host.Incremental)
	newHash := hosts.Hash(merged)

	modeLabel := "增量"
	if !host.Incremental {
		modeLabel = "全量"
	}

	if !changed {
		return SyncResult{
			Changed: false,
			Skipped: true,
			Hash:    newHash,
			Message: fmt.Sprintf("内容无变化，已跳过写入（%s模式）", modeLabel),
		}, nil
	}

	// Best-effort backup before modifying.
	backupPath := hostsPath + ".hosts-configure.bak"
	_ = writeRemoteFileWithRetry(sftpClient, backupPath, existingBytes, 1)

	mergedBytes := []byte(merged)
	if err := writeRemoteFileWithRetry(sftpClient, hostsPath, mergedBytes, 3); err != nil {
		return SyncResult{}, fmt.Errorf("写入远端 hosts (%s) 失败: %w", hostsPath, err)
	}

	msg := fmt.Sprintf("同步成功（%s模式，写入 %d 字节）", modeLabel, len(mergedBytes))
	if host.FlushDNS {
		if flushErr := flushDNS(sshClient, host.OSType); flushErr != nil {
			msg += fmt.Sprintf("；刷新 DNS 提示: %v", flushErr)
		} else {
			msg += "；已刷新 DNS 缓存"
		}
	}

	return SyncResult{
		Changed:   true,
		Skipped:   false,
		Hash:      newHash,
		BytesSent: len(mergedBytes),
		Message:   msg,
	}, nil
}

// ReadHosts reads the current content of a remote host's hosts file via SFTP.
func (c *Client) ReadHosts(ctx context.Context, host model.Host, cred model.Credential, timeout time.Duration) (string, error) {
	sshClient, err := c.dial(ctx, host, cred, timeout)
	if err != nil {
		return "", err
	}
	defer sshClient.Close()

	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return "", fmt.Errorf("SFTP 初始化失败: %w", err)
	}
	defer sftpClient.Close()

	hostsPath := normalizeSFTPPath(host.EffectiveHostsPath(), host.OSType)
	data, err := readRemoteFile(sftpClient, hostsPath)
	if err != nil {
		return "", fmt.Errorf("读取远端 hosts (%s) 失败: %w", hostsPath, err)
	}
	return string(data), nil
}

func (c *Client) dial(ctx context.Context, host model.Host, cred model.Credential, timeout time.Duration) (*ssh.Client, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	authMethod, err := buildAuthMethod(cred)
	if err != nil {
		return nil, err
	}

	config := &ssh.ClientConfig{
		User:            cred.Username,
		Auth:            []ssh.AuthMethod{authMethod},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // Intranet management convenience; consider known_hosts pinning in future.
		Timeout:         timeout,
	}

	port := host.Port
	if port <= 0 {
		port = 22
	}
	addr := net.JoinHostPort(host.Address, fmt.Sprintf("%d", port))

	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("TCP 连接 %s 失败: %w", addr, err)
	}

	_ = conn.SetDeadline(time.Now().Add(timeout))
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("SSH 握手/认证失败 (%s): %w", addr, err)
	}
	_ = conn.SetDeadline(time.Time{})

	return ssh.NewClient(sshConn, chans, reqs), nil
}

func buildAuthMethod(cred model.Credential) (ssh.AuthMethod, error) {
	switch cred.AuthType {
	case model.AuthPassword:
		return ssh.Password(cred.Secret), nil
	case model.AuthPrivateKey:
		var signer ssh.Signer
		var err error
		if cred.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(cred.Secret), []byte(cred.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(cred.Secret))
		}
		if err != nil {
			return nil, fmt.Errorf("解析私钥失败: %w", err)
		}
		return ssh.PublicKeys(signer), nil
	default:
		return nil, fmt.Errorf("不支持的认证方式: %s", cred.AuthType)
	}
}

func normalizeSFTPPath(path, osType string) string {
	p := strings.TrimSpace(path)
	if osType == model.OSWindows {
		p = strings.ReplaceAll(p, `\`, `/`)
		// Windows OpenSSH SFTP expects paths like /C:/Windows/System32/drivers/etc/hosts
		if len(p) >= 2 && p[1] == ':' && !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
	}
	return p
}

func readRemoteFile(client *sftp.Client, path string) ([]byte, error) {
	f, err := client.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// writeRemoteFileWithRetry writes in-place (preserving ACLs on Windows and Linux)
// with short retries to handle transient locks by Windows Defender / DNS Client.
func writeRemoteFileWithRetry(client *sftp.Client, path string, data []byte, maxAttempts int) error {
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		f, err := client.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
		if err != nil {
			lastErr = err
		} else {
			_, writeErr := f.Write(data)
			closeErr := f.Close()
			if writeErr == nil && closeErr == nil {
				return nil
			}
			if writeErr != nil {
				lastErr = writeErr
			} else {
				lastErr = closeErr
			}
		}
		if attempt < maxAttempts {
			time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
		}
	}
	return lastErr
}

func flushDNS(client *ssh.Client, osType string) error {
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()

	var cmd string
	if osType == model.OSWindows {
		cmd = "ipconfig /flushdns"
	} else {
		cmd = "command -v resolvectl >/dev/null 2>&1 && resolvectl flush-caches || true"
	}
	output, err := session.CombinedOutput(cmd)
	if err != nil {
		return fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(output)))
	}
	return nil
}
