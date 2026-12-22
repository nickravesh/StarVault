// Package testsupport provides fakes for tests and for running the app
// against a local GitHub: a fake GitHub API and git fixture repos.
package testsupport

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	Archived      bool

	// Gone makes GitHub answer 404 for it: deleted or made private.
	Gone bool
	// Block, if set, makes GitHub answer 451 with a block object carrying
	// this reason (for example "dmca"). Disabled answers 403 with a block.
	Block    string
	Disabled bool

	// formerly are its earlier names, which GitHub redirects.
	formerly []string
}

// listed reports whether GitHub still shows the repo in star lists.
func (r *FakeRepo) listed() bool { return !r.Gone && r.Block == "" && !r.Disabled }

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
// ETag headers), repositories by id, and the primary and secondary limits.
// Scenario controls (Star, Unstar, Rename, Touch, Delete, Block, Fail5xx,
// SecondaryLimit, ListingFilter) change what it serves, like GitHub
// changing under StarVault.
type FakeGitHub struct {
	mu    sync.Mutex
	users map[string]*FakeUser
	repos map[int64]*FakeRepo
	Limit int // requests per window; 0 means unlimited
	used  int
	Reset time.Time
	Calls []string
	Delay time.Duration

	offline   atomic.Bool
	fail5xx   int // the next n requests answer 502
	secondary int // the next n requests answer 403 with Retry-After
	// ListingFilter, if set, changes the star list served for a login, for
	// truncated or suspect listings.
	ListingFilter func(login string, stars []FakeStar) []FakeStar

	// tokens are the tokens it accepts. Each has its own hourly budget.
	tokens map[string]*FakeToken

	server *httptest.Server
}

// FakeToken is a token the fake GitHub accepts.
type FakeToken struct {
	Login   string
	Limit   int       // requests an hour; 0 means 5,000
	Expires time.Time // sent as the expiry header; after it, 401
	// Scopes is the X-OAuth-Scopes header, for a classic token; nil sends none.
	Scopes *string
	Used   int
}

// AddToken makes the fake GitHub accept a token.
func (f *FakeGitHub) AddToken(token string, t FakeToken) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t.Limit == 0 {
		t.Limit = 5000
	}
	if f.tokens == nil {
		f.tokens = map[string]*FakeToken{}
	}
	f.tokens[token] = &t
}

// RevokeToken makes a token stop working.
func (f *FakeGitHub) RevokeToken(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.tokens, token)
}

// TokenUsed returns how many requests a token made.
func (f *FakeGitHub) TokenUsed(token string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.tokens[token]; t != nil {
		return t.Used
	}
	return 0
}

// NewFakeGitHub starts a fake GitHub. Close it with Close.
func NewFakeGitHub() *FakeGitHub {
	f := &FakeGitHub{users: map[string]*FakeUser{}, repos: map[int64]*FakeRepo{}, Reset: time.Now().Add(time.Hour)}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// URL is the fake API's base URL.
func (f *FakeGitHub) URL() string { return f.server.URL }

// SetOffline makes GitHub unreachable, or reachable again: every request's
// connection is closed without an answer.
func (f *FakeGitHub) SetOffline(off bool) { f.offline.Store(off) }

// Close stops the server.
func (f *FakeGitHub) Close() { f.server.Close() }

// AddUser adds or replaces a user, and registers the repos they starred.
func (f *FakeGitHub) AddUser(u *FakeUser) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[strings.ToLower(u.Login)] = u
	for _, s := range u.Starred {
		f.repos[s.Repo.ID] = s.Repo
	}
}

// RemoveUser makes GitHub answer 404 for a user: renamed or deleted.
func (f *FakeGitHub) RemoveUser(login string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.users, strings.ToLower(login))
}

// AddRepo registers a repo that nobody has starred.
func (f *FakeGitHub) AddRepo(r *FakeRepo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repos[r.ID] = r
}

// Repo returns a registered repo by id, or nil.
func (f *FakeGitHub) Repo(id int64) *FakeRepo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.repos[id]
}

