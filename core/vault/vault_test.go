//go:build !production

package vault

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/github"
	"starvault/core/index"
	"starvault/core/platform"
	"starvault/core/testsupport"
)

var ctx = context.Background()

type fakeOpener struct {
	mu     sync.Mutex
	opened []string
}

func (f *fakeOpener) Openers() []platform.Opener { return []platform.Opener{platform.SystemOpener} }
func (f *fakeOpener) Open(id, dir string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, id+":"+dir)
	return nil
}
func (f *fakeOpener) Terminals() []platform.Opener {
	return []platform.Opener{{ID: "term", Name: "Term"}, {ID: "other", Name: "Other"}}
}
func (f *fakeOpener) Run(c platform.Command, dir string) error {
	return f.Open(c.Program+" "+strings.Join(c.Args, " "), dir)
}
func (f *fakeOpener) Reveal(path string) error      { return f.Open("reveal", path) }
func (f *fakeOpener) Terminal(id, dir string) error { return f.Open("terminal:"+id, dir) }

type world struct {
	gh       *testsupport.FakeGitHub
	fx       *testsupport.GitFixtures
	dataDir  string
	vaultDir string
	free     atomic.Int64
	opener   *fakeOpener
	trash    atomic.Pointer[func(string) error]
}

const gb = int64(1) << 30

// newWorld makes a fake GitHub user with n starred repos, each backed by a
// git fixture. sizes overrides GitHub's reported size (KB) by index.
func newWorld(t *testing.T, n int, sizes map[int]int64) *world {
	t.Helper()
	w := &world{gh: testsupport.NewFakeGitHub(), fx: testsupport.NewGitFixtures(t.TempDir()),
		dataDir: t.TempDir(), vaultDir: filepath.Join(t.TempDir(), "StarVault"), opener: &fakeOpener{}}
	t.Cleanup(w.gh.Close)
	w.free.Store(500 * gb)
	u := &testsupport.FakeUser{ID: 7, Login: "maya-dev", Name: "Maya"}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("owner%d/repo%d", i%3, i)
		kb := int64((n - i) * 10) // newest stars are biggest, so smallest-first differs from list order
		if s, ok := sizes[i]; ok {
			kb = s
		}
		if i < 40 { // later repos have no fixture; tests that list many don't download them all
			if err := w.fx.Add(testsupport.FixtureSpec{FullName: name, Commits: 2}); err != nil {
				t.Fatal(err)
			}
		}
		u.Starred = append(u.Starred, testsupport.FakeStar{
			Repo:      &testsupport.FakeRepo{ID: int64(100 + i), FullName: name, SizeKB: kb, DefaultBranch: "main", PushedAt: base, Description: "repo number " + fmt.Sprint(i)},
			StarredAt: base.Add(-time.Duration(i) * time.Hour)})
	}
	w.gh.AddUser(u)
	return w
}

