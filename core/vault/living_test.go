//go:build !production

package vault

// Phase 2 scenarios: the vault keeps living after the first minute. Each
// runs the whole core against the fake GitHub and git fixtures, with the
// hourly and daily schedules shortened.

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/index"
	"starvault/core/testsupport"
)

type fakeNotifier struct {
	mu   sync.Mutex
	sent [][2]string
}

func (f *fakeNotifier) Notify(title, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, [2]string{title, body})
	return nil
}

func (f *fakeNotifier) all() [][2]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][2]string{}, f.sent...)
}

// living returns a service with schedules shortened to fractions of a
// second: star lists every 300 ms, gone confirmed after 300 ms.
func (w *world) living(t *testing.T, tweak func(*Config)) (*Service, *fakeNotifier) {
	t.Helper()
	n := &fakeNotifier{}
	s := w.service(t)
	s.cfg.Recheck = 50 * time.Millisecond
	s.cfg.ListEvery = 300 * time.Millisecond
	s.cfg.CheckEvery = time.Hour
	s.cfg.CheckJitter = time.Millisecond
	s.cfg.ConfirmAfter = 300 * time.Millisecond
	s.cfg.ProbeEvery = time.Hour
	s.cfg.NotifyDelay = 20 * time.Millisecond
	s.cfg.Notifier = n
	if tweak != nil {
		tweak(&s.cfg)
	}
	return s, n
}

// keepAll creates the vault and waits until all n repos are safe.
func (w *world) keepAll(t *testing.T, s *Service, n int) {
	t.Helper()
	s.LookupProfile(ctx, "maya-dev")
	waitFor(t, "estimate", 10*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "all safe", 60*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == n })
}

func repoNamed(t *testing.T, s *Service, name string) RepoView {
	t.Helper()
	page, prob := s.ListRepos(ctx, index.ListRequest{Sort: index.SortName, Limit: 500})
	if prob != nil {
		t.Fatal(prob)
	}
	for _, r := range page.Rows {
		if r.FullName == name {
			rv, prob := s.Repo(ctx, r.ID)
			if prob != nil {
				t.Fatal(prob)
			}
			return rv
		}
	}
	return RepoView{}
}

func activityKinds(t *testing.T, s *Service) []string {
	t.Helper()
	a, prob := s.Activity(ctx, 0, 200)
	if prob != nil {
		t.Fatal(prob)
	}
	var kinds []string
	for _, e := range a.Entries {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}

func hasActivity(t *testing.T, s *Service, kind string) bool {
	return slices.Contains(activityKinds(t, s), kind)
}

// noted reports whether Activity says so, given a moment: a line is written
// just after the change it's about.
func noted(t *testing.T, s *Service, kind string) bool {
	for end := time.Now().Add(5 * time.Second); !hasActivity(t, s, kind); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestNewStarsAndPushesArriveWithinTheHour(t *testing.T) {
	w := newWorld(t, 5, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 5)

	if err := w.fx.Add(testsupport.FixtureSpec{FullName: "new/star", Commits: 1}); err != nil {
		t.Fatal(err)
	}
	w.gh.Star("maya-dev", &testsupport.FakeRepo{ID: 500, FullName: "new/star", SizeKB: 5, DefaultBranch: "main", PushedAt: time.Now()}, time.Now())
	waitFor(t, "the new star kept", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 6 })
	if !noted(t, s, "newStars") {
		t.Errorf("Activity should say new repos arrived: %v", activityKinds(t, s))
	}

	tip, _ := w.fx.PushFiles("owner0/repo0", "main", map[string]string{"NEW.md": "news"})
	w.gh.Touch(100, time.Now())
	rv := repoNamed(t, s, "owner0/repo0")
	waitFor(t, "the push fetched and the folder moved", 20*time.Second, func() bool {
		b, _ := os.ReadFile(filepath.Join(rv.Path, "NEW.md"))
		return string(b) == "news"
	})
	if got := gitAt(t, rv.Path, "rev-parse", "refs/starvault/heads/main"); got != tip {
		t.Errorf("authoritative ref %s, want %s", got, tip)
	}
	waitFor(t, "updated in Activity", 5*time.Second, func() bool { return hasActivity(t, s, "updated") })
	if sc, err := gitengine.ReadSidecar(rv.Path); err != nil || sc.Head != tip {
		t.Errorf("sidecar should record the new head: %+v %v", sc, err)
	}
}

func TestDailyCheckFindsQuietChanges(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, func(c *Config) { c.CheckEvery = 400 * time.Millisecond })
	w.keepAll(t, s, 3)
	// A push GitHub's star list doesn't show (pushed_at unchanged).
	tip, _ := w.fx.Push("owner1/repo1", "main")
	rv := repoNamed(t, s, "owner1/repo1")
	waitFor(t, "the daily check fetched it", 20*time.Second, func() bool {
		return gitAt(t, rv.Path, "rev-parse", "HEAD") == tip
	})
}

