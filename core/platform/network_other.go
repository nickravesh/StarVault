//go:build !darwin && !linux && !windows

package platform

func isNetwork(string) bool { return false }
