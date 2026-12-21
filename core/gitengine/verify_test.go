package gitengine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"starvault/core/domain"
	"starvault/core/testsupport"
)

// A clone verifies intact; one with a damaged object doesn't.
func TestVerify(t *testing.T) {
	e, fx := setup(t)
	if err := fx.Add(testsupport.FixtureSpec{FullName: "o/v", Commits: 3, Files: map[string]string{"a.txt": "hello"}}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "v")
	if _, err := e.Clone(context.Background(), CloneRequest{FullName: "o/v", History: domain.HistoryFull, Dir: dir, Room: func(int64) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	for _, full := range []bool{false, true} {
		res, err := e.Verify(context.Background(), dir, full)
		if err != nil || res.Damaged != 0 {
			t.Fatalf("intact (full %v): %+v %v", full, res, err)
		}
	}
	// Lose the pack: every object is missing.
	packs, _ := filepath.Glob(filepath.Join(dir, ".git", "objects", "pack", "*.pack"))
	if len(packs) == 0 {
		t.Fatal("no pack")
	}
	for _, p := range packs {
		os.Chmod(p, 0o644)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	res, err := e.Verify(context.Background(), dir, false)
	if err != nil || res.Damaged == 0 || res.Detail == "" {
		t.Errorf("damaged: %+v %v", res, err)
	}
}