func TestRewriteIsPreservedAndTheFolderKept(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	rv := repoNamed(t, s, "owner0/repo0")
	old := gitAt(t, rv.Path, "rev-parse", "HEAD")
	w.fx.Rewrite("owner0/repo0", "main", 0)
	w.gh.Touch(100, time.Now())
	waitFor(t, "rewrite preserved", 20*time.Second, func() bool { return repoNamed(t, s, "owner0/repo0").PreservedCount == 1 })
	rv = repoNamed(t, s, "owner0/repo0")
	if rv.FolderState != gitengine.FolderRewritten || rv.RewrittenAt.IsZero() {
		t.Errorf("folder state %q rewritten at %v", rv.FolderState, rv.RewrittenAt)
	}
	if len(rv.Preserved) != 1 || rv.Preserved[0].Kind != gitengine.KindRewritten || rv.Preserved[0].Commit != old {
		t.Errorf("preserved %+v", rv.Preserved)
	}
	if gitAt(t, rv.Path, "rev-parse", "HEAD") != old {
		t.Error("the folder must keep the old version")
	}
	if rv.Status != domain.StatusSafe {
		t.Errorf("a rewrite is nothing wrong: %s", rv.Status)
	}
	waitFor(t, "rewrite in Activity", 5*time.Second, func() bool { return hasActivity(t, s, "rewritten") })
}

func TestUnstarredReposAreKept(t *testing.T) {
	w := newWorld(t, 6, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 6)
	before := repoNamed(t, s, "owner1/repo1").Path
	w.gh.Unstar("maya-dev", 101)
	waitFor(t, "noticed as unstarred", 20*time.Second, func() bool { return counts(t, s).Unstarred == 1 })
	rv := repoNamed(t, s, "owner1/repo1")
	if rv.Status != domain.StatusSafe || rv.Path != before {
		t.Errorf("an unstarred repo stays kept and Safe: %s %s", rv.Status, rv.Path)
	}
	if !noted(t, s, "unstarred") {
		t.Error("Activity should say it's no longer starred")
	}
	if c := counts(t, s); c.ByStatus[domain.StatusGone] != 0 {
		t.Errorf("unstarred isn't gone: %+v", c)
	}
	// Starring it again needs no download.
	w.gh.Star("maya-dev", w.gh.Repo(101), time.Now())
	waitFor(t, "starred again", 20*time.Second, func() bool { return counts(t, s).Unstarred == 0 })
	if repoNamed(t, s, "owner1/repo1").Path != before {
		t.Error("starring again must not download again")
	}
}

