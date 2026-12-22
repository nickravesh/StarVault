//go:build !production

package vault

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"starvault/core/domain"
)

// movedWorld is a vault of three repos, one of them removed, with a file
// of the user's and (off Windows) a symlink in a repo.
func movedWorld(t *testing.T, tweak func(*Config)) (*world, *Service) {
	t.Helper()
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, func(c *Config) {
		quickModes(c)
		if tweak != nil {
			tweak(c)
		}
	})
	w.keepAll(t, s, 3)
	if _, prob := s.Remove(ctx, []int64{repoNamed(t, s, "owner1/repo1").ID}, false); prob != nil {
		t.Fatal(prob)
	}
	if err := os.WriteFile(filepath.Join(w.vaultDir, "notes.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("README.md", filepath.Join(repoNamed(t, s, "owner0/repo0").Path, "link")); err != nil {
			t.Fatal(err)
		}
	}
	return w, s
}

// checkMoved checks that the vault is whole at dest and gone from where
// it was.
func checkMoved(t *testing.T, w *world, s *Service, from, dest string) {
	t.Helper()
	waitFor(t, "moved", 20*time.Second, func() bool {
		info, prob := s.VaultInfo(ctx)
		return prob == nil && info.Path == dest && summaryOf(t, s).Mode == "" && !exists(from)
	})
	if st := s.readSettings(); st.LastVault != dest {
		t.Errorf("settings still say %q", st.LastVault)
	}
	waitFor(t, "safe at the new place", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 2 })
	if c := counts(t, s); c.Total != 2 || c.Removed != 1 {
		t.Errorf("counts after the move: %+v", c)
	}
	rv := repoNamed(t, s, "owner0/repo0")
	if filepath.Dir(filepath.Dir(rv.Path)) != dest || gitAt(t, rv.Path, "rev-parse", "HEAD") == "" {
		t.Errorf("a repo at the new place: %q", rv.Path)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Lstat(filepath.Join(rv.Path, "link")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("a symlink is copied as a link: %v", err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dest, "notes.txt")); err != nil || string(b) != "mine" {
		t.Errorf("the user's own file: %q %v", b, err)
	}
	if exists(filepath.Join(dest, ".starvault", markerName)) {
		t.Error("the move's marker is left behind")
	}
	waitFor(t, "noted", 5*time.Second, func() bool { return hasActivity(t, s, "vaultMoved") })
	// The removed repo comes back from the new place.
	if prob := s.Restore(ctx, []int64{removedNames(t, s)["owner1/repo1"].ID}); prob != nil {
		t.Fatal(prob)
	}
	if rv := repoNamed(t, s, "owner1/repo1"); filepath.Dir(filepath.Dir(rv.Path)) != dest {
		t.Errorf("restored to %q", rv.Path)
	}
}

func TestMoveSameVolume(t *testing.T) {
	w, s := movedWorld(t, nil)
	from := w.vaultDir
	dest := filepath.Join(t.TempDir(), "Elsewhere", "StarVault")
	if prob := s.MoveVault(ctx, dest); prob != nil {
		t.Fatal(prob)
	}
	checkMoved(t, w, s, from, dest)
}

func TestMoveCopiesAndVerifies(t *testing.T) {
	w, s := movedWorld(t, func(c *Config) { c.MoveCopy = true })
	from := w.vaultDir
	dest := t.TempDir() // an empty folder the user chose
	if prob := s.MoveVault(ctx, dest); prob != nil {
		t.Fatal(prob)
	}
	checkMoved(t, w, s, from, dest)
}

// Changes wait while the vault moves; destinations that can't work are
// refused before anything happens.
func TestMoveRefusals(t *testing.T) {
	hold := make(chan struct{})
	var once sync.Once
	w, s := movedWorld(t, func(c *Config) {
		c.MoveCopy = true
		c.moveStep = func(step string) bool {
			if step == "repo" {
				once.Do(func() { close(hold) })
				return true
			}
			return false
		}
	})
	if prob := s.MoveVault(ctx, filepath.Join(w.vaultDir, "inside")); prob == nil || prob.Code != domain.CodeInvalidPath {
		t.Errorf("a folder inside the vault: %+v", prob)
	}
	full := t.TempDir()
	os.WriteFile(filepath.Join(full, "x"), []byte("x"), 0o644)
	if prob := s.MoveVault(ctx, full); prob == nil || prob.Code != domain.CodeInvalidPath {
		t.Errorf("a folder with files in it: %+v", prob)
	}
	if summaryOf(t, s).Mode != "" {
		t.Fatal("a refused move changed the mode")
	}

	if prob := s.MoveVault(ctx, filepath.Join(t.TempDir(), "New")); prob != nil {
		t.Fatal(prob)
	}
	<-hold
	sum := summaryOf(t, s)
	if sum.Mode != modeMoving || sum.Move == nil || sum.Move.Total != 2 {
		t.Errorf("while moving: %q %+v", sum.Mode, sum.Move)
	}
	if prob := s.UpdateNow(ctx, nil); prob == nil || prob.Code != domain.CodeVaultMoving {
		t.Errorf("a change while moving: %+v", prob)
	}
	if prob := s.MoveVault(ctx, filepath.Join(t.TempDir(), "Again")); prob == nil {
		t.Error("a second move")
	}
}

