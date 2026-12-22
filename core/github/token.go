package github

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"starvault/core/domain"
)

// The optional GitHub token (ADR-008). It goes to the API's own host and
// nowhere else: not to another host, not across a redirect to one, not to
// git, and not into a problem, a log or a file.

// TokenAccess says what a token may do beyond reading public data.
type TokenAccess string

const (
	// TokenReads: nothing. Also for fine-grained tokens, whose permissions
	// GitHub doesn't report.
	TokenReads TokenAccess = "read"
	// TokenWrites: it can change something of the account's.
	TokenWrites TokenAccess = "write"
	// TokenChangesRepos: it can change the account's repos.
	TokenChangesRepos TokenAccess = "repos"
)

// TokenInfo is what GitHub says about a token. It never holds the token.
type TokenInfo struct {
	Login string `json:"login"`
	// Limit is how many requests an hour it allows.
	Limit     int         `json:"limit"`
	ExpiresAt time.Time   `json:"expiresAt,omitzero"`
	Access    TokenAccess `json:"access"`
	// FineGrained tokens don't tell what they can do.
	FineGrained bool `json:"fineGrained"`
}

// tokenRE accepts GitHub's formats: a prefix and letters, digits and
// underscores, or the older 40 hex digits. Anything else can't be a token,
// and could smuggle something into a header.
var tokenRE = regexp.MustCompile(`^[A-Za-z0-9_]{20,255}$`)

// CleanToken trims what people paste around a token. ok is false for text
// that can't be one.
func CleanToken(s string) (token string, ok bool) {
	s = strings.Trim(strings.TrimSpace(s), "\"'`")
	return s, tokenRE.MatchString(s)
}

// SetToken uses a token from now on; "" goes back to anonymous. What GitHub
// said about the hourly limit no longer applies.
func (c *Client) SetToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if token == c.token {
		return
	}
	c.token = token
	c.limit = RateLimit{}
}

// OnTokenRejected calls fn when GitHub refuses the token in use: it expired
// or was revoked. The client carries on anonymously.
func (c *Client) OnTokenRejected(fn func()) {
	c.mu.Lock()
	c.rejected = fn
	c.mu.Unlock()
}

// authorize adds the token to a request to the API's own host, and returns
// the token used.
func (c *Client) authorize(req *http.Request) string {
	c.mu.Lock()
	t := c.token
	c.mu.Unlock()
	if t == "" || !c.own(req.URL) {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+t)
	return t
}

// own reports whether u is the API itself: the same scheme and host.
func (c *Client) own(u *url.URL) bool {
	b, err := url.Parse(c.base)
	return err == nil && u.Scheme == b.Scheme && strings.EqualFold(u.Host, b.Host)
}

// redirect keeps the token on the API's own redirects (a renamed repo) and
// takes it off any other. Go would keep it for a subdomain.
func (c *Client) redirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("stopped after %d redirects", len(via))
	}
	if !c.own(req.URL) {
		req.Header.Del("Authorization")
	}
	return nil
}

// reject drops a token GitHub refused, unless it was replaced meanwhile.
func (c *Client) reject(token string) {
	c.mu.Lock()
	if c.token != token {
		c.mu.Unlock()
		return
	}
	c.token, c.limit = "", RateLimit{}
	fn := c.rejected
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// expiryLayouts are how GitHub writes a token's expiry.
var expiryLayouts = []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700", time.RFC3339}

// CheckToken asks GitHub about a token without using it for anything else.
// It doesn't wait for the anonymous limit: that's often why it's added.
func (c *Client) CheckToken(ctx context.Context, token string) (TokenInfo, *domain.Problem) {
	token, ok := CleanToken(token)
	if !ok {
		return TokenInfo{}, domain.NewProblem(domain.CodeInvalidToken, domain.ScopeInput, "That doesn't look like a GitHub token.", "")
	}
	req, err := c.request(ctx, "/user", "", "")
	if err != nil {
		return TokenInfo{}, domain.Internal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return TokenInfo{}, offline(err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		resp.Body.Close()
		return TokenInfo{}, domain.NewProblem(domain.CodeInvalidToken, domain.ScopeInput, "GitHub doesn't accept that token. It may have expired or been revoked.", "401 from /user")
	default:
		defer resp.Body.Close()
		if p := tokenLimit(resp); p != nil {
			return TokenInfo{}, p
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return TokenInfo{}, domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeInput, "GitHub couldn't check that token. Try again in a moment.", fmt.Sprintf("%d from /user", resp.StatusCode))
	}
	var u struct {
		Login string `json:"login"`
	}
	if err := decode(resp, &u); err != nil || !loginRE.MatchString(u.Login) {
		return TokenInfo{}, domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeInput, "GitHub sent a reply StarVault couldn't read.", "/user")
	}
	info := TokenInfo{Login: u.Login, Access: TokenReads, FineGrained: strings.HasPrefix(token, "github_pat_")}
	if lim, ok := parseLimit(resp.Header); ok {
		info.Limit = lim.Limit
	}
	if exp := resp.Header.Get("github-authentication-token-expiration"); exp != "" {
		for _, l := range expiryLayouts {
			if t, err := time.Parse(l, exp); err == nil {
				info.ExpiresAt = t.UTC()
				break
			}
		}
	}
	info.Access = scopeAccess(resp.Header.Get("X-OAuth-Scopes"))
	return info, nil
}

// tokenLimit is a limit the token itself has reached.
func tokenLimit(resp *http.Response) *domain.Problem {
	if lim, ok := parseLimit(resp.Header); ok && lim.Remaining == 0 {
		return domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeInput,
			fmt.Sprintf("That token has used up its hourly limit. Try again after %s.", lim.Reset.Local().Format("15:04")), "")
	}
	return nil
}

// scopeAccess reads a classic token's scopes. Any scope that isn't known to
// only read counts as writing.
func scopeAccess(scopes string) TokenAccess {
	access := TokenReads
	for _, s := range strings.Split(scopes, ",") {
		s = strings.TrimSpace(s)
		switch {
		case s == "" || s == "user:email" || strings.HasPrefix(s, "read:"):
		case s == "public_repo" || s == "workflow" || s == "delete_repo" || s == "admin:org" || strings.HasPrefix(s, "repo"):
			return TokenChangesRepos
		default:
			access = TokenWrites
		}
	}
	return access
}
