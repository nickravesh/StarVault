package github

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/testsupport"
)

func TestNormalizeLogin(t *testing.T) {
	ok := map[string]string{
		"maya-dev":                              "maya-dev",
		"  @maya-dev \n":                        "maya-dev",
		"https://github.com/maya-dev":           "maya-dev",
		"github.com/Maya-Dev/":                  "Maya-Dev",
		"https://github.com/maya-dev?tab=stars": "maya-dev",
		"http://www.github.com/a1":              "a1",
		"x":                                     "x",
		"abcdefghijabcdefghijabcdefghijabcdefghi": "abcdefghijabcdefghijabcdefghijabcdefghi", // 39
	}
	for in, want := range ok {
		got, p := NormalizeLogin(in)
		if p != nil || got != want {
			t.Errorf("NormalizeLogin(%q) = %q, %v; want %q", in, got, p, want)
		}
	}
	for _, bad := range []string{"", " ", "-maya", "maya-", "ma ya", "maya/dev", "../etc", "abcdefghijabcdefghijabcdefghijabcdefghij", "github.com/a/b", "https://evil.com/github.com", "maya_dev", "@"} {
		if got, p := NormalizeLogin(bad); p == nil || p.Code != domain.CodeInvalidLogin {
			t.Errorf("NormalizeLogin(%q) = %q, %v; want invalid", bad, got, p)
		}
	}
}

