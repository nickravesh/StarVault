package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/testsupport"
)

const goodToken = "github_pat_11AAAAAAA0fakefakefakefake_0123456789abcdef"

func TestCheckToken(t *testing.T) {
	f := testsupport.NewFakeGitHub()
	defer f.Close()
	f.Limit, f.Reset = 1, time.Now().Add(time.Hour)
	c := New(Options{BaseURL: f.URL()})
	// The anonymous limit is used up: checking a token must still work.
	_, _ = c.LookupProfile(context.Background(), "someone")
	if _, prob := c.LookupProfile(context.Background(), "other"); prob == nil || prob.Code != domain.CodeRateLimited {
		t.Fatalf("the limit: %v", prob)
	}
	exp := time.Now().Add(90 * 24 * time.Hour).UTC().Truncate(time.Second)
	f.AddToken(goodToken, testsupport.FakeToken{Login: "maya-dev", Expires: exp})
	info, prob := c.CheckToken(context.Background(), "  "+goodToken+"\n")
	if prob != nil || info.Login != "maya-dev" || info.Limit != 5000 || !info.ExpiresAt.Equal(exp) || info.Access != TokenReads || !info.FineGrained {
		t.Fatalf("info %+v %v", info, prob)
	}
	// Checking isn't using.
	if l := c.RateLimit(); l.Limit != 1 {
		t.Errorf("the limit after a check: %+v", l)
	}
	for scopes, want := range map[string]TokenAccess{"": TokenReads, "read:user, user:email": TokenReads, "gist": TokenWrites,
		"public_repo": TokenChangesRepos, "gist, repo": TokenChangesRepos, "repo:status": TokenChangesRepos, "something:new": TokenWrites} {
		f.AddToken("ghp_classicclassicclassic", testsupport.FakeToken{Login: "maya-dev", Scopes: &scopes})
		if info, prob := c.CheckToken(context.Background(), "ghp_classicclassicclassic"); prob != nil || info.Access != want || info.FineGrained {
			t.Errorf("scopes %q: %+v %v, want %s", scopes, info, prob, want)
		}
	}
	calls := len(f.CallLog())
	for _, bad := range []string{"", "short", "has spaces in the middle of it", goodToken + "\r\nX-Evil: 1", "https://github.com/settings/tokens"} {
		if _, prob := c.CheckToken(context.Background(), bad); prob == nil || prob.Code != domain.CodeInvalidToken {
			t.Errorf("%q: %v", bad, prob)
		}
	}
	if len(f.CallLog()) != calls {
		t.Error("text that can't be a token must not be sent")
	}
	_, prob = c.CheckToken(context.Background(), "ghp_unknownunknownunknown")
	if prob == nil || prob.Code != domain.CodeInvalidToken {
		t.Fatalf("an unknown token: %v", prob)
	}
	if b, _ := json.Marshal(prob); strings.Contains(string(b), "ghp_unknown") {
		t.Errorf("a problem names the token: %s", b)
	}
}

// With a token the limit is the token's; when GitHub refuses it, the same
// request succeeds anonymously and the owner is told once.
func TestTokenUseAndRejection(t *testing.T) {
	f := testsupport.NewFakeGitHub()
	defer f.Close()
	f.Limit = 60
	f.AddUser(&testsupport.FakeUser{ID: 1, Login: "maya-dev"})
	f.AddToken(goodToken, testsupport.FakeToken{Login: "maya-dev"})
	c := New(Options{BaseURL: f.URL()})
	rejected := 0
	c.OnTokenRejected(func() { rejected++ })
	c.SetToken(goodToken)
	if _, prob := c.Stars(context.Background(), "maya-dev", 1, ""); prob != nil {
		t.Fatal(prob)
	}
	if c.RateLimit().Limit != 5000 || f.Used() != 0 || f.TokenUsed(goodToken) != 1 {
		t.Errorf("limit %+v, anonymous requests %d", c.RateLimit(), f.Used())
	}
	f.RevokeToken(goodToken)
	for range 2 {
		if _, prob := c.Stars(context.Background(), "maya-dev", 1, ""); prob != nil {
			t.Fatalf("after revoking: %v", prob)
		}
	}
	if rejected != 1 || c.RateLimit().Limit != 60 || f.Used() != 2 {
		t.Errorf("rejected %d times, limit %+v, anonymous requests %d", rejected, c.RateLimit(), f.Used())
	}
}

// The token never reaches another host, whatever GitHub's API redirects to,
// and does stay on the API's own redirects.
func TestTokenStaysHome(t *testing.T) {
	var leaked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = append(leaked, r.Header.Get("Authorization"))
		fmt.Fprint(w, `{"id":5,"full_name":"a/b"}`)
	}))
	defer other.Close()
	home := ""
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/a/away":
			http.Redirect(w, r, other.URL+"/repositories/5", http.StatusMovedPermanently)
		case "/repos/a/old":
			http.Redirect(w, r, "/repositories/5", http.StatusMovedPermanently)
		case "/repositories/5":
			home = r.Header.Get("Authorization")
			fmt.Fprint(w, `{"id":5,"full_name":"a/b"}`)
		}
	}))
	defer api.Close()
	c := New(Options{BaseURL: api.URL})
	c.SetToken(goodToken)
	if _, prob := c.RepositoryNamed(context.Background(), "a/away"); prob != nil {
		t.Fatal(prob)
	}
	if len(leaked) != 1 || leaked[0] != "" {
		t.Fatalf("another host was sent %q", leaked)
	}
	if _, prob := c.RepositoryNamed(context.Background(), "a/old"); prob != nil || home != "Bearer "+goodToken {
		t.Errorf("the API's own redirect: %v, %d characters sent", prob, len(home))
	}
}
