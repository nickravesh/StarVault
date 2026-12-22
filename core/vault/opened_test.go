//go:build !production

package vault

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/testsupport"
)

// preservedOne waits until owner0/repo0 has a preserved version, from
// before its history was rewritten.
func preservedOne(t *testing.T, w *world, s *Service) RepoView {
	t.Helper()
	if _, err := w.fx.Rewrite("owner0/repo0", "main", 0); err != nil {
		t.Fatal(err)
	}
	w.gh.Touch(100, time.Now())
	waitFor(t, "a preserved version", 20*time.Second, func() bool { return repoNamed(t, s, "owner0/repo0").PreservedCount == 1 })
	return repoNamed(t, s, "owner0/repo0")
}

// openOne opens a repo's only preserved version and returns its folder.
func openOne(t *testing.T, w *world, s *Service, id int64) string {
	t.Helper()
	rv, prob := s.Repo(ctx, id)
	if prob != nil {
		t.Fatal(prob)
	}
	// Right after an update the reconciler may still hold the repo.
	waitFor(t, "opened", 10*time.Second, func() bool {
		prob = s.OpenPreserved(ctx, id, rv.Preserved[0].ID, "system")
		return prob == nil
	})
	rv, _ = s.Repo(ctx, id)
	at := filepath.Join(w.vaultDir, filepath.FromSlash(rv.Preserved[0].OpenedPath))
	w.opener.mu.Lock()
	defer w.opener.mu.Unlock()
	if last := w.opener.opened[len(w.opener.opened)-1]; last != "system:"+at {
		t.Errorf("opened %s, want %s", last, at)
	}
	return at
}

// headOf is the commit a folder shows, or "" if git can't tell.
func headOf(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestOpenPreserved(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 2)
	rv := preservedOne(t, w, s)
	before, _ := s.VaultInfo(ctx)

	// Not without room for it, and then nothing is left behind.
	free := w.free.Swap(1)
	waitFor(t, "no room", 10*time.Second, func() bool {
		prob := s.OpenPreserved(ctx, rv.ID, rv.Preserved[0].ID, "system")
		return prob != nil && prob.Code == domain.CodeDiskMargin
	})
	w.free.Store(free)
	if entries, _ := os.ReadDir(filepath.Join(w.vaultDir, ".starvault", "opened")); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}

	at := openOne(t, w, s, rv.ID)
	if filepath.Dir(at) != filepath.Join(w.vaultDir, ".starvault", "opened") || !strings.HasPrefix(filepath.Base(at), "repo0@20") {
		t.Errorf("opened at %s", at)
	}
	if got := gitAt(t, at, "rev-parse", "HEAD"); got != rv.Preserved[0].Commit {
		t.Errorf("shows %s, want %s", got, rv.Preserved[0].Commit)
	}
	now, _ := s.Repo(ctx, rv.ID)
	if info, _ := s.VaultInfo(ctx); now.Preserved[0].OpenedBytes <= 0 || info.UsedBytes != before.UsedBytes+now.Preserved[0].OpenedBytes {
		t.Errorf("its space counts: %d, vault %d then %d", now.Preserved[0].OpenedBytes, before.UsedBytes, info.UsedBytes)
	}
	if again := openOne(t, w, s, rv.ID); again != at {
		t.Errorf("opening it again made %s", again)
	}

	// The user's changes aren't deleted without asking, whichever way.
	write(t, filepath.Join(at, "mine.txt"), "mine")
	edited := func(prob *domain.Problem) bool { return prob != nil && prob.Code == domain.CodeVersionEdited }
	waitFor(t, "the question", 10*time.Second, func() bool { return edited(s.ClosePreserved(ctx, rv.ID, rv.Preserved[0].ID, false)) })
	if _, prob := s.Remove(ctx, []int64{rv.ID}, true); !edited(prob) {
		t.Errorf("removing its repo: %v", prob)
	}
	if !exists(filepath.Join(at, "mine.txt")) || !exists(rv.Path) {
		t.Fatal("the user's file or the repo is gone")
	}
	if prob := s.ClosePreserved(ctx, rv.ID, rv.Preserved[0].ID, true); prob != nil {
		t.Fatal(prob)
	}
	if exists(at) || strings.Contains(gitAt(t, rv.Path, "worktree", "list"), "opened") {
		t.Error("closing removes the folder, and git forgets it")
	}
	if now, _ := s.Repo(ctx, rv.ID); now.PreservedCount != 1 || now.Preserved[0].OpenedPath != "" || now.Preserved[0].OpenedBytes != 0 {
		t.Errorf("the version stays preserved and isn't open: %+v", now.Preserved)
	}

	// Deleted by hand: it's closed at the next look.
	at = openOne(t, w, s, rv.ID)
	if err := os.RemoveAll(at); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "closed", 10*time.Second, func() bool { rv, _ := s.Repo(ctx, rv.ID); return rv.Preserved[0].OpenedPath == "" })

	// Untouched, it goes with its repo.
	at = openOne(t, w, s, rv.ID)
	if _, prob := s.Remove(ctx, []int64{rv.ID}, true); prob != nil {
		t.Fatal(prob)
	}
	if exists(at) || exists(rv.Path) {
		t.Error("removing a repo closes its versions")
	}
	if entries, _ := os.ReadDir(filepath.Join(w.vaultDir, ".starvault", "staging")); len(entries) != 0 {
		t.Errorf("left in staging: %v", entries)
	}
}

