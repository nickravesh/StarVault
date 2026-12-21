//go:build !production

package gitengine

// The git fixture suite for updates. It doubles as the check of the git
// assumptions K1–K10 (docs/redesign/assumptions.md §3): each test says which
// assumption it confirms.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/testsupport"
)

var bg = context.Background()

// userGit runs git as the user would in their folder, with a neutral config.
func userGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=User", "GIT_AUTHOR_EMAIL=user@example.invalid", "GIT_COMMITTER_NAME=User", "GIT_COMMITTER_EMAIL=user@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

type kept struct {
	t       *testing.T
	e       *Engine
	fx      *testsupport.GitFixtures
	name    string
	dir     string
	history domain.History
	head    string
	branch  string
	def     string
	clock   time.Time
}

// keep makes a fixture and clones it the way a first download does.
func keep(t *testing.T, spec testsupport.FixtureSpec, history domain.History) *kept {
	t.Helper()
	e, fx := setup(t)
	if err := fx.Add(spec); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "vault", spec.FullName)
	res, err := e.Clone(bg, CloneRequest{FullName: spec.FullName, History: history, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return &kept{t: t, e: e, fx: fx, name: spec.FullName, dir: dir, history: history, head: res.Head, branch: res.DefaultBranch,
		def: "main", clock: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
}

// update runs an update the way the vault does, remembering the folder.
func (k *kept) update() (UpdateResult, error) {
	k.t.Helper()
	k.clock = k.clock.Add(time.Minute)
	res, err := k.e.Update(bg, UpdateRequest{Dir: k.dir, FullName: k.name, History: k.history, DefaultBranch: k.def,
		FolderHead: k.head, FolderBranch: k.branch, Now: k.clock})
	if err == nil {
		k.head, k.branch = res.Folder.Head, res.Folder.Branch
	}
	return res, err
}

func (k *kept) mustUpdate() UpdateResult {
	k.t.Helper()
	res, err := k.update()
	if err != nil {
		k.t.Fatal(err)
	}
	return res
}

func (k *kept) refs(prefix string) map[string]string {
	k.t.Helper()
	m := map[string]string{}
	out := userGit(k.t, k.dir, "for-each-ref", "--format=%(objectname) %(refname)", prefix)
	for _, line := range strings.Split(out, "\n") {
		if sha, ref, ok := strings.Cut(line, " "); ok {
			m[ref] = sha
		}
	}
	return m
}

// authoritativeMatchesUpstream checks refs/starvault/heads|tags equal what
// the fixture now has.
func (k *kept) authoritativeMatchesUpstream() {
	k.t.Helper()
	up, _ := k.fx.Refs(k.name)
	want := map[string]string{}
	for ref, sha := range up {
		want["refs/starvault/"+strings.TrimPrefix(ref, "refs/")] = sha
	}
	got := k.refs("refs/starvault/heads/")
	for r, s := range k.refs("refs/starvault/tags/") {
		got[r] = s
	}
	if !equalMaps(got, want) {
		k.t.Fatalf("authoritative refs\n got %v\nwant %v", got, want)
	}
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func (k *kept) reachable(sha string) bool {
	k.t.Helper()
	out := userGit(k.t, k.dir, "for-each-ref", "--contains", sha, "--format=%(refname)", "refs/starvault/heads/", "refs/starvault/tags/", "refs/starvault/preserved/")
	return out != ""
}

func (k *kept) folderFile(name string) string {
	b, _ := os.ReadFile(filepath.Join(k.dir, name))
	return string(b)
}

// Confirms K3: forced refspecs into the scratch namespace observe a
// fast-forward, and the folder follows it.
func TestUpdateFastForward(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/ff", Commits: 2}, domain.HistoryFull)
	res := k.mustUpdate()
	if res.Changed() || res.Folder.State != FolderCurrent || res.Folder.Moved {
		t.Fatalf("nothing upstream changed: %+v", res)
	}
	sha, _ := k.fx.PushFiles("o/ff", "main", map[string]string{"NEW.md": "new"})
	res = k.mustUpdate()
	if len(res.Changes) != 1 || res.Changes[0].Kind != "updated" || len(res.Preserved) != 0 {
		t.Fatalf("changes %+v preserved %+v", res.Changes, res.Preserved)
	}
	if !res.Folder.Moved || res.Folder.Head != sha || k.folderFile("NEW.md") != "new" {
		t.Fatalf("folder should fast-forward: %+v", res.Folder)
	}
	if got := userGit(t, k.dir, "rev-parse", "refs/remotes/origin/main"); got != sha {
		t.Errorf("plain-git copy not refreshed: %s", got)
	}
	if res.Folder.At.IsZero() {
		t.Error("folder commit time")
	}
	k.authoritativeMatchesUpstream()
}

// Confirms K3 and K9: a force-push is observed, the old tip is preserved
// and stays reachable, and the folder isn't moved without the user's OK.
func TestUpdateRewritePreservesAndKeepsFolder(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/rw", Commits: 3}, domain.HistoryFull)
	old := k.head
	if _, err := k.fx.Rewrite("o/rw", "main", 0); err != nil {
		t.Fatal(err)
	}
	res := k.mustUpdate()
	if len(res.Preserved) != 1 || res.Preserved[0].Kind != KindRewritten || res.Preserved[0].Commit != old {
		t.Fatalf("preserved %+v", res.Preserved)
	}
	if !strings.HasPrefix(res.Preserved[0].PreservedRef, "refs/starvault/preserved/rewritten/20261217T090100Z-"+old[:7]+"/heads/main") {
		t.Errorf("preserved ref name %s", res.Preserved[0].PreservedRef)
	}
	if !res.RewroteFolderBranch("main") || res.Folder.State != FolderRewritten || res.Folder.Moved || res.Folder.Head != old {
		t.Fatalf("folder must stay on the old version: %+v", res.Folder)
	}
	if userGit(t, k.dir, "rev-parse", "HEAD") != old {
		t.Fatal("HEAD moved")
	}
	k.authoritativeMatchesUpstream()
	// gc --auto and maintenance never run anything (K9): the old commit stays.
	userGit(t, k.dir, "-c", "gc.auto=0", "gc", "--auto")
	if !k.reachable(old) {
		t.Fatal("old tip must stay reachable from a preserved ref")
	}
	// A second update keeps saying so, without preserving again.
	res = k.mustUpdate()
	if res.Changed() || res.Folder.State != FolderRewritten {
		t.Fatalf("second update: %+v", res)
	}
	// Switch to GitHub's version.
	fr, err := k.e.SwitchToUpstream(bg, k.dir, "main")
	if err != nil || !fr.Moved || fr.Head != k.fx.Head("o/rw", "main") {
		t.Fatalf("switch: %+v %v", fr, err)
	}
	k.head = fr.Head
	if res := k.mustUpdate(); res.Folder.State != FolderCurrent {
		t.Fatalf("after switch: %+v", res.Folder)
	}
}

// Two rewrites on one day get two preserved versions that can't collide.
func TestTwoRewritesInOneDay(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/two", Commits: 2}, domain.HistoryFull)
	first := k.head
	k.fx.Rewrite("o/two", "main", 0)
	r1 := k.mustUpdate()
	second := k.fx.Head("o/two", "main")
	k.fx.Rewrite("o/two", "main", 0)
	r2 := k.mustUpdate()
	if len(r1.Preserved) != 1 || len(r2.Preserved) != 1 || r1.Preserved[0].PreservedRef == r2.Preserved[0].PreservedRef {
		t.Fatalf("two distinct preserved versions: %+v %+v", r1.Preserved, r2.Preserved)
	}
	if !k.reachable(first) || !k.reachable(second) {
		t.Fatal("both earlier tips kept")
	}
	if n := len(k.refs("refs/starvault/preserved/")); n != 2 {
		t.Fatalf("preserved refs: %d", n)
	}
}

// Confirms K4 is not relied on: deleting foo and creating foo/bar in one
// update works, because promotion uses two ordered transactions.
func TestDeletedBranchThenNestedBranch(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/nest", Commits: 2, Branches: []string{"foo"}}, domain.HistoryFull)
	foo := k.fx.Head("o/nest", "foo")
	k.fx.PushFiles("o/nest", "foo", map[string]string{"f": "1"})
	k.mustUpdate()
	foo = k.fx.Head("o/nest", "foo")
	if err := k.fx.DeleteRef("o/nest", "foo"); err != nil {
		t.Fatal(err)
	}
	k.fx.CreateBranch("o/nest", "foo/bar", "main")
	res := k.mustUpdate()
	kinds := map[string]string{}
	for _, c := range res.Changes {
		kinds[c.Ref] = c.Kind
	}
	if kinds["refs/heads/foo"] != "deleted" || kinds["refs/heads/foo/bar"] != "added" {
		t.Fatalf("changes %+v", res.Changes)
	}
	if len(res.Preserved) != 1 || res.Preserved[0].Kind != KindDeletedRef || res.Preserved[0].Commit != foo {
		t.Fatalf("preserved %+v", res.Preserved)
	}
	if _, ok := k.refs("refs/remotes/origin/")["refs/remotes/origin/foo/bar"]; !ok {
		t.Error("plain-git copy of foo/bar")
	}
	k.authoritativeMatchesUpstream()
	if !k.reachable(foo) {
		t.Fatal("deleted branch kept")
	}
}

// A moved tag is preserved, and the plain-git tag follows upstream.
func TestMovedTag(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/tag", Commits: 2, Tags: []string{"v1"}}, domain.HistoryFull)
	oldTag := k.fx.Head("o/tag", "refs/tags/v1")
	k.fx.Push("o/tag", "main")
	k.fx.MoveTag("o/tag", "v1", "main")
	res := k.mustUpdate()
	var moved *PreservedRef
	for i, p := range res.Preserved {
		if p.Kind == KindMovedTag {
			moved = &res.Preserved[i]
		}
	}
	if moved == nil || moved.Commit != oldTag || moved.OriginalRef != "refs/tags/v1" {
		t.Fatalf("preserved %+v", res.Preserved)
	}
	if got := userGit(t, k.dir, "rev-parse", "refs/tags/v1"); got != k.fx.Head("o/tag", "refs/tags/v1") {
		t.Errorf("plain tag %s", got)
	}
	k.authoritativeMatchesUpstream()
}

// A tag deleted upstream is preserved; the plain tag goes only if it's
// still upstream's, so the user's own tags stay.
func TestDeletedTagAndUserTags(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/dtag", Commits: 2, Tags: []string{"v1", "v2"}}, domain.HistoryFull)
	userGit(t, k.dir, "tag", "mine")
	userGit(t, k.dir, "tag", "-f", "v2", "HEAD~1") // the user moved upstream's tag locally
	k.fx.DeleteRef("o/dtag", "refs/tags/v1")
	k.fx.DeleteRef("o/dtag", "refs/tags/v2")
	res := k.mustUpdate()
	if len(res.Preserved) != 2 {
		t.Fatalf("both deletions preserved: %+v", res.Preserved)
	}
	tags := k.refs("refs/tags/")
	if _, ok := tags["refs/tags/v1"]; ok {
		t.Error("upstream's deleted tag should leave the plain copy")
	}
	if _, ok := tags["refs/tags/mine"]; !ok {
		t.Error("the user's tag must stay")
	}
	if _, ok := tags["refs/tags/v2"]; !ok {
		t.Error("a tag the user changed must stay")
	}
}

// The working-folder contract: every way the user can be working in the
// folder keeps it where it is, while the history still updates.
func TestFolderContract(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, k *kept)
		want  string
	}{
		{"modified file", func(t *testing.T, k *kept) {
			os.WriteFile(filepath.Join(k.dir, "README.md"), []byte("mine"), 0o644)
		}, FolderYourChanges},
		{"untracked file", func(t *testing.T, k *kept) {
			os.WriteFile(filepath.Join(k.dir, "notes.txt"), []byte("mine"), 0o644)
		}, FolderYourChanges},
		{"local commit", func(t *testing.T, k *kept) {
			os.WriteFile(filepath.Join(k.dir, "mine.txt"), []byte("x"), 0o644)
			userGit(t, k.dir, "add", "mine.txt")
			userGit(t, k.dir, "commit", "-q", "-m", "mine")
		}, FolderYourChanges},
		{"detached", func(t *testing.T, k *kept) {
			userGit(t, k.dir, "checkout", "-q", "--detach", "HEAD")
		}, FolderOtherBranch},
		{"other branch", func(t *testing.T, k *kept) {
			userGit(t, k.dir, "checkout", "-q", "-b", "experiment")
		}, FolderOtherBranch},
		{"index.lock", func(t *testing.T, k *kept) {
			os.WriteFile(filepath.Join(k.dir, ".git", "index.lock"), nil, 0o644)
		}, FolderYourChanges},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k := keep(t, testsupport.FixtureSpec{FullName: "o/f", Commits: 2}, domain.HistoryFull)
			c.setup(t, k)
			before := userGit(t, k.dir, "rev-parse", "HEAD")
			newTip, _ := k.fx.Push("o/f", "main")
			res := k.mustUpdate()
			if res.Folder.State != c.want || res.Folder.Moved {
				t.Fatalf("state %q want %q", res.Folder.State, c.want)
			}
			if userGit(t, k.dir, "rev-parse", "HEAD") != before {
				t.Fatal("the folder must not move")
			}
			if userGit(t, k.dir, "rev-parse", "refs/starvault/heads/main") != newTip {
				t.Fatal("history still updates")
			}
			if c.name == "modified file" {
				if _, err := k.e.SwitchToUpstream(bg, k.dir, "main"); err == nil {
					t.Fatal("switching must refuse a folder with changes")
				}
			}
			if c.name == "local commit" {
				userGit(t, k.dir, "checkout", "-q", "README.md")
				if _, err := k.e.SwitchToUpstream(bg, k.dir, "main"); err == nil {
					t.Fatal("switching must refuse commits kept nowhere else")
				}
			}
		})
	}
	t.Run("updates off", func(t *testing.T) {
		k := keep(t, testsupport.FixtureSpec{FullName: "o/off", Commits: 2}, domain.HistoryFull)
		k.fx.Push("o/off", "main")
		res, err := k.e.Update(bg, UpdateRequest{Dir: k.dir, FullName: k.name, History: k.history, DefaultBranch: "main",
			FolderHead: k.head, FolderBranch: k.branch, KeepFolder: true, Now: k.clock})
		if err != nil || res.Folder.State != FolderUpdatesOff || res.Folder.Moved {
			t.Fatalf("%+v %v", res.Folder, err)
		}
	})
	t.Run("user pulled themselves", func(t *testing.T) {
		k := keep(t, testsupport.FixtureSpec{FullName: "o/pull", Commits: 2}, domain.HistoryFull)
		k.fx.Push("o/pull", "main")
		k.mustUpdate()
		tip, _ := k.fx.Push("o/pull", "main")
		userGit(t, k.dir, "fetch", "-q", k.fx.BaseURL()+"o/pull.git", "main")
		userGit(t, k.dir, "merge", "-q", "--ff-only", "FETCH_HEAD")
		res := k.mustUpdate()
		if res.Folder.State != FolderCurrent || res.Folder.Head != tip {
			t.Fatalf("a folder already at upstream's tip is current: %+v", res.Folder)
		}
	})
}

