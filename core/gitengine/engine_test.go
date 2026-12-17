//go:build !production

package gitengine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/testsupport"
)

func setup(t *testing.T) (*Engine, *testsupport.GitFixtures) {
	t.Helper()
	fx := testsupport.NewGitFixtures(t.TempDir())
	o := Options{AppDir: t.TempDir()}
	UseDevBase(&o, fx.BaseURL())
	e, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return e, fx
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestFullClone(t *testing.T) {
	e, fx := setup(t)
	if err := fx.Add(testsupport.FixtureSpec{FullName: "charm/tea", Commits: 3, Branches: []string{"dev", "feature/x"}, Tags: []string{"v1.0.0"},
		Files: map[string]string{"README.md": "hi", "src/main.go": "package main"}}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "staging", "1")
	var phases []string
	res, err := e.Clone(context.Background(), CloneRequest{FullName: "charm/tea", History: domain.HistoryFull, Dir: dir,
		Progress: func(p Progress) { phases = append(phases, p.Phase) },
		Room:     func(n int64) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Empty || res.DefaultBranch != "main" || res.Files != 3 || res.TreeBytes == 0 || len(res.Head) != 40 {
		t.Errorf("result %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "main.go")); err != nil {
		t.Error("working files not checked out")
	}
	if n := gitOut(t, dir, "rev-list", "--count", "HEAD"); n != "3" {
		t.Errorf("full history should have 3 commits, has %s", n)
	}
	refs := gitOut(t, dir, "for-each-ref", "--format=%(refname)", "refs/starvault/")
	for _, want := range []string{"refs/starvault/heads/main", "refs/starvault/heads/dev", "refs/starvault/heads/feature/x", "refs/starvault/tags/v1.0.0"} {
		if !strings.Contains(refs, want) {
			t.Errorf("baseline ref %s missing from:\n%s", want, refs)
		}
	}
	if strings.Contains(refs, "HEAD") {
		t.Error("origin/HEAD must not become an authoritative ref")
	}
	if len(phases) == 0 || phases[len(phases)-1] != "checkout" {
		t.Errorf("progress phases %v", phases)
	}
	if err := WriteSidecar(dir, Sidecar{GitHubID: 1, FullName: "charm/tea", History: domain.HistoryFull, KeptAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "starvault", "meta.json")); err != nil {
		t.Error("sidecar missing")
	}
	if n, _ := DiskUsage(dir); n == 0 {
		t.Error("disk usage should be measured")
	}
}

func TestCurrentVersionOnly(t *testing.T) {
	e, fx := setup(t)
	fx.Add(testsupport.FixtureSpec{FullName: "big/mono", Commits: 5, Branches: []string{"other"}, Tags: []string{"v2"}})
	dir := filepath.Join(t.TempDir(), "s")
	if _, err := e.Clone(context.Background(), CloneRequest{FullName: "big/mono", History: domain.HistoryCurrent, Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if n := gitOut(t, dir, "rev-list", "--count", "HEAD"); n != "1" {
		t.Errorf("current version only should have 1 commit, has %s", n)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "shallow")); err != nil {
		t.Error("expected a shallow repo")
	}
	if refs := gitOut(t, dir, "for-each-ref", "--format=%(refname)", "refs/starvault/heads/"); refs != "refs/starvault/heads/main" {
		t.Errorf("single branch baseline, got %q", refs)
	}
}

func TestEmptyRepo(t *testing.T) {
	e, fx := setup(t)
	fx.Add(testsupport.FixtureSpec{FullName: "new/empty", Empty: true})
	dir := filepath.Join(t.TempDir(), "s")
	res, err := e.Clone(context.Background(), CloneRequest{FullName: "new/empty", History: domain.HistoryFull, Dir: dir})
	if err != nil || !res.Empty {
		t.Fatalf("empty repo should be kept as is: %+v %v", res, err)
	}
}

func TestNoRoomStopsBeforeCheckout(t *testing.T) {
	e, fx := setup(t)
	fx.Add(testsupport.FixtureSpec{FullName: "x/y", BigFileBytes: 200_000})
	dir := filepath.Join(t.TempDir(), "s")
	stop := errors.New("no room")
	_, err := e.Clone(context.Background(), CloneRequest{FullName: "x/y", History: domain.HistoryFull, Dir: dir,
		Room: func(n int64) error {
			if n < 200_000 {
				t.Errorf("tree size %d too small", n)
			}
			return stop
		}})
	if !errors.Is(err, stop) {
		t.Fatalf("want the room error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "big.bin")); err == nil {
		t.Error("nothing should be checked out when there's no room")
	}
}

func TestFsckRejectsDotGit(t *testing.T) {
	e, fx := setup(t)
	if err := fx.Add(testsupport.FixtureSpec{FullName: "evil/repo", DotGitAttack: true}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "s")
	_, err := e.Clone(context.Background(), CloneRequest{FullName: "evil/repo", History: domain.HistoryFull, Dir: dir})
	var p *domain.Problem
	if !errors.As(err, &p) || p.Code != domain.CodeGitFailed {
		t.Fatalf("a tree with .git must be refused, got %v", err)
	}
	if !strings.Contains(p.Sentence, "unsafe") {
		t.Errorf("sentence %q", p.Sentence)
	}
}

// Confirms K7: old commits with legacy problems (here a bad timezone and a
// missing space before the date) still download, while fsck stays on for
// the security checks (TestFsckRejectsDotGit).
func TestLegacyCommitsStillDownload(t *testing.T) {
	e, fx := setup(t)
	if err := fx.Add(testsupport.FixtureSpec{FullName: "old/repo", Commits: 1}); err != nil {
		t.Fatal(err)
	}
	bare := fx.Bare("old/repo")
	parent := fx.Head("old/repo", "main")
	tree := strings.TrimSpace(gitOut(t, bare, "rev-parse", parent+"^{tree}"))
	raw := "tree " + tree + "\nparent " + parent +
		"\nauthor Old Timer <old@example.com>1104537600 +12345\ncommitter Old Timer <old@example.com> 1104537600 +12345\n\nfrom 2005\n"
	cmd := exec.Command("git", "-C", bare, "hash-object", "-t", "commit", "--literally", "-w", "--stdin")
	cmd.Stdin = strings.NewReader(raw)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	legacy := strings.TrimSpace(string(out))
	gitOut(t, bare, "update-ref", "refs/heads/main", legacy)
	if fsck, err := exec.Command("git", "-C", bare, "fsck", "--strict").CombinedOutput(); err == nil || !strings.Contains(string(fsck), "missingSpaceBeforeDate") {
		t.Fatalf("the fixture must have a legacy problem; fsck said %s", fsck)
	}

	dir := filepath.Join(t.TempDir(), "s")
	if _, err := e.Clone(context.Background(), CloneRequest{FullName: "old/repo", History: domain.HistoryFull, Dir: dir}); err != nil {
		t.Fatalf("a legacy commit must download: %v", err)
	}
	if got := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD")); got != legacy {
		t.Errorf("HEAD %s, want the legacy commit %s", got, legacy)
	}
}

func TestMissingRepo(t *testing.T) {
	e, _ := setup(t)
	_, err := e.Clone(context.Background(), CloneRequest{FullName: "no/such", History: domain.HistoryFull, Dir: filepath.Join(t.TempDir(), "s")})
	var p *domain.Problem
	if !errors.As(err, &p) || p.Code != domain.CodeGitNotFound {
		t.Fatalf("got %v", err)
	}
}

func TestCancelKillsClone(t *testing.T) {
	e, fx := setup(t)
	fx.Add(testsupport.FixtureSpec{FullName: "slow/big", BigFileBytes: 64 << 20})
	dir := filepath.Join(t.TempDir(), "s")
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 1)
	done := make(chan error)
	go func() {
		_, err := e.Clone(ctx, CloneRequest{FullName: "slow/big", History: domain.HistoryFull, Dir: dir,
			Progress: func(Progress) {
				select {
				case started <- struct{}{}:
				default:
				}
			}})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(20 * time.Second):
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Log("clone finished before cancel; nothing to check")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel didn't stop git")
	}
	// After cancelling, git and its helpers are gone: the staging folder can
	// be removed and stays removed.
	os.RemoveAll(dir)
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(dir); err == nil {
		t.Error("something kept writing into the staging folder after cancel")
	}
}

func TestHardeningOverridesRepoConfig(t *testing.T) {
	e, fx := setup(t)
	fx.Add(testsupport.FixtureSpec{FullName: "a/b"})
	dir := filepath.Join(t.TempDir(), "s")
	if _, err := e.Clone(context.Background(), CloneRequest{FullName: "a/b", History: domain.HistoryFull, Dir: dir}); err != nil {
		t.Fatal(err)
	}
	// A hostile .git/config tries to run a command through fsmonitor and a hook.
	// Forward slashes: a Windows path's backslashes are escapes to git config.
	marker := filepath.Join(t.TempDir(), "pwned")
	touch := `"touch ` + filepath.ToSlash(marker) + `"`
	cfg := "[core]\n\tfsmonitor = " + touch + "\n\tpager = " + touch + "\n"
	f, _ := os.OpenFile(filepath.Join(dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(cfg)
	f.Close()
	os.MkdirAll(filepath.Join(dir, ".git", "hooks"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "hooks", "post-checkout"), []byte("#!/bin/sh\ntouch '"+filepath.ToSlash(marker)+"'\n"), 0o755)
	if _, err := e.run(context.Background(), dir, "status", "--porcelain"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.run(context.Background(), dir, "checkout", "-q", "-B", "tmp"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a hostile .git/config ran a command")
	}
}

func TestEnvironmentIsAllowlisted(t *testing.T) {
	t.Setenv("GIT_DIR", "/tmp/elsewhere")
	t.Setenv("SECRET_TOKEN", "x")
	e, _ := setup(t)
	for _, kv := range e.env {
		if strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "SECRET_TOKEN=") {
			t.Errorf("leaked %s", kv)
		}
	}
}

func TestParseProgress(t *testing.T) {
	p, ok := parseProgress("Receiving objects:  45% (450/1000), 1.50 MiB | 2.00 MiB/s")
	if !ok || p.Phase != "receiving" || p.Percent != 45 || p.Bytes != 1572864 {
		t.Errorf("got %+v %v", p, ok)
	}
	p, ok = parseProgress("Resolving deltas: 100% (20/20), done.")
	if !ok || p.Phase != "resolving" || p.Percent != 100 {
		t.Errorf("got %+v %v", p, ok)
	}
	if _, ok := parseProgress("remote: Enumerating objects: 5, done."); ok {
		t.Error("enumerating isn't progress")
	}
}

func TestLFSPointersCheckOutWithoutFilter(t *testing.T) {
	e, fx := setup(t)
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:4d7a\nsize 12345\n"
	fx.Add(testsupport.FixtureSpec{FullName: "lfs/repo", Files: map[string]string{
		".gitattributes": "*.psd filter=lfs diff=lfs merge=lfs -text\n",
		"art.psd":        pointer,
	}})
	dir := filepath.Join(t.TempDir(), "s")
	if _, err := e.Clone(context.Background(), CloneRequest{FullName: "lfs/repo", History: domain.HistoryFull, Dir: dir}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "art.psd"))
	if err != nil || string(b) != pointer {
		t.Fatalf("pointer file should be kept as is: %q %v", b, err)
	}
}