// An opened version works on after its repo's folder or the whole vault
// moves, and a rebuilt index knows it.
func TestOpenedFollowsMoves(t *testing.T) {
	for _, c := range []struct {
		name  string
		tweak func(*Config)
	}{{"renamed", nil}, {"copied", func(c *Config) { c.MoveCopy = true }}} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, 2, nil)
			s, _ := w.living(t, func(cfg *Config) {
				quickModes(cfg)
				if c.tweak != nil {
					c.tweak(cfg)
				}
			})
			w.keepAll(t, s, 2)
			rv := preservedOne(t, w, s)
			at := openOne(t, w, s, rv.ID)
			commit := rv.Preserved[0].Commit
			works := func(what, at string) {
				t.Helper()
				waitFor(t, what, 20*time.Second, func() bool { return headOf(at) == commit })
			}

			w.fx.Rename("owner0/repo0", "neworg/engine")
			w.gh.Rename(100, "neworg/engine")
			waitFor(t, "renamed", 20*time.Second, func() bool { rv, _ := s.Repo(ctx, rv.ID); return rv.PreviousName != "" })
			waitFor(t, "the folder moved", 10*time.Second, func() bool { return s.MoveFolder(ctx, rv.ID) == nil })
			if got := headOf(at); got != commit {
				t.Errorf("right after Move folder it shows %q", got)
			}

			from, dest := w.vaultDir, filepath.Join(t.TempDir(), "Moved Vault")
			if prob := s.MoveVault(ctx, dest); prob != nil {
				t.Fatal(prob)
			}
			waitFor(t, "moved", 20*time.Second, func() bool {
				info, prob := s.VaultInfo(ctx)
				return prob == nil && info.Path == dest && summaryOf(t, s).Mode == "" && !exists(from)
			})
			at = filepath.Join(dest, ".starvault", "opened", filepath.Base(at))
			works("the version at the new place", at)

			// Another computer, with nothing but the folders.
			s.Close()
			if err := os.Remove(filepath.Join(dest, ".starvault", snapshotName)); err != nil {
				t.Fatal(err)
			}
			w.vaultDir = dest
			s2 := openElsewhere(t, w)
			waitFor(t, "found again", 20*time.Second, func() bool {
				rv := repoNamed(t, s2, "neworg/engine")
				return len(rv.Preserved) == 1 && rv.Preserved[0].OpenedPath == ".starvault/opened/"+filepath.Base(at) && rv.Preserved[0].OpenedBytes > 0
			})
		})
	}
}

// The index may come from somebody else's vault: closing a version must
// never delete anything outside .starvault/opened.
func TestOpenedPathStaysInside(t *testing.T) {
	v := &openVault{path: t.TempDir()}
	for _, bad := range []string{"", ".", "..", "owner0/repo0", ".starvault/opened", ".starvault/opened/", ".starvault/opened/..", ".starvault/opened/.",
		".starvault/opened/../../owner0", ".starvault/opened/a/b", ".starvault/removed/1", "../x", "/etc", `.starvault/opened/..\..\x`, `C:\x`, ".starvault/opened/c:x"} {
		if at, err := v.openedPath(bad); err == nil {
			t.Errorf("%q became %s", bad, at)
		}
	}
	if at, err := v.openedPath(".starvault/opened/engine@2026-03-02 (2)"); err != nil || at != filepath.Join(v.path, ".starvault", "opened", "engine@2026-03-02 (2)") {
		t.Errorf("a good one: %s %v", at, err)
	}
	elsewhere := t.TempDir()
	if err := os.MkdirAll(filepath.Join(v.path, ".starvault"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(v.path, ".starvault", "opened")); err != nil {
		t.Skip("no symlinks here")
	}
	if at, err := v.openedPath(".starvault/opened/x"); err == nil {
		t.Errorf("a link out of the vault became %s", at)
	}
}

func TestChangesAndSubmodules(t *testing.T) {
	w := newWorld(t, 1, nil)
	if err := w.fx.Add(testsupport.FixtureSpec{FullName: "owner1/uses", Commits: 1, Files: map[string]string{".gitmodules": `
[submodule "a"]
	path = a
	url = https://github.com/x/a.git
[submodule "b"]
	path = b
	url = ../b
[submodule "again"]
	path = again
	url = git@github.com:X/A.git
[submodule "far"]
	path = far
	url = https://gitlab.com/y/z.git
[submodule "up"]
	path = up
	url = ../../other/up.git
`}}); err != nil {
		t.Fatal(err)
	}
	w.gh.Star("maya-dev", &testsupport.FakeRepo{ID: 900, FullName: "owner1/uses", SizeKB: 10, DefaultBranch: "main", PushedAt: time.Now()}, time.Now())
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 2)
	rv := repoNamed(t, s, "owner1/uses")
	subs, prob := s.Submodules(ctx, rv.ID)
	if prob != nil || strings.Join(subs.Repos, " ") != "x/a owner1/b other/up" || subs.Elsewhere != 1 || rv.Submodules != 5 {
		t.Errorf("submodules %+v of %d, %v", subs, rv.Submodules, prob)
	}
	write(t, filepath.Join(rv.Path, "mine.txt"), "mine")
	c, prob := s.Changes(ctx, rv.ID)
	if prob != nil || len(c.Files) != 1 || c.Files[0].Path != "mine.txt" || c.Files[0].Kind != "new" || c.Branch != "main" {
		t.Errorf("changes %+v %v", c, prob)
	}
}
