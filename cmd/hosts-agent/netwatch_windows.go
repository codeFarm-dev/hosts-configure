//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	iphlpapi                        = syscall.NewLazyDLL("iphlpapi.dll")
	procNotifyUnicastIpAddressChg   = iphlpapi.NewProc("NotifyUnicastIpAddressChange")
	procCancelMibChangeNotify2      = iphlpapi.NewProc("CancelMibChangeNotify2")
)

const (
	afUnspec = 0
)

// startIPChangeWatcher registers a native Windows kernel notification via
// NotifyUnicastIpAddressChange (iphlpapi.dll). Zero polling, zero idle CPU.
// Returns a cleanup function to unregister the callback.
func startIPChangeWatcher(onChange func()) func() {
	cb := syscall.NewCallback(func(callerContext, row uintptr, notificationType uint32) uintptr {
		if onChange != nil {
			go onChange()
		}
		return 0
	})

	var handle uintptr
	ret, _, _ := procNotifyUnicastIpAddressChg.Call(
		afUnspec,
		cb,
		0,
		0, // initialNotification = FALSE (we already report once on startup)
		uintptr(unsafe.Pointer(&handle)),
	)
	if ret != 0 || handle == 0 {
		return func() {}
	}
	return func() {
		procCancelMibChangeNotify2.Call(handle)
	}
}
