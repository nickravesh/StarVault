// Package testsupport provides fakes for tests and for running the app
// against a local GitHub: a fake GitHub API and git fixture repos.
package testsupport

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FakeRepo is a repo the fake GitHub knows.
type FakeRepo struct {
	ID            int64
	FullName      string
	Description   string
	Topics        []string
	Language      string
	DefaultBranch string
	SizeKB        int64
	PushedAt      time.Time
	Stars         int
}

// FakeUser is a GitHub user with a star list (newest star first).
type FakeUser struct {
	ID      int64
	Login   string
	Name    string
	Starred []FakeStar
}

// FakeStar is one starred repo.
type FakeStar struct {
	Repo      *FakeRepo
	StarredAt time.Time
}

// FakeGitHub is an in-memory stand-in for api.github.com. It implements
// what StarVault uses: users, star lists (with star+json, paging, Link and
// ETag headers) and a primary rate limit.
type FakeGitHub struct {
	mu     sync.Mutex
	users  map[string]*FakeUser
	Limit  int // requests per window; 0 means unlimited
	used   int
	Reset  time.Time
	Calls  []string
	Delay  time.Duration
	server *httptest.Server
}

// NewFakeGitHub starts a fake GitHub. Close it with Close.
func NewFakeGitHub() *FakeGitHub {
	f := &FakeGitHub{users: map[string]*FakeUser{}, Reset: time.Now().Add(time.Hour)}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// URL is the fake API's base URL.
func (f *FakeGitHub) URL() string { return f.server.URL }

// Close stops the server.
func (f *FakeGitHub) Close() { f.server.Close() }

// AddUser adds or replaces a user.
func (f *FakeGitHub) AddUser(u *FakeUser) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[strings.ToLower(u.Login)] = u
}

// Used returns how many requests counted against the limit.
func (f *FakeGitHub) Used() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.used
}

// CallLog returns the paths requested so far.
func (f *FakeGitHub) CallLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.Calls...)
}

func (f *FakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	if f.Delay > 0 {
		time.Sleep(f.Delay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, r.URL.RequestURI())
	if f.Limit > 0 {
		if time.Now().After(f.Reset) {
			f.used, f.Reset = 0, time.Now().Add(time.Hour)
		}
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(f.Limit))
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(f.Reset.Unix(), 10))
		if f.used >= f.Limit {
			w.Header().Set("X-RateLimit-Remaining", "0")
			http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
			return
		}
		f.used++
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(f.Limit-f.used))
	}
	if r.Header.Get("User-Agent") == "" {
		http.Error(w, `{"message":"User-Agent required"}`, http.StatusForbidden)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "users" {
		http.NotFound(w, r)
		return
	}
	u := f.users[strings.ToLower(parts[1])]
	if u == nil {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		return
	}
	switch {
	case len(parts) == 2:
		writeJSON(w, r, map[string]any{"id": u.ID, "login": u.Login, "name": u.Name, "avatar_url": "https://avatars.example/" + u.Login, "type": "User"})
	case len(parts) == 3 && parts[2] == "starred":
		f.serveStarred(w, r, u)
	default:
		http.NotFound(w, r)
	}
}

func (f *FakeGitHub) serveStarred(w http.ResponseWriter, r *http.Request, u *FakeUser) {
	per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if per <= 0 {
		per = 30
	}
	if per > 100 {
		per = 100
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}
	last := (len(u.Starred) + per - 1) / per
	if last > 1 {
		w.Header().Set("Link", fmt.Sprintf(`<%s/users/%s/starred?per_page=%d&page=%d>; rel="next", <%s/users/%s/starred?per_page=%d&page=%d>; rel="last"`,
			f.server.URL, u.Login, per, min(page+1, last), f.server.URL, u.Login, per, last))
	}
	start, end := (page-1)*per, page*per
	if start > len(u.Starred) {
		start = len(u.Starred)
	}
	if end > len(u.Starred) {
		end = len(u.Starred)
	}
	star := strings.Contains(r.Header.Get("Accept"), "star+json")
	var items []any
	for _, s := range u.Starred[start:end] {
		repo := map[string]any{
			"id": s.Repo.ID, "full_name": s.Repo.FullName, "description": s.Repo.Description, "topics": s.Repo.Topics,
			"language": s.Repo.Language, "default_branch": s.Repo.DefaultBranch, "size": s.Repo.SizeKB,
			"pushed_at": s.Repo.PushedAt.UTC().Format(time.RFC3339), "archived": false, "fork": false,
			"stargazers_count": s.Repo.Stars, "html_url": "https://github.com/" + s.Repo.FullName,
		}
		if star {
			items = append(items, map[string]any{"starred_at": s.StarredAt.UTC().Format(time.RFC3339), "repo": repo})
		} else {
			items = append(items, repo)
		}
	}
	if items == nil {
		items = []any{}
	}
	writeJSON(w, r, items)
}

// writeJSON writes v with a content ETag and honours If-None-Match.
func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	b, _ := json.Marshal(v)
	etag := fmt.Sprintf(`W/"%x"`, sha1.Sum(b))
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}
