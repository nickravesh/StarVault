// Package github talks to GitHub's REST API: profile lookups, star lists and
// repositories by id.
// It only reads public data, sends an honest User-Agent, uses conditional
// requests, and stops before GitHub's rate limit rather than after
// (system design §3.8, assumptions G1–G5).
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"starvault/core/domain"
)

// DefaultBaseURL is GitHub's API.
const DefaultBaseURL = "https://api.github.com"

// Options configure a Client.
type Options struct {
	BaseURL   string // defaults to DefaultBaseURL
	UserAgent string // e.g. "StarVault/0.2.0"
	HTTP      *http.Client
	Now       func() time.Time
}

// Client is a GitHub API client. It's safe for concurrent use.
type Client struct {
	base string
	ua   string
	http *http.Client
	now  func() time.Time

	mu       sync.Mutex
	limit    RateLimit
	profiles map[string]cachedProfile
	token    string // optional; see token.go
	rejected func()
}

type cachedProfile struct {
	p  domain.Profile
	at time.Time
}

// RateLimit is GitHub's last reported API budget.
type RateLimit struct {
	Limit     int       `json:"limit"`
	Remaining int       `json:"remaining"`
	Reset     time.Time `json:"reset"`
	Known     bool      `json:"known"`
}

// New returns a client.
func New(o Options) *Client {
	if o.BaseURL == "" {
		o.BaseURL = DefaultBaseURL
	}
	if o.UserAgent == "" {
		o.UserAgent = "StarVault"
	}
	hc := http.Client{Timeout: 30 * time.Second}
	if o.HTTP != nil {
		hc = *o.HTTP
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	c := &Client{base: strings.TrimRight(o.BaseURL, "/"), ua: o.UserAgent, http: &hc, now: o.Now, profiles: map[string]cachedProfile{}}
	hc.CheckRedirect = c.redirect
	return c
}

// RateLimit returns the last budget GitHub reported.
func (c *Client) RateLimit() RateLimit {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.limit
}

// profileCacheFor is how long a looked-up profile is reused, so typing on the
// welcome screen doesn't spend the anonymous budget twice on one name.
const profileCacheFor = 10 * time.Minute

// LookupProfile finds a GitHub user and counts their public stars.
func (c *Client) LookupProfile(ctx context.Context, login string) (domain.Profile, *domain.Problem) {
	login, p := NormalizeLogin(login)
	if p != nil {
		return domain.Profile{}, p
	}
	key := strings.ToLower(login)
	c.mu.Lock()
	if cp, ok := c.profiles[key]; ok && c.now().Sub(cp.at) < profileCacheFor {
		c.mu.Unlock()
		return cp.p, nil
	}
	c.mu.Unlock()

	var u struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
		Type      string `json:"type"`
	}
	resp, prob := c.get(ctx, "/users/"+url.PathEscape(login), "", "")
	if prob != nil {
		if prob.Code == domain.CodeRepoNotFound {
			return domain.Profile{}, domain.NewProblem(domain.CodeUserNotFound, domain.ScopeSource,
				fmt.Sprintf("No GitHub user called %s.", login), "404 from /users/"+login)
		}
		return domain.Profile{}, prob
	}
	err := decode(resp, &u)
	if err != nil {
		return domain.Profile{}, domain.Internal(err)
	}
	prof := domain.Profile{ID: u.ID, Login: u.Login, Name: u.Name, AvatarURL: u.AvatarURL, Stars: -1}

	// The star count: ask for one star per page; the last page number is the count.
	resp, prob = c.get(ctx, "/users/"+url.PathEscape(u.Login)+"/starred?per_page=1", "", "")
	if prob == nil {
		last := lastPage(resp.Header.Get("Link"))
		var items []json.RawMessage
		if err := decode(resp, &items); err == nil {
			if last > 0 {
				prof.Stars = last
			} else {
				prof.Stars = len(items)
			}
		}
	} else if prob.Code == domain.CodeRateLimited || prob.Code == domain.CodeOffline {
		return domain.Profile{}, prob
	}
	c.mu.Lock()
	c.profiles[key] = cachedProfile{prof, c.now()}
	c.mu.Unlock()
	return prof, nil
}