// Confirms K5 and the promotion's crash safety: whichever step StarVault
// is killed after, the next update ends exactly where an uninterrupted one
// would, with every old tip still reachable and nothing preserved twice.
func TestKillAtEveryStep(t *testing.T) {
	for _, at := range []string{"fetched", "preserved", "created", "remotes", "folder"} {
		t.Run(at, func(t *testing.T) {
			k := keep(t, testsupport.FixtureSpec{FullName: "o/kill", Commits: 3, Branches: []string{"foo", "gone"}, Tags: []string{"v1"}}, domain.HistoryFull)
			oldMain, oldGone, oldTag := k.head, k.fx.Head("o/kill", "gone"), k.fx.Head("o/kill", "refs/tags/v1")
			k.fx.Rewrite("o/kill", "main", 0)
			k.fx.DeleteRef("o/kill", "gone")
			k.fx.DeleteRef("o/kill", "foo")
			k.fx.CreateBranch("o/kill", "foo/bar", "main")
			k.fx.MoveTag("o/kill", "v1", "main")
			crashAt = func(s string) error {
				if s == at {
					return errors.New("killed at " + s)
				}
				return nil
			}
			_, err := k.update()
			crashAt = nil
			if err == nil || !strings.Contains(err.Error(), "killed") {
				t.Fatalf("expected the simulated kill, got %v", err)
			}
			for _, sha := range []string{oldMain, oldGone, oldTag} {
				if !k.reachable(sha) {
					t.Fatalf("after the kill, %s must still be reachable", sha[:7])
				}
			}
			k.mustUpdate()
			k.authoritativeMatchesUpstream()
			for _, sha := range []string{oldMain, oldGone, oldTag} {
				if !k.reachable(sha) {
					t.Fatalf("%s lost", sha[:7])
				}
			}
			var kinds []string
			for ref := range k.refs("refs/starvault/preserved/") {
				kinds = append(kinds, strings.Split(strings.TrimPrefix(ref, "refs/starvault/preserved/"), "/")[0]+":"+ref[strings.LastIndex(ref, "/")+1:])
			}
			sort.Strings(kinds)
			if strings.Join(kinds, " ") != "deletedRef:foo deletedRef:gone movedTag:v1 rewritten:main" {
				t.Fatalf("each change preserved exactly once: %v", kinds)
			}
			if res := k.mustUpdate(); res.Changed() {
				t.Fatalf("a third update changes nothing: %+v", res.Changes)
			}
		})
	}
}

