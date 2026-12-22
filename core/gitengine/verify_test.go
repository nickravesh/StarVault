//go:build !production

package gitengine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// unpack turns a copy's packs into loose objects, so one object can be
// damaged on its own.
func unpack(t *testing.T, dir string) {
	t.Helper()
	packs, _ := filepath.Glob(filepath.Join(dir, ".git", "objects", "pack", "*.pack"))
	out := t.TempDir()
	for _, p := range packs {
		moved := filepath.Join(out, filepath.Base(p))
		os.Chmod(p, 0o644)
		if err := os.Rename(p, moved); err != nil {
			t.Fatal(err)
		}
		idx := strings.TrimSuffix(p, ".pack") + ".idx"
		os.Chmod(idx, 0o644)
		os.Remove(idx)
		f, err := os.Open(moved)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", "-C", dir, "unpack-objects", "-q")
		cmd.Stdin = f
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("unpack: %v %s", err, out)
		}
		f.Close()
	}
}

func corruptLoose(t *testing.T, dir, sha string) {
	t.Helper()
	p := filepath.Join(dir, ".git", "objects", sha[:2], sha[2:])
	os.Chmod(p, 0o644)
	if err := os.WriteFile(p, []byte("not an object any more"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (k *kept) repair() error {
	k.t.Helper()
	k.clock = k.clock.Add(time.Minute)
	_, err := k.e.Repair(bg, UpdateRequest{Dir: k.dir, FullName: k.name, History: k.history, DefaultBranch: k.def,
		FolderHead: k.head, FolderBranch: k.branch, Now: k.clock}, filepath.Join(k.t.TempDir(), "scratch"))
	return err
}

func (k *kept) damaged(full bool) int {
	k.t.Helper()
	res, err := k.e.Verify(bg, k.dir, full)
	if err != nil {
		k.t.Fatal(err)
	}
	return res.Damaged
}

// A damaged loose object is replaced from GitHub.
func TestRepairLooseObject(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/loose", Commits: 3}, domain.HistoryFull)
	unpack(t, k.dir)
	corruptLoose(t, k.dir, k.head)
	if k.damaged(false) == 0 {
		t.Fatal("the damage isn't seen")
	}
	if err := k.repair(); err != nil {
		t.Fatal(err)
	}
	if n := k.damaged(true); n != 0 {
		t.Errorf("still damaged after repair: %d", n)
	}
	if userGit(t, k.dir, "rev-parse", "HEAD") != k.head {
		t.Error("the folder moved")
	}
}

// A damaged pack is replaced from GitHub.
func TestRepairPack(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/pack", Commits: 4, Files: map[string]string{"big.txt": strings.Repeat("all work and no play ", 400)}}, domain.HistoryFull)
	packs, _ := filepath.Glob(filepath.Join(k.dir, ".git", "objects", "pack", "*.pack"))
	if len(packs) != 1 {
		t.Fatalf("packs: %v", packs)
	}
	b, _ := os.ReadFile(packs[0])
	for i := len(b) / 2; i < len(b)/2+64 && i < len(b)-20; i++ {
		b[i] ^= 0xff
	}
	os.Chmod(packs[0], 0o644)
	if err := os.WriteFile(packs[0], b, 0o444); err != nil {
		t.Fatal(err)
	}
	if k.damaged(true) == 0 {
		t.Fatal("the damage isn't seen")
	}
	if err := k.repair(); err != nil {
		t.Fatal(err)
	}
	if n := k.damaged(true); n != 0 {
		t.Errorf("still damaged after repair: %d", n)
	}
}

// Damage to history only a preserved version holds can't come back from
// GitHub: it's reported, and nothing else is lost.
func TestRepairCantFixPreservedOnly(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/pres", Commits: 3}, domain.HistoryFull)
	old := k.head
	if _, err := k.fx.Rewrite("o/pres", "main", 0); err != nil {
		t.Fatal(err)
	}
	k.mustUpdate()
	unpack(t, k.dir)
	corruptLoose(t, k.dir, old)
	_ = k.repair() // may fail: the old commit has no good copy anywhere
	if k.damaged(false) == 0 {
		t.Error("damage only a preserved version had is reported")
	}
	if len(k.refs("refs/starvault/preserved/")) != 1 {
		t.Error("the preserved version's ref is kept")
	}
	k.authoritativeMatchesUpstream()
}

// The weekly repack keeps every object.
func TestMaintainKeepsEverything(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/m", Commits: 3}, domain.HistoryFull)
	old := k.head
	k.fx.Rewrite("o/m", "main", 0)
	k.mustUpdate()
	for i := 0; i < 3; i++ {
		k.fx.Push("o/m", "main")
		k.mustUpdate()
	}
	if err := k.e.Maintain(bg, k.dir); err != nil {
		t.Fatal(err)
	}
	if !k.reachable(old) || k.damaged(true) != 0 {
		t.Error("the repack lost something")
	}
}
