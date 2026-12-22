//go:build !production

package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/index"
	"starvault/core/testsupport"
)

// sam adds a second GitHub user who starred some of maya's repos and, first
// in their list, extra ones of their own.
func (w *world) sam(t *testing.T, shared []int64, extra int, sizes map[int]int64) {
	t.Helper()
	u := &testsupport.FakeUser{ID: 9, Login: "sam-ops", Name: "Sam"}
	base := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	for i := range extra {
		name := fmt.Sprintf("samsown/tool%d", i)
		if i < 40 {
			if err := w.fx.Add(testsupport.FixtureSpec{FullName: name, Commits: 2}); err != nil {
				t.Fatal(err)
			}
		}
		kb := int64(5 + i)
		if s, ok := sizes[i]; ok {
			kb = s
		}
		u.Starred = append(u.Starred, testsupport.FakeStar{StarredAt: base.Add(-time.Duration(i) * time.Minute),
			Repo: &testsupport.FakeRepo{ID: int64(500 + i), FullName: name, SizeKB: kb, DefaultBranch: "main", PushedAt: base}})
	}
	for _, id := range shared {
		u.Starred = append(u.Starred, testsupport.FakeStar{Repo: w.gh.Repo(id), StarredAt: base.Add(-24 * time.Hour)})
	}
	w.gh.AddUser(u)
}

func follow(t *testing.T, s *Service, login string) index.Source {
	t.Helper()
	src, prob := s.AddSource(ctx, login)
	if prob != nil {
		t.Fatal(prob)
	}
	return src
}

func found(t *testing.T, s *Service, q string) []string {
	t.Helper()
	p, prob := s.ListRepos(ctx, index.ListRequest{Query: q, Sort: index.SortName, Limit: 500})
	if prob != nil {
		t.Fatal(prob)
	}
	out := []string{}
	for _, r := range p.Rows {
		out = append(out, r.FullName)
	}
	return out
}

// A second profile's estimate counts only what the vault doesn't have, and
// adding it reuses what the estimate read. Shared repos aren't downloaded
// twice.
func TestAddSource(t *testing.T) {
	w := newWorld(t, 4, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 4)
	w.sam(t, []int64{100, 101}, 3, nil)
	// One of the shared repos was removed by the user: it's neither in the
	// vault nor going to download.
	if _, prob := s.Remove(ctx, []int64{repoNamed(t, s, "owner1/repo1").ID}, false); prob != nil {
		t.Fatal(prob)
	}

	if _, prob := s.LookupProfile(ctx, "@sam-ops"); prob != nil {
		t.Fatal(prob)
	}
	var e Estimate
	waitFor(t, "the estimate", 10*time.Second, func() bool { e, _ = s.Estimate("sam-ops"); return e.Done })
	if e.InVault != 1 || e.Breakdown.Repos != 3 || e.Breakdown.TotalBytes != domain.EstimateDiskBytes(5+6+7, domain.HistoryFull) {
		t.Errorf("estimate: %+v", e)
	}

	pages := func() int {
		n := 0
		for _, c := range w.gh.CallLog() {
			if strings.HasPrefix(c, "/users/sam-ops/starred?per_page=100") {
				n++
			}
		}
		return n
	}
	before := pages()
	src := follow(t, s, "sam-ops")
	// Looked at now, not once they're downloaded: the "hourly" check comes
	// round every 300 ms here.
	if n, have := pages()-before, counts(t, s).BySource[src.ID]; n > 1 || have != 4 {
		t.Errorf("the estimate's page is reused: %d of 4 repos at once, and it was asked for %d more times", have, n)
	}
	waitFor(t, "sam's repos", 30*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 6 })
	c := counts(t, s)
	if c.Total != 6 || c.BySource[src.ID] != 4 || c.Removed != 1 {
		t.Errorf("counts: %+v", c)
	}
	if got := found(t, s, "from:@sam-ops"); !slices.Equal(got, []string{"owner0/repo0", "samsown/tool0", "samsown/tool1", "samsown/tool2"}) {
		t.Errorf("from sam: %v", got)
	}
	if !noted(t, s, "sourceAdded") {
		t.Error("following a profile is in Activity")
	}
	if _, prob := s.AddSource(ctx, "SAM-ops"); prob == nil || prob.Code != domain.CodeAlreadyFollowed {
		t.Errorf("following again: %v", prob)
	}
	if _, prob := s.AddSource(ctx, "nobody-here"); prob == nil || prob.Code != domain.CodeUserNotFound {
		t.Errorf("an unknown user: %v", prob)
	}
	// vault.json lists both, so another computer follows both.
	vf, prob := readVaultFile(w.vaultDir)
	if prob != nil || len(vf.Sources) != 2 || vf.Sources[1].Login != "sam-ops" || !vf.Sources[1].StoppedAt.IsZero() {
		t.Errorf("vault.json: %+v %v", vf.Sources, prob)
	}
}

