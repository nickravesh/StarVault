package localapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/vault"
)

// fakeApp answers like vault.Service.
type fakeApp struct {
	open    bool
	added   string
	history domain.History
	hold    chan struct{} // AddNamed waits for its caller to go away
	left    chan struct{}
}

func (a *fakeApp) HasVault() bool { return a.open }

func (a *fakeApp) Summary(context.Context) (vault.Summary, *domain.Problem) {
	return vault.Summary{Vault: vault.VaultInfo{Path: "/v"}, Offline: true, Active: []int64{1, 2}}, nil
}

func (a *fakeApp) AddNamed(ctx context.Context, text string, history domain.History) (vault.NamedResult, *domain.Problem) {
	if a.hold != nil {
		close(a.hold)
		<-ctx.Done()
		close(a.left)
	}
	a.added, a.history = text, history
	return vault.NamedResult{Added: []string{"a/b"}, Problems: []vault.RepoCandidate{{Input: "x/y", Problem: domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeInput, "No.", "")}}}, nil
}

func (a *fakeApp) UpdateNamed(_ context.Context, repos []string) ([]string, *domain.Problem) {
	if len(repos) == 1 {
		return nil, domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeInput, repos[0]+" isn't in your vault.", "")
	}
	return repos, nil
}

// shortDir is a folder whose path a socket can have.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "sv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func TestLocalAPI(t *testing.T) {
	ctx := context.Background()
	long := filepath.Join(shortDir(t), strings.Repeat("long", 30))
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"short path": shortDir(t), "long path": long} {
		t.Run(name, func(t *testing.T) {
			if _, err := Dial(dir); !errors.Is(err, ErrNotRunning) {
				t.Fatalf("nothing runs: %v", err)
			}
			app := &fakeApp{}
			s, err := Serve(dir, app, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Serve(dir, app, nil); err == nil {
				t.Error("two apps answer in one data folder")
			}
			c, err := Dial(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if st, prob := c.Status(ctx); prob != nil || st.Vault != "" || st.Version != domain.Version {
				t.Errorf("without a vault: %+v, %v", st, prob)
			}
			app.open = true
			if st, prob := c.Status(ctx); prob != nil || st.Vault != "/v" || !st.Offline || st.Running != 2 {
				t.Errorf("status: %+v, %v", st, prob)
			}
			res, prob := c.Add(ctx, AddRequest{Text: "a/b\nx/y", History: domain.HistoryFull})
			if prob != nil || app.added != "a/b\nx/y" || app.history != domain.HistoryFull || len(res.Added) != 1 ||
				len(res.Problems) != 1 || res.Problems[0].Problem.Code != domain.CodeRepoNotFound {
				t.Errorf("add: %+v, %v", res, prob)
			}
			if up, prob := c.Update(ctx, UpdateRequest{Repos: []string{"a/b", "c/d"}}); prob != nil || len(up.Repos) != 2 {
				t.Errorf("update: %+v, %v", up, prob)
			}
			if _, prob := c.Update(ctx, UpdateRequest{Repos: []string{"no/no"}}); prob == nil || prob.Code != domain.CodeRepoNotFound {
				t.Errorf("a problem should arrive whole: %v", prob)
			}
			if _, prob := c.Add(ctx, AddRequest{Text: strings.Repeat("x", maxRequest)}); prob == nil {
				t.Error("a huge request was read")
			}
			if err := s.Close(); err != nil {
				t.Error(err)
			}
			if _, err := Dial(dir); !errors.Is(err, ErrNotRunning) {
				t.Errorf("after closing: %v", err)
			}
			if left, _ := os.ReadDir(dir); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

// TestSocketIsTheUsersOwn: nobody else on the computer can connect.
func TestSocketIsTheUsersOwn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the data folder's own permissions apply")
	}
	long := filepath.Join(shortDir(t), strings.Repeat("long", 30))
	os.Mkdir(long, 0o700)
	for _, dir := range []string{shortDir(t), long} {
		s, err := Serve(dir, &fakeApp{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, socketName)
		if b, err := os.ReadFile(filepath.Join(dir, pointerName)); err == nil {
			path = string(b)
		}
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 || st.Mode()&os.ModeSocket == 0 {
			t.Errorf("socket: %v, %v", st, err)
		}
		if st, err := os.Stat(filepath.Dir(path)); err != nil || st.Mode().Perm() != 0o700 {
			t.Errorf("its folder: %v, %v", st, err)
		}
		s.Close()
	}
}

// TestSocketLeftByACrash is taken over by the next start.
func TestSocketLeftByACrash(t *testing.T) {
	dir := shortDir(t)
	l, err := net.Listen("unix", filepath.Join(dir, socketName))
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	if _, err := Dial(dir); !errors.Is(err, ErrNotRunning) {
		t.Errorf("nothing answers: %v", err)
	}
	s, err := Serve(dir, &fakeApp{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if c, err := Dial(dir); err != nil {
		t.Error(err)
	} else {
		c.Close()
	}
}

// TestCallerLeaves: ⌃C in the terminal stops what the app does for it.
func TestCallerLeaves(t *testing.T) {
	dir := shortDir(t)
	app := &fakeApp{hold: make(chan struct{}), left: make(chan struct{})}
	s, err := Serve(dir, app, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := Dial(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-app.hold; cancel() }()
	if _, prob := c.Add(ctx, AddRequest{Text: "a/b"}); prob == nil {
		t.Error("a given up request worked")
	}
	select {
	case <-app.left:
	case <-time.After(10 * time.Second):
		t.Error("the app went on for a caller that left")
	}
}

// TestOtherVersion: an answer that isn't ours is a problem, not a crash.
func TestOtherVersion(t *testing.T) {
	dir := shortDir(t)
	l, err := net.Listen("unix", filepath.Join(dir, socketName))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.NotFoundHandler()}
	go srv.Serve(l)
	defer srv.Close()
	c, err := Dial(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, prob := c.Status(context.Background()); prob == nil || !strings.Contains(prob.Sentence, "another version") {
		t.Errorf("%v", prob)
	}
}
