//go:build !darwin && !windows

package platform

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Trash moves a file or folder to the Trash as the freedesktop.org Trash
// specification describes (system design §3.10): the home Trash for files
// on the home volume, otherwise the volume's own .Trash/$uid or
// .Trash-$uid. It never copies across volumes and never deletes.
func Trash(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	dev, err := deviceOf(abs)
	if err != nil {
		return err
	}
	trash, top, err := trashFor(abs, dev)
	if err != nil {
		return err
	}
	for _, d := range []string{filepath.Join(trash, "files"), filepath.Join(trash, "info")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	// The path recorded is absolute in the home Trash, and relative to the
	// volume's top in a volume's Trash.
	recorded := abs
	if top != "" {
		if rel, err := filepath.Rel(top, abs); err == nil {
			recorded = rel
		}
	}
	info := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n", escapePath(recorded), time.Now().Format("2006-01-02T15:04:05"))
	base := filepath.Base(abs)
	for i := 1; i < 10000; i++ {
		name := base
		if i > 1 {
			name = base + "." + strconv.Itoa(i)
		}
		infoPath := filepath.Join(trash, "info", name+".trashinfo")
		f, err := os.OpenFile(infoPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, werr := f.WriteString(info)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		dest := filepath.Join(trash, "files", name)
		if _, err := os.Lstat(dest); werr == nil && err == nil {
			_ = os.Remove(infoPath)
			continue
		}
		if werr == nil {
			werr = os.Rename(abs, dest)
		}
		if werr != nil {
			_ = os.Remove(infoPath)
			return werr
		}
		return nil
	}
	return errors.New("the Trash has no free name")
}

// trashFor picks the Trash directory for a path on device dev, and the top
// of its volume when it's not the home Trash.
func trashFor(abs string, dev uint64) (trash, top string, err error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	if err := os.MkdirAll(data, 0o700); err == nil {
		if d, err := deviceOf(data); err == nil && d == dev {
			return filepath.Join(data, "Trash"), "", nil
		}
	}
	top = abs
	for {
		parent := filepath.Dir(top)
		if parent == top {
			break
		}
		if d, err := deviceOf(parent); err != nil || d != dev {
			break
		}
		top = parent
	}
	uid := strconv.Itoa(os.Getuid())
	// $topdir/.Trash, if the administrator made one: a real directory with
	// the sticky bit, never a link.
	if st, err := os.Lstat(filepath.Join(top, ".Trash")); err == nil && st.IsDir() && st.Mode()&os.ModeSticky != 0 && st.Mode()&os.ModeSymlink == 0 {
		dir := filepath.Join(top, ".Trash", uid)
		if err := os.MkdirAll(dir, 0o700); err == nil {
			return dir, top, nil
		}
	}
	dir := filepath.Join(top, ".Trash-"+uid)
	if st, err := os.Lstat(dir); err == nil && (!st.IsDir() || st.Mode()&os.ModeSymlink != 0) {
		return "", "", fmt.Errorf("%s isn't a usable Trash", dir)
	}
	return dir, top, nil
}

func deviceOf(path string) (uint64, error) {
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Dev), nil
}

// escapePath percent-encodes a path for a .trashinfo file, keeping slashes.
func escapePath(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}
