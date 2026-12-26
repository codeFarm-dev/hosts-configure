//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

//go:embed hosts-agent.ico
var appIconBytes []byte

//go:embed tray-dark.ico
var trayDarkIconBytes []byte

//go:embed tray-light.ico
var trayLightIconBytes []byte

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")

	procRegisterClassExW     = user32.NewProc("RegisterClassExW")
	procRegisterWindowMsgW   = user32.NewProc("RegisterWindowMessageW")
	procCreateWindowExW      = user32.NewProc("CreateWindowExW")
	procDefWindowProcW       = user32.NewProc("DefWindowProcW")
	procGetMessageW          = user32.NewProc("GetMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessageW     = user32.NewProc("DispatchMessageW")
	procPostQuitMessage      = user32.NewProc("PostQuitMessage")
	procDestroyWindow        = user32.NewProc("DestroyWindow")
	procShowWindow           = user32.NewProc("ShowWindow")
	procSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	procCreatePopupMenu      = user32.NewProc("CreatePopupMenu")
	procAppendMenuW          = user32.NewProc("AppendMenuW")
	procTrackPopupMenu       = user32.NewProc("TrackPopupMenu")
	procDestroyMenu          = user32.NewProc("DestroyMenu")
	procSetMenuItemBitmaps   = user32.NewProc("SetMenuItemBitmaps")
	procGetCursorPos         = user32.NewProc("GetCursorPos")
	procPostMessageW         = user32.NewProc("PostMessageW")
	procLoadImageW           = user32.NewProc("LoadImageW")
	procGetWindowTextW       = user32.NewProc("GetWindowTextW")
	procSetWindowTextW       = user32.NewProc("SetWindowTextW")
	procSendMessageW         = user32.NewProc("SendMessageW")
	procGetSystemMetrics     = user32.NewProc("GetSystemMetrics")
	procIsDialogMessageW     = user32.NewProc("IsDialogMessageW")
	procMessageBoxW          = user32.NewProc("MessageBoxW")
	procSetProcessDpiAware   = user32.NewProc("SetProcessDPIAware")
	procGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
	procShellNotifyIconW     = shell32.NewProc("Shell_NotifyIconW")
	procGetStockObject       = gdi32.NewProc("GetStockObject")
	procCreateFontW          = gdi32.NewProc("CreateFontW")
	procCreateSolidBrush     = gdi32.NewProc("CreateSolidBrush")
	procCreateDIBSection     = gdi32.NewProc("CreateDIBSection")
	procSetBkMode            = gdi32.NewProc("SetBkMode")
	procSetTextColor         = gdi32.NewProc("SetTextColor")
	procGetDC                = user32.NewProc("GetDC")
	procReleaseDC            = user32.NewProc("ReleaseDC")
	procGetDeviceCaps        = gdi32.NewProc("GetDeviceCaps")
	procAdjustWindowRectEx   = user32.NewProc("AdjustWindowRectEx")
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmCommand     = 0x0111
	wmCtlColorSt  = 0x0138
	wmSetFont     = 0x0030
	wmUser        = 0x0400
	wmTrayIcon    = wmUser + 1
	wmStatusEvent = wmUser + 2
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfChecked   = 0x00000008
	mfGrayed    = 0x00000001
	mfDisabled  = 0x00000002
	mfByCommand = 0x00000000

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	imageIcon      = 1
	lrLoadFromFile = 0x00000010

	swShow = 5
	swHide = 0

	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsChild       = 0x40000000
	wsVisible     = 0x10000000
	wsBorder      = 0x00800000
	wsTabStop     = 0x00010000
	wsExDlgModal  = 0x00000001
	wsExClientEdg = 0x00000200
	wsExToolWin   = 0x00000080
	esAutoHScroll = 0x0080
	ssCenterImage = 0x0200
	bsDefPushBtn  = 0x0001
	bsPushBtn     = 0x0000

	emSetMargins  = 0x00D3
	ecLeftMargin  = 0x0001
	ecRightMargin = 0x0002

	defaultGUIFont = 17
	transparentBk  = 1
	logPixelsY     = 90

	idStatusItem = 1000
	idOpenCfg    = 1001
	idReportNow  = 1002
	idAutoStart  = 1003
	idOpenWeb    = 1004
	idExit       = 1005

	idEditServer = 2001
	idBtnSave    = 2002
	idBtnCancel  = 2003
	idLabelState = 2004
	idEditToken  = 2005
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type point struct {
	X, Y int32
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         syscall.GUID
	HBalloonIcon     uintptr
}

var (
	globalReporter *Reporter
	globalMainHwnd uintptr
	globalCfgHwnd   uintptr
	globalEditHwnd  uintptr
	globalTokenHwnd uintptr
	globalStatHwnd  uintptr
	globalAppIcon  uintptr
	globalTrayIcon uintptr
	globalNID      notifyIconDataW
	globalHInst     uintptr
	globalFont      uintptr
	globalFontBold  uintptr
	globalBgBrush   uintptr
	globalNeedCfg   bool
	globalDPI       int = 96
	globalDotGreen       uintptr
	globalDotYellow      uintptr
	globalDotRed         uintptr
	wmTaskbarCreated     uint32
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

func scaleDPI(px int) int {
	return (px*globalDPI + 48) / 96
}

func createUIFont(ptSize int, weight int) uintptr {
	height := -(ptSize * globalDPI) / 72
	h, _, _ := procCreateFontW.Call(
		uintptr(int32(height)),
		0, 0, 0,
		uintptr(weight),
		0, 0, 0,
		1, // DEFAULT_CHARSET
		0, 0,
		5, // CLEARTYPE_QUALITY
		0,
		uintptr(unsafe.Pointer(utf16Ptr("Microsoft YaHei UI"))),
	)
	if h == 0 {
		h, _, _ = procGetStockObject.Call(defaultGUIFont)
	}
	return h
}

func installService(cfgPath string, cfg Config) error {
	if cfg.ServerURL == "" || cfg.Token == "" {
		return fmt.Errorf("请先配置服务端地址和一次性授权 Token")
	}
	return installWindowsService(cfgPath)
}

func uninstallService() error {
	return uninstallWindowsService()
}

func runAgent(cfgPath string, cfg Config) {
	// If launched by Windows Service Control Manager, run headlessly with zero GUI/tray.
	if maybeRunAsWindowsService(cfgPath, cfg) {
		return
	}

	runtime.LockOSThread()
	// Declare DPI awareness so Windows returns the true physical tray icon size (SM_CXSMICON)
	// and never stretches a 16px icon blurry on 125%/150%/200% displays.
	procSetProcessDpiAware.Call()

	globalHInst, _, _ = procGetModuleHandleW.Call(0)
	if msgID, _, _ := procRegisterWindowMsgW.Call(uintptr(unsafe.Pointer(utf16Ptr("TaskbarCreated")))); msgID != 0 {
		wmTaskbarCreated = uint32(msgID)
	}
	if hdc, _, _ := procGetDC.Call(0); hdc != 0 {
		if dpi, _, _ := procGetDeviceCaps.Call(hdc, logPixelsY); dpi >= 96 {
			globalDPI = int(dpi)
		}
		procReleaseDC.Call(0, hdc)
	}
	globalFont = createUIFont(10, 400)
	globalFontBold = createUIFont(9, 600)
	// Soft Win11 neutral surface background (#F6F7F9)
	globalBgBrush, _, _ = procCreateSolidBrush.Call(0x00F9F7F6)
	dotSize := scaleDPI(12)
	if dotSize < 12 {
		dotSize = 12
	}
	globalDotGreen = createDotBitmap(dotSize, 0x22, 0xc5, 0x5e)  // green
	globalDotYellow = createDotBitmap(dotSize, 0xf5, 0x9e, 0x0b) // yellow/amber
	globalDotRed = createDotBitmap(dotSize, 0xef, 0x44, 0x44)    // red
	// App/window icons use the colorful Win11 icon; system tray uses exact-DPI black/white wireframe icon.
	traySize, _, _ := procGetSystemMetrics.Call(49) // SM_CXSMICON
	if traySize < 16 {
		traySize = 16
	}
	globalAppIcon = loadEmbeddedIcon("hosts-agent.ico", appIconBytes, 32)
	if isLightTaskbar() {
		globalTrayIcon = loadEmbeddedIcon("tray-dark.ico", trayDarkIconBytes, int(traySize))
	} else {
		globalTrayIcon = loadEmbeddedIcon("tray-light.ico", trayLightIconBytes, int(traySize))
	}

	globalReporter = newReporter(cfgPath, cfg, func(ok bool, status string) {
		if globalMainHwnd != 0 {
			procPostMessageW.Call(globalMainHwnd, wmStatusEvent, 0, 0)
		}
	})

	registerWindowClasses()

	className := utf16Ptr("HostsAgentTrayWnd")
	title := utf16Ptr("Hosts Configure Agent")
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExToolWin,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		wsOverlapped,
		0, 0, 0, 0,
		0, 0, globalHInst, 0,
	)
	globalMainHwnd = hwnd
	checkForUpdateAsync()

	if cfg.ServerURL == "" || cfg.Token == "" {
		// First launch: require user to configure server URL and one-time token before continuing.
		globalNeedCfg = true
		showConfigDialog()
	} else {
		addTrayIcon(hwnd)
		globalReporter.Start()
	}

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		if globalCfgHwnd != 0 {
			handled, _, _ := procIsDialogMessageW.Call(globalCfgHwnd, uintptr(unsafe.Pointer(&m)))
			if handled != 0 {
				continue
			}
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	globalReporter.Stop()
	deleteTrayIcon()
}

func registerWindowClasses() {
	mainCls := wndClassExW{
		WndProc:   syscall.NewCallback(trayWndProc),
		Instance:  globalHInst,
		Icon:      globalAppIcon,
		IconSm:    globalAppIcon,
		ClassName: utf16Ptr("HostsAgentTrayWnd"),
	}
	mainCls.Size = uint32(unsafe.Sizeof(mainCls))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&mainCls)))

	cfgCls := wndClassExW{
		WndProc:    syscall.NewCallback(cfgWndProc),
		Instance:   globalHInst,
		Icon:       globalAppIcon,
		IconSm:     globalAppIcon,
		Background: globalBgBrush,
		ClassName:  utf16Ptr("HostsAgentCfgWnd"),
	}
	cfgCls.Size = uint32(unsafe.Sizeof(cfgCls))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&cfgCls)))
}

