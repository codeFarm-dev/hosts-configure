//go:build linux

package main

import (
	"syscall"
)

const (
	rtmgrpIPv4IfAddr = 0x10
	rtmgrpIPv6IfAddr = 0x100
)

// startIPChangeWatcher listens on a Linux NETLINK_ROUTE socket subscribed to
// RTMGRP_IPV4_IFADDR | RTMGRP_IPV6_IFADDR. It blocks in the kernel until an IP
// address is added, removed, or modified — zero polling, zero idle CPU.
func startIPChangeWatcher(onChange func()) func() {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_DGRAM, syscall.NETLINK_ROUTE)
	if err != nil {
		return func() {}
	}

	sa := &syscall.SockaddrNetlink{
		Family: syscall.AF_NETLINK,
		Groups: rtmgrpIPv4IfAddr | rtmgrpIPv6IfAddr,
	}
	if err := syscall.Bind(fd, sa); err != nil {
		_ = syscall.Close(fd)
		return func() {}
	}

	stopCh := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			select {
			case <-stopCh:
				return
			default:
			}
			n, _, err := syscall.Recvfrom(fd, buf, 0)
			if err != nil {
				select {
				case <-stopCh:
					return
				default:
					continue
				}
			}
			if n > 0 && onChange != nil {
				onChange()
			}
		}
	}()

	return func() {
		close(stopCh)
		_ = syscall.Close(fd)
	}
}
