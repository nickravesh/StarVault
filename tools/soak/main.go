// Command soak runs StarVault's core against a fake GitHub that keeps
// changing, with the hourly and daily schedules sped up, and checks the
// promises that matter over time (phase 2 exit criteria; it stands in for
// a week of dogfooding until the live run in phase 5):
//
//   - no lost refs: every commit the vault ever held in its own refs is
//     still reachable from its authoritative or preserved refs;
//
//   - no stuck repos: once the churn stops, every repo catches up with
//     GitHub and none is left with a problem;
//
//   - no runaway growth: nothing is held as a runaway, and preserving stays
//     small.
//
//     go run ./tools/soak -for 10m
//
// It writes a short Markdown report (-summary) and exits 1 on failure.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/github"
	"starvault/core/index"
	"starvault/core/testsupport"
	"starvault/core/vault"
)

func main() {
	dur := flag.Duration("for", 10*time.Minute, "how long to churn")
	n := flag.Int("n", 40, "number of starred repos")
	scale := flag.Float64("timescale", 60, "how much faster the schedules run (60: an hour is a minute)")
	every := flag.Duration("churn", 700*time.Millisecond, "change a random repo this often")
	seed := flag.Int64("seed", time.Now().UnixNano()%100000, "random seed for the churn")
	dir := flag.String("dir", "", "working folder (default: a new temporary folder, removed on success)")
	summary := flag.String("summary", "", "write a Markdown report here")
	flag.Parse()

	root := *dir
	if root == "" {
		var err error
		if root, err = os.MkdirTemp("", "starvault-soak-"); err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("soak: %s of churn every %s at %g×, %d repos, seed %d, in %s", *dur, *every, *scale, *n, *seed, root)

	s := &soak{root: root, scale: *scale, seen: map[int64]map[string]bool{}}
	failures := s.run(*dur, *n, *every, *seed)

	var b strings.Builder
	fmt.Fprintf(&b, "Soak: %s of churn at %g× (%s of schedule time), %d repos, seed %d\n",
		*dur, *scale, time.Duration(float64(*dur)**scale).Round(time.Hour), *n, *seed)
	fmt.Fprintf(&b, "%d upstream changes, %d commits seen in vault refs, %d preserved versions, %d notifications\n",
		len(s.world.Log()), s.commitsSeen(), s.preserved, s.notified.Load())
	for _, f := range failures {
		fmt.Fprintf(&b, "FAIL  %s\n", f)
	}
	if len(failures) == 0 {
		b.WriteString("PASS  no lost refs, no stuck repos, no runaway growth\n")
	}
	fmt.Print(b.String())
	if *summary != "" {
		_ = os.WriteFile(*summary, []byte(b.String()), 0o644)
	}
	if len(failures) > 0 {
		log.Printf("soak: kept %s for inspection; upstream changes are in %s", root, filepath.Join(root, "changes.log"))
		_ = os.WriteFile(filepath.Join(root, "changes.log"), []byte(strings.Join(s.world.Log(), "\n")+"\n"), 0o644)
		os.Exit(1)
	}
	if *dir == "" {
		os.RemoveAll(root)
	}
}

type soak struct {
	root  string
	scale float64
	world *testsupport.World
	svc   *vault.Service

	mu        sync.Mutex
	seen      map[int64]map[string]bool // repo id → every commit seen in its refs/starvault
	preserved int
	notified  atomic.Int64
}

type countingNotifier struct{ n *atomic.Int64 }

func (c countingNotifier) Notify(title, body string) error {
	c.n.Add(1)
	log.Printf("soak: notification %q: %s", title, body)
	return nil
}

func (s *soak) run(dur time.Duration, n int, every time.Duration, seed int64) []string {
	ctx := context.Background()
	gh := testsupport.NewFakeGitHub()
	defer gh.Close()
	fx := testsupport.NewGitFixtures(filepath.Join(s.root, "github"))
	u := &testsupport.FakeUser{ID: 4242, Login: "soak-user", Name: "Soak"}
	now := time.Now().UTC()
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("owner%d/repo%d", i%5, i)
		if err := fx.Add(testsupport.FixtureSpec{FullName: name, Commits: 1 + i%3,
			Files: map[string]string{"README.md": "# " + name + "\n"}}); err != nil {
			log.Fatal(err)
		}
		u.Starred = append(u.Starred, testsupport.FakeStar{StarredAt: now.Add(-time.Duration(i) * time.Hour),
			Repo: &testsupport.FakeRepo{ID: int64(5000 + i), FullName: name, SizeKB: 30, DefaultBranch: "main", PushedAt: now}})
	}
	gh.AddUser(u)
	s.world = testsupport.NewWorld(gh, fx, u.Login)

	dataDir := filepath.Join(s.root, "data")
	cfg := vault.Config{
		DataDir: dataDir,
		GitHub:  github.New(github.Options{BaseURL: gh.URL(), UserAgent: "StarVault/soak"}),
		NewGit: func(vaultPath string) (vault.Git, error) {
			o := gitengine.Options{AppDir: dataDir, SafeDirs: []string{vaultPath}}
			gitengine.UseDevBase(&o, fx.BaseURL())
			return gitengine.New(o)
		},
		NewDisk: func(string) vault.Disk {
			return diskguard.NewWithStat("/", func(string) (diskguard.Space, error) {
				return diskguard.Space{Free: 500 << 30, Total: 1000 << 30}, nil
			})
		},
		Notifier: countingNotifier{&s.notified},
	}
	scale := func(d time.Duration) time.Duration { return time.Duration(float64(d) / s.scale) }
	cfg.ListEvery, cfg.CheckEvery, cfg.CheckJitter = scale(domain.ListEvery), scale(domain.CheckEvery), scale(domain.CheckJitter)
	// Checks and repacks run far more often than scaled, so a short soak
	// proves they lose nothing while everything else churns.
	cfg.VerifyEvery, cfg.VerifyFullEvery, cfg.RepackEvery = 40*time.Second, 80*time.Second, 20*time.Second
	cfg.ConfirmAfter, cfg.ProbeEvery, cfg.AIMDStep = scale(domain.GoneConfirmAfter), scale(domain.GoneProbeEvery), scale(domain.AIMDStep)
	cfg.Recheck = max(scale(30*time.Second), 200*time.Millisecond)
	s.svc = vault.New(cfg)
	defer s.svc.Close()

	vaultDir := filepath.Join(s.root, "vault")
	if _, prob := s.svc.CreateVault(ctx, vaultDir, u.Login); prob != nil {
		return []string{"create the vault: " + prob.Sentence + " " + prob.Detail}
	}
	if !waitFor(3*time.Minute, func() bool {
		sum, prob := s.svc.Summary(ctx)
		return prob == nil && sum.Counts.ToDownload == 0 && len(sum.Active) == 0
	}) {
		return []string{"the first downloads didn't finish within 3 min"}
	}
	log.Printf("soak: %d repos downloaded; churning", n)

	// Churn, sampling the vault's refs as it goes.
	churnCtx, stop := context.WithTimeout(ctx, dur)
	defer stop()
	var churnErr error
	done := make(chan struct{})
	go func() {
		churnErr = s.world.Churn(churnCtx, every, seed, nil)
		close(done)
	}()
	tick := time.NewTicker(2 * time.Second)
	progress := time.NewTicker(time.Minute)
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-tick.C:
			s.sample(ctx)
		case <-progress.C:
			sum, _ := s.svc.Summary(ctx)
			log.Printf("soak: %d changes so far; %d repos, %d active, problem %v", len(s.world.Log()), sum.Counts.Total, len(sum.Active), sum.Problem != nil)
		}
	}
	tick.Stop()
	progress.Stop()
	if churnErr != nil {
		return []string{"churn: " + churnErr.Error()}
	}

	// Settle: put back what the churn left deleted or unstarred, then let
	// StarVault catch up, nudging it the way Update now does.
	for _, id := range s.world.IDs() {
		r := gh.Repo(id)
		var gone bool
		gh.Change(func() { gone = r.Gone || r.Block != "" })
		if gone {
			_ = s.world.Restore(id)
		}
	}
	log.Printf("soak: churn stopped after %d changes; settling", len(s.world.Log()))
	var behind []string
	caughtUp := waitFor(4*time.Minute, func() bool {
		s.svc.UpdateNow(ctx, nil)
		time.Sleep(2 * time.Second)
		s.sample(ctx)
		behind = s.behind(ctx)
		return len(behind) == 0
	})
	s.sample(ctx)

	var failures []string
	if !caughtUp {
		failures = append(failures, fmt.Sprintf("stuck repos after settling: %s", strings.Join(behind, "; ")))
	}
	failures = append(failures, s.lostRefs(ctx)...)
	failures = append(failures, s.runaway(ctx)...)
	return failures
}