// Stopping a profile and keeping its repos: they stay, keep updating and
// show under No longer followed; what wasn't downloaded leaves. Another
// computer learns the same from the vault folder. Following again brings
// them back.
func TestStopAndKeep(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	w.sam(t, []int64{100}, 3, map[int]int64{2: 20 << 20}) // tool2 waits for an OK
	src := follow(t, s, "sam-ops")
	waitFor(t, "sam's repos", 30*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 5 })

	p, prob := s.PreviewStop(ctx, src.ID)
	if prob != nil || p.Login != "sam-ops" || p.Kept != 2 || p.Pending != 1 || p.KeptBytes <= 0 {
		t.Fatalf("preview: %+v %v", p, prob)
	}
	if _, prob := s.RemoveSource(ctx, src.ID, true, false); prob != nil {
		t.Fatal(prob)
	}
	want := []string{"samsown/tool0", "samsown/tool1"}
	if got := found(t, s, "is:unfollowed"); !slices.Equal(got, want) {
		t.Errorf("no longer followed: %v", got)
	}
	if c := counts(t, s); c.Total != 5 || c.Unfollowed != 2 || c.Unstarred != 0 {
		t.Errorf("counts: %+v", c)
	}
	if rv := repoNamed(t, s, "samsown/tool0"); fmt.Sprint(rv.Sources) != "[stopped:sam-ops]" {
		t.Errorf("sources: %v", rv.Sources)
	}
	// It still updates, from the routine check.
	id := repoNamed(t, s, "samsown/tool0").ID
	if _, err := w.fx.Push("samsown/tool0", "main"); err != nil {
		t.Fatal(err)
	}
	head := gitAt(t, repoNamed(t, s, "samsown/tool0").Path, "rev-parse", "HEAD")
	if prob := s.UpdateNow(ctx, []int64{id}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "an update after the stop", 20*time.Second, func() bool {
		return gitAt(t, repoNamed(t, s, "samsown/tool0").Path, "rev-parse", "HEAD") != head
	})
	if _, prob := s.PreviewStop(ctx, src.ID); prob == nil {
		t.Error("a stopped profile can't be stopped again")
	}
	s.Close()

	// Another computer, from the folders alone.
	if err := os.Remove(filepath.Join(w.vaultDir, ".starvault", snapshotName)); err != nil {
		t.Fatal(err)
	}
	s2 := openElsewhere(t, w)
	waitFor(t, "the folders learned", 20*time.Second, func() bool { return slices.Equal(found(t, s2, "is:unfollowed"), want) })
	info, _ := s2.VaultInfo(ctx)
	if len(info.Sources) != 1 || info.Sources[0].Login != "maya-dev" {
		t.Errorf("sources elsewhere: %+v", info.Sources)
	}

	follow(t, s2, "sam-ops")
	waitFor(t, "sam's repos back", 30*time.Second, func() bool { return len(found(t, s2, "from:@sam-ops")) == 4 })
	if got := found(t, s2, "is:unfollowed"); len(got) != 0 {
		t.Errorf("followed again: %v", got)
	}
}

// Stopping a profile and removing its repos takes only those no other
// source has, asks before one that may be the only copy, and can be undone.
func TestStopAndRemove(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	w.sam(t, []int64{100}, 2, nil)
	src := follow(t, s, "sam-ops")
	waitFor(t, "sam's repos", 30*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 5 })
	if _, err := w.fx.Rewrite("samsown/tool1", "main", 0); err != nil {
		t.Fatal(err)
	}
	w.gh.Touch(501, time.Now())
	waitFor(t, "a preserved version", 20*time.Second, func() bool { return repoNamed(t, s, "samsown/tool1").PreservedCount == 1 })

	if _, prob := s.RemoveSource(ctx, src.ID, false, false); prob == nil || prob.Code != domain.CodeIrreplaceable {
		t.Fatalf("the only copy asks first: %v", prob)
	}
	if info, _ := s.VaultInfo(ctx); len(info.Sources) != 2 {
		t.Error("asking changes nothing")
	}
	res, prob := s.RemoveSource(ctx, src.ID, false, true)
	if prob != nil || len(res.Removed) != 2 {
		t.Fatalf("removed: %+v %v", res, prob)
	}
	if got := found(t, s, ""); !slices.Equal(got, []string{"owner0/repo0", "owner1/repo1", "owner2/repo2"}) {
		t.Errorf("maya's repos stay: %v", got)
	}
	// Undo: the repos, and the profile.
	if prob := s.Restore(ctx, res.Removed); prob != nil {
		t.Fatal(prob)
	}
	follow(t, s, "sam-ops")
	waitFor(t, "everything back", 20*time.Second, func() bool { return len(found(t, s, "from:@sam-ops")) == 3 && len(found(t, s, "")) == 5 })
}