func TestGoneFromGitHubIsConfirmedPreservedAndAnnounced(t *testing.T) {
	w := newWorld(t, 6, nil)
	s, notes := w.living(t, nil)
	w.keepAll(t, s, 6)
	w.gh.Delete(102)
	waitFor(t, "gone confirmed", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusGone] == 1 })
	rv := repoNamed(t, s, "owner2/repo2")
	if rv.GoneReason != "deleted" || rv.GoneAt.IsZero() {
		t.Errorf("gone reason %q at %v", rv.GoneReason, rv.GoneAt)
	}
	if len(rv.Preserved) == 0 || rv.Preserved[0].Kind != gitengine.KindRepoGone {
		t.Fatalf("every branch kept as a preserved version: %+v", rv.Preserved)
	}
	if got := gitAt(t, rv.Path, "rev-parse", rv.Preserved[0].PreservedRef); got != rv.Preserved[0].Commit {
		t.Errorf("preserved ref on disk %s", got)
	}
	// Two lookups an hour (here 300 ms) apart, never one.
	var lookups int
	for _, c := range w.gh.CallLog() {
		if strings.Contains(c, "/repositories/102") {
			lookups++
		}
	}
	if lookups < 2 {
		t.Errorf("gone needs two 404s, saw %d lookups", lookups)
	}
	waitFor(t, "one notification", 5*time.Second, func() bool { return len(notes.all()) == 1 })
	n := notes.all()[0]
	if strings.Contains(n[0], "owner2/repo2") || !strings.Contains(n[1], "owner2/repo2") {
		t.Errorf("the repo name goes in the body only: %q", n)
	}
	if !noted(t, s, "gone") {
		t.Error("Activity should record it")
	}
	// Frozen: no update runs for it, even when asked.
	time.Sleep(700 * time.Millisecond)
	if repoNamed(t, s, "owner2/repo2").Status != domain.StatusGone {
		t.Error("gone stays gone")
	}
	// The same repo served again resumes quietly.
	w.gh.Restore(102)
	waitFor(t, "back", 20*time.Second, func() bool { return repoNamed(t, s, "owner2/repo2").Status == domain.StatusSafe })
	// Its line is written once the whole star list is read, just after.
	waitFor(t, "back in Activity", 5*time.Second, func() bool { return hasActivity(t, s, "back") })
	if len(notes.all()) != 1 {
		t.Errorf("coming back sends no notification: %v", notes.all())
	}
}

func TestBlockedIsGoneWithGitHubsReason(t *testing.T) {
	w := newWorld(t, 6, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 6)
	w.gh.BlockRepo(103, "dmca")
	waitFor(t, "blocked", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusGone] == 1 })
	if rv := repoNamed(t, s, "owner0/repo3"); rv.GoneReason != "dmca" {
		t.Errorf("reason %q", rv.GoneReason)
	}
}

func TestSuspectListingChangesNothing(t *testing.T) {
	w := newWorld(t, 30, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 30)
	w.gh.Change(func() {
		w.gh.ListingFilter = func(_ string, stars []testsupport.FakeStar) []testsupport.FakeStar { return stars[:20] }
	})
	waitFor(t, "the suspect listing noted", 20*time.Second, func() bool { return hasActivity(t, s, "listingSuspect") })
	time.Sleep(time.Second) // several more listings
	for _, c := range w.gh.CallLog() {
		if strings.Contains(c, "/repositories/") {
			t.Fatalf("a suspect listing must not lead to lookups: %s", c)
		}
	}
	if c := counts(t, s); c.Unstarred != 0 || c.ByStatus[domain.StatusSafe] != 30 {
		t.Errorf("nothing changes: %+v", c)
	}
	n := 0
	for _, k := range activityKinds(t, s) {
		if k == "listingSuspect" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("noted once a day, not every hour: %d", n)
	}
}

func TestGitNotFoundAsksGitHub(t *testing.T) {
	w := newWorld(t, 5, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 5)
	// git can't find it, but the API still serves it: not gone (G8).
	w.fx.Remove("owner1/repo4")
	w.gh.Touch(104, time.Now())
	waitFor(t, "looked up by id", 20*time.Second, func() bool {
		return slices.ContainsFunc(w.gh.CallLog(), func(c string) bool { return strings.Contains(c, "/repositories/104") })
	})
	time.Sleep(300 * time.Millisecond)
	rv := repoNamed(t, s, "owner1/repo4")
	if rv.Status == domain.StatusGone || rv.ProblemCode != domain.CodeGitNotFound {
		t.Errorf("status %s problem %q", rv.Status, rv.ProblemCode)
	}
}

