package platform

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Rename moves a file or folder on its volume. Windows refuses while anything
// has the folder or a file in it open, and something often does for a moment:
// an antivirus, a search indexer, or StarVault itself reading a README. So a
// refusal is tried again for about two and a half seconds.
func Rename(from, to string) error {
	for wait := 10 * time.Millisecond; ; wait *= 2 {
		err := os.Rename(from, to)
		busy := errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
		if !busy || wait > 1280*time.Millisecond {
			return err
		}
		// Access is denied too when something is in the way, which waiting
		// doesn't change.
		if _, there := os.Lstat(to); there == nil {
			return err
		}
		time.Sleep(wait)
	}
}