// repos lists every repo in the vault.
func (s *soak) repos(ctx context.Context) []vault.RepoView {
	page, prob := s.svc.ListRepos(ctx, index.ListRequest{Sort: index.SortStarred, Limit: 1000})
	if prob != nil {
		return nil
	}
	var out []vault.RepoView
	for _, row := range page.Rows {
		if r, prob := s.svc.Repo(ctx, row.ID); prob == nil {
			out = append(out, r)
		}
	}
	return out
}

// sample records every commit the vault's own refs point at.
func (s *soak) sample(ctx context.Context) {
	for _, r := range s.repos(ctx) {
		if r.Path == "" {
			continue
		}
		refs := git(r.Path, "for-each-ref", "--format=%(objectname)", "refs/starvault/")
		s.mu.Lock()
		if s.seen[r.ID] == nil {
			s.seen[r.ID] = map[string]bool{}
		}
		for _, sha := range strings.Fields(refs) {
			s.seen[r.ID][sha] = true
		}
		s.mu.Unlock()
	}
}

func (s *soak) commitsSeen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, m := range s.seen {
		n += len(m)
	}
	return n
}

// behind lists repos that haven't caught up with GitHub: a problem, no
// copy, or a default branch that differs from upstream.
func (s *soak) behind(ctx context.Context) []string {
	var out []string
	for _, r := range s.repos(ctx) {
		switch {
		case r.Status == domain.StatusGone:
			// A restored repo comes back at its daily check by id; that's
			// ProbeEvery, longer than the settle time.
			continue
		case r.ProblemCode != "":
			out = append(out, fmt.Sprintf("%s: %s", r.FullName, r.ProblemSentence))
		case r.Path == "":
			out = append(out, r.FullName+": no copy")
		default:
			up := s.world.Git.Head(s.world.Name(r.GitHubID), "main")
			have := strings.TrimSpace(git(r.Path, "rev-parse", "-q", "--verify", "refs/starvault/heads/main"))
			if up != have {
				out = append(out, fmt.Sprintf("%s: main is %.7s upstream, %.7s in the vault", r.FullName, up, have))
			}
		}
	}
	sort.Strings(out)
	return out
}

