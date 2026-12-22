package platform

import "golang.org/x/sys/unix"

// isNetwork reports whether path is on a network drive: macOS marks every
// disk of this computer as local.
func isNetwork(path string) bool {
	var st unix.Statfs_t
	return unix.Statfs(path, &st) == nil && st.Flags&unix.MNT_LOCAL == 0
}
