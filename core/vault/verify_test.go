//go:build !production

package vault

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/gitengine"
)

// slowGit lets a test hold a check open and counts repacks.
type slowGit struct {
	Git
	hold    atomic.Bool
	started atomic.Int32
	stopped atomic.Int32
	repacks atomic.Int32
}

func (g *slowGit) Verify(ctx context.Context, dir string, full bool) (gitengine.VerifyResult, error) {
	g.started.Add(1)
	if g.hold.Load() {
		<-ctx.Done()
		g.stopped.Add(1)
		return gitengine.VerifyResult{}, ctx.Err()
	}
	return g.Git.Verify(ctx, dir, full)
}

func (g *slowGit) Maintain(ctx context.Context, dir string) error {
	g.repacks.Add(1)
	return g.Git.Maintain(ctx, dir)
}

func withSlowGit(c *Config, g *slowGit) {
	real := c.NewGit
	c.NewGit = func(p string) (Git, error) {
		inner, err := real(p)
		g.Git = inner
		return g, err
	}
}

// damagePack flips bytes in the middle of a copy's packs.
func damagePack(t *testing.T, repo string) {
	t.Helper()
	packs, _ := filepath.Glob(filepath.Join(repo, ".git", "objects", "pack", "*.pack"))
	if len(packs) == 0 {
		t.Fatal("no packs")
	}
	for _, p := range packs {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for i := len(b) / 2; i < len(b)/2+40 && i < len(b)-20; i++ {
			b[i] ^= 0xff
		}
		os.Chmod(p, 0o644)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// damageObject unpacks a copy's packs and overwrites one object.
func damageObject(t *testing.T, repo, sha string) {
	t.Helper()
	out := t.TempDir()
	packs, _ := filepath.Glob(filepath.Join(repo, ".git", "objects", "pack", "pack-*"))
	for _, p := range packs {
		if err := os.Rename(p, filepath.Join(out, filepath.Base(p))); err != nil {
			t.Fatal(err)
		}
	}
	packs, _ = filepath.Glob(filepath.Join(out, "*.pack"))
	for _, p := range packs {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", "-C", repo, "unpack-objects", "-q")
		cmd.Stdin = f
		b, err := cmd.CombinedOutput()
		f.Close()
		if err != nil {
			t.Fatalf("unpack: %v %s", err, b)
		}
	}
	p := filepath.Join(repo, ".git", "objects", sha[:2], sha[2:])
	os.Chmod(p, 0o644)
	if err := os.WriteFile(p, []byte("not an object any more"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Verify Vault Now finds a damaged copy, repairs it from GitHub and says
// so; the others are only read.
func TestVerifyVaultRepairs(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	bad := repoNamed(t, s, "owner1/repo1")
	head := gitAt(t, bad.Path, "rev-parse", "HEAD")
	damagePack(t, bad.Path)

	if prob := s.VerifyVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	if v := summaryOf(t, s).Verifying; v == nil || v.Total != 3 {
		t.Errorf("progress: %+v", v)
	}
	waitFor(t, "verified", 30*time.Second, func() bool { return hasActivity(t, s, "verified") })
	if !hasActivity(t, s, "repaired") || hasActivity(t, s, "damaged") {
		t.Error("the damaged copy is repaired, and noted as that")
	}
	if summaryOf(t, s).Verifying != nil {
		t.Error("the progress ends")
	}
	if c := counts(t, s); c.ByStatus[domain.StatusSafe] != 3 {
		t.Errorf("after the repair: %+v", c.ByStatus)
	}
	after := repoNamed(t, s, "owner1/repo1")
	if after.Damaged != 0 || gitAt(t, after.Path, "rev-parse", "HEAD") != head {
		t.Errorf("repaired copy: %d damaged", after.Damaged)
	}
	gitAt(t, after.Path, "fsck", "--full")
	if left, _ := os.ReadDir(filepath.Join(w.vaultDir, ".starvault", "staging")); len(left) != 0 {
		t.Errorf("the repair's scratch folder is left: %v", left)
	}
}

// Damage GitHub can't fix is reported once, isn't Safe, and stays reported
// after an update succeeds.
func TestDamageGitHubCannotRepair(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, n := w.living(t, nil)
	w.keepAll(t, s, 2)
	rv := repoNamed(t, s, "owner0/repo0")
	old := gitAt(t, rv.Path, "rev-parse", "HEAD")
	// The old version leaves GitHub; only this vault has it.
	if _, err := w.fx.Rewrite("owner0/repo0", "main", 0); err != nil {
		t.Fatal(err)
	}
	if prob := s.UpdateNow(ctx, []int64{rv.ID}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "preserved", 10*time.Second, func() bool { return repoNamed(t, s, "owner0/repo0").PreservedCount == 1 })
	damageObject(t, rv.Path, old)

	if prob := s.VerifyVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "verified", 30*time.Second, func() bool { return hasActivity(t, s, "verified") })
	after := repoNamed(t, s, "owner0/repo0")
	if after.Damaged == 0 || after.Status != domain.StatusCantUpdate || !hasActivity(t, s, "damaged") {
		t.Fatalf("unrepairable damage: %d damaged, %s", after.Damaged, after.Status)
	}
	if gitAt(t, after.Path, "for-each-ref", "--format=%(objectname)", "refs/starvault/preserved/") != old {
		t.Error("the preserved version's ref is kept")
	}
	waitFor(t, "notified", 5*time.Second, func() bool { return len(n.all()) == 1 })

	checked := after.LastCheckedAt
	s.UpdateNow(ctx, []int64{after.ID})
	waitFor(t, "updated again", 10*time.Second, func() bool {
		r := repoNamed(t, s, "owner0/repo0")
		return r.LastCheckedAt.After(checked) && !r.Downloading
	})
	if r := repoNamed(t, s, "owner0/repo0"); r.Damaged == 0 || r.Status != domain.StatusCantUpdate {
		t.Errorf("an update doesn't hide damage: %d, %s", r.Damaged, r.Status)
	}
}

// A check leaves the repo Safe and gives way to Update now.
func TestCheckGivesWay(t *testing.T) {
	g := &slowGit{}
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, func(c *Config) { withSlowGit(c, g) })
	w.keepAll(t, s, 2)
	g.hold.Store(true)
	if prob := s.VerifyVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "checking", 5*time.Second, func() bool { return g.started.Load() > 0 })
	sum := summaryOf(t, s)
	if len(sum.Active) != 0 || sum.Counts.ByStatus[domain.StatusSafe] != 2 {
		t.Errorf("a check isn't an update: active %v, %+v", sum.Active, sum.Counts.ByStatus)
	}
	for _, name := range []string{"owner0/repo0", "owner1/repo1"} {
		rv := repoNamed(t, s, name)
		sha, err := w.fx.Push(name, "main")
		if err != nil {
			t.Fatal(err)
		}
		if prob := s.UpdateNow(ctx, []int64{rv.ID}); prob != nil {
			t.Fatal(prob)
		}
		waitFor(t, "updated during a check", 10*time.Second, func() bool {
			return strings.TrimSpace(gitAt(t, rv.Path, "rev-parse", "HEAD")) == sha
		})
	}
	if g.stopped.Load() == 0 {
		t.Error("no check gave way")
	}
	// It's still due, and finishes once nothing is in the way.
	g.hold.Store(false)
	s.mu.Lock()
	v := s.v
	s.mu.Unlock()
	v.mu.Lock()
	for id := range v.active {
		v.yieldUpkeep(id)
	}
	v.mu.Unlock()
	waitFor(t, "verified", 20*time.Second, func() bool { return hasActivity(t, s, "verified") })
}

// Copies are checked and repacked on schedule without being asked, and a
// Verify Vault Now carries on after a relaunch.
func TestUpkeepSchedule(t *testing.T) {
	g := &slowGit{}
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, func(c *Config) {
		withSlowGit(c, g)
		c.VerifyEvery, c.VerifyFullEvery, c.RepackEvery = time.Second, 3*time.Second, time.Second
	})
	w.keepAll(t, s, 2)
	waitFor(t, "repacked and checked", 20*time.Second, func() bool { return g.repacks.Load() >= 3 && g.started.Load() >= 3 })
	if hasActivity(t, s, "verified") || hasActivity(t, s, "damaged") {
		t.Error("routine checks of intact copies aren't news")
	}
	g.hold.Store(true)
	if prob := s.VerifyVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	s.Close()

	s2, _ := w.living(t, nil)
	if _, prob := s2.OpenLastVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "finished after a relaunch", 20*time.Second, func() bool { return hasActivity(t, s2, "verified") })
}
