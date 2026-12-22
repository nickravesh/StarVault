//go:build !production

package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"starvault/core/applog"
	"starvault/core/domain"
	"starvault/core/testsupport"
)

// The log has one line per piece of work, and a report made from it says
// nothing about who, where or which repos unless asked to.
func TestLogAndDiagnostics(t *testing.T) {
	const token = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	w := newWorld(t, 4, map[int]int64{3: 20 << 20}) // #3 waits for an OK
	if err := w.fx.Remove("owner1/repo1"); err != nil {
		t.Fatal(err) // its download fails, with its name in git's message
	}
	f, err := applog.Open(filepath.Join(w.dataDir, "logs"), applog.MaxBytes, applog.Keep)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := w.service(t)
	s.cfg.Log, s.log, s.cfg.LogTail, s.cfg.Version = applog.New(f), applog.New(f), f.Tail, "1.2.3"

	// Before there's a vault.
	r := s.Diagnostics(ctx, false)
	for _, want := range []string{"StarVault:  1.2.3", "Vault:      not open", "Git:        2."} {
		if !strings.Contains(r, want) {
			t.Errorf("without a vault, %q is missing:\n%s", want, r)
		}
	}

	s.LookupProfile(ctx, "maya-dev")
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "two safe and one failed", 20*time.Second, func() bool {
		return counts(t, s).ByStatus[domain.StatusSafe] == 2 && repoNamed(t, s, "owner1/repo1").ProblemCode != ""
	})
	w.gh.AddToken(token, testsupport.FakeToken{Login: "maya-dev"})
	if _, prob := s.SetToken(ctx, token); prob != nil {
		t.Fatal(prob)
	}

	var done, failed int
	for _, l := range f.Tail(10_000) {
		var e struct {
			Msg, Kind, Outcome, Problem string
			Repo, Ms                    int64
		}
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
		if e.Msg != "operation" {
			continue
		}
		switch {
		case e.Kind == "" || e.Repo == 0:
			t.Errorf("an operation without its facts: %s", l)
		case e.Outcome == outcomeDone:
			done++
		case e.Outcome == outcomeFailed && e.Problem != "":
			failed++
		}
	}
	if done != 2 || failed == 0 {
		t.Errorf("%d done, %d failed:\n%s", done, failed, strings.Join(f.Tail(100), "\n"))
	}

	home, _ := os.UserHomeDir()
	r = s.Diagnostics(ctx, false)
	for _, bad := range []string{token, "maya-dev", "owner0", "owner1", "repo1", w.vaultDir, home + "/"} {
		if strings.Contains(r, bad) {
			t.Errorf("the report says %q:\n%s", bad, r)
		}
	}
	for _, want := range []string{"4: ", "Waiting:    size 1", "schema 4", "format 1, at <vault>", "Token:      ok", "operation"} {
		if !strings.Contains(r, want) {
			t.Errorf("%q is missing:\n%s", want, r)
		}
	}
	if r = s.Diagnostics(ctx, true); !strings.Contains(r, "owner1/repo1") || !strings.Contains(r, "maya-dev") || strings.Contains(r, token) || strings.Contains(r, w.vaultDir) {
		t.Errorf("with names:\n%s", r)
	}
	if len(r) > 60_000 {
		t.Errorf("too long for an issue: %d", len(r))
	}
}
