//go:build !windows

package diskguard

import "golang.org/x/sys/unix"

// Stat reads the space of the volume holding path.
func Stat(path string) (Space, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return Space{}, err
	}
	return Space{Free: int64(s.Bavail) * int64(s.Bsize), Total: int64(s.Blocks) * int64(s.Bsize)}, nil
}