// Confirms K5: a fetch that's killed part-way leaves no partial refs.
func TestKilledFetchLeavesNoPartialRefs(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/big", Commits: 1}, domain.HistoryFull)
	k.fx.PushFiles("o/big", "main", map[string]string{"big.bin": strings.Repeat("x", 1)})
	k.fx.Rewrite("o/big", "main", 40<<20)
	before := k.refs("refs/starvault/")
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	_, err := k.e.Update(ctx, UpdateRequest{Dir: k.dir, FullName: k.name, History: k.history, DefaultBranch: "main",
		FolderHead: k.head, FolderBranch: k.branch, Now: k.clock,
		Progress: func(p Progress) {
			if p.Phase == "receiving" {
				cancel()
			}
		}})
	if err == nil {
		t.Skip("the fetch finished before it could be cancelled")
	}
	if after := k.refs("refs/starvault/"); !equalMaps(before, after) {
		t.Fatalf("refs changed by a killed fetch:\n%v\n%v", before, after)
	}
	k.mustUpdate()
	k.authoritativeMatchesUpstream()
}

// "Current version only": the latest version replaces the last; nothing
// is preserved, and the folder follows even a rewrite.
func TestCurrentOnlyUpdate(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/cur", Commits: 3, Branches: []string{"dev"}, Tags: []string{"v1"}}, domain.HistoryCurrent)
	tip, _ := k.fx.PushFiles("o/cur", "main", map[string]string{"NEW.md": "1"})
	res := k.mustUpdate()
	if len(res.Preserved) != 0 || !res.Folder.Moved || res.Folder.Head != tip || k.folderFile("NEW.md") != "1" {
		t.Fatalf("current-only update: %+v", res)
	}
	if n := userGit(t, k.dir, "rev-list", "--count", "HEAD"); n != "1" {
		t.Errorf("still one commit deep: %s", n)
	}
	auth := k.refs("refs/starvault/")
	if len(auth) != 2 || auth["refs/starvault/heads/main"] != tip {
		t.Errorf("only the default branch is kept: %v", auth)
	}
	k.fx.Rewrite("o/cur", "main", 0)
	res = k.mustUpdate()
	if len(res.Preserved) != 0 || !res.Folder.Moved {
		t.Fatalf("a rewrite of a current-only repo isn't preserved: %+v", res)
	}
}

