//go:build !linux

package main

// trayHostAvailable is always true on macOS (the menu bar) and Windows
// (the notification area).
func trayHostAvailable() bool { return true }