func TestValidFullName(t *testing.T) {
	for _, s := range []string{"charmbracelet/bubbletea", "a/b", "o/.github", "o/repo.js", "o/x_y-z"} {
		if !ValidFullName(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []string{"", "a", "a/", "/b", "a/b/c", "a/..", "a/.", "a/b c", "a/b.git", "-a/b", "a/b\x00"} {
		if ValidFullName(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func fake(t *testing.T, stars int) *testsupport.FakeGitHub {
	t.Helper()
	f := testsupport.NewFakeGitHub()
	t.Cleanup(f.Close)
	u := &testsupport.FakeUser{ID: 7, Login: "Maya-Dev", Name: "Maya"}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < stars; i++ {
		r := &testsupport.FakeRepo{ID: int64(1000 + i), FullName: fmt.Sprintf("owner%d/repo-%d", i%50, i), SizeKB: int64(i * 10), DefaultBranch: "main", PushedAt: base}
		u.Starred = append(u.Starred, testsupport.FakeStar{Repo: r, StarredAt: base.Add(-time.Duration(i) * time.Hour)})
	}
	u.Starred = append(u.Starred, testsupport.FakeStar{Repo: &testsupport.FakeRepo{ID: 9, FullName: "bad/../name"}, StarredAt: base})
	f.AddUser(u)
	return f
}

func TestLookupProfile(t *testing.T) {
	f := fake(t, 250)
	c := New(Options{BaseURL: f.URL(), UserAgent: "StarVault/test"})
	p, prob := c.LookupProfile(context.Background(), " @maya-dev ")
	if prob != nil {
		t.Fatal(prob)
	}
	if p.ID != 7 || p.Login != "Maya-Dev" || p.Stars != 251 {
		t.Errorf("profile %+v", p)
	}
	used := f.Used()
	if _, prob := c.LookupProfile(context.Background(), "maya-dev"); prob != nil || f.Used() != used {
		t.Errorf("second lookup should be cached (used %d → %d)", used, f.Used())
	}
	if _, prob := c.LookupProfile(context.Background(), "nobody-here"); prob == nil || prob.Code != domain.CodeUserNotFound {
		t.Errorf("want userNotFound, got %v", prob)
	}
	if _, prob := c.LookupProfile(context.Background(), "bad name"); prob == nil || prob.Code != domain.CodeInvalidLogin {
		t.Errorf("want invalid login, got %v", prob)
	}
	for _, call := range f.CallLog() {
		if call == "/users/bad%20name" {
			t.Error("malformed login reached GitHub")
		}
	}
}

func TestStarsPagingAndETags(t *testing.T) {
	f := fake(t, 10000)
	c := New(Options{BaseURL: f.URL(), UserAgent: "StarVault/test"})
	ctx := context.Background()
	first, prob := c.Stars(ctx, "maya-dev", 1, "")
	if prob != nil {
		t.Fatal(prob)
	}
	if len(first.Repos) != 100 || first.LastPage != 101 || first.ETag == "" {
		t.Fatalf("page 1: %d repos, last %d, etag %q", len(first.Repos), first.LastPage, first.ETag)
	}
	if first.Repos[0].FullName != "owner0/repo-0" || first.Repos[0].StarredAt.IsZero() || first.Repos[0].ID != 1000 {
		t.Errorf("newest star first with starred_at: %+v", first.Repos[0])
	}
	total, skipped := 0, 0
	for page := 1; page <= first.LastPage; page++ {
		sp, prob := c.Stars(ctx, "maya-dev", page, "")
		if prob != nil {
			t.Fatal(prob)
		}
		total += len(sp.Repos)
		skipped += sp.Skipped
	}
	if total != 10000 || skipped != 1 {
		t.Errorf("total %d skipped %d", total, skipped)
	}
	again, prob := c.Stars(ctx, "maya-dev", 1, first.ETag)
	if prob != nil || !again.NotModified {
		t.Errorf("unchanged page should be 304: %+v %v", again, prob)
	}
}

func TestRateLimit(t *testing.T) {
	f := fake(t, 500)
	f.Limit = 3
	c := New(Options{BaseURL: f.URL(), UserAgent: "StarVault/test"})
	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		if _, prob := c.Stars(ctx, "maya-dev", i, ""); prob != nil {
			t.Fatalf("page %d: %v", i, prob)
		}
	}
	if rl := c.RateLimit(); !rl.Known || rl.Remaining != 0 {
		t.Fatalf("limit %+v", rl)
	}
	calls := len(f.CallLog())
	_, prob := c.Stars(ctx, "maya-dev", 4, "")
	if prob == nil || prob.Code != domain.CodeRateLimited || prob.Retry.At.IsZero() {
		t.Fatalf("want rateLimited with a reset time, got %v", prob)
	}
	if len(f.CallLog()) != calls {
		t.Error("the governor should stop before sending a request GitHub would refuse")
	}
}

func TestRateLimitResponse(t *testing.T) {
	f := fake(t, 10)
	f.Limit = 1
	c := New(Options{BaseURL: f.URL(), UserAgent: "StarVault/test"})
	f.Limit = 1
	ctx := context.Background()
	c.Stars(ctx, "maya-dev", 1, "")
	// Forget what we know, so the next request reaches GitHub and gets a 403.
	c.mu.Lock()
	c.limit = RateLimit{}
	c.mu.Unlock()
	_, prob := c.Stars(ctx, "maya-dev", 1, "")
	if prob == nil || prob.Code != domain.CodeRateLimited {
		t.Fatalf("want rateLimited from a 403, got %v", prob)
	}
}

func TestOffline(t *testing.T) {
	c := New(Options{BaseURL: "http://127.0.0.1:1", UserAgent: "StarVault/test", HTTP: &http.Client{Timeout: 2 * time.Second}})
	_, prob := c.LookupProfile(context.Background(), "maya-dev")
	if prob == nil || prob.Code != domain.CodeOffline {
		t.Fatalf("want offline, got %v", prob)
	}
}

func TestLastPage(t *testing.T) {
	link := `<https://api.github.com/user/7/starred?per_page=100&page=2>; rel="next", <https://api.github.com/user/7/starred?per_page=100&page=13>; rel="last"`
	if n := lastPage(link); n != 13 {
		t.Errorf("lastPage = %d", n)
	}
	if n := lastPage(""); n != 0 {
		t.Errorf("empty = %d", n)
	}
}

func TestRepository(t *testing.T) {
	f := testsupport.NewFakeGitHub()
	defer f.Close()
	f.AddRepo(&testsupport.FakeRepo{ID: 1, FullName: "o/a", DefaultBranch: "main", PushedAt: time.Now()})
	f.AddRepo(&testsupport.FakeRepo{ID: 2, FullName: "o/b", DefaultBranch: "main"})
	f.AddRepo(&testsupport.FakeRepo{ID: 3, FullName: "o/c", DefaultBranch: "main", Disabled: true})
	c := New(Options{BaseURL: f.URL(), UserAgent: "StarVault/test"})
	ctx := context.Background()

	r, prob := c.Repository(ctx, 1)
	if prob != nil || r.State != RepoPresent || r.Repo.FullName != "o/a" || r.Repo.ID != 1 {
		t.Fatalf("present: %+v %v", r, prob)
	}
	f.Rename(1, "new/a")
	if r, _ := c.Repository(ctx, 1); r.Repo.FullName != "new/a" {
		t.Fatalf("renamed: %+v", r)
	}
	f.Delete(2)
	if r, prob := c.Repository(ctx, 2); prob != nil || r.State != RepoGone {
		t.Fatalf("gone: %+v %v", r, prob)
	}
	if r, prob := c.Repository(ctx, 99); prob != nil || r.State != RepoGone {
		t.Fatalf("never existed: %+v %v", r, prob)
	}
	f.Restore(2)
	f.BlockRepo(2, "dmca")
	if r, prob := c.Repository(ctx, 2); prob != nil || r.State != RepoBlocked || r.Reason != "dmca" {
		t.Fatalf("blocked: %+v %v", r, prob)
	}
	if r, prob := c.Repository(ctx, 3); prob != nil || r.State != RepoBlocked || r.Reason != "tos" {
		t.Fatalf("disabled: %+v %v", r, prob)
	}
	// Answers that say nothing are problems, never "gone".
	f.Fail5xx(1)
	if _, prob := c.Repository(ctx, 1); prob == nil || prob.Code != domain.CodeGitHubFailed {
		t.Fatalf("5xx: %v", prob)
	}
	f.SecondaryLimit(1)
	if _, prob := c.Repository(ctx, 1); prob == nil || prob.Code != domain.CodeRateLimited {
		t.Fatalf("secondary limit: %v", prob)
	}
	// The secondary limit's Retry-After holds back further requests.
	calls := len(f.CallLog())
	if _, prob := c.Repository(ctx, 1); prob == nil || prob.Code != domain.CodeRateLimited || len(f.CallLog()) != calls {
		t.Fatalf("governor after Retry-After: %v", prob)
	}
	time.Sleep(1100 * time.Millisecond)
	if r, prob := c.Repository(ctx, 1); prob != nil || r.State != RepoPresent {
		t.Fatalf("after Retry-After: %+v %v", r, prob)
	}
}
