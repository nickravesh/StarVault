package platform

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A folder something reads for a moment can still be moved; one that stays
// open is reported.
func TestRenameWaits(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "repo"), filepath.Join(dir, "removed")
	if err := os.Mkdir(from, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "README.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	hold := func() *os.Root {
		root, err := os.OpenRoot(from)
		if err != nil {
			t.Fatal(err)
		}
		return root
	}

	root := hold()
	if err := os.Rename(from, to); err == nil {
		t.Fatal("Windows moved an open folder: Rename isn't needed any more")
	}
	time.AfterFunc(300*time.Millisecond, func() { root.Close() })
	if err := Rename(from, to); err != nil {
		t.Fatalf("a folder that was open for a moment: %v", err)
	}
	if err := Rename(to, from); err != nil {
		t.Fatal(err)
	}

	root = hold()
	defer root.Close()
	if err := Rename(from, to); err == nil {
		t.Error("a folder that stays open was moved")
	}

	// Something in the way is reported at once.
	if err := os.Mkdir(to, 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := Rename(from, to); err == nil || time.Since(start) > time.Second {
		t.Errorf("a folder in the way: %v after %s", err, time.Since(start))
	}
}