func TestRenamedRepoIsFollowed(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	folder := repoNamed(t, s, "owner0/repo0").Path
	if err := w.fx.Rename("owner0/repo0", "neworg/engine"); err != nil {
		t.Fatal(err)
	}
	w.gh.Rename(100, "neworg/engine")
	tip, _ := w.fx.Push("neworg/engine", "main")
	w.gh.Touch(100, time.Now())
	waitFor(t, "updated under its new name", 20*time.Second, func() bool {
		return gitAt(t, folder, "rev-parse", "HEAD") == tip
	})
	waitFor(t, "the sidecar renamed", 5*time.Second, func() bool {
		sc, _ := gitengine.ReadSidecar(folder)
		return sc.FullName == "neworg/engine"
	})
	rv := repoNamed(t, s, "neworg/engine")
	if rv.PreviousName != "owner0/repo0" || rv.Path != folder {
		t.Errorf("the folder keeps its name until moved: %q %q", rv.PreviousName, rv.Path)
	}
	if !noted(t, s, "renamed") {
		t.Error("Activity should say it was renamed")
	}
}

func TestRunawayRewritesAreHeld(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, func(c *Config) { c.RunawayMinBytes = 1 })
	w.keepAll(t, s, 3)
	w.fx.Rewrite("owner0/repo0", "main", 2<<20) // 2 MB of noise against a 30 KB repo
	w.gh.Touch(100, time.Now())
	waitFor(t, "held", 20*time.Second, func() bool { return repoNamed(t, s, "owner0/repo0").Hold == domain.HoldRunaway })
	rv := repoNamed(t, s, "owner0/repo0")
	if rv.Status != domain.StatusNeedsOK || rv.PreservedCount != 1 {
		t.Errorf("status %s preserved %d", rv.Status, rv.PreservedCount)
	}
	// Held: further rewrites aren't fetched.
	w.fx.Rewrite("owner0/repo0", "main", 0)
	w.gh.Touch(100, time.Now().Add(time.Second))
	time.Sleep(time.Second)
	if repoNamed(t, s, "owner0/repo0").PreservedCount != 1 {
		t.Error("a held repo isn't updated")
	}
}

func TestShortBudgetReadsRoundRobin(t *testing.T) {
	w := newWorld(t, 250, nil) // 3 pages
	w.free.Store(gb)           // downloads wait for disk, so only listings use the API
	s, _ := w.living(t, nil)
	s.LookupProfile(ctx, "maya-dev")
	waitFor(t, "estimate", 10*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	v, _ := s.vault()
	src, _ := v.db.Sources(ctx)
	// Leave room for page 1 plus one more page per listing.
	// Page 1, then budget for one more page: Remaining 6 minus the reserve.
	w.gh.Change(func() { w.gh.Limit = domain.ListingReserve + 2 })
	waitFor(t, "a round-robin reading", 10*time.Second, func() bool {
		got, _ := v.db.Source(ctx, src[0].ID)
		return got.Cursor == 3
	})
	got, _ := v.db.Source(ctx, src[0].ID)
	if got.CompleteListings != src[0].CompleteListings {
		t.Errorf("a partial reading isn't complete: %d", got.CompleteListings)
	}
}

func TestPausedWhileQuitIsNoted(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 2)
	info, _ := s.VaultInfo(ctx)
	s.Close()
	db, err := index.Open(s.indexFor(info.ID))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMeta(ctx, "last_running_at", time.Now().Add(-5*time.Hour).UTC().Format(time.RFC3339))
	db.Close()
	s2, _ := w.living(t, nil)
	if _, prob := s2.OpenLastVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	if !noted(t, s2, "pausedWhileQuit") {
		t.Errorf("Activity should say updates paused while quit: %v", activityKinds(t, s2))
	}
}

