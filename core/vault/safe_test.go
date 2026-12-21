//go:build !production

package vault

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/testsupport"
)

// gatedGit holds one repo's clone or upgrade until its operation is
// cancelled, after it has started writing to staging, so a test can act
// mid-download.
type gatedGit struct {
	Git
	mu   sync.Mutex
	gate map[string]bool
}

func (g *gatedGit) hold(fullName string, on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.gate == nil {
		g.gate = map[string]bool{}
	}
	g.gate[fullName] = on
}

func (g *gatedGit) Clone(ctx context.Context, req gitengine.CloneRequest) (gitengine.CloneResult, error) {
	g.mu.Lock()
	held := g.gate[req.FullName]
	g.mu.Unlock()
	if held {
		_ = os.MkdirAll(filepath.Join(req.Dir, ".git"), 0o755)
		<-ctx.Done()
		return gitengine.CloneResult{}, ctx.Err()
	}
	return g.Git.Clone(ctx, req)
}

// Update holds only full-history updates (Get full history), so a
// current-only copy's routine checks still run.
func (g *gatedGit) Update(ctx context.Context, req gitengine.UpdateRequest) (gitengine.UpdateResult, error) {
	g.mu.Lock()
	held := g.gate[req.FullName] && req.History == domain.HistoryFull
	g.mu.Unlock()
	if held {
		<-ctx.Done()
		return gitengine.UpdateResult{}, ctx.Err()
	}
	return g.Git.Update(ctx, req)
}

// gated wraps the service's git in a gatedGit.
func gated(s *Service) *gatedGit {
	g := &gatedGit{}
	newGit := s.cfg.NewGit
	s.cfg.NewGit = func(p string) (Git, error) {
		inner, err := newGit(p)
		g.Git = inner
		return g, err
	}
	return g
}

func isActive(t *testing.T, s *Service, id int64) bool {
	sum, prob := s.Summary(ctx)
	if prob != nil {
		t.Fatal(prob)
	}
	return slices.Contains(sum.Active, id)
}

// A repo held for its size downloads once allowed, with the history the
// user chose. Cancel discards the partial download and returns it to Needs
// your OK (spec §3.3).
func TestAllowAndCancel(t *testing.T) {
	w := newWorld(t, 6, map[int]int64{5: 20 << 20}) // #5: 20 GB → held
	s := w.service(t)
	g := gated(s)
	s.LookupProfile(ctx, "maya-dev")
	waitFor(t, "estimate", 10*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "five safe", 30*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 5 })
	rv := repoNamed(t, s, "owner2/repo5")
	if rv.Status != domain.StatusNeedsOK || rv.Hold != domain.HoldSize || rv.History != domain.HistoryCurrent {
		t.Fatalf("held repo: %s %s %s", rv.Status, rv.Hold, rv.History)
	}
	if rv.Estimates.FullBytes != 40*gb || rv.Estimates.CurrentBytes != int64(float64(20*gb)*domain.CurrentDiskFactor) {
		t.Errorf("estimates %+v", rv.Estimates)
	}
	if prob := s.Cancel(ctx, rv.ID); prob == nil {
		t.Error("a held repo has nothing to cancel")
	}

	// Allow full history; the download is held mid-way.
	g.hold("owner2/repo5", true)
	if prob := s.Allow(ctx, []int64{rv.ID}, domain.HistoryFull); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "the allowed download to start", 10*time.Second, func() bool { return isActive(t, s, rv.ID) })
	rv = repoNamed(t, s, "owner2/repo5")
	if rv.Status != domain.StatusUpdating || rv.Allowed != domain.HistoryFull || rv.History != domain.HistoryFull {
		t.Errorf("allowed: %s allowed=%q history=%s", rv.Status, rv.Allowed, rv.History)
	}
	staging := filepath.Join(w.vaultDir, ".starvault", "staging", strconv.FormatInt(rv.GitHubID, 10))
	if _, err := os.Stat(staging); err != nil {
		t.Fatalf("staging: %v", err)
	}

	if prob := s.Cancel(ctx, rv.ID); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "back to Needs your OK", 10*time.Second, func() bool {
		r := repoNamed(t, s, "owner2/repo5")
		return r.Status == domain.StatusNeedsOK && !isActive(t, s, rv.ID)
	})
	waitFor(t, "staging discarded", 5*time.Second, func() bool { _, err := os.Stat(staging); return os.IsNotExist(err) })
	rv = repoNamed(t, s, "owner2/repo5")
	if rv.Allowed != "" || rv.History != domain.HistoryCurrent || rv.ProblemCode != "" {
		t.Errorf("after cancel: allowed=%q history=%s problem=%q", rv.Allowed, rv.History, rv.ProblemCode)
	}

	// Allow the current version only, and let it finish.
	g.hold("owner2/repo5", false)
	if prob := s.Allow(ctx, []int64{rv.ID}, domain.HistoryCurrent); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "the allowed repo safe", 20*time.Second, func() bool { return repoNamed(t, s, "owner2/repo5").Status == domain.StatusSafe })
	rv = repoNamed(t, s, "owner2/repo5")
	if rv.History != domain.HistoryCurrent || rv.Hold != domain.HoldNone || rv.Path == "" {
		t.Errorf("kept: history=%s hold=%q path=%q", rv.History, rv.Hold, rv.Path)
	}
	if prob := s.Cancel(ctx, rv.ID); prob == nil {
		t.Error("a kept repo has nothing to cancel")
	}
	if !hasActivity(t, s, "allowed") {
		t.Error("Allow isn't in Activity")
	}
}