// Get full history: a current-only copy updated with full history gains
// every earlier commit, branch and tag, and its folder's git fetches every
// branch from then on (spec §3.9).
func TestGetFullHistory(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/up", Commits: 3, Branches: []string{"dev"}, Tags: []string{"v1"}}, domain.HistoryCurrent)
	if !shallow(k.dir) {
		t.Fatal("a current-only copy is shallow")
	}
	k.history = domain.HistoryFull
	res := k.mustUpdate()
	if shallow(k.dir) || len(res.Preserved) != 0 {
		t.Fatalf("after getting full history: shallow=%v preserved=%v", shallow(k.dir), res.Preserved)
	}
	if n := userGit(t, k.dir, "rev-list", "--count", "HEAD"); n != "3" {
		t.Errorf("every commit is there: %s", n)
	}
	k.authoritativeMatchesUpstream()
	if got := userGit(t, k.dir, "config", "--get-all", "remote.origin.fetch"); got != "+refs/heads/*:refs/remotes/origin/*" {
		t.Errorf("the folder's refspec: %q", got)
	}
	if remotes := k.refs("refs/remotes/origin/"); remotes["refs/remotes/origin/dev"] == "" {
		t.Errorf("plain git sees every branch: %v", remotes)
	}
	// From now on it's an ordinary full-history copy: rewrites are preserved.
	k.fx.Rewrite("o/up", "main", 0)
	if res := k.mustUpdate(); len(res.Preserved) != 1 {
		t.Errorf("a rewrite after getting full history is preserved: %+v", res.Preserved)
	}
}