func isLightTaskbar() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetIntegerValue("SystemUsesLightTheme")
	if err != nil {
		return false
	}
	return val == 1
}

func loadEmbeddedIcon(filename string, data []byte, size int) uintptr {
	tmpDir := filepath.Join(os.TempDir(), "hosts-agent")
	_ = os.MkdirAll(tmpDir, 0o755)
	icoPath := filepath.Join(tmpDir, filename)
	if err := os.WriteFile(icoPath, data, 0o644); err != nil {
		return 0
	}
	hIcon, _, _ := procLoadImageW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(icoPath))),
		imageIcon,
		uintptr(size), uintptr(size),
		lrLoadFromFile,
	)
	return hIcon
}

func addTrayIcon(hwnd uintptr) {
	globalNID = notifyIconDataW{
		CbSize:           uint32(unsafe.Sizeof(globalNID)),
		Hwnd:             hwnd,
		UID:              1,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayIcon,
		HIcon:            globalTrayIcon,
	}
	copyUTF16(globalNID.SzTip[:], "Hosts Configure Agent")
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&globalNID)))
}

func updateTrayTip() {
	_, status, _ := globalReporter.Status()
	tip := "Hosts Agent - " + status
	if len([]rune(tip)) > 120 {
		tip = string([]rune(tip)[:120])
	}
	copyUTF16(globalNID.SzTip[:], tip)
	globalNID.UFlags = nifTip
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&globalNID)))
}