// StarPage is one page of a star list.
type StarPage struct {
	Repos       []domain.UpstreamRepo
	ETag        string
	NotModified bool
	// LastPage is the number of the last page, if GitHub said; 0 otherwise.
	LastPage int
	// Skipped counts entries StarVault refused to use (malformed names).
	Skipped int
}

// Stars fetches page (1-based) of a user's star list, newest star first
// (G3). With a stored etag, an unchanged page comes back NotModified (G1).
func (c *Client) Stars(ctx context.Context, login string, page int, etag string) (StarPage, *domain.Problem) {
	login, p := NormalizeLogin(login)
	if p != nil {
		return StarPage{}, p
	}
	path := fmt.Sprintf("/users/%s/starred?per_page=%d&page=%d", url.PathEscape(login), domain.StarsPerPage, page)
	resp, prob := c.get(ctx, path, "application/vnd.github.star+json", etag)
	if prob != nil {
		if prob.Code == domain.CodeRepoNotFound {
			return StarPage{}, domain.NewProblem(domain.CodeUserNotFound, domain.ScopeSource,
				fmt.Sprintf("No GitHub user called %s.", login), "404 from "+path)
		}
		return StarPage{}, prob
	}
	out := StarPage{ETag: resp.Header.Get("ETag"), LastPage: lastPage(resp.Header.Get("Link"))}
	if resp.StatusCode == http.StatusNotModified {
		resp.Body.Close()
		out.NotModified = true
		return out, nil
	}
	var items []struct {
		StarredAt time.Time `json:"starred_at"`
		Repo      apiRepo   `json:"repo"`
	}
	if err := decode(resp, &items); err != nil {
		return StarPage{}, domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeSource, "GitHub sent a reply StarVault couldn't read.", err.Error())
	}
	for _, it := range items {
		if it.Repo.ID == 0 || !ValidFullName(it.Repo.FullName) {
			out.Skipped++
			continue
		}
		r := it.Repo.toDomain()
		r.StarredAt = it.StarredAt
		out.Repos = append(out.Repos, r)
	}
	return out, nil
}

type apiRepo struct {
	ID            int64     `json:"id"`
	FullName      string    `json:"full_name"`
	Description   *string   `json:"description"`
	Topics        []string  `json:"topics"`
	Language      *string   `json:"language"`
	DefaultBranch string    `json:"default_branch"`
	Size          int64     `json:"size"`
	PushedAt      time.Time `json:"pushed_at"`
	Archived      bool      `json:"archived"`
	Fork          bool      `json:"fork"`
	Stars         int       `json:"stargazers_count"`
	HTMLURL       string    `json:"html_url"`
}

func (a apiRepo) toDomain() domain.UpstreamRepo {
	r := domain.UpstreamRepo{ID: a.ID, FullName: a.FullName, Topics: a.Topics, DefaultBranch: a.DefaultBranch,
		SizeKB: a.Size, PushedAt: a.PushedAt, Archived: a.Archived, Fork: a.Fork, Stars: a.Stars, HTMLURL: a.HTMLURL}
	if a.Description != nil {
		r.Description = *a.Description
	}
	if a.Language != nil {
		r.Language = *a.Language
	}
	if r.Topics == nil {
		r.Topics = []string{}
	}
	return r
}

// RepoState is what GET /repositories/{id} says about a repo.
type RepoState string

const (
	RepoPresent RepoState = "present" // 200; the repo may have a new name
	RepoGone    RepoState = "gone"    // 404: deleted, made private or never existed
	RepoBlocked RepoState = "blocked" // 451, or 403 with a block object (G6)
)

// RepoLookup is the answer about one repo.
type RepoLookup struct {
	State RepoState
	Repo  domain.UpstreamRepo // set when present
	// Reason is GitHub's block reason (for example "dmca"), when blocked.
	Reason string
	// ETag names this answer; asked again with it, an unchanged repo comes
	// back present and NotModified, without Repo.
	ETag        string
	NotModified bool
}

