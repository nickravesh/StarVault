package platform

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The lock is exclusive between two opens, even in one process, and the
// holder's details stay readable.
func TestLockFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lock")
	a, err := LockFile(p)
	if errors.Is(err, ErrNoLocks) {
		t.Skip("no locks on this filesystem")
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.File().WriteAt([]byte(`{"machine":"a"}`), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := LockFile(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("a second lock: %v", err)
	}
	b, err := readAll(p)
	if err != nil || string(b) != `{"machine":"a"}` {
		t.Errorf("the holder's details: %q %v", b, err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := LockFile(p)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	c.Close()
}

func readAll(p string) ([]byte, error) { return os.ReadFile(p) }
