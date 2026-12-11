// Package platform holds the OS-specific services the core needs: where
// StarVault keeps its own data, and opening folders in editors, the file
// manager and a terminal (system design §3.10).
package platform

import (
	"os"
	"path/filepath"
	"runtime"
)

// DataDir is where StarVault keeps its own data (indexes, git config):
//   - macOS: ~/Library/Application Support/StarVault
//   - Windows: %AppData%\StarVault
//   - Linux: $XDG_DATA_HOME/StarVault, or ~/.local/share/StarVault
//
// STARVAULT_DATA_DIR overrides it (used for sandboxed test runs).
func DataDir() (string, error) {
	if d := os.Getenv("STARVAULT_DATA_DIR"); d != "" {
		return d, nil
	}
	if runtime.GOOS == "linux" {
		if x := os.Getenv("XDG_DATA_HOME"); x != "" {
			return filepath.Join(x, "StarVault"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "share", "StarVault"), nil
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "StarVault"), nil
}

// DefaultVaultDir is the suggested vault folder: ~/StarVault.
func DefaultVaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "StarVault"), nil
}