// Repository looks a repo up by its numeric id, which survives renames and
// transfers (G7). Answers that say nothing about the repo (5xx, 429, a 403
// without a block, network errors) come back as a problem: the caller tries
// again later and never treats them as gone (system design §3.2).
func (c *Client) Repository(ctx context.Context, id int64) (RepoLookup, *domain.Problem) {
	return c.RepositoryIf(ctx, id, "")
}

// RepositoryIf is Repository, answered cheaply if nothing changed since the
// answer with this ETag.
func (c *Client) RepositoryIf(ctx context.Context, id int64, etag string) (RepoLookup, *domain.Problem) {
	look, prob := c.lookup(ctx, "/repositories/"+strconv.FormatInt(id, 10), etag)
	if prob == nil && look.State == RepoPresent && !look.NotModified && look.Repo.ID != id {
		return RepoLookup{}, domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeRepo, "GitHub sent a reply StarVault couldn't read.", fmt.Sprintf("asked for %d, got %d", id, look.Repo.ID))
	}
	return look, prob
}

// RepositoryNamed looks a repo up by "owner/repo". GitHub redirects a
// renamed repo's old name, so the answer may have another name.
func (c *Client) RepositoryNamed(ctx context.Context, fullName string) (RepoLookup, *domain.Problem) {
	if !ValidFullName(fullName) {
		return RepoLookup{}, domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeInput, "That doesn't look like a GitHub repo.", "input: "+fullName)
	}
	owner, name, _ := strings.Cut(fullName, "/")
	return c.lookup(ctx, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name), "")
}

func (c *Client) lookup(ctx context.Context, path, etag string) (RepoLookup, *domain.Problem) {
	resp, prob := c.do(ctx, path, "", etag)
	if prob != nil {
		return RepoLookup{}, prob
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		var a apiRepo
		if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&a); err != nil || a.ID == 0 || !ValidFullName(a.FullName) {
			return RepoLookup{}, domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeRepo, "GitHub sent a reply StarVault couldn't read.", fmt.Sprintf("decode %s: %v", path, err))
		}
		return RepoLookup{State: RepoPresent, Repo: a.toDomain(), ETag: resp.Header.Get("ETag")}, nil
	case http.StatusNotModified:
		return RepoLookup{State: RepoPresent, NotModified: true, ETag: etag}, nil
	case http.StatusNotFound:
		return RepoLookup{State: RepoGone}, nil
	case http.StatusUnavailableForLegalReasons, http.StatusForbidden:
		var body struct {
			Block *struct {
				Reason string `json:"reason"`
			} `json:"block"`
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = json.Unmarshal(raw, &body)
		if body.Block != nil {
			reason := body.Block.Reason
			if reason == "" {
				reason = "blocked"
			}
			return RepoLookup{State: RepoBlocked, Reason: reason}, nil
		}
		if p := c.limitProblem(resp); p != nil {
			return RepoLookup{}, p
		}
		return RepoLookup{}, domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeRepo, "GitHub refused the request.", fmt.Sprintf("%d from %s: %s", resp.StatusCode, path, raw))
	case http.StatusTooManyRequests:
		if p := c.limitProblem(resp); p != nil {
			return RepoLookup{}, p
		}
		fallthrough
	default:
		p := domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeRepo, "GitHub had a problem. StarVault will try again.", fmt.Sprintf("%d from %s", resp.StatusCode, path))
		p.Retry = domain.Retry{Kind: "auto", At: c.now().Add(time.Minute)}
		return RepoLookup{}, p
	}
}

// request builds a GET to the API.
func (c *Client) request(ctx context.Context, path, accept, etag string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	return req, nil
}

// do performs one GET, honouring and recording the rate limit, and returns
// the response whatever its status. Problems are only the governor's and
// the network's. If GitHub refuses the token, the request is sent again
// without one.
func (c *Client) do(ctx context.Context, path, accept, etag string) (*http.Response, *domain.Problem) {
	if p := c.governor(); p != nil {
		return nil, p
	}
	req, err := c.request(ctx, path, accept, etag)
	if err != nil {
		return nil, domain.Internal(err)
	}
	token := c.authorize(req)
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, domain.NewProblem(domain.CodeOffline, domain.ScopeVault, "Cancelled.", ctx.Err().Error())
		}
		return nil, offline(err)
	}
	if token != "" && resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		c.reject(token)
		return c.do(ctx, path, accept, etag)
	}
	c.recordLimit(resp.Header, token)
	return resp, nil
}