// Cancel deletes only what the move made, and the vault carries on where
// it was.
func TestCancelMove(t *testing.T) {
	for _, chosen := range []bool{false, true} {
		var stops int
		w, s := movedWorld(t, func(c *Config) {
			c.MoveCopy = true
			c.moveStep = func(step string) bool {
				if step == "repo" {
					stops++
					return stops == 2 // one repo copied
				}
				return false
			}
		})
		dest := filepath.Join(t.TempDir(), "New")
		if chosen {
			os.Mkdir(dest, 0o755)
		}
		if prob := s.MoveVault(ctx, dest); prob != nil {
			t.Fatal(prob)
		}
		waitFor(t, "one copied", 5*time.Second, func() bool { m := summaryOf(t, s).Move; return m != nil && m.Done == 1 })
		if prob := s.CancelMove(ctx); prob != nil {
			t.Fatal(prob)
		}
		if chosen {
			if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
				t.Errorf("the folder the user chose is left, empty: %v %v", entries, err)
			}
		} else if exists(dest) {
			t.Error("the folder the move made is deleted")
		}
		sum := summaryOf(t, s)
		if sum.Mode != "" || sum.Move != nil || sum.Vault.Path != w.vaultDir {
			t.Errorf("after cancelling: %q %+v %q", sum.Mode, sum.Move, sum.Vault.Path)
		}
		if prob := s.UpdateNow(ctx, nil); prob != nil {
			t.Errorf("after cancelling: %+v", prob)
		}
		if !hasActivity(t, s, "moveCancelled") {
			t.Error("cancelling is noted")
		}
	}
}

// A move killed at any step, of the copy or of the commit, finishes when
// StarVault starts again, with nothing lost and the old folder gone.
func TestMoveResumesAfterKill(t *testing.T) {
	steps := []string{"repo", "copied", "rest", "destWritten", "committing", "settings", "movedTo", "cleaning", "delete"}
	for _, stopAt := range steps {
		t.Run(stopAt, func(t *testing.T) {
			stopped := make(chan struct{})
			var once sync.Once
			seen := 0
			w, s := movedWorld(t, func(c *Config) {
				c.MoveCopy = true
				c.moveStep = func(step string) bool {
					if step != stopAt {
						return false
					}
					seen++
					if stopAt == "repo" && seen < 2 {
						return false // a repo copied, the next not
					}
					once.Do(func() { close(stopped) })
					return true
				}
			})
			from := w.vaultDir
			dest := filepath.Join(t.TempDir(), "New", "StarVault")
			if prob := s.MoveVault(ctx, dest); prob != nil {
				t.Fatal(prob)
			}
			select {
			case <-stopped:
			case <-time.After(20 * time.Second):
				t.Fatalf("never reached %s", stopAt)
			}
			s.Close() // killed there

			if stopAt == "delete" {
				// The old folder, opened on its own, says where the vault went.
				other := New(s.cfg)
				other.cfg.DataDir = t.TempDir()
				if _, prob := other.OpenVault(ctx, from); prob == nil || prob.Code != domain.CodeVaultMoved || prob.Detail != dest {
					t.Errorf("the old folder: %+v", prob)
				}
				other.Close()
			}

			s2, _ := w.living(t, quickModes)
			if _, prob := s2.OpenLastVault(ctx); prob != nil {
				t.Fatal(prob)
			}
			checkMoved(t, w, s2, from, dest)
		})
	}
}

// Repos stay usable during a copy, so the user can change one that's been
// copied already. It's copied again before the move commits.
func TestMoveKeepsChangesMadeMeanwhile(t *testing.T) {
	var w *world
	w, s := movedWorld(t, func(c *Config) {
		c.MoveCopy = true
		c.moveStep = func(step string) bool {
			if step == "copied" {
				write(t, filepath.Join(w.vaultDir, "owner0", "repo0", "idea.txt"), "during the copy")
			}
			return false
		}
	})
	from := w.vaultDir
	dest := filepath.Join(t.TempDir(), "StarVault")
	if prob := s.MoveVault(ctx, dest); prob != nil {
		t.Fatal(prob)
	}
	checkMoved(t, w, s, from, dest)
	if b, err := os.ReadFile(filepath.Join(dest, "owner0", "repo0", "idea.txt")); err != nil || string(b) != "during the copy" {
		t.Errorf("a change made during the copy: %q %v", b, err)
	}
}

// What changes in the old folder after the move committed stays there: the
// vault is used from its new place, and nothing that differs from what was
// copied is deleted.
func TestMoveNeverDeletesWhatChanged(t *testing.T) {
	for _, tc := range []struct{ name, file, gone string }{
		{"a repo", "owner0/repo0/idea.txt", "owner2/repo2"},
		{"a file of the user's", "notes.txt", "owner0/repo0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var w *world
			w, s := movedWorld(t, func(c *Config) {
				c.MoveCopy = true
				c.moveStep = func(step string) bool {
					if step == "delete" {
						write(t, filepath.Join(w.vaultDir, filepath.FromSlash(tc.file)), "after the commit")
					}
					return false
				}
			})
			from := w.vaultDir
			dest := filepath.Join(t.TempDir(), "StarVault")
			if prob := s.MoveVault(ctx, dest); prob != nil {
				t.Fatal(prob)
			}
			waitFor(t, "moved", 20*time.Second, func() bool {
				info, prob := s.VaultInfo(ctx)
				return prob == nil && info.Path == dest && hasActivity(t, s, "vaultMoved")
			})
			if !hasActivity(t, s, "moveLeftovers") {
				t.Error("what's left in the old folder isn't noted")
			}
			if b, err := os.ReadFile(filepath.Join(from, filepath.FromSlash(tc.file))); err != nil || string(b) != "after the commit" {
				t.Errorf("the change in the old folder: %q %v", b, err)
			}
			if exists(filepath.Join(from, filepath.FromSlash(tc.gone))) {
				t.Errorf("%s didn't change, so it goes", tc.gone)
			}
			if vf, prob := readVaultFile(from); prob != nil || vf.MovedTo != dest {
				t.Errorf("the old folder still says where the vault went: %+v %v", vf, prob)
			}
		})
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Error(err)
	}
}