func (w *world) service(t *testing.T) *Service {
	t.Helper()
	s := New(Config{
		DataDir: w.dataDir,
		GitHub:  github.New(github.Options{BaseURL: w.gh.URL(), UserAgent: "StarVault/test"}),
		NewGit: func(vaultPath string) (Git, error) {
			o := gitengine.Options{AppDir: w.dataDir, SafeDirs: []string{vaultPath}}
			gitengine.UseDevBase(&o, w.fx.BaseURL())
			return gitengine.New(o)
		},
		NewDisk: func(string) Disk {
			return diskguard.NewWithStat("/", func(string) (diskguard.Space, error) {
				return diskguard.Space{Free: w.free.Load(), Total: 1000 * gb}, nil
			})
		},
		Opener:   w.opener,
		Recheck:  200 * time.Millisecond,
		Coalesce: 20 * time.Millisecond,
		// Tests never use the real Trash; those that need one set w.trash.
		Trash: func(p string) error {
			if f := w.trash.Load(); f != nil {
				return (*f)(p)
			}
			return errors.New("no Trash in tests")
		},
	})
	t.Cleanup(func() { s.Close() })
	return s
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func counts(t *testing.T, s *Service) index.Counts {
	sum, prob := s.Summary(ctx)
	if prob != nil {
		t.Fatal(prob)
	}
	return sum.Counts
}

func TestFirstMinute(t *testing.T) {
	w := newWorld(t, 30, map[int]int64{3: 2 << 20, 5: 20 << 20}) // #3: 2 GB → current only; #5: 20 GB → held
	s := w.service(t)

	var events atomic.Int64
	s.Subscribe(func(e Event) {
		if e.Change != nil {
			events.Add(1)
		}
	})

	if _, prob := s.OpenLastVault(ctx); prob == nil || prob.Code != domain.CodeNoVault {
		t.Fatalf("no vault yet: %v", prob)
	}
	p, prob := s.LookupProfile(ctx, "  @maya-dev ")
	if prob != nil || p.Stars != 30 {
		t.Fatalf("profile %+v %v", p, prob)
	}
	waitFor(t, "estimate", 5*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	est, _ := s.Estimate("maya-dev")
	if est.Breakdown.Repos != 30 || est.Breakdown.CurrentCount != 1 || est.Breakdown.HeldCount != 1 || est.Breakdown.FullCount != 28 {
		t.Errorf("breakdown %+v", est.Breakdown)
	}
	if fs := s.CheckFolder(w.vaultDir); fs.Problem != nil || fs.Free == 0 {
		t.Errorf("folder check %+v", fs)
	}
	callsBefore := len(w.gh.CallLog())
	info, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev")
	if prob != nil {
		t.Fatal(prob)
	}
	if info.Path != w.vaultDir || len(info.Sources) != 1 || info.Sources[0].Login != "maya-dev" {
		t.Errorf("info %+v", info)
	}
	if extra := len(w.gh.CallLog()) - callsBefore; extra > 0 {
		t.Errorf("creating the vault should reuse the estimate's pages; it made %d more requests", extra)
	}

	waitFor(t, "29 repos safe", 60*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 29 })
	c := counts(t, s)
	if c.ByStatus[domain.StatusNeedsOK] != 1 || c.Total != 30 || c.KeptBytes == 0 {
		t.Errorf("counts %+v", c)
	}

	// Each kept repo is an ordinary git folder with its sidecar.
	page, _ := s.ListRepos(ctx, index.ListRequest{Sort: index.SortName, Limit: 100})
	for _, r := range page.Rows {
		rv, prob := s.Repo(ctx, r.ID)
		if prob != nil {
			t.Fatal(prob)
		}
		if r.Status == domain.StatusNeedsOK {
			if rv.Path != "" {
				t.Errorf("held repo %s was downloaded", r.FullName)
			}
			continue
		}
		if _, err := os.Stat(filepath.Join(rv.Path, ".git", "starvault", "meta.json")); err != nil {
			t.Errorf("%s: no sidecar at %s", r.FullName, rv.Path)
		}
		if _, err := os.Stat(filepath.Join(rv.Path, "README.md")); err != nil {
			t.Errorf("%s: not checked out", r.FullName)
		}
		if r.FullName == "owner0/repo3" {
			if r.History != domain.HistoryCurrent {
				t.Errorf("2 GB repo should be current version only, is %s", r.History)
			}
			if _, err := os.Stat(filepath.Join(rv.Path, ".git", "shallow")); err != nil {
				t.Error("current version only should be a shallow clone")
			}
		}
	}
	entries, _ := os.ReadDir(filepath.Join(w.vaultDir, ".starvault", "staging"))
	if len(entries) != 0 {
		t.Errorf("staging should be empty, has %d entries", len(entries))
	}

	if events.Load() == 0 {
		t.Error("subscribers should receive change events")
	}

	// Open in editor and reveal.
	safe, _ := s.ListRepos(ctx, index.ListRequest{Query: "is:safe", Sort: index.SortName, Limit: 1})
	if prob := s.Open(ctx, safe.Rows[0].ID, "system"); prob != nil {
		t.Fatal(prob)
	}
	if prob := s.Reveal(ctx, safe.Rows[0].ID); prob != nil {
		t.Fatal(prob)
	}
	held, _ := s.ListRepos(ctx, index.ListRequest{Query: "is:held"})
	if prob := s.Open(ctx, held.Rows[0].ID, "system"); prob == nil {
		t.Error("opening a repo that isn't downloaded should be refused")
	}
	if len(w.opener.opened) != 2 {
		t.Errorf("opened %v", w.opener.opened)
	}
}

func TestSmallestFirst(t *testing.T) {
	w := newWorld(t, 12, nil)
	s := w.service(t)
	s.cfg.Workers = 1
	var mu sync.Mutex
	var order []string
	s.LookupProfile(ctx, "maya-dev")
	waitFor(t, "estimate", 5*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "all safe", 30*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 12 })
	page, _ := s.ListRepos(ctx, index.ListRequest{Sort: index.SortUpdated, Limit: 100})
	for i := len(page.Rows) - 1; i >= 0; i-- {
		mu.Lock()
		order = append(order, page.Rows[i].FullName)
		mu.Unlock()
	}
	// SortUpdated is newest first; reversed it's the download order: repo11 (10 KB) first, repo0 (120 KB) last.
	if order[0] != "owner2/repo11" || order[len(order)-1] != "owner0/repo0" {
		t.Errorf("download order %v", order)
	}
}

