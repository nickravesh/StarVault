package platform

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// isNetwork reports whether path is on a mapped network drive or a share.
func isNetwork(path string) bool {
	vol := filepath.VolumeName(path)
	if strings.HasPrefix(vol, `\\`) && !strings.HasPrefix(vol, `\\?\`) && !strings.HasPrefix(vol, `\\.\`) {
		return true
	}
	root, err := windows.UTF16PtrFromString(vol + `\`)
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_REMOTE
}
