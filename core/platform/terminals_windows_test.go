package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A console program gets a window of its own and starts in the folder.
func TestStartConsole(t *testing.T) {
	cmd, err := exec.LookPath("cmd.exe")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "a repo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := startConsole(cmd, dir, "/c", "cd>where.txt"); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		b, err := os.ReadFile(filepath.Join(dir, "where.txt"))
		if got := strings.TrimSpace(string(b)); err == nil && got != "" {
			if !strings.EqualFold(filepath.Base(got), "a repo") {
				t.Errorf("it started in %q", got)
			}
			time.Sleep(500 * time.Millisecond) // it's still in the folder, which can't be deleted until it leaves
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("nothing ran in the console")
}
