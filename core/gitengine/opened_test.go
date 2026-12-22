//go:build !production

package gitengine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"starvault/core/domain"
	"starvault/core/testsupport"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// withPreserved keeps a repo that has a preserved version: from before its
// history was rewritten or, with the current version only, from when it went
// from GitHub.
func withPreserved(t *testing.T, history domain.History) (*kept, PreservedRef) {
	t.Helper()
	k := keep(t, testsupport.FixtureSpec{FullName: "o/engine", Commits: 3, Files: map[string]string{"main.go": "the old one\n"}}, history)
	if history == domain.HistoryCurrent {
		pv, err := k.e.PreserveGone(bg, k.dir, "main", k.clock)
		if err != nil || len(pv) != 1 {
			t.Fatalf("gone: %+v %v", pv, err)
		}
		return k, pv[0]
	}
	if _, err := k.fx.Rewrite(k.name, "main", 0); err != nil {
		t.Fatal(err)
	}
	res, err := k.update()
	if err != nil || len(res.Preserved) != 1 {
		t.Fatalf("rewrite: %+v %v", res.Preserved, err)
	}
	return k, res.Preserved[0]
}

func TestOpenAndCloseVersion(t *testing.T) {
	for _, history := range []domain.History{domain.HistoryFull, domain.HistoryCurrent} {
		t.Run(string(history), func(t *testing.T) {
			k, p := withPreserved(t, history)
			path := filepath.Join(t.TempDir(), "opened", "engine@2026-12-17")
			if n, err := k.e.VersionSize(bg, k.dir, p.Commit); err != nil || n == 0 {
				t.Errorf("size before opening: %d %v", n, err)
			}
			if err := k.e.OpenVersion(bg, k.dir, p.PreservedRef, p.Commit, path); err != nil {
				t.Fatal(err)
			}
			if got := userGit(t, path, "rev-parse", "HEAD"); got != p.Commit {
				t.Errorf("shows %s, want %s", got, p.Commit)
			}
			if read(t, filepath.Join(path, "main.go")) != "the old one\n" {
				t.Error("the old files aren't there")
			}
			opened, err := k.e.OpenedVersions(k.dir)
			if err != nil || len(opened) != 1 || opened[0].Ref != p.PreservedRef || opened[0].Name != "engine@2026-12-17" {
				t.Fatalf("opened: %+v %v", opened, err)
			}
			if edited, err := k.e.VersionEdited(bg, path, p.Commit); edited || err != nil {
				t.Errorf("edited as opened: %v %v", edited, err)
			}
			// It's no obstacle to updates or checks, and git doesn't forget it.
			if _, err := k.fx.Push(k.name, "main"); err != nil {
				t.Fatal(err)
			}
			if _, err := k.update(); err != nil {
				t.Errorf("updating with a version open: %v", err)
			}
			if res, err := k.e.Verify(bg, k.dir, true); err != nil || res.Damaged != 0 {
				t.Errorf("verifying with a version open: %+v %v", res, err)
			}
			if err := k.e.Maintain(bg, k.dir); err != nil {
				t.Errorf("repacking with a version open: %v", err)
			}

			write(t, filepath.Join(path, "main.go"), "mine\n")
			if edited, err := k.e.VersionEdited(bg, path, p.Commit); !edited || err != nil {
				t.Errorf("a changed file: %v %v", edited, err)
			}
			userGit(t, path, "commit", "-qam", "mine")
			if edited, err := k.e.VersionEdited(bg, path, p.Commit); !edited || err != nil {
				t.Errorf("a commit: %v %v", edited, err)
			}

			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			userGit(t, k.dir, "worktree", "prune")
			if opened, _ := k.e.OpenedVersions(k.dir); len(opened) != 1 {
				t.Error("a locked version survives git's own tidying")
			}
			if err := k.e.ForgetVersion(k.dir, path); err != nil {
				t.Fatal(err)
			}
			if out := userGit(t, k.dir, "worktree", "list"); strings.Count(out, "\n") != 0 {
				t.Errorf("git still lists it: %s", out)
			}
			// And again under the same name.
			if err := k.e.OpenVersion(bg, k.dir, p.PreservedRef, p.Commit, path); err != nil {
				t.Errorf("opening it again: %v", err)
			}
		})
	}
}

