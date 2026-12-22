package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTrash moves a file, a folder, and a folder with a read-only file, like
// a git pack, to the real system Trash. It runs only when
// STARVAULT_TEST_TRASH=1 (CI), so a developer's Trash never fills up with
// test folders.
func TestTrash(t *testing.T) {
	if os.Getenv("STARVAULT_TEST_TRASH") != "1" {
		t.Skip("set STARVAULT_TEST_TRASH=1 to use the real Trash")
	}
	write := func(t *testing.T, path string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("pack"), mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		file string // inside the trashed path; "" when that is the file
		mode os.FileMode
	}{
		{"file", "", 0o644},
		{"folder", "objects/pack.pack", 0o644},
		{"folder with a read-only file", "objects/pack.pack", 0o444},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "starvault-trash-test")
			write(t, filepath.Join(path, filepath.FromSlash(c.file)), c.mode)
			if err := Trash(path); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("it's still there: %v", err)
			}
		})
	}
}
