package platform

import (
	"errors"
	"os"
)

// ErrLocked means another process holds the lock.
var ErrLocked = errors.New("locked by another process")

// ErrNoLocks means the filesystem doesn't support locks (some network
// filesystems); the caller falls back on a heartbeat in the file.
var ErrNoLocks = errors.New("this filesystem doesn't support locks")

// FileLock is an exclusive advisory lock on an open file. The lock covers
// a byte far past the file's contents, so other processes can still read
// what the holder writes there (Windows locks block reads of the range).
type FileLock struct {
	f      *os.File
	locked bool
}

// File is the locked file, for writing the holder's details.
func (l *FileLock) File() *os.File { return l.f }

// Locked reports whether the OS lock is held; false after ErrNoLocks.
func (l *FileLock) Locked() bool { return l.locked }

// LockFile opens (creating) path and takes an exclusive lock on it without
// waiting. On ErrNoLocks the file is still returned open, unlocked.
func LockFile(path string) (*FileLock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	switch err := lockFile(f); {
	case err == nil:
		return &FileLock{f: f, locked: true}, nil
	case errors.Is(err, ErrNoLocks):
		return &FileLock{f: f}, ErrNoLocks
	default:
		f.Close()
		return nil, err
	}
}

// Close releases the lock and closes the file.
func (l *FileLock) Close() error {
	if l.locked {
		_ = unlockFile(l.f)
		l.locked = false
	}
	return l.f.Close()
}
