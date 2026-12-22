package applog

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestRotates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	f, err := Open(dir, 1000, 3)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("x", 99) + "\n"
	for range 75 { // 7.5 files' worth
		if _, err := f.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	es, _ := os.ReadDir(dir)
	total := int64(0)
	for _, e := range es {
		st, _ := e.Info()
		if st.Size() > 1000 || st.Size()%100 != 0 {
			t.Errorf("%s is %d bytes: too large, or a line was cut", e.Name(), st.Size())
		}
		total += st.Size()
	}
	if len(es) != 3 || total < 2000 {
		t.Errorf("%d files, %d bytes", len(es), total)
	}
	f.Close()
	if _, err := f.Write([]byte(line)); err == nil {
		t.Error("wrote after Close")
	}
	// The next run carries on in the same file.
	f, _ = Open(dir, 1000, 3)
	defer f.Close()
	f.Write([]byte("newest\n"))
	if got := f.Tail(2); len(got) != 2 || got[1] != "newest" || got[0]+"\n" != line {
		t.Errorf("tail %q", got)
	}
	if got := f.Tail(1000); len(got) > 30 || got[len(got)-1] != "newest" {
		t.Errorf("the whole log is %d lines", len(got))
	}
}

// Every way a secret could get into a log line.
func TestLogHasNoSecrets(t *testing.T) {
	dir := t.TempDir()
	f, err := Open(dir, MaxBytes, Keep)
	if err != nil {
		t.Fatal(err)
	}
	l := New(f)
	hidden := []string{
		"ghp_abcdefghijklmnopqrstuvwxyz0123456789", "github_pat_11ABCDEFG0abcdefghijkl_mnopqrstuvwxyz0123456789",
		"gho_16C7e42F292c6912E7710c838347Ae178B4a", "hunter2", "p@ss/w0rd", "dXNlcjpwYXNz", "s3cr3t",
	}
	l.Info("using " + hidden[0])
	l.Info("clone", "detail", "fatal: unable to access 'https://user:"+hidden[3]+"@proxy.example:8080/'")
	l.Error("proxy", "err", errors.New("CONNECT http://me:"+hidden[4]+"@10.0.0.1:3128 failed"))
	l.Info("header", "h", "Proxy-Authorization: Basic "+hidden[5], "g", "authorization: bearer "+hidden[1])
	l.With("token", hidden[2]).Info("with")
	l.Info("group", slog.Group("g", "url", "socks5h://a:"+hidden[3]+"@h", "form", "password="+hidden[6]+"&x=1"))
	l.Info("json", "body", `{"secret":"`+hidden[6]+`","access_token" : "`+hidden[6]+`"}`)
	l.Info("struct", "v", struct{ A, B string }{"x", hidden[1]})
	l.Info(strings.Repeat("a", maxLine-10) + " " + hidden[0])
	Lines(l).Write([]byte("internal problem: " + hidden[1] + "\n"))
	f.Close()
	b, _ := os.ReadFile(filepath.Join(dir, "starvault.log"))
	for _, h := range hidden {
		if strings.Contains(string(b), h) || strings.Contains(string(b), h[:min(len(h), 14)]) {
			t.Errorf("%s is in the log:\n%s", h, b)
		}
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 10 {
		t.Errorf("%d lines", len(lines))
	}
	for _, s := range lines {
		var v map[string]any
		if err := json.Unmarshal([]byte(s), &v); err != nil || v["time"] == nil || v["level"] == nil {
			t.Errorf("not a log entry: %s (%v)", s, err)
		}
	}
	if st, _ := os.Stat(filepath.Join(dir, "starvault.log")); st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("others can read the log: %v", st.Mode())
	}
	// What isn't secret stays readable.
	for _, s := range []string{"https://github.com/orbit/engine.git", "user@example.com wrote", "commit 16c7e42f292c6912e7710c838347ae178b4a1234", "1 token needed", "git@github.com:orbit/engine"} {
		if got := Secrets(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

func TestWritesFromManyPlaces(t *testing.T) {
	f, err := Open(t.TempDir(), 5000, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	l := New(f)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 20 {
				l.Info("op", "i", i)
			}
		})
	}
	wg.Wait()
	for _, s := range f.Tail(1000) {
		if !json.Valid([]byte(s)) {
			t.Errorf("mixed up: %q", s)
		}
	}
	if n := len(f.Tail(1000)); n != 160 {
		t.Errorf("%d lines, want 160", n)
	}
}

func TestScrubber(t *testing.T) {
	text := strings.Join([]string{
		`vault at /Users/kim/Star Vault, data in /Users/kim/Library/Application Support/StarVault`,
		`{"detail":"fatal: could not read /Users/kim/Star Vault/orbit/engine/.git/HEAD"}`,
		`https://github.com/orbit/engine.git and git@github.com:secret-org/plans and https://api.github.com/repos/other/thing`,
		`staging /Users/kim/Star Vault/.starvault/staging/123 opened /Users/kim/Star Vault/.starvault/opened/engine@2026-12-22/x`,
		`orbit/engine failed; ORBIT/Engine. Then "toolsmith/fast.json", (loose/harbor (2)) and @maya-dev,maya-dev maya-devil`,
		`path /Users/kimberly/x stays, 3/4 done, and/or`,
	}, "\n")
	names := &Scrubber{Home: "/Users/kim", Vault: "/Users/kim/Star Vault", HideNames: true,
		Names: []string{"orbit/engine", "toolsmith/fast.json", "loose/harbor"}, Logins: []string{"maya-dev", "maya"}}
	got := names.Clean(text)
	for _, bad := range []string{"/Users/kim/", "Star Vault", "orbit", "engine", "Engine", "secret-org", "plans", "other/thing", "toolsmith", "fast.json", "harbor", "maya-dev "} {
		if strings.Contains(got, bad) {
			t.Errorf("%q is still there:\n%s", bad, got)
		}
	}
	for _, good := range []string{"~/Library/Application Support/StarVault", "<vault>/<repo>/.git/HEAD", "https://github.com/<repo>", ".starvault/opened/<repo>/x",
		"/Users/kimberly/x stays, 3/4 done, and/or", "@<profile>,<profile> maya-devil"} {
		if !strings.Contains(got, good) {
			t.Errorf("%q should be there:\n%s", good, got)
		}
	}
	names.HideNames = false
	got = names.Clean(text)
	if !strings.Contains(got, "<vault>/orbit/engine/.git/HEAD") || !strings.Contains(got, "maya-dev") || strings.Contains(got, "/Users/kim/") {
		t.Errorf("with names:\n%s", got)
	}
	// Windows, as it is and as JSON writes it.
	w := &Scrubber{Home: `C:\Users\kim`, Vault: `C:\Users\kim\StarVault`, HideNames: true, Names: []string{"orbit/engine"}}
	got = w.Clean(`c:\users\Kim\StarVault\orbit\engine and "C:\\Users\\kim\\StarVault\\orbit\\engine\\x" and C:/Users/kim/AppData, D:\y\orbit\engine`)
	if want := `<vault>\<repo> and "<vault>\\<repo>\\x" and ~/AppData, D:\y\<repo>`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
