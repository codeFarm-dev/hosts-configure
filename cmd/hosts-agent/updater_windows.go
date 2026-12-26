//go:build windows

package main

import (
	"fmt"
	"os/exec"
	"unsafe"
)

const (
	mbYesNo           = 0x00000004
	mbIconInformation = 0x00000040
	mbTopMost         = 0x00040000
	idYes             = 6
)

func notifyUpdateAvailable(latest, downloadURL, notes string) {
	msg := fmt.Sprintf("检测到新版本：v%s（当前版本：v%s）\n", latest, agentVersion)
	if notes != "" {
		msg += "\n更新说明：\n" + notes + "\n"
	}
	msg += "\n是否立即通过浏览器直接下载最新版本？"

	ret, _, _ := procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(msg))),
		uintptr(unsafe.Pointer(utf16Ptr("Hosts Configure Agent 发现新版本"))),
		mbYesNo|mbIconInformation|mbTopMost,
	)
	if ret == idYes {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", downloadURL).Start()
	}
}