// A download whose files are far larger than its estimate waits for an OK,
// and once allowed, downloads with what it measured reserved (§3.7).
func TestOversizedWaitsForOK(t *testing.T) {
	w := newWorld(t, 3, nil)
	if err := w.fx.Add(testsupport.FixtureSpec{FullName: "bomb/files", BigFileBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	u := &testsupport.FakeUser{ID: 7, Login: "maya-dev"}
	u.Starred = append(u.Starred, testsupport.FakeStar{Repo: &testsupport.FakeRepo{ID: 999, FullName: "bomb/files", SizeKB: 1, DefaultBranch: "main"}, StarredAt: time.Now()})
	w.gh.AddUser(u)
	s := w.service(t)
	s.cfg.OversizeMinBytes = 1
	s.LookupProfile(ctx, "maya-dev")
	waitFor(t, "estimate", 10*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "held as oversized", 20*time.Second, func() bool { return repoNamed(t, s, "bomb/files").Hold == domain.HoldOversized })
	rv := repoNamed(t, s, "bomb/files")
	if rv.Status != domain.StatusNeedsOK || rv.HeldBytes < 1<<20 || rv.Estimates.CurrentBytes < 1<<20 || rv.ProblemCode != "" {
		t.Errorf("oversized: %s held=%d est=%+v problem=%q", rv.Status, rv.HeldBytes, rv.Estimates, rv.ProblemCode)
	}
	if _, err := os.Stat(filepath.Join(w.vaultDir, "bomb")); !os.IsNotExist(err) {
		t.Errorf("an oversized repo leaves nothing behind: %v", err)
	}
	if !hasActivity(t, s, "oversized") {
		t.Error("the hold isn't in Activity")
	}
	if prob := s.Allow(ctx, []int64{rv.ID}, domain.HistoryFull); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "the allowed repo safe", 20*time.Second, func() bool { return repoNamed(t, s, "bomb/files").Status == domain.StatusSafe })
}

// A runaway repo the user lets continue updates again, with a fresh day's
// allowance; the guard still holds it if it keeps going.
func TestAllowRunawayContinues(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, func(c *Config) { c.RunawayMinBytes = 1 })
	w.keepAll(t, s, 3)
	w.fx.Rewrite("owner0/repo0", "main", 2<<20)
	w.gh.Touch(100, time.Now())
	waitFor(t, "held", 20*time.Second, func() bool { return repoNamed(t, s, "owner0/repo0").Hold == domain.HoldRunaway })
	rv := repoNamed(t, s, "owner0/repo0")
	if prob := s.Allow(ctx, []int64{rv.ID}, rv.History); prob != nil {
		t.Fatal(prob)
	}
	rv = repoNamed(t, s, "owner0/repo0")
	if rv.Hold != domain.HoldNone || rv.Status == domain.StatusNeedsOK {
		t.Errorf("continued: hold=%q status=%s", rv.Hold, rv.Status)
	}
	// A plain push is fetched again; a second huge rewrite is held again.
	w.fx.Rewrite("owner0/repo0", "main", 2<<20)
	w.gh.Touch(100, time.Now().Add(time.Second))
	waitFor(t, "held again", 20*time.Second, func() bool {
		r := repoNamed(t, s, "owner0/repo0")
		return r.Hold == domain.HoldRunaway && r.PreservedCount == 2
	})
}

