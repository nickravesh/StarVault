//go:build !windows

package platform

import "os"

// Rename moves a file or folder on its volume.
func Rename(from, to string) error { return os.Rename(from, to) }
