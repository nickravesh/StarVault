package testsupport

import (
	"context"
	"testing"
	"time"
)

func TestWorldChangesAPIAndGitTogether(t *testing.T) {
	gh := NewFakeGitHub()
	defer gh.Close()
	fx := NewGitFixtures(t.TempDir())
	u := &FakeUser{ID: 1, Login: "maya"}
	for i, name := range []string{"a/one", "b/two"} {
		if err := fx.Add(FixtureSpec{FullName: name, Commits: 1}); err != nil {
			t.Fatal(err)
		}
		u.Starred = append(u.Starred, FakeStar{Repo: &FakeRepo{ID: int64(10 + i), FullName: name, DefaultBranch: "main"}})
	}
	gh.AddUser(u)
	w := NewWorld(gh, fx, "maya")
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	w.Now = func() time.Time { return at }

	if id, ok := w.Find("A/ONE"); !ok || id != 10 {
		t.Fatalf("find: %d %v", id, ok)
	}
	tip := fx.Head("a/one", "main")
	if err := w.Push(10); err != nil {
		t.Fatal(err)
	}
	if fx.Head("a/one", "main") == tip || !gh.Repo(10).PushedAt.Equal(at) {
		t.Error("a push moves the branch and pushed_at")
	}
	if err := w.Rename(10, "a/uno"); err != nil {
		t.Fatal(err)
	}
	if w.Name(10) != "a/uno" || fx.Head("a/uno", "main") == "" {
		t.Error("a rename moves the API name and the clone URL")
	}
	if err := w.Branch(11, "feature"); err != nil {
		t.Fatal(err)
	}
	if err := w.DeleteBranch(11, "feature"); err != nil {
		t.Fatal(err)
	}
	if fx.Head("b/two", "feature") != "" {
		t.Error("branch deleted")
	}
	w.Unstar(11)
	if len(gh.users["maya"].Starred) != 1 {
		t.Error("unstarred")
	}
	w.Star(11)
	w.Star(11)
	if len(gh.users["maya"].Starred) != 2 || gh.users["maya"].Starred[0].Repo.ID != 11 {
		t.Error("starred again, once, at the top")
	}
	w.Delete(10)
	if !gh.Repo(10).Gone {
		t.Error("deleted")
	}
	w.Restore(10)
	if gh.Repo(10).Gone || len(w.Log()) != 9 {
		t.Errorf("restored; log %v", w.Log())
	}

	// Churn keeps going until its context ends, and every change works.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := w.Churn(ctx, 5*time.Millisecond, 1, nil); err != nil {
		t.Fatal(err)
	}
	if len(w.Log()) < 9+3 {
		t.Errorf("churn made only %d changes", len(w.Log())-9)
	}
}
