//go:build windows

package main

// Windows auto-start is now implemented via native Windows Service in windows_service.go
// so the client starts at boot even before any user logs in.
