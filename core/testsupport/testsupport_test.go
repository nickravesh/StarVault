package testsupport

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestFixtureChanges(t *testing.T) {
	g := NewGitFixtures(t.TempDir())
	if err := g.Add(FixtureSpec{FullName: "o/r", Commits: 2, Branches: []string{"foo"}, Tags: []string{"v1"}}); err != nil {
		t.Fatal(err)
	}
	main0 := g.Head("o/r", "main")
	main1, err := g.Push("o/r", "main")
	if err != nil || main1 == main0 {
		t.Fatalf("push: %v", err)
	}
	if _, err := fixtureGit(g.Bare("o/r"), "merge-base", "--is-ancestor", main0, main1); err != nil {
		t.Fatal("a push is a fast-forward")
	}
	main2, err := g.Rewrite("o/r", "main", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixtureGit(g.Bare("o/r"), "merge-base", "--is-ancestor", main1, main2); err == nil {
		t.Fatal("a rewrite isn't a fast-forward")
	}
	tag0 := g.Head("o/r", "refs/tags/v1")
	if err := g.MoveTag("o/r", "v1", "main"); err != nil || g.Head("o/r", "refs/tags/v1") == tag0 {
		t.Fatalf("move tag: %v", err)
	}
	if err := g.DeleteRef("o/r", "foo"); err != nil {
		t.Fatal(err)
	}
	if err := g.CreateBranch("o/r", "foo/bar", "main"); err != nil {
		t.Fatal(err)
	}
	refs, _ := g.Refs("o/r")
	if refs["refs/heads/foo/bar"] != main2 || refs["refs/heads/foo"] != "" {
		t.Fatalf("refs %v", refs)
	}
	if err := g.MakeEmpty("o/r"); err != nil {
		t.Fatal(err)
	}
	if refs, _ := g.Refs("o/r"); len(refs) != 0 {
		t.Fatalf("empty: %v", refs)
	}
}

func get(t *testing.T, url string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	return resp, body
}

func TestFakeRepositories(t *testing.T) {
	f := NewFakeGitHub()
	defer f.Close()
	a := &FakeRepo{ID: 1, FullName: "o/a", DefaultBranch: "main"}
	b := &FakeRepo{ID: 2, FullName: "o/b", DefaultBranch: "main"}
	f.AddUser(&FakeUser{ID: 7, Login: "maya", Starred: []FakeStar{{Repo: a, StarredAt: time.Now()}, {Repo: b, StarredAt: time.Now()}}})
	if resp, body := get(t, f.URL()+"/repositories/1"); resp.StatusCode != 200 || body["full_name"] != "o/a" {
		t.Fatalf("200: %d %v", resp.StatusCode, body)
	}
	f.Rename(1, "neworg/a")
	if _, body := get(t, f.URL()+"/repositories/1"); body["full_name"] != "neworg/a" {
		t.Fatalf("renamed: %v", body)
	}
	f.Delete(2)
	if resp, _ := get(t, f.URL()+"/repositories/2"); resp.StatusCode != 404 {
		t.Fatalf("gone: %d", resp.StatusCode)
	}
	f.Restore(2)
	f.BlockRepo(2, "dmca")
	resp, body := get(t, f.URL()+"/repositories/2")
	if resp.StatusCode != 451 || body["block"].(map[string]any)["reason"] != "dmca" {
		t.Fatalf("blocked: %d %v", resp.StatusCode, body)
	}
	// Blocked and deleted repos leave star lists.
	req, _ := http.NewRequest("GET", f.URL()+"/users/maya/starred?per_page=100", nil)
	req.Header.Set("User-Agent", "test")
	r2, _ := http.DefaultClient.Do(req)
	var list []map[string]any
	json.NewDecoder(r2.Body).Decode(&list)
	r2.Body.Close()
	if len(list) != 1 || list[0]["full_name"] != "neworg/a" {
		t.Fatalf("list %v", list)
	}
	f.Unstar("maya", 1)
	f.Fail5xx(1)
	if resp, _ := get(t, f.URL()+"/users/maya"); resp.StatusCode != 502 {
		t.Fatalf("5xx: %d", resp.StatusCode)
	}
	f.SecondaryLimit(1)
	if resp, _ := get(t, f.URL()+"/users/maya"); resp.StatusCode != 403 || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("secondary: %d", resp.StatusCode)
	}
	if resp, _ := get(t, f.URL()+"/users/maya"); resp.StatusCode != 200 {
		t.Fatalf("recovered: %d", resp.StatusCode)
	}
	if !strings.Contains(strings.Join(f.CallLog(), " "), "/repositories/2") {
		t.Error("call log")
	}
}
