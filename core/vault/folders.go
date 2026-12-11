package vault

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// windowsReserved are names Windows can't use for files or folders.
var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// safeComponent makes one path component usable on every OS StarVault
// supports. Names were already checked against GitHub's rules.
func safeComponent(s string) string {
	base := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
	if windowsReserved[base] {
		s += "_"
	}
	if strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") {
		s = strings.TrimRight(s, ". ") + "_"
	}
	return s
}

// chooseFolder picks a repo's folder, relative to the vault: owner/repo,
// or "owner/repo (2)" when that's taken, ignoring case, because folders
// must not collide on case-insensitive disks.
func (v *openVault) chooseFolder(ctx context.Context, fullName string) (string, error) {
	owner, name, ok := strings.Cut(fullName, "/")
	if !ok || owner == "" || name == "" || strings.ContainsAny(fullName, `\:`) || strings.Contains(name, "/") {
		return "", fmt.Errorf("unexpected repo name %q", fullName)
	}
	owner, name = safeComponent(owner), safeComponent(name)
	ownerDir := filepath.Join(v.path, owner)
	if st, err := os.Lstat(ownerDir); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s is a link; StarVault won't write through it", ownerDir)
	}
	for i := 1; i < 1000; i++ {
		cand := owner + "/" + name
		if i > 1 {
			cand = fmt.Sprintf("%s/%s (%d)", owner, name, i)
		}
		taken, err := v.db.FolderTaken(ctx, cand)
		if err != nil {
			return "", err
		}
		if taken {
			continue
		}
		if _, err := os.Lstat(filepath.Join(v.path, filepath.FromSlash(cand))); err == nil {
			continue
		}
		return cand, nil
	}
	return "", fmt.Errorf("no free folder name for %s", fullName)
}
