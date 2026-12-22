package platform

import (
	"os"
	"path/filepath"
)

// isNetwork reports whether path is on a network drive.
func isNetwork(path string) bool {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return networkMount(string(b), path)
}