// Stopping a profile while its repos download stops the downloads.
func TestStopWhileDownloading(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, nil)
	g := gated(s)
	w.keepAll(t, s, 2)
	w.sam(t, nil, 6, nil)
	for i := range 6 {
		g.hold(fmt.Sprintf("samsown/tool%d", i), true)
	}
	src := follow(t, s, "sam-ops")
	waitFor(t, "downloads under way", 20*time.Second, func() bool {
		sum, _ := s.Summary(ctx)
		return len(sum.Active) > 0
	})
	if _, prob := s.RemoveSource(ctx, src.ID, true, false); prob != nil {
		t.Fatal(prob)
	}
	if c := counts(t, s); c.Total != 2 || c.Running != 0 {
		t.Errorf("after stopping: %+v", c)
	}
}

// A profile GitHub no longer has is that source's problem: the summary
// line stays about the vault, and the other profile's list goes on.
func TestMissingProfileIsItsOwnProblem(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 2)
	w.sam(t, nil, 1, nil)
	src := follow(t, s, "sam-ops")
	waitFor(t, "sam's repo", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 3 })
	w.gh.RemoveUser("sam-ops")
	problem := func() *domain.Problem {
		sum, _ := s.Summary(ctx)
		return sum.SourceProblems[src.ID]
	}
	waitFor(t, "sam's problem", 20*time.Second, func() bool { return problem() != nil })
	time.Sleep(300 * time.Millisecond) // maya's list answers meanwhile
	sum, _ := s.Summary(ctx)
	if p := problem(); p == nil || p.Code != domain.CodeUserNotFound || sum.Problem != nil || sum.Counts.Total != 3 {
		t.Errorf("source problem %v, vault problem %v, %d repos", p, sum.Problem, sum.Counts.Total)
	}
}

// fixedLimit is a GitHub whose hourly budget doesn't move.
type fixedLimit struct {
	GitHub
	rl github.RateLimit
}

func (f fixedLimit) RateLimit() github.RateLimit { return f.rl }

// The hourly budget is shared: a list gets what the others don't need, never
// less than an equal share, and lists read at once don't count it twice.
func TestBudgetIsShared(t *testing.T) {
	now := time.Now()
	v := &openVault{s: &Service{}, allotted: map[int64]int{}}
	limit := func(remaining int) {
		v.s.cfg.GitHub = fixedLimit{rl: github.RateLimit{Known: true, Limit: 60, Remaining: remaining + domain.ListingReserve, Reset: now.Add(time.Hour)}}
	}
	star := func(id int64, pages int) index.Source {
		return index.Source{ID: id, Kind: domain.SourceStars, Pages: pages}
	}
	srcs := []index.Source{star(1, 100), star(2, 3), {ID: 3, Kind: domain.SourceAdded}}

	limit(50)
	if n := v.allot(srcs, 1, 99, now); n != 47 {
		t.Errorf("a long list next to a short one: %d, want 47", n)
	}
	if n := v.allot(srcs, 2, 2, now); n != 2 {
		t.Errorf("the short one still reads everything: %d", n)
	}
	v.spent(1)
	if v.allotted[1] != 46 {
		t.Errorf("a request is counted: %d", v.allotted[1])
	}
	v.unallot(1)
	v.unallot(2)

	long := []index.Source{star(1, 100), star(2, 100)}
	a, b := v.allot(long, 1, 99, now), v.allot(long, 2, 99, now)
	if a != 25 || b != 25 {
		t.Errorf("two long lists share: %d and %d", a, b)
	}
	v.unallot(1)
	v.unallot(2)
	limit(0)
	if n := v.allot(long, 1, 99, now); n != 0 {
		t.Errorf("nothing left: %d", n)
	}
	v.unallot(1)
	v.s.cfg.GitHub = fixedLimit{}
	if n := v.allot(long, 1, 99, now); n != 99 {
		t.Errorf("no limit known yet: %d", n)
	}
}