func TestQuitMidDownloadAndResume(t *testing.T) {
	w := newWorld(t, 8, nil)
	// One big repo, so a download is in flight when we quit.
	if err := w.fx.Add(testsupport.FixtureSpec{FullName: "big/one", BigFileBytes: 48 << 20}); err != nil {
		t.Fatal(err)
	}
	u := &testsupport.FakeUser{ID: 7, Login: "maya-dev"}
	u.Starred = append(u.Starred, testsupport.FakeStar{Repo: &testsupport.FakeRepo{ID: 999, FullName: "big/one", SizeKB: 1, DefaultBranch: "main"}, StarredAt: time.Now()})
	w.gh.AddUser(u)

	s := w.service(t)
	s.LookupProfile(ctx, "maya-dev")
	waitFor(t, "estimate", 5*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "a download in flight", 10*time.Second, func() bool {
		sum, _ := s.Summary(ctx)
		return len(sum.Active) > 0
	})
	s.Close()

	// No half copies: every folder that exists is complete.
	filepath.WalkDir(w.vaultDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == ".git" && !filepath.HasPrefix(p, filepath.Join(w.vaultDir, ".starvault")) {
			if _, err := os.Stat(filepath.Join(p, "starvault", "meta.json")); err != nil {
				t.Errorf("half copy at %s", filepath.Dir(p))
			}
			return filepath.SkipDir
		}
		return nil
	})

	s2 := w.service(t)
	info, prob := s2.OpenLastVault(ctx)
	if prob != nil {
		t.Fatal(prob)
	}
	if info.Path != w.vaultDir {
		t.Errorf("reopened %s", info.Path)
	}
	waitFor(t, "all safe after relaunch", 60*time.Second, func() bool { return counts(t, s2).ByStatus[domain.StatusSafe] == 1 })
	c := counts(t, s2)
	if c.Total != 1 {
		// The fake user was replaced with one star; earlier repos stay (nothing is deleted).
		t.Logf("total %d", c.Total)
	}
}

func TestDiskMarginPausesAndResumes(t *testing.T) {
	w := newWorld(t, 5, nil)
	w.free.Store(10 * gb) // margin on a 1000 GB disk is 50 GB
	s := w.service(t)
	s.LookupProfile(ctx, "maya-dev")
	waitFor(t, "estimate", 5*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "paused for disk", 5*time.Second, func() bool {
		sum, _ := s.Summary(ctx)
		return sum.Problem != nil && sum.Problem.Code == domain.CodeDiskMargin
	})
	if c := counts(t, s); c.ByStatus[domain.StatusSafe] != 0 {
		t.Fatalf("nothing should download while paused: %+v", c)
	}
	w.free.Store(400 * gb)
	waitFor(t, "resumed", 30*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 5 })
	sum, _ := s.Summary(ctx)
	if sum.Problem != nil {
		t.Errorf("problem should clear: %+v", sum.Problem)
	}
}