// K10: a worktree has absolute paths in it, and works again after the repo,
// the checkout or both have moved (Move vault, Move folder, another
// computer, another drive letter).
func TestRelinkVersion(t *testing.T) {
	k, p := withPreserved(t, domain.HistoryFull)
	root := filepath.Dir(filepath.Dir(k.dir))
	path := filepath.Join(root, ".starvault", "opened", "engine@2026-12-17")
	if err := k.e.OpenVersion(bg, k.dir, p.PreservedRef, p.Commit, path); err != nil {
		t.Fatal(err)
	}
	works := func(what, dir, path string) {
		t.Helper()
		if err := k.e.RelinkVersion(bg, dir, path); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got := userGit(t, path, "rev-parse", "HEAD"); got != p.Commit {
			t.Errorf("%s: the version shows %s", what, got)
		}
		if list := userGit(t, dir, "worktree", "list", "--porcelain"); !strings.Contains(list, "engine@2026-12-17") || strings.Contains(list, "prunable") {
			t.Errorf("%s: the repo has lost it:\n%s", what, list)
		}
		record := filepath.Join(dir, ".git", "worktrees", "engine@2026-12-17", "gitdir")
		if b := read(t, record); !sameFile(filepath.FromSlash(strings.TrimSpace(b)), filepath.Join(path, ".git")) {
			t.Errorf("%s: git thinks it's at %s", what, b)
		}
	}
	works("nothing moved", k.dir, path)

	dir2 := filepath.Join(root, "o", "motor")
	if err := os.Rename(k.dir, dir2); err != nil {
		t.Fatal(err)
	}
	works("the repo moved", dir2, path)

	// Everything moved, to a path with a space.
	root2 := filepath.Join(t.TempDir(), "Star Vault")
	if err := os.Rename(root, root2); err != nil {
		t.Fatal(err)
	}
	works("the vault moved", filepath.Join(root2, "o", "motor"), filepath.Join(root2, ".starvault", "opened", "engine@2026-12-17"))
}

func TestChanges(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/r", Commits: 2, Files: map[string]string{
		"a.txt": "a\n", "b.txt": "some text that is long enough to be found again\n", "c.txt": "c\n", ".gitignore": "*.log\n"}}, domain.HistoryFull)
	c, err := k.e.Changes(bg, k.dir, 10)
	if err != nil || len(c.Files)+len(c.Commits)+c.MoreFiles+c.MoreCommits != 0 || c.Branch != "main" {
		t.Fatalf("an untouched folder: %+v %v", c, err)
	}
	write(t, filepath.Join(k.dir, "a.txt"), "mine\n")
	write(t, filepath.Join(k.dir, "new dir", "x\ty.txt"), "new\n")
	write(t, filepath.Join(k.dir, "ünï.txt"), "new\n")
	write(t, filepath.Join(k.dir, "debug.log"), "ignored\n")
	userGit(t, k.dir, "mv", "b.txt", "renamed.txt")
	if err := os.Remove(filepath.Join(k.dir, "c.txt")); err != nil {
		t.Fatal(err)
	}
	c, err = k.e.Changes(bg, k.dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range c.Files {
		got[f.Path] = f.Kind + f.From
	}
	want := map[string]string{"a.txt": "changed", "new dir/": "new", "ünï.txt": "new", "renamed.txt": "renamedb.txt", "c.txt": "deleted"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files: %v, want %v", got, want)
	}

	userGit(t, k.dir, "checkout", "-qb", "mine")
	userGit(t, k.dir, "add", "-A")
	userGit(t, k.dir, "commit", "-qm", "First: a \"quoted\" thing")
	for range 3 {
		userGit(t, k.dir, "commit", "-q", "--allow-empty", "-m", "Another\n\nwith a body")
	}
	c, err = k.e.Changes(bg, k.dir, 3)
	if err != nil || c.Branch != "mine" || len(c.Files) != 0 || len(c.Commits) != 3 || c.MoreCommits != 1 || c.Commits[0].Subject != "Another" || c.Commits[0].At.IsZero() {
		t.Errorf("commits: %+v %v", c, err)
	}
	for _, name := range []string{"1", "2", "3", "4"} {
		write(t, filepath.Join(k.dir, name), "x")
	}
	if c, _ = k.e.Changes(bg, k.dir, 3); len(c.Files) != 3 || c.MoreFiles != 1 {
		t.Errorf("a limited list: %d files and %d more", len(c.Files), c.MoreFiles)
	}
}

func TestSubmoduleURLs(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/r", Commits: 1, Files: map[string]string{".gitmodules": `[submodule "lib/a"]
	path = lib/a
	url = https://github.com/x/a.git
[submodule "b"]
	path = b
	url = ../b.git
[submodule "no url"]
	path = c
`}}, domain.HistoryFull)
	if got := k.e.SubmoduleURLs(bg, k.dir); !reflect.DeepEqual(got, []string{"https://github.com/x/a.git", "../b.git"}) {
		t.Errorf("%q", got)
	}
	k = keep(t, testsupport.FixtureSpec{FullName: "o/none", Commits: 1}, domain.HistoryFull)
	if got := k.e.SubmoduleURLs(bg, k.dir); got != nil {
		t.Errorf("none: %q", got)
	}
}