func TestSlept(t *testing.T) {
	now := time.Now()
	if slept(now.Add(-30*time.Second), now, 30*time.Second) {
		t.Error("an ordinary tick isn't a wake")
	}
	// A monotonic clock that kept counting through sleep (Windows).
	if !slept(now.Add(-2*time.Hour), now, 30*time.Second) {
		t.Error("a two-hour gap between ticks is a wake")
	}
	// Wall clock jumped ahead of the monotonic one (macOS, Linux).
	last := now.Add(-30 * time.Second)
	jumped := now.Round(0).Add(3 * time.Hour)
	if !slept(last, jumped, 30*time.Second) {
		t.Error("a wall clock three hours ahead is a wake")
	}
}

func TestAIMD(t *testing.T) {
	t0 := time.Now()
	a := newAIMD(4, 8, 5*time.Minute, t0)
	if a.limit(t0) != 4 || a.limit(t0.Add(5*time.Minute)) != 5 || a.limit(t0.Add(30*time.Minute)) != 8 {
		t.Fatal("adds one every step up to the max")
	}
	a.throttle(t0.Add(30 * time.Minute))
	if a.limit(t0.Add(31*time.Minute)) != 4 {
		t.Fatal("halves on a throttle")
	}
	a.throttle(t0)
	a.throttle(t0)
	a.throttle(t0)
	if a.limit(t0) != 1 {
		t.Fatal("never below one")
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Now()
	if d := retryAfter(0, time.Time{}, now); d < 50*time.Second || d > 70*time.Second {
		t.Errorf("first retry after about a minute: %v", d)
	}
	if d := retryAfter(99, now.Add(-time.Hour), now); d < 5*time.Hour || d > 7*time.Hour {
		t.Errorf("at most six hours: %v", d)
	}
	if d := retryAfter(99, now.Add(-25*time.Hour), now); d < 21*time.Hour {
		t.Errorf("daily once it's Can't update: %v", d)
	}
}

func TestComposeNotices(t *testing.T) {
	got := composeNotices([]notice{{kind: noticeGone, repo: "a/b"}, {kind: noticeGone, repo: "c/d"}, {kind: noticeGone, repo: "a/b"},
		{kind: noticeCantUpdate, repo: "e/f"}, {kind: noticeDisk, text: "Paused: 9 GB free."}})
	want := [][2]string{
		{"2 repos are gone from GitHub", "a/b and c/d are gone from GitHub. Your copies are kept."},
		{"A repo can't update", "e/f hasn't updated for a day. StarVault keeps trying."},
		{"StarVault paused updates", "Paused: 9 GB free."},
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if names([]string{"a", "b", "c", "d", "e"}) != "a, b and 3 more" {
		t.Error(names([]string{"a", "b", "c", "d", "e"}))
	}
	for _, tc := range []struct {
		absent, members int
		trips           bool
	}{{4, 10, false}, {5, 200, false}, {11, 200, true}, {51, 5000, true}, {50, 5000, false}} {
		if domain.BreakerTrips(tc.absent, tc.members) != tc.trips {
			t.Errorf("breaker(%d, %d) should be %v", tc.absent, tc.members, tc.trips)
		}
	}
}

func TestCantUpdateIsAnnouncedOnce(t *testing.T) {
	var offset atomic.Int64
	w := newWorld(t, 3, nil)
	s, notes := w.living(t, func(c *Config) {
		c.Now = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	})
	w.keepAll(t, s, 3)
	// git can't find it while GitHub still serves it: a lasting problem.
	w.fx.Remove("owner2/repo2")
	w.gh.Touch(102, time.Now())
	waitFor(t, "the problem recorded", 20*time.Second, func() bool {
		return repoNamed(t, s, "owner2/repo2").ProblemCode == domain.CodeGitNotFound
	})
	if repoNamed(t, s, "owner2/repo2").Status != domain.StatusSafe {
		t.Error("a fresh problem doesn't change the status yet")
	}
	offset.Store(int64(25 * time.Hour))
	waitFor(t, "Can't update", 20*time.Second, func() bool {
		return repoNamed(t, s, "owner2/repo2").Status == domain.StatusCantUpdate
	})
	waitFor(t, "a notification", 5*time.Second, func() bool {
		return slices.ContainsFunc(notes.all(), func(n [2]string) bool { return n[0] == "A repo can't update" })
	})
	waitFor(t, "Activity", 5*time.Second, func() bool { return hasActivity(t, s, "cantUpdate") })
	time.Sleep(500 * time.Millisecond)
	n := 0
	for _, m := range notes.all() {
		if m[0] == "A repo can't update" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("announced once per run of failures, got %d", n)
	}
}

func TestDiskPauseNotifiesOnce(t *testing.T) {
	w := newWorld(t, 3, nil)
	w.free.Store(10 * gb) // the margin on a 1000 GB disk is 50 GB
	s, notes := w.living(t, nil)
	s.LookupProfile(ctx, "maya-dev")
	waitFor(t, "estimate", 10*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "a notification", 10*time.Second, func() bool { return len(notes.all()) == 1 })
	time.Sleep(500 * time.Millisecond)
	if got := notes.all(); len(got) != 1 || got[0][0] != "StarVault paused updates" || !strings.Contains(got[0][1], "GB free") {
		t.Errorf("one disk notification: %q", got)
	}
}

func TestTryAgainIgnoresTheRetryWait(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	w.fx.Remove("owner2/repo2")
	w.gh.Touch(102, time.Now())
	waitFor(t, "a problem", 20*time.Second, func() bool { return repoNamed(t, s, "owner2/repo2").ProblemCode != "" })
	rv := repoNamed(t, s, "owner2/repo2")
	if rv.NextAttemptAt.Before(time.Now().Add(30 * time.Second)) {
		t.Fatalf("the retry should wait about a minute: %v", rv.NextAttemptAt)
	}
	if err := w.fx.Add(testsupport.FixtureSpec{FullName: "owner2/repo2", Commits: 2}); err != nil {
		t.Fatal(err)
	}
	if prob := s.UpdateNow(ctx, []int64{rv.ID}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "fixed by Try again", 10*time.Second, func() bool { return repoNamed(t, s, "owner2/repo2").ProblemCode == "" })
}

func TestPauseStopsUpdatesUntilResumed(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	until, prob := s.Pause(ctx, PauseHour)
	if prob != nil || until.Before(time.Now().Add(59*time.Minute)) {
		t.Fatalf("%v %v", until, prob)
	}
	if sum, _ := s.Summary(ctx); !sum.PausedUntil.Equal(until) {
		t.Errorf("summary paused until %v", sum.PausedUntil)
	}
	if st := s.Settings(); !st.PausedUntil.Equal(until) {
		t.Error("the pause is remembered across launches")
	}
	calls := len(w.gh.CallLog())
	tip, _ := w.fx.Push("owner0/repo0", "main")
	w.gh.Touch(100, time.Now())
	time.Sleep(time.Second)
	if n := len(w.gh.CallLog()); n != calls {
		t.Errorf("paused means no requests: %d more", n-calls)
	}
	if prob := s.Resume(ctx); prob != nil {
		t.Fatal(prob)
	}
	path := repoNamed(t, s, "owner0/repo0").Path
	waitFor(t, "updated after resuming", 20*time.Second, func() bool { return gitAt(t, path, "rev-parse", "HEAD") == tip })
	if _, prob := s.Pause(ctx, "forever and ever"); prob == nil {
		t.Error("unknown pauses are refused")
	}
}

func TestSwitchToGitHubsVersion(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	w.fx.Rewrite("owner0/repo0", "main", 0)
	w.gh.Touch(100, time.Now())
	waitFor(t, "rewritten", 20*time.Second, func() bool {
		return repoNamed(t, s, "owner0/repo0").FolderState == gitengine.FolderRewritten
	})
	rv := repoNamed(t, s, "owner0/repo0")
	if prob := s.SwitchToGitHubsVersion(ctx, rv.ID); prob != nil {
		t.Fatal(prob)
	}
	rv = repoNamed(t, s, "owner0/repo0")
	if rv.FolderState != "" || gitAt(t, rv.Path, "rev-parse", "HEAD") != w.fx.Head("owner0/repo0", "main") {
		t.Errorf("switched: %q", rv.FolderState)
	}
	// With changes of the user's, it refuses and keeps them.
	w.fx.Rewrite("owner0/repo0", "main", 0)
	w.gh.Touch(100, time.Now().Add(time.Second))
	waitFor(t, "rewritten again", 20*time.Second, func() bool {
		return repoNamed(t, s, "owner0/repo0").FolderState == gitengine.FolderRewritten
	})
	os.WriteFile(filepath.Join(rv.Path, "mine.txt"), []byte("mine"), 0o644)
	if prob := s.SwitchToGitHubsVersion(ctx, rv.ID); prob == nil || prob.Code != domain.CodeFolderBusy {
		t.Fatalf("must refuse a folder with changes: %v", prob)
	}
	if b, _ := os.ReadFile(filepath.Join(rv.Path, "mine.txt")); string(b) != "mine" {
		t.Error("the user's file must stay")
	}
}

func TestMoveFolderAfterRename(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	old := repoNamed(t, s, "owner0/repo0")
	w.fx.Rename("owner0/repo0", "neworg/engine")
	w.gh.Rename(100, "neworg/engine")
	waitFor(t, "renamed", 20*time.Second, func() bool { return repoNamed(t, s, "neworg/engine").PreviousName == "owner0/repo0" })
	if prob := s.MoveFolder(ctx, old.ID); prob != nil {
		t.Fatal(prob)
	}
	rv := repoNamed(t, s, "neworg/engine")
	if rv.PreviousName != "" || rv.Folder != "neworg/engine" || rv.Path != filepath.Join(w.vaultDir, "neworg", "engine") {
		t.Errorf("moved: %q %q %q", rv.PreviousName, rv.Folder, rv.Path)
	}
	if _, err := os.Stat(old.Path); !os.IsNotExist(err) {
		t.Error("the old folder should be gone")
	}
	if sc, err := gitengine.ReadSidecar(rv.Path); err != nil || sc.FullName != "neworg/engine" {
		t.Errorf("sidecar %+v %v", sc, err)
	}
	if prob := s.MoveFolder(ctx, old.ID); prob == nil {
		t.Error("moving again has nothing to do")
	}
	// It keeps updating in its new place.
	tip, _ := w.fx.Push("neworg/engine", "main")
	w.gh.Touch(100, time.Now())
	waitFor(t, "updated in the new folder", 20*time.Second, func() bool { return gitAt(t, rv.Path, "rev-parse", "HEAD") == tip })
}

func TestSettings(t *testing.T) {
	w := newWorld(t, 1, nil)
	s, notes := w.living(t, nil)
	st := s.Settings()
	if st.KeepRunning != nil || !st.Notifications || st.StartAtLogin {
		t.Fatalf("defaults %+v", st)
	}
	yes, no := true, false
	st, prob := s.UpdateSettings(SettingsPatch{KeepRunning: &yes, StartAtLogin: &yes, Notifications: &no})
	if prob != nil || st.KeepRunning == nil || !*st.KeepRunning || !st.StartAtLogin || st.Notifications {
		t.Fatalf("patched %+v %v", st, prob)
	}
	s.UpdateSettings(SettingsPatch{StartAtLogin: &no})
	s2, _ := w.living(t, nil)
	if got := s2.Settings(); got.KeepRunning == nil || got.StartAtLogin || got.Notifications {
		t.Errorf("remembered %+v", got)
	}
	s.deliver([]notice{{kind: noticeGone, repo: "a/b"}})
	if len(notes.all()) != 0 {
		t.Error("notifications off means none")
	}
}
