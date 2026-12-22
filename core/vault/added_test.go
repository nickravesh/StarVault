//go:build !production

package vault

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/testsupport"
)

// loose adds a repo on GitHub that nobody starred.
func (w *world) loose(t *testing.T, id int64, name string, kb int64) {
	t.Helper()
	if err := w.fx.Add(testsupport.FixtureSpec{FullName: name, Commits: 3}); err != nil {
		t.Fatal(err)
	}
	w.gh.AddRepo(&testsupport.FakeRepo{ID: id, FullName: name, SizeKB: kb, DefaultBranch: "main", PushedAt: time.Now().Add(-time.Hour), Description: "loose"})
}

func (w *world) namedCalls(name string) int {
	n := 0
	for _, c := range w.gh.CallLog() {
		if strings.EqualFold(c, "/repos/"+name) {
			n++
		}
	}
	return n
}

func candidates(cs []RepoCandidate) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.FullName+" "+c.State)
	}
	return strings.Join(out, ", ")
}

// Pasted text with new, known, removed, renamed, missing and foreign repos:
// the dialog says what each would do, and adding does that.
func TestAddRepos(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 2)
	w.loose(t, 700, "acme/new", 12)
	w.loose(t, 701, "acme/old-name", 14)
	w.gh.Rename(701, "acme/new-name")
	if err := w.fx.Rename("acme/old-name", "acme/new-name"); err != nil {
		t.Fatal(err)
	}
	if _, prob := s.Remove(ctx, []int64{repoNamed(t, s, "owner1/repo1").ID}, false); prob != nil {
		t.Fatal(prob)
	}

	text := "https://github.com/acme/new/tree/main\nacme/old-name, acme/new-name\nowner0/repo0\nowner1/repo1\nacme/nothing\nhttps://gitlab.com/a/b\n"
	cs, prob := s.LookupRepos(ctx, text)
	if prob != nil {
		t.Fatal(prob)
	}
	want := "acme/new new, acme/new-name new, owner0/repo0 inVault, owner1/repo1 removed, acme/nothing problem,  problem"
	if got := candidates(cs); got != want {
		t.Errorf("candidates:\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(cs[4].Problem.Sentence, "acme/nothing") || !strings.Contains(cs[5].Problem.Sentence, "gitlab.com") {
		t.Errorf("why not: %q, %q", cs[4].Problem.Sentence, cs[5].Problem.Sentence)
	}

	res, prob := s.AddRepos(ctx, text, "")
	if prob != nil {
		t.Fatal(prob)
	}
	if len(res.Added) != 2 || len(res.Restored) != 1 || len(res.InVault) != 1 || len(res.Problems) != 2 {
		t.Errorf("added: %+v", res)
	}
	if n := w.namedCalls("acme/new"); n != 1 {
		t.Errorf("GitHub was asked %d times about one repo", n)
	}
	waitFor(t, "the added repos", 30*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 4 })
	if got := found(t, s, "from:added"); !slices.Equal(got, []string{"acme/new", "acme/new-name", "owner1/repo1"}) {
		t.Errorf("added by you: %v", got)
	}
	r := repoNamed(t, s, "acme/new")
	if fmt.Sprint(r.Sources) != "[added]" || r.Unstarred || !r.StarredAt.IsZero() || !hasActivity(t, s, "added") {
		t.Errorf("an added repo: %v unstarred %v starred %v", r.Sources, r.Unstarred, r.StarredAt)
	}

	// Another computer knows they were added by hand.
	s.Close()
	s2 := openElsewhere(t, w)
	if got := found(t, s2, "from:added"); len(got) != 3 {
		t.Errorf("elsewhere: %v", got)
	}
	// One whose files were deleted for good can be added again.
	id := repoNamed(t, s2, "acme/new").ID
	if _, prob := s2.Remove(ctx, []int64{id}, false); prob != nil {
		t.Fatal(prob)
	}
	if prob := s2.DeletePermanently(ctx, []int64{id}); prob != nil {
		t.Fatal(prob)
	}
	if res, prob := s2.AddRepos(ctx, "acme/new", ""); prob != nil || len(res.Added) != 1 {
		t.Fatalf("again: %+v %v", res, prob)
	}
	waitFor(t, "it downloads again", 20*time.Second, func() bool { return repoNamed(t, s2, "acme/new").Status == domain.StatusSafe })
}

// Choosing a history is the OK a large repo waits for; without a choice the
// policy holds it, as for a star.
func TestAddLargeRepo(t *testing.T) {
	w := newWorld(t, 1, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 1)
	w.loose(t, 700, "acme/huge", 20<<20)
	w.loose(t, 701, "acme/huger", 21<<20)
	cs, prob := s.LookupRepos(ctx, "acme/huge")
	if prob != nil || cs[0].Hold != domain.HoldSize || cs[0].Estimates.FullBytes <= cs[0].Estimates.CurrentBytes {
		t.Fatalf("candidate: %+v %v", cs, prob)
	}
	if _, prob := s.AddRepos(ctx, "acme/huge", ""); prob != nil {
		t.Fatal(prob)
	}
	if _, prob := s.AddRepos(ctx, "acme/huger", domain.HistoryFull); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "the chosen one", 20*time.Second, func() bool { return repoNamed(t, s, "acme/huger").Status == domain.StatusSafe })
	if r := repoNamed(t, s, "acme/huger"); r.History != domain.HistoryFull {
		t.Errorf("history: %s", r.History)
	}
	if r := repoNamed(t, s, "acme/huge"); r.Status != domain.StatusNeedsOK {
		t.Errorf("without a choice it waits: %s", r.Status)
	}
	if _, prob := s.AddRepos(ctx, "acme/huge", "sideways"); prob == nil {
		t.Error("an unknown history is refused")
	}
}

// A repo no star list shows is looked up by id: a push, a new name and an
// archive are noticed, and a 404 goes the way of any other gone repo.
func TestAddedRepoIsLookedUp(t *testing.T) {
	w := newWorld(t, 1, nil)
	w.gh.Limit = 5000 // as with a token: lookups are hourly
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 1)
	w.loose(t, 700, "acme/new", 12)
	if _, prob := s.AddRepos(ctx, "acme/new", ""); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "it's safe", 20*time.Second, func() bool { return repoNamed(t, s, "acme/new").Status == domain.StatusSafe })
	head := gitAt(t, repoNamed(t, s, "acme/new").Path, "rev-parse", "HEAD")
	if _, err := w.fx.Push("acme/new", "main"); err != nil {
		t.Fatal(err)
	}
	w.gh.Touch(700, time.Now())
	waitFor(t, "the push", 20*time.Second, func() bool { return gitAt(t, repoNamed(t, s, "acme/new").Path, "rev-parse", "HEAD") != head })

	w.gh.Rename(700, "acme/newer")
	if err := w.fx.Rename("acme/new", "acme/newer"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new name", 20*time.Second, func() bool { return len(found(t, s, "owner:acme newer")) == 1 })
	if !hasActivity(t, s, "renamed") {
		t.Error("a rename is in Activity")
	}
	w.gh.Delete(700)
	waitFor(t, "it's gone from GitHub", 20*time.Second, func() bool { return repoNamed(t, s, "acme/newer").Status == domain.StatusGone })
	if r := repoNamed(t, s, "acme/newer"); r.PreservedCount == 0 {
		t.Error("a gone repo's branches are preserved")
	}
}
