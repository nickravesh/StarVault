//go:build !production

package vault

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/platform"
	"starvault/core/testsupport"
)

const testToken = "github_pat_11TESTTEST0fakefakefakefake_0123456789abcdef"

// holds returns the files under the folders that contain the token.
func holds(t *testing.T, token string, dirs ...string) []string {
	t.Helper()
	var out []string
	for _, d := range dirs {
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return nil
			}
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(token)) {
				out = append(out, p)
			}
			return nil
		})
	}
	return out
}

// A token is checked, kept in the secret store only, used for the API, and
// found again at the next launch.
func TestSetToken(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	w := newWorld(t, 3, nil)
	w.gh.Limit = 60
	secrets := &platform.MemorySecret{}
	s, _ := w.living(t, func(c *Config) { c.Secrets = secrets })
	s.LoadToken()
	w.keepAll(t, s, 3)
	if st := s.Token(); st.Status != TokenNone {
		t.Fatalf("no token yet: %+v", st)
	}

	if st, prob := s.SetToken(ctx, "ghp_notknownnotknownnotknown"); prob == nil || st.Status != TokenNone {
		t.Fatalf("GitHub doesn't know it: %+v %v", st, prob)
	}
	if _, err := secrets.Get(); err == nil {
		t.Fatal("a token GitHub refused was stored")
	}
	exp := time.Now().Add(60 * 24 * time.Hour).UTC().Truncate(time.Second)
	w.gh.AddToken(testToken, testsupport.FakeToken{Login: "maya-dev", Expires: exp})
	st, prob := s.SetToken(ctx, testToken+"\n")
	if prob != nil || st.Status != TokenOK || st.Info.Login != "maya-dev" || !st.Info.ExpiresAt.Equal(exp) || st.SessionOnly || st.Notice != "" {
		t.Fatalf("set: %+v %v", st, prob)
	}
	waitFor(t, "star lists read with it", 10*time.Second, func() bool { return w.gh.TokenUsed(testToken) > 3 })
	sum, _ := s.Summary(ctx)
	b, _ := json.Marshal(sum)
	if bytes.Contains(b, []byte(testToken)) || strings.Contains(logged.String(), testToken) {
		t.Error("the token is in the summary or the log")
	}
	if sum.RateLimit.Limit != 5000 || sum.Token.Status != TokenOK {
		t.Errorf("summary: %+v %+v", sum.RateLimit, sum.Token)
	}
	s.Close()
	if in := holds(t, testToken, w.dataDir, w.vaultDir); len(in) > 0 {
		t.Errorf("the token is in %v", in)
	}

	s2, _ := w.living(t, func(c *Config) { c.Secrets = secrets })
	used := w.gh.TokenUsed(testToken)
	anonymous := w.gh.Used()
	s2.LoadToken()
	if _, prob := s2.OpenLastVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "the next launch uses it", 10*time.Second, func() bool { return w.gh.TokenUsed(testToken) > used })
	if w.gh.Used() != anonymous {
		t.Errorf("%d anonymous requests although a token is stored", w.gh.Used()-anonymous)
	}

	if prob := s2.RemoveToken(); prob != nil {
		t.Fatal(prob)
	}
	if _, err := secrets.Get(); err == nil || s2.Token().Status != TokenNone {
		t.Errorf("removed: %+v", s2.Token())
	}
	waitFor(t, "anonymous again", 10*time.Second, func() bool { return w.gh.Used() > anonymous })
}

// A revoked token stops nothing: StarVault carries on without it, says so
// once, and takes a new one.
func TestTokenStops(t *testing.T) {
	w := newWorld(t, 2, nil)
	w.gh.Limit = 5000
	secrets := &platform.MemorySecret{}
	s, _ := w.living(t, func(c *Config) { c.Secrets = secrets })
	s.LoadToken()
	w.keepAll(t, s, 2)
	w.gh.AddToken(testToken, testsupport.FakeToken{Login: "maya-dev"})
	if _, prob := s.SetToken(ctx, testToken); prob != nil {
		t.Fatal(prob)
	}
	w.gh.RevokeToken(testToken)
	waitFor(t, "GitHub's refusal", 10*time.Second, func() bool { return s.Token().Status == TokenStopped })
	if s.Token().Notice != NoticeStopped {
		t.Errorf("it's said: %+v", s.Token())
	}
	used := w.gh.Used()
	waitFor(t, "star lists without it", 10*time.Second, func() bool { return w.gh.Used() > used })
	s.DismissTokenNotice(NoticeStopped)
	if st := s.Token(); st.Notice != "" || st.Status != TokenStopped {
		t.Errorf("once: %+v", st)
	}
	s.Close()

	// Still refused at the next launch: nothing is said again. Accepted
	// again: it's used.
	s2, _ := w.living(t, func(c *Config) { c.Secrets = secrets })
	s2.LoadToken()
	waitFor(t, "it's read", 5*time.Second, func() bool { return !s2.tokenPending() })
	if st := s2.Token(); st.Status != TokenStopped || st.Notice != "" {
		t.Errorf("next launch: %+v", st)
	}
	s2.Close()
	w.gh.AddToken(testToken, testsupport.FakeToken{Login: "maya-dev"})
	s3, _ := w.living(t, func(c *Config) { c.Secrets = secrets })
	s3.LoadToken()
	waitFor(t, "it works again", 5*time.Second, func() bool { return s3.Token().Status == TokenOK })
}

// Expiring soon is said once; without a secret store the token lasts for
// the session; and the offer comes once, over 1,500 stars.
func TestTokenNotices(t *testing.T) {
	w := newWorld(t, 0, nil)
	s, _ := w.living(t, func(c *Config) { c.Secrets = &platform.MemorySecret{Err: platform.ErrNoSecretStore} })
	w.gh.AddToken(testToken, testsupport.FakeToken{Login: "maya-dev", Expires: time.Now().Add(6 * 24 * time.Hour)})
	st, prob := s.SetToken(ctx, testToken)
	if prob != nil || !st.SessionOnly || st.Notice != NoticeExpiring {
		t.Fatalf("no store, expiring: %+v %v", st, prob)
	}
	s.DismissTokenNotice(NoticeExpiring)
	if s.Token().Notice != "" {
		t.Error("said once")
	}
	if s.readSettings().Token != nil {
		t.Error("a token for this session isn't remembered")
	}
	if prob := s.RemoveToken(); prob != nil {
		t.Errorf("removing it: %v", prob)
	}

	none := s.Token()
	if got := s.tokenOffer(none, domain.TokenOfferStars).Notice; got != "" {
		t.Errorf("no offer for a short list: %q", got)
	}
	if got := s.tokenOffer(none, domain.TokenOfferStars+1).Notice; got != NoticeOffer {
		t.Errorf("offer: %q", got)
	}
	s.DismissTokenNotice(NoticeOffer)
	if got := s.tokenOffer(none, 5000).Notice; got != "" {
		t.Errorf("offered once: %q", got)
	}
}