func deleteTrayIcon() {
	globalNID.UFlags = 0
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&globalNID)))
}

func trayWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	if wmTaskbarCreated != 0 && message == wmTaskbarCreated {
		if !globalNeedCfg {
			addTrayIcon(hwnd)
		}
		return 0
	}
	switch message {
	case wmTrayIcon:
		switch uint32(lParam) {
		case wmRButtonUp:
			showContextMenu(hwnd)
		case wmLButtonDbl:
			showConfigDialog()
		}
		return 0
	case wmStatusEvent:
		updateTrayTip()
		if globalCfgHwnd != 0 && globalStatHwnd != 0 {
			_, status, _ := globalReporter.Status()
			procSetWindowTextW.Call(globalStatHwnd, uintptr(unsafe.Pointer(utf16Ptr("状态: "+status))))
		}
		return 0
	case wmCommand:
		switch int(wParam & 0xffff) {
		case idStatusItem, idOpenCfg:
			showConfigDialog()
		case idReportNow:
			globalReporter.TriggerNow()
		case idAutoStart:
			enabled := isAutoStartEnabled()
			if err := setAutoStart(!enabled); err != nil {
				msgBox(hwnd, "设置开机自启失败: "+err.Error(), "Hosts Configure Agent")
			}
		case idOpenWeb:
			url := globalReporter.GetConfig().ServerURL
			_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
		case idExit:
			procDestroyWindow.Call(hwnd)
		}
		return 0
	case wmDestroy:
		if globalCfgHwnd != 0 {
			procDestroyWindow.Call(globalCfgHwnd)
			globalCfgHwnd = 0
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

func showContextMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	ok, _, at := globalReporter.Status()
	autoFlags := uintptr(mfString)
	if isAutoStartEnabled() {
		autoFlags |= mfChecked
	}

	var statusLabel string
	var dotBmp uintptr
	if at.IsZero() {
		statusLabel = "等待上报"
		dotBmp = globalDotYellow
	} else if ok {
		statusLabel = "在线  " + at.Format("15:04:05")
		dotBmp = globalDotGreen
	} else {
		statusLabel = "异常  " + at.Format("15:04:05")
		dotBmp = globalDotRed
	}

	procAppendMenuW.Call(menu, mfString, idStatusItem, uintptr(unsafe.Pointer(utf16Ptr(statusLabel))))
	if dotBmp != 0 {
		procSetMenuItemBitmaps.Call(menu, idStatusItem, mfByCommand, dotBmp, dotBmp)
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	procAppendMenuW.Call(menu, mfString, idOpenCfg, uintptr(unsafe.Pointer(utf16Ptr("配置服务端地址..."))))
	procAppendMenuW.Call(menu, mfString, idReportNow, uintptr(unsafe.Pointer(utf16Ptr("立即上报 IP"))))
	procAppendMenuW.Call(menu, autoFlags, idAutoStart, uintptr(unsafe.Pointer(utf16Ptr("开机自启（系统服务）"))))
	procAppendMenuW.Call(menu, mfString, idOpenWeb, uintptr(unsafe.Pointer(utf16Ptr("打开管理页面"))))
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	procAppendMenuW.Call(menu, mfString, idExit, uintptr(unsafe.Pointer(utf16Ptr("退出"))))

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
}

func showConfigDialog() {
	if globalCfgHwnd != 0 {
		procShowWindow.Call(globalCfgHwnd, swShow)
		procSetForegroundWindow.Call(globalCfgHwnd)
		return
	}

	s := scaleDPI
	clientW, clientH := s(368), s(196)
	style := uintptr(wsOverlapped | wsCaption | wsSysMenu | wsVisible)
	rc := winRect{Left: 0, Top: 0, Right: int32(clientW), Bottom: int32(clientH)}
	procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), style, 0, wsExDlgModal)
	winW := int(rc.Right - rc.Left)
	winH := int(rc.Bottom - rc.Top)

	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	x := (int(sw) - winW) / 2
	y := (int(sh) - winH) / 2

	hwnd, _, _ := procCreateWindowExW.Call(
		wsExDlgModal,
		uintptr(unsafe.Pointer(utf16Ptr("HostsAgentCfgWnd"))),
		uintptr(unsafe.Pointer(utf16Ptr("Hosts Configure 客户端设置"))),
		style,
		uintptr(x), uintptr(y), uintptr(winW), uintptr(winH),
		0, 0, globalHInst, 0,
	)
	globalCfgHwnd = hwnd

	makeCtrl := func(exStyle uintptr, cls, text string, ctrlStyle uintptr, cx, cy, cw, ch, id int, font uintptr) uintptr {
		h, _, _ := procCreateWindowExW.Call(
			exStyle,
			uintptr(unsafe.Pointer(utf16Ptr(cls))),
			uintptr(unsafe.Pointer(utf16Ptr(text))),
			wsChild|wsVisible|ctrlStyle,
			uintptr(cx), uintptr(cy), uintptr(cw), uintptr(ch),
			hwnd, uintptr(id), globalHInst, 0,
		)
		procSendMessageW.Call(h, wmSetFont, font, 1)
		return h
	}

	cfg := globalReporter.GetConfig()
	_, status, _ := globalReporter.Status()
	statusText := "状态：" + status
	if globalNeedCfg {
		statusText = "首次启动，请填写服务端地址与一次性 Token"
	}

	pad := s(16)
	fullW := clientW - pad*2
	editH := s(24) // Exact height so Microsoft YaHei UI 10pt sits dead-center vertically
	editPad := uintptr(s(6))

	yPos := s(14)
	makeCtrl(0, "STATIC", "服务端地址", 0, pad, yPos, fullW, s(18), 0, globalFontBold)
	yPos += s(20)
	globalEditHwnd = makeCtrl(wsExClientEdg, "EDIT", cfg.ServerURL, wsTabStop|esAutoHScroll, pad, yPos, fullW, editH, idEditServer, globalFont)
	procSendMessageW.Call(globalEditHwnd, emSetMargins, ecLeftMargin|ecRightMargin, editPad|(editPad<<16))

	yPos += editH + s(10)
	makeCtrl(0, "STATIC", "一次性授权 Token", 0, pad, yPos, fullW, s(18), 0, globalFontBold)
	yPos += s(20)
	globalTokenHwnd = makeCtrl(wsExClientEdg, "EDIT", cfg.Token, wsTabStop|esAutoHScroll, pad, yPos, fullW, editH, idEditToken, globalFont)
	procSendMessageW.Call(globalTokenHwnd, emSetMargins, ecLeftMargin|ecRightMargin, editPad|(editPad<<16))

	yPos += editH + s(10)
	globalStatHwnd = makeCtrl(0, "STATIC", statusText, ssCenterImage, pad, yPos, fullW, s(18), idLabelState, globalFont)

	btnCloseLabel := "关闭"
	if globalNeedCfg {
		btnCloseLabel = "退出"
	}
	btnY := clientH - pad - s(28)
	cancelW := s(68)
	saveW := s(108)
	gap := s(8)
	makeCtrl(0, "BUTTON", "保存并上报", wsTabStop|bsDefPushBtn, clientW-pad-cancelW-gap-saveW, btnY, saveW, s(28), idBtnSave, globalFont)
	makeCtrl(0, "BUTTON", btnCloseLabel, wsTabStop|bsPushBtn, clientW-pad-cancelW, btnY, cancelW, s(28), idBtnCancel, globalFont)

	procSetForegroundWindow.Call(hwnd)
}

func cfgWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmCtlColorSt:
		// Seamless matching background for static labels & slightly muted color for status text.
		procSetBkMode.Call(wParam, transparentBk)
		if lParam == globalStatHwnd {
			procSetTextColor.Call(wParam, 0x0064748B) // muted slate (BGR: #64748b)
		} else {
			procSetTextColor.Call(wParam, 0x002B2018) // crisp dark text
		}
		return globalBgBrush
	case wmCommand:
		switch int(wParam & 0xffff) {
		case idBtnSave:
			urlBuf := make([]uint16, 512)
			procGetWindowTextW.Call(globalEditHwnd, uintptr(unsafe.Pointer(&urlBuf[0])), uintptr(len(urlBuf)))
			urlVal := strings.TrimSpace(syscall.UTF16ToString(urlBuf))

			tokBuf := make([]uint16, 512)
			procGetWindowTextW.Call(globalTokenHwnd, uintptr(unsafe.Pointer(&tokBuf[0])), uintptr(len(tokBuf)))
			tokVal := strings.TrimSpace(syscall.UTF16ToString(tokBuf))

			if urlVal == "" || tokVal == "" {
				msgBox(hwnd, "服务端地址和授权 Token 都不能为空", "提示")
				return 0
			}
			if err := globalReporter.UpdateSettings(urlVal, tokVal); err != nil {
				msgBox(hwnd, "保存失败: "+err.Error(), "错误")
				return 0
			}
			if globalNeedCfg {
				globalNeedCfg = false
				addTrayIcon(globalMainHwnd)
				globalReporter.Start()
				procShowWindow.Call(hwnd, swHide)
				procDestroyWindow.Call(hwnd)
				globalCfgHwnd = 0
				return 0
			}
			procSetWindowTextW.Call(globalStatHwnd, uintptr(unsafe.Pointer(utf16Ptr("状态: 已保存，正在上报..."))))
			return 0
		case idBtnCancel:
			procDestroyWindow.Call(hwnd)
			globalCfgHwnd = 0
			cfg := globalReporter.GetConfig()
			if globalNeedCfg && (cfg.ServerURL == "" || cfg.Token == "") {
				procPostQuitMessage.Call(0)
			}
			return 0
		}
	case wmClose:
		procDestroyWindow.Call(hwnd)
		globalCfgHwnd = 0
		cfg := globalReporter.GetConfig()
		if globalNeedCfg && (cfg.ServerURL == "" || cfg.Token == "") {
			procPostQuitMessage.Call(0)
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

func msgBox(hwnd uintptr, text, title string) {
	procMessageBoxW.Call(
		hwnd,
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		0,
	)
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

// createDotBitmap creates a crisp anti-aliased 32-bit ARGB colored circle bitmap for menu items.
func createDotBitmap(size int, r, g, b byte) uintptr {
	bmi := bitmapInfoHeader{
		BiSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:    int32(size),
		BiHeight:   -int32(size), // top-down DIB
		BiPlanes:   1,
		BiBitCount: 32,
	}
	var bits unsafe.Pointer
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return 0
	}
	defer procReleaseDC.Call(0, hdc)

	hBmp, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hBmp == 0 || bits == nil {
		return 0
	}

	pixels := unsafe.Slice((*uint32)(bits), size*size)
	center := float64(size) / 2.0
	radius := float64(size)*0.36
	for y := 0; y < size; y++ {
		dy := float64(y) + 0.5 - center
		for x := 0; x < size; x++ {
			dx := float64(x) + 0.5 - center
			dist := dx*dx + dy*dy
			// Smooth 1px edge anti-aliasing around radius
			outer := radius + 0.6
			inner := radius - 0.6
			var alpha float64
			if dist <= inner*inner {
				alpha = 1
			} else if dist >= outer*outer {
				alpha = 0
			} else {
				alpha = (outer - sqrtApprox(dist)) / 1.2
			}
			if alpha > 0 {
				a := uint32(alpha*255 + 0.5)
				// Premultiplied BGRA
				pr := uint32(float64(r)*alpha + 0.5)
				pg := uint32(float64(g)*alpha + 0.5)
				pb := uint32(float64(b)*alpha + 0.5)
				pixels[y*size+x] = (a << 24) | (pr << 16) | (pg << 8) | pb
			}
		}
	}
	return hBmp
}

func sqrtApprox(v float64) float64 {
	if v <= 0 {
		return 0
	}
	x := v
	for i := 0; i < 6; i++ {
		x = 0.5 * (x + v/x)
	}
	return x
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func copyUTF16(dst []uint16, s string) {
	u, _ := syscall.UTF16FromString(s)
	for i := range dst {
		dst[i] = 0
	}
	copy(dst, u)
}
