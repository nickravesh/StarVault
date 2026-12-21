package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTrash moves a folder with a read-only file, like a git pack, to the
// real system Trash. It runs only when STARVAULT_TEST_TRASH=1 (CI), so a
// developer's Trash never fills up with test folders.
func TestTrash(t *testing.T) {
	if os.Getenv("STARVAULT_TEST_TRASH") != "1" {
		t.Skip("set STARVAULT_TEST_TRASH=1 to use the real Trash")
	}
	dir := filepath.Join(t.TempDir(), "starvault-trash-test")
	if err := os.MkdirAll(filepath.Join(dir, "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "objects", "pack.pack"), []byte("pack"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := Trash(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}