// Change runs fn with the fake locked, so it can change repos and users
// safely while requests are being served. fn must not call the fake's other
// methods (Repo, Rename, …): they take the same lock, so it would deadlock.
// Look repos up first, then change them inside fn.
func (f *FakeGitHub) Change(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// Star adds a repo to the top of a user's star list (newest first).
func (f *FakeGitHub) Star(login string, r *FakeRepo, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.users[strings.ToLower(login)]
	f.repos[r.ID] = r
	u.Starred = slices.Insert(u.Starred, 0, FakeStar{Repo: r, StarredAt: at})
}

// Unstar removes a repo from a user's star list.
func (f *FakeGitHub) Unstar(login string, id int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.users[strings.ToLower(login)]
	u.Starred = slices.DeleteFunc(u.Starred, func(s FakeStar) bool { return s.Repo.ID == id })
}

// Rename gives a repo a new full name; its id stays (G7).
func (f *FakeGitHub) Rename(id int64, fullName string) {
	f.Change(func() {
		r := f.repos[id]
		r.formerly = append(r.formerly, r.FullName)
		r.FullName = fullName
	})
}

// Touch records a push: pushed_at moves (G9).
func (f *FakeGitHub) Touch(id int64, at time.Time) {
	f.Change(func() { f.repos[id].PushedAt = at })
}

// Delete makes a repo answer 404 and leave every star list.
func (f *FakeGitHub) Delete(id int64) {
	f.Change(func() { f.repos[id].Gone = true })
}

// Restore serves a deleted or blocked repo again.
func (f *FakeGitHub) Restore(id int64) {
	f.Change(func() {
		r := f.repos[id]
		r.Gone, r.Block, r.Disabled = false, "", false
	})
}

// BlockRepo makes a repo answer 451 with a block object (a legal takedown).
func (f *FakeGitHub) BlockRepo(id int64, reason string) {
	f.Change(func() { f.repos[id].Block = reason })
}

// Fail5xx makes the next n requests answer 502.
func (f *FakeGitHub) Fail5xx(n int) { f.Change(func() { f.fail5xx = n }) }

// SecondaryLimit makes the next n requests answer 403 with Retry-After: 1,
// as GitHub's secondary rate limits do (G5).
func (f *FakeGitHub) SecondaryLimit(n int) { f.Change(func() { f.secondary = n }) }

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
	if f.offline.Load() {
		panic(http.ErrAbortHandler) // hangs up without an answer
	}
	if f.Delay > 0 {
		time.Sleep(f.Delay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, r.URL.RequestURI())
	if f.fail5xx > 0 {
		f.fail5xx--
		http.Error(w, `{"message":"Server Error"}`, http.StatusBadGateway)
		return
	}
	if f.secondary > 0 {
		f.secondary--
		w.Header().Set("Retry-After", "1")
		http.Error(w, `{"message":"You have exceeded a secondary rate limit."}`, http.StatusForbidden)
		return
	}
	var token *FakeToken
	if auth := r.Header.Get("Authorization"); auth != "" {
		token = f.tokens[strings.TrimPrefix(auth, "Bearer ")]
		if token == nil || (!token.Expires.IsZero() && time.Now().After(token.Expires)) {
			http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
			return
		}
		token.Used++
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(token.Limit))
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(max(token.Limit-token.Used, 0)))
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
		if !token.Expires.IsZero() {
			w.Header().Set("github-authentication-token-expiration", token.Expires.UTC().Format("2006-01-02 15:04:05 MST"))
		}
		if token.Scopes != nil {
			w.Header().Set("X-OAuth-Scopes", *token.Scopes)
		}
	} else if f.Limit > 0 {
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
	if len(parts) == 1 && parts[0] == "user" {
		if token == nil {
			http.Error(w, `{"message":"Requires authentication"}`, http.StatusUnauthorized)
			return
		}
		writeJSON(w, r, map[string]any{"login": token.Login, "id": 1})
		return
	}
	if len(parts) == 2 && parts[0] == "repositories" {
		f.serveRepository(w, r, parts[1])
		return
	}
	if len(parts) == 3 && parts[0] == "repos" {
		f.serveNamed(w, r, parts[1]+"/"+parts[2])
		return
	}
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

func repoJSON(r *FakeRepo) map[string]any {
	return map[string]any{
		"id": r.ID, "full_name": r.FullName, "description": r.Description, "topics": r.Topics,
		"language": r.Language, "default_branch": r.DefaultBranch, "size": r.SizeKB,
		"pushed_at": r.PushedAt.UTC().Format(time.RFC3339), "archived": r.Archived, "fork": false,
		"stargazers_count": r.Stars, "html_url": "https://github.com/" + r.FullName,
	}
}

// serveRepository answers GET /repositories/{id} the way assumption G6
// describes: 200 with the current name, 404, or 451/403 with a block.
func (f *FakeGitHub) serveRepository(w http.ResponseWriter, r *http.Request, idText string) {
	id, _ := strconv.ParseInt(idText, 10, 64)
	repo := f.repos[id]
	switch {
	case repo == nil || repo.Gone:
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	case repo.Block != "":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnavailableForLegalReasons)
		json.NewEncoder(w).Encode(map[string]any{"message": "Repository access blocked",
			"block": map[string]any{"reason": repo.Block, "created_at": "2026-01-01T00:00:00Z", "html_url": "https://github.com/github/dmca"}})
	case repo.Disabled:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]any{"message": "Repository access blocked",
			"block": map[string]any{"reason": "tos", "created_at": "2026-01-01T00:00:00Z"}})
	default:
		writeJSON(w, r, repoJSON(repo))
	}
}

// serveNamed answers GET /repos/{owner}/{repo}: like the lookup by id, with
// a redirect to that for a name the repo no longer has.
func (f *FakeGitHub) serveNamed(w http.ResponseWriter, r *http.Request, name string) {
	for id, repo := range f.repos {
		if strings.EqualFold(repo.FullName, name) {
			f.serveRepository(w, r, strconv.FormatInt(id, 10))
			return
		}
	}
	for id, repo := range f.repos {
		if slices.ContainsFunc(repo.formerly, func(old string) bool { return strings.EqualFold(old, name) }) {
			http.Redirect(w, r, fmt.Sprintf("%s/repositories/%d", f.server.URL, id), http.StatusMovedPermanently)
			return
		}
	}
	http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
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
	var stars []FakeStar
	for _, s := range u.Starred {
		if s.Repo.listed() {
			stars = append(stars, s)
		}
	}
	if f.ListingFilter != nil {
		stars = f.ListingFilter(u.Login, stars)
	}
	last := (len(stars) + per - 1) / per
	if last > 1 {
		w.Header().Set("Link", fmt.Sprintf(`<%s/users/%s/starred?per_page=%d&page=%d>; rel="next", <%s/users/%s/starred?per_page=%d&page=%d>; rel="last"`,
			f.server.URL, u.Login, per, min(page+1, last), f.server.URL, u.Login, per, last))
	}
	start, end := (page-1)*per, page*per
	if start > len(stars) {
		start = len(stars)
	}
	if end > len(stars) {
		end = len(stars)
	}
	star := strings.Contains(r.Header.Get("Accept"), "star+json")
	var items []any
	for _, s := range stars[start:end] {
		repo := repoJSON(s.Repo)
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