// get performs one GET, honouring and recording the rate limit. A 304 is
// returned as a response, not a problem.
func (c *Client) get(ctx context.Context, path, accept, etag string) (*http.Response, *domain.Problem) {
	resp, prob := c.do(ctx, path, accept, etag)
	if prob != nil {
		return nil, prob
	}
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotModified:
		return resp, nil
	case resp.StatusCode == http.StatusNotFound:
		resp.Body.Close()
		return nil, domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeSource, "Not found on GitHub.", "404 from "+path)
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		defer resp.Body.Close()
		if p := c.limitProblem(resp); p != nil {
			return nil, p
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeVault, "GitHub refused the request.", fmt.Sprintf("%d from %s: %s", resp.StatusCode, path, body))
	default:
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		p := domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeVault, "GitHub had a problem. StarVault will try again.", fmt.Sprintf("%d from %s: %s", resp.StatusCode, path, body))
		p.Retry = domain.Retry{Kind: "auto", At: c.now().Add(time.Minute)}
		return nil, p
	}
}

// governor refuses to send a request GitHub would reject for the rate limit.
func (c *Client) governor() *domain.Problem {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.limit.Known && c.limit.Remaining <= 0 && c.now().Before(c.limit.Reset) {
		return rateLimited(c.limit.Reset)
	}
	return nil
}

// recordLimit remembers the budget, unless the token it's for was changed
// while the request ran.
func (c *Client) recordLimit(h http.Header, token string) {
	l, ok := parseLimit(h)
	if !ok {
		return
	}
	c.mu.Lock()
	if c.token == token {
		c.limit = l
	}
	c.mu.Unlock()
}

func parseLimit(h http.Header) (RateLimit, bool) {
	lim, err1 := strconv.Atoi(h.Get("X-RateLimit-Limit"))
	rem, err2 := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	reset, err3 := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return RateLimit{}, false
	}
	return RateLimit{Limit: lim, Remaining: rem, Reset: time.Unix(reset, 0), Known: true}, true
}

// limitProblem recognises GitHub's primary and secondary rate limits.
func (c *Client) limitProblem(resp *http.Response) *domain.Problem {
	if s := resp.Header.Get("Retry-After"); s != "" {
		if secs, err := strconv.Atoi(s); err == nil {
			at := c.now().Add(time.Duration(secs) * time.Second)
			c.mu.Lock()
			c.limit = RateLimit{Limit: c.limit.Limit, Remaining: 0, Reset: at, Known: true}
			c.mu.Unlock()
			return rateLimited(at)
		}
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return rateLimited(c.RateLimit().Reset)
	}
	return nil
}

func rateLimited(reset time.Time) *domain.Problem {
	p := domain.NewProblem(domain.CodeRateLimited, domain.ScopeVault,
		fmt.Sprintf("Waiting on GitHub's hourly limit until %s.", reset.Local().Format("15:04")),
		"rate limit until "+reset.UTC().Format(time.RFC3339))
	p.Retry = domain.Retry{Kind: "auto", At: reset}
	p.Actions = []string{"addToken"}
	return p
}

func offline(err error) *domain.Problem {
	p := domain.NewProblem(domain.CodeOffline, domain.ScopeVault, "Offline. StarVault will carry on when the connection is back.", err.Error())
	p.Retry = domain.Retry{Kind: "auto"}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		p.Sentence = "GitHub isn't answering. StarVault will try again."
	}
	return p
}

func decode(resp *http.Response, v any) error {
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(v)
}

var lastRE = regexp.MustCompile(`<[^>]*[?&]page=(\d+)[^>]*>;\s*rel="last"`)

// lastPage reads the last page number from a Link header.
func lastPage(link string) int {
	m := lastRE.FindStringSubmatch(link)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}