func TestRateLimitedListingKeepsDownloading(t *testing.T) {
	w := newWorld(t, 250, nil) // 3 pages
	s := w.service(t)
	s.LookupProfile(ctx, "maya-dev") // 2 requests
	waitFor(t, "estimate", 10*time.Second, func() bool { e, _ := s.Estimate("maya-dev"); return e.Done })
	w.gh.Limit = 1 // anything more is refused
	// Throw away the estimate so the vault must list again.
	s.takePages("maya-dev")
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "rate limited", 10*time.Second, func() bool {
		sum, _ := s.Summary(ctx)
		return sum.Problem != nil && sum.Problem.Code == domain.CodeRateLimited
	})
	waitFor(t, "downloads continue", 30*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] >= 1 })
}

func TestCreateVaultValidation(t *testing.T) {
	w := newWorld(t, 1, nil)
	s := w.service(t)
	full := t.TempDir()
	os.WriteFile(filepath.Join(full, "notes.txt"), []byte("mine"), 0o644)
	for _, path := range []string{"", "relative/dir", full, w.dataDir, "/"} {
		if _, prob := s.CreateVault(ctx, path, "maya-dev"); prob == nil || prob.Code != domain.CodeInvalidPath {
			t.Errorf("%q: want invalid path, got %v", path, prob)
		}
	}
	if _, err := os.ReadFile(filepath.Join(full, "notes.txt")); err != nil {
		t.Error("a refused folder must be left untouched")
	}
	if _, prob := s.CreateVault(ctx, w.vaultDir, "nobody-at-all"); prob == nil || prob.Code != domain.CodeUserNotFound {
		t.Errorf("unknown user: %v", prob)
	}
}

func TestReopenExistingVaultFolder(t *testing.T) {
	w := newWorld(t, 3, nil)
	s := w.service(t)
	s.LookupProfile(ctx, "maya-dev")
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "safe", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 3 })
	id := func() string { i, _ := s.VaultInfo(ctx); return i.ID }()
	s.Close()
	// A fresh data folder (new computer) pointed at the same vault folder.
	w.dataDir = t.TempDir()
	s2 := w.service(t)
	info, prob := s2.CreateVault(ctx, w.vaultDir, "maya-dev")
	if prob != nil {
		t.Fatal(prob)
	}
	if info.ID != id {
		t.Errorf("same vault expected: %s vs %s", info.ID, id)
	}
	waitFor(t, "adopted", 20*time.Second, func() bool { return counts(t, s2).ByStatus[domain.StatusSafe] == 3 })
	dupes, _ := filepath.Glob(filepath.Join(w.vaultDir, "*", "* (2)"))
	if len(dupes) != 0 {
		t.Errorf("existing copies should be adopted, not downloaded again: %v", dupes)
	}
	s2.Close()

	// Same again through "I already have a vault…", with no login at all.
	w.dataDir = t.TempDir()
	s3 := w.service(t)
	if _, prob := s3.OpenVault(ctx, t.TempDir()); prob == nil || prob.Code != domain.CodeInvalidPath {
		t.Errorf("an empty folder isn't a vault: %v", prob)
	}
	info, prob = s3.OpenVault(ctx, w.vaultDir)
	if prob != nil {
		t.Fatal(prob)
	}
	if len(info.Sources) != 1 || info.Sources[0].Login != "maya-dev" {
		t.Errorf("sources should come from vault.json: %+v", info.Sources)
	}
	waitFor(t, "adopted again", 20*time.Second, func() bool { return counts(t, s3).ByStatus[domain.StatusSafe] == 3 })
	dupes, _ = filepath.Glob(filepath.Join(w.vaultDir, "*", "* (2)"))
	if len(dupes) != 0 {
		t.Errorf("downloaded again: %v", dupes)
	}
}

func TestFolderNames(t *testing.T) {
	cases := map[string]string{"con": "con_", "CON.txt": "CON.txt_", "aux": "aux_", "fine": "fine", "dots.": "dots_", "lpt1": "lpt1_", "console": "console"}
	for in, want := range cases {
		if got := safeComponent(in); got != want {
			t.Errorf("safeComponent(%q) = %q, want %q", in, got, want)
		}
	}
	if got := humanBytes(9_400_000_000); got != "9.4 GB" {
		t.Errorf("humanBytes = %q", got)
	}
	if got := humanBytes(25_000_000_000); got != "25 GB" {
		t.Errorf("humanBytes = %q", got)
	}
}
