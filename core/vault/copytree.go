package vault

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// treeCount is what a copy is verified by: how many entries a tree has and
// how many bytes its regular files hold.
type treeCount struct {
	Entries int
	Bytes   int64
}

// copyTree copies src into dst, which mustn't exist yet: folders, regular
// files with their permissions and modification times, and symlinks as
// links, never followed. skip, if set, leaves out a path (relative, with
// forward slashes) and everything under it. It returns what it copied.
func copyTree(ctx context.Context, src, dst string, skip func(rel string) bool) (treeCount, error) {
	var n treeCount
	type dirTime struct {
		path string
		mod  time.Time
	}
	var dirs []dirTime
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel != "." && skip != nil && skip(filepath.ToSlash(rel)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if err := removeFile(target); err != nil {
				return err
			}
			if err := os.Symlink(link, target); err != nil {
				return err
			}
		case d.IsDir():
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			dirs = append(dirs, dirTime{target, info.ModTime()})
			if rel != "." {
				n.Entries++
			}
			return os.Chmod(target, info.Mode().Perm()|0o700)
		case info.Mode().IsRegular():
			if err := copyFileTo(p, target, info); err != nil {
				return err
			}
			n.Bytes += info.Size()
		default:
			return nil // sockets, devices: nothing a repo needs
		}
		n.Entries++
		return nil
	})
	if err != nil {
		return n, err
	}
	// Folders' times last: adding their contents changed them.
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Chtimes(dirs[i].path, dirs[i].mod, dirs[i].mod)
	}
	return n, nil
}

// copyFileTo copies one regular file, then gives it the original's
// permissions and modification time. The copy is written writable first:
// git's objects are read-only.
func copyFileTo(src, dst string, info fs.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// A copy an interrupted move left behind is replaced.
	if err := removeFile(dst); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chtimes(dst, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	return os.Chmod(dst, info.Mode().Perm())
}

// countTree counts a tree the way copyTree copies it.
func countTree(root string, skip func(rel string) bool) (treeCount, error) {
	var n treeCount
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return err
		}
		if skip != nil && skip(filepath.ToSlash(rel)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0, d.IsDir():
			n.Entries++
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			n.Entries++
			n.Bytes += info.Size()
		}
		return nil
	})
	return n, err
}

// treeSignature sums up what a tree looks like without reading its files:
// every file and link, with its permissions, size and modification time. If
// it differs from an earlier one, something in the tree changed. Folders
// aren't in it (an empty one holds nothing to lose), nor the files Finder
// and Explorer leave behind when a folder is only looked at. A tree that
// doesn't exist has the signature "", and one with no files noFiles.
func treeSignature(ctx context.Context, root string, skip func(rel string) bool) (string, error) {
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return err
		}
		if skip != nil && skip(filepath.ToSlash(rel)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		switch d.Name() {
		case ".DS_Store", "Thumbs.db", "desktop.ini":
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "%q %v %q\n", rel, info.Mode(), link)
		case info.IsDir():
		default:
			fmt.Fprintf(h, "%q %v %d %d\n", rel, info.Mode(), info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// noFiles is treeSignature of a tree with no files in it.
var noFiles = hex.EncodeToString(sha256.New().Sum(nil))

// removeFile removes a file or link if there is one.
func removeFile(p string) error {
	if _, err := os.Lstat(p); err != nil {
		return nil
	}
	return os.Remove(p)
}