// Get full history upgrades a current-only copy in place; cancelling it
// leaves the copy as it was (spec §3.9).
func TestGetFullHistory(t *testing.T) {
	w := newWorld(t, 4, map[int]int64{3: 2 << 20}) // #3: 2 GB → current only
	s := w.service(t)
	g := gated(s)
	w.keepAll(t, s, 4)
	rv := repoNamed(t, s, "owner0/repo3")
	if rv.History != domain.HistoryCurrent {
		t.Fatalf("history %s", rv.History)
	}
	if n := gitAt(t, rv.Path, "rev-list", "--count", "HEAD"); n != "1" {
		t.Fatalf("a current-only copy has one commit: %s", n)
	}
	full := repoNamed(t, s, "owner0/repo0")
	if prob := s.GetFullHistory(ctx, []int64{full.ID}); prob == nil {
		t.Error("a full-history repo can't get full history again")
	}

	// Cancelled mid-way: still current version only.
	g.hold("owner0/repo3", true)
	if prob := s.GetFullHistory(ctx, []int64{rv.ID}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "the upgrade to start", 10*time.Second, func() bool {
		r := repoNamed(t, s, "owner0/repo3")
		return r.Downloading && r.Operation == "upgrade" && r.UpgradeRequested
	})
	if prob := s.Cancel(ctx, rv.ID); prob != nil {
		t.Fatal(prob)
	}
	// The routine check that was due may run next, as current version only.
	waitFor(t, "the upgrade to stop", 10*time.Second, func() bool {
		r := repoNamed(t, s, "owner0/repo3")
		return r.Operation != "upgrade" && r.Status == domain.StatusSafe
	})
	rv = repoNamed(t, s, "owner0/repo3")
	if rv.History != domain.HistoryCurrent || rv.UpgradeRequested || rv.ProblemCode != "" {
		t.Errorf("after cancel: %s requested=%v problem=%q", rv.History, rv.UpgradeRequested, rv.ProblemCode)
	}

	g.hold("owner0/repo3", false)
	if prob := s.GetFullHistory(ctx, []int64{rv.ID}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "full history", 20*time.Second, func() bool { return repoNamed(t, s, "owner0/repo3").History == domain.HistoryFull })
	rv = repoNamed(t, s, "owner0/repo3")
	if n := gitAt(t, rv.Path, "rev-list", "--count", "HEAD"); n != "2" || rv.UpgradeRequested {
		t.Errorf("after the upgrade: %s commits, requested=%v", n, rv.UpgradeRequested)
	}
	if sc, err := gitengine.ReadSidecar(rv.Path); err != nil || sc.History != domain.HistoryFull {
		t.Errorf("sidecar %+v %v", sc, err)
	}
	if !hasActivity(t, s, "fullHistory") {
		t.Error("the upgrade isn't in Activity")
	}
}