// An upstream that empties keeps everything it had as deleted refs, and
// the folder stays as it was.
func TestRepoBecomesEmpty(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/empty", Commits: 2, Branches: []string{"dev"}}, domain.HistoryFull)
	k.fx.MakeEmpty("o/empty")
	res := k.mustUpdate()
	if !res.Empty || len(res.Preserved) != 2 || res.Folder.Moved {
		t.Fatalf("emptied: %+v", res)
	}
	if k.folderFile("README.md") == "" {
		t.Error("the folder keeps its files")
	}
}

// An empty repo that gets its first commits: the folder gets them.
func TestEmptyRepoGetsCommits(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/new", Empty: true}, domain.HistoryFull)
	tip, err := k.fx.PushFiles("o/new", "main", map[string]string{"README.md": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	res := k.mustUpdate()
	if res.Empty || !res.Folder.Moved || res.Folder.Head != tip || k.folderFile("README.md") != "hello" {
		t.Fatalf("first commits: %+v", res)
	}
}

// When upstream renames its default branch and the folder is otherwise
// current, the folder follows it.
func TestDefaultBranchRenamed(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/trunk", Commits: 2}, domain.HistoryFull)
	k.fx.CreateBranch("o/trunk", "trunk", "main")
	k.fx.SetDefaultBranch("o/trunk", "trunk")
	k.fx.DeleteRef("o/trunk", "main")
	tip, _ := k.fx.Push("o/trunk", "trunk")
	k.def = "trunk"
	res := k.mustUpdate()
	if !res.Folder.Moved || res.Folder.Branch != "trunk" || res.Folder.Head != tip {
		t.Fatalf("folder should follow the rename: %+v", res.Folder)
	}
	if b := userGit(t, k.dir, "symbolic-ref", "--short", "HEAD"); b != "trunk" {
		t.Errorf("branch %s", b)
	}
	if len(res.Preserved) != 1 || res.Preserved[0].OriginalRef != "refs/heads/main" {
		t.Errorf("old default preserved: %+v", res.Preserved)
	}
}

// A hostile local config can't widen what fetch touches or run anything.
func TestHostileConfigDuringUpdate(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/host", Commits: 2, Tags: []string{"v1"}}, domain.HistoryFull)
	userGit(t, k.dir, "tag", "mine")
	userGit(t, k.dir, "branch", "mywork")
	marker := filepath.Join(t.TempDir(), "ran")
	for _, kv := range [][2]string{
		{"remote.origin.fetch", "+refs/*:refs/*"},
		{"fetch.prune", "true"},
		{"fetch.pruneTags", "true"},
		{"remote.origin.prune", "true"},
		{"core.fsmonitor", "touch " + filepath.ToSlash(marker)},
		{"core.hooksPath", filepath.ToSlash(t.TempDir())},
	} {
		userGit(t, k.dir, "config", kv[0], kv[1])
	}
	k.fx.Push("o/host", "main")
	k.mustUpdate()
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("fsmonitor ran")
	}
	refs := k.refs("refs/")
	for _, r := range []string{"refs/tags/mine", "refs/heads/mywork", "refs/tags/v1"} {
		if _, ok := refs[r]; !ok {
			t.Errorf("%s was pruned", r)
		}
	}
	k.authoritativeMatchesUpstream()
}

// A gone repo gets a repoGone preserved version for every branch, default
// branch first.
func TestPreserveGone(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/gone", Commits: 2, Branches: []string{"dev", "a"}}, domain.HistoryFull)
	pv, err := k.e.PreserveGone(bg, k.dir, "main", k.clock)
	if err != nil || len(pv) != 3 || pv[0].OriginalRef != "refs/heads/main" || pv[0].Kind != KindRepoGone {
		t.Fatalf("%+v %v", pv, err)
	}
	if n := len(k.refs("refs/starvault/preserved/repoGone/")); n != 3 {
		t.Fatalf("refs %d", n)
	}
}

// LFS pointers and submodules are noticed for the status sentence.
func TestTreeFacts(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/facts", Commits: 1}, domain.HistoryFull)
	k.fx.PushFiles("o/facts", "main", map[string]string{
		".gitattributes": "*.psd filter=lfs diff=lfs merge=lfs -text\n",
		".gitmodules":    "[submodule \"a\"]\n\tpath = vendor/a\n\turl = https://example.invalid/a\n[submodule \"b\"]\n\tpath = vendor/b\n\turl = https://example.invalid/b\n",
	})
	res := k.mustUpdate()
	if !res.LFS || res.Submodules != 2 {
		t.Fatalf("lfs %v submodules %d", res.LFS, res.Submodules)
	}
	head, branch, at, lfs, subs := k.e.FolderFacts(bg, k.dir)
	if head != res.Folder.Head || branch != "main" || at.IsZero() || !lfs || subs != 2 {
		t.Errorf("folder facts %s %s %v %v %d", head, branch, at, lfs, subs)
	}
	if res.GitBytes == 0 {
		t.Error("git bytes")
	}
}

// A missing folder is a typed problem, not a crash.
func TestUpdateMissingFolder(t *testing.T) {
	e, _ := setup(t)
	_, err := e.Update(bg, UpdateRequest{Dir: filepath.Join(t.TempDir(), "nope"), FullName: "o/x", History: domain.HistoryFull, DefaultBranch: "main"})
	var p *domain.Problem
	if !errors.As(err, &p) || p.Code != domain.CodeFolderMissing {
		t.Fatalf("%v", err)
	}
}

// A repo deleted upstream fails as "not found", which triggers the
// disappearance check (G8).
func TestUpdateGoneUpstream(t *testing.T) {
	k := keep(t, testsupport.FixtureSpec{FullName: "o/del", Commits: 2}, domain.HistoryFull)
	k.fx.Remove("o/del")
	_, err := k.update()
	var p *domain.Problem
	if !errors.As(err, &p) || p.Code != domain.CodeGitNotFound {
		t.Fatalf("%v", err)
	}
	if !k.reachable(k.head) {
		t.Fatal("nothing lost")
	}
}

// parsePreserved reads back what preservedName wrote.
func TestParsePreserved(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 1, 0, 0, time.UTC)
	name := preservedName("deletedRef", at, "0123456789abcdef", "refs/heads/feature/x")
	p, ok := parsePreserved(name, "0123456789abcdef")
	if !ok || p.Kind != "deletedRef" || p.OriginalRef != "refs/heads/feature/x" || !p.At.Equal(at) || p.Commit != "0123456789abcdef" {
		t.Fatalf("%+v %v", p, ok)
	}
	if _, ok := parsePreserved("refs/starvault/preserved/odd", "x"); ok {
		t.Error("a name not made by preservedName was read")
	}
}
