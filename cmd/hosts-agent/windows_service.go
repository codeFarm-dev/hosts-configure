//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	winServiceName        = "HostsConfigureAgent"
	winServiceDisplayName = "Hosts Configure Agent"
	winServiceDesc        = "自动通过系统事件上报主机名与网卡 IP，并接收 Hosts 统一管理服务端下发的 hosts 配置（无需登录即可运行）。"

	runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValName = "HostsConfigureAgent"
)

var (
	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

type agentWindowsService struct {
	cfgPath string
	cfg     Config
}

func (s *agentWindowsService) Execute(args []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}

	rep := newReporter(s.cfgPath, s.cfg, nil)
	rep.Start()
	status <- svc.Status{State: svc.Running, Accepts: accepted}

	for c := range req {
		switch c.Cmd {
		case svc.Interrogate:
			status <- c.CurrentStatus
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			rep.Stop()
			return false, 0
		}
	}
	return false, 0
}

func maybeRunAsWindowsService(cfgPath string, cfg Config) bool {
	isSvc, err := svc.IsWindowsService()
	if err != nil || !isSvc {
		return false
	}
	_ = svc.Run(winServiceName, &agentWindowsService{cfgPath: cfgPath, cfg: cfg})
	return true
}

func isAutoStartEnabled() bool {
	m, err := mgr.Connect()
	if err != nil {
		// Standard users may not have SCM write access; try read-only query.
		return isServiceInstalledReadOnly()
	}
	defer m.Disconnect()
	s, err := m.OpenService(winServiceName)
	if err != nil {
		return false
	}
	s.Close()
	return true
}

func isServiceInstalledReadOnly() bool {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(h)
	namePtr, err := syscall.UTF16PtrFromString(winServiceName)
	if err != nil {
		return false
	}
	sh, err := windows.OpenService(h, namePtr, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	_ = windows.CloseServiceHandle(sh)
	return true
}

func setAutoStart(enable bool) error {
	if !isAdmin() {
		return elevateForServiceAction(enable)
	}
	if enable {
		return installWindowsService(defaultConfigPath())
	}
	return uninstallWindowsService()
}

func isAdmin() bool {
	var sid *windows.SID
	err := windows.AllocateAndInitializeSid(
		&windows.SECURITY_NT_AUTHORITY,
		2,
		windows.SECURITY_BUILTIN_DOMAIN_RID,
		windows.DOMAIN_ALIAS_RID_ADMINS,
		0, 0, 0, 0, 0, 0,
		&sid,
	)
	if err != nil {
		return false
	}
	defer windows.FreeSid(sid)
	member, err := windows.Token(0).IsMember(sid)
	return err == nil && member
}

func elevateForServiceAction(enable bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	arg := "-uninstall"
	if enable {
		arg = "-install"
	}
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr("runas"))),
		uintptr(unsafe.Pointer(utf16Ptr(exe))),
		uintptr(unsafe.Pointer(utf16Ptr(arg))),
		0,
		1, // SW_SHOWNORMAL
	)
	if ret <= 32 {
		return fmt.Errorf("已取消管理员授权或启动提权失败 (code=%d)", ret)
	}
	return nil
}

func installWindowsService(cfgPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}

	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接服务管理器失败（请以管理员运行）: %w", err)
	}
	defer m.Disconnect()

	// Remove legacy HKCU Run entry so it never double-starts after login.
	removeLegacyRunKey()

	// Stop and delete old service definition if present.
	if s, err := m.OpenService(winServiceName); err == nil {
		_, _ = s.Control(svc.Stop)
		time.Sleep(500 * time.Millisecond)
		_ = s.Delete()
		s.Close()
		time.Sleep(500 * time.Millisecond)
	}

	// Copy exe to ProgramData\hosts-agent so it stays safe even if original download is moved.
	svcDir := filepath.Dir(cfgPath)
	_ = os.MkdirAll(svcDir, 0o755)
	svcExe := filepath.Join(svcDir, "hosts-agent.exe")
	if !strings.EqualFold(exe, svcExe) {
		if data, rErr := os.ReadFile(exe); rErr == nil {
			_ = os.WriteFile(svcExe, data, 0o755)
		} else {
			svcExe = exe
		}
	} else {
		svcExe = exe
	}

	s, err := m.CreateService(
		winServiceName,
		svcExe,
		mgr.Config{
			DisplayName: winServiceDisplayName,
			Description: winServiceDesc,
			StartType:   mgr.StartAutomatic,
		},
		"-config", cfgPath,
	)
	if err != nil {
		return fmt.Errorf("创建系统服务失败: %w", err)
	}
	defer s.Close()

	// Configure automatic recovery restart on failure.
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
	}, 86400)

	if err := s.Start(); err != nil {
		return fmt.Errorf("启动系统服务失败: %w", err)
	}

	// Register HKLM Run entry so the system tray icon starts automatically after user login.
	if err := setTrayAutoStart(svcExe, cfgPath); err != nil {
		return fmt.Errorf("系统服务已启动，但设置托盘开机自启失败: %w", err)
	}
	return nil
}

func uninstallWindowsService() error {
	removeLegacyRunKey()
	removeTrayAutoStart()

	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接服务管理器失败（请以管理员运行）: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(winServiceName)
	if err != nil {
		return nil // Already uninstalled
	}
	defer s.Close()

	_, _ = s.Control(svc.Stop)
	time.Sleep(500 * time.Millisecond)
	if err := s.Delete(); err != nil {
		return fmt.Errorf("删除系统服务失败: %w", err)
	}
	return nil
}

func removeLegacyRunKey() {
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue(runValName)
		k.Close()
	}
}

func setTrayAutoStart(svcExe, cfgPath string) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	cmd := fmt.Sprintf(`"%s" -config "%s"`, svcExe, cfgPath)
	return k.SetStringValue(runValName, cmd)
}

func removeTrayAutoStart() {
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, runKeyPath, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue(runValName)
		k.Close()
	}
}