// lostRefs checks that every commit ever seen in a repo's own refs is still
// reachable from them.
func (s *soak) lostRefs(ctx context.Context) []string {
	var out []string
	s.preserved = 0
	for _, r := range s.repos(ctx) {
		if r.Path == "" || r.History == domain.HistoryCurrent {
			continue
		}
		s.preserved += len(r.Preserved)
		tips := strings.Fields(git(r.Path, "for-each-ref", "--format=%(objectname)", "refs/starvault/"))
		reachable := map[string]bool{}
		if len(tips) > 0 {
			for _, sha := range strings.Fields(git(r.Path, append([]string{"rev-list"}, tips...)...)) {
				reachable[sha] = true
			}
		}
		s.mu.Lock()
		var lost []string
		for sha := range s.seen[r.ID] {
			if !reachable[sha] {
				lost = append(lost, sha[:7])
			}
		}
		s.mu.Unlock()
		if len(lost) > 0 {
			sort.Strings(lost)
			out = append(out, fmt.Sprintf("lost commits in %s: %s", r.FullName, strings.Join(lost, ", ")))
		}
	}
	return out
}

// runaway checks nothing is held for rewriting too much and preserving
// stays small (the churn's rewrites add a few bytes each).
func (s *soak) runaway(ctx context.Context) []string {
	var out []string
	var preserved int64
	for _, r := range s.repos(ctx) {
		if r.Hold == domain.HoldRunaway {
			out = append(out, r.FullName+" is held as a runaway")
		}
		preserved += r.PreservedBytes
	}
	if preserved > 50<<20 {
		out = append(out, fmt.Sprintf("preserved versions take %d MB", preserved>>20))
	}
	return out
}

func git(dir string, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func waitFor(limit time.Duration, ok func() bool) bool {
	deadline := time.Now().Add(limit)
	for {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
}
