package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
	"starvault/core/localapi"
	"starvault/core/platform"
	"starvault/core/vault"
)

var now = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

// opened records what would have been opened.
type opened struct{ got []string }

func (o *opened) Openers() []platform.Opener {
	return []platform.Opener{{ID: "code", Name: "Visual Studio Code"}, {ID: "zed", Name: "Zed"}}
}
func (o *opened) Terminals() []platform.Opener { return []platform.Opener{{ID: "term", Name: "Term"}} }
func (o *opened) Open(id, dir string) error {
	o.got = append(o.got, id+" "+dir)
	return nil
}
func (o *opened) Run(platform.Command, string) error { return errors.New("not used") }
func (o *opened) Reveal(string) error                { return errors.New("not used") }
func (o *opened) Terminal(id, dir string) error      { return o.Open(id, dir) }

// world is a vault as a closed StarVault leaves it.
type world struct {
	t           *testing.T
	data, vault string
	opened      opened
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dir, err := os.MkdirTemp("", "sv") // short enough for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	w := &world{t: t, data: filepath.Join(dir, "data"), vault: filepath.Join(dir, "vault")}
	w.write(filepath.Join(w.data, "settings.json"), map[string]any{"lastVault": w.vault, "lastVaultId": "v1", "opener": "zed"})
	w.write(filepath.Join(w.vault, ".starvault", "vault.json"), map[string]any{"format": 1, "id": "v1"})

	ctx := context.Background()
	path := filepath.Join(w.data, "vaults", "v1", "index.db")
	db, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	src, err := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	if err != nil {
		t.Fatal(err)
	}
	var stars []domain.UpstreamRepo
	for i, n := range []string{"spf13/cobra", "other/cobra", "charmbracelet/gum", "big/one"} {
		stars = append(stars, domain.UpstreamRepo{ID: int64(i + 1), FullName: n, SizeKB: 100, DefaultBranch: "main", Language: "Go",
			Description: "nice \u009b31m\x1b[31m <b>", StarredAt: now.Add(-time.Duration(i) * time.Hour)})
	}
	stars[3].SizeKB = 20 << 20 // waits for an OK
	if _, _, err := db.UpsertStars(ctx, src.ID, stars, now); err != nil {
		t.Fatal(err)
	}
	db.Close()
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`UPDATE repos SET folder = full_name, last_updated_at = ?, disk_bytes = 31744 WHERE full_name IN ('spf13/cobra', 'charmbracelet/gum')`,
		now.Add(-5*time.Minute).Format("2006-01-02T15:04:05.000000000Z")); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) write(path string, v any) {
	w.t.Helper()
	b, _ := json.Marshal(v)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) run(terminal bool, args ...string) (code int, out, errs string) {
	var o, e bytes.Buffer
	code = Run(context.Background(), args, Env{Stdout: &o, Stderr: &e, Terminal: terminal, DataDir: w.data, Opener: &w.opened, Now: func() time.Time { return now }})
	return code, o.String(), e.String()
}

func TestReadCommands(t *testing.T) {
	w := newWorld(t)
	gum := filepath.Join(w.vault, "charmbracelet", "gum")
	for _, c := range []struct {
		args string
		tty  bool
		code int
		out  string // exact
		errs string // contained
	}{
		{args: "list --sort name", out: "big/one\tneedsOK\t#\t\ncharmbracelet/gum\tsafe\t31744\t2026-12-22T08:55:00Z\nother/cobra\tupdating\t#\t\nspf13/cobra\tsafe\t31744\t2026-12-22T08:55:00Z\n"},
		{args: "find gum", tty: true, out: "NAME                STATUS   SIZE    UPDATED\ncharmbracelet/gum   Safe     32 KB   5 min ago\n"},
		{args: "find cobra -is:safe", out: "other/cobra\tupdating\t#\t\n"},
		{args: "find is:held", out: "big/one\tneedsOK\t#\t\n"},
		{args: "find zebra", code: 2, errs: "Nothing in your vault matches"},
		{args: "path gum", out: gum + "\n"},
		{args: "path Charmbracelet/GUM", out: gum + "\n"},
		{args: "path https://github.com/charmbracelet/gum/tree/main", out: gum + "\n"},
		{args: "path cobra", code: 1, errs: "2 repos are called cobra. Say which one: other/cobra or spf13/cobra."},
		{args: "path nobody/none", code: 2, errs: "nobody/none isn't in your vault."},
		{args: "path other/cobra", code: 1, errs: "isn't downloaded yet"},
		{args: "open gum", out: "Opened charmbracelet/gum in Zed.\n"},
		{args: "open gum --terminal", out: "Opened charmbracelet/gum in a terminal.\n"},
		{args: "add x/y", code: 3, errs: "StarVault isn't running."},
		{args: "update", code: 3, errs: "StarVault isn't running."},
		{args: "list everything", code: 1, errs: "To search, use find."},
		{args: "list --full", code: 1, errs: "list doesn't have an option --full."},
		{args: "list --sort colour", code: 1, errs: "--sort takes"},
		{args: "add x/y --full --current", code: 1, errs: "not both"},
		{args: "remove gum", code: 1, errs: "There's no command called remove."},
		{args: "find", code: 1, errs: "Say what to find"},
	} {
		code, out, errs := w.run(c.tty, strings.Fields(c.args)...)
		if i := strings.Index(c.out, "#"); i >= 0 { // an estimate, whatever it is
			for _, line := range strings.Split(out, "\n") {
				if f := strings.Split(line, "\t"); len(f) == 4 && f[2] != "31744" {
					out = strings.Replace(out, "\t"+f[2]+"\t", "\t#\t", 1)
				}
			}
		}
		if code != c.code || out != c.out || !strings.Contains(errs, c.errs) || (c.errs == "") != (errs == "") {
			t.Errorf("%s: exit %d\n%s%s", c.args, code, out, errs)
		}
	}
	if got := strings.Join(w.opened.got, "|"); got != "zed "+gum+"|term "+gum {
		t.Errorf("opened %s", got)
	}
}

func TestJSON(t *testing.T) {
	w := newWorld(t)
	_, out, _ := w.run(true, "find", "gum", "--json")
	var repos []repoJSON
	if err := json.Unmarshal([]byte(out), &repos); err != nil || len(repos) != 1 {
		t.Fatalf("%v: %s", err, out)
	}
	r := repos[0]
	if r.Name != "charmbracelet/gum" || r.Path != filepath.Join(w.vault, "charmbracelet", "gum") || r.Status != domain.StatusSafe ||
		len(r.From) != 1 || r.From[0] != "stars:maya-dev" || !strings.Contains(r.Description, "\u009b31m") {
		t.Errorf("%+v", r)
	}
	if strings.ContainsAny(out, "\x1b\u009b") {
		t.Errorf("a description can command the terminal: %q", out)
	}
	if code, out, _ := w.run(false, "find", "zebra", "--json"); code != 2 || strings.TrimSpace(out) != "[]" {
		t.Errorf("nothing found: exit %d, %s", code, out)
	}
	code, out, errs := w.run(false, "path", "cobra", "--json")
	var p problemJSON
	if err := json.Unmarshal([]byte(errs), &p); err != nil || code != 1 || out != "" || p.Code != domain.CodeAmbiguousRepo {
		t.Errorf("a problem: exit %d, %q, %q", code, out, errs)
	}
	var st statusJSON
	if _, out, _ := w.run(false, "status", "--json"); json.Unmarshal([]byte(out), &st) != nil || st.Repos != 4 || st.Running || !st.Connected ||
		st.ByStatus[domain.StatusSafe] != 2 || len(st.Profiles) != 1 {
		t.Errorf("status: %s", out)
	}
}

// TestDriveAway: the library is there without the vault's drive, its folders
// aren't.
func TestDriveAway(t *testing.T) {
	w := newWorld(t)
	if err := os.Rename(w.vault, w.vault+" elsewhere"); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := w.run(false, "list"); code != 0 || strings.Count(out, "\n") != 4 {
		t.Errorf("list: exit %d, %s", code, out)
	}
	for _, cmd := range []string{"path", "open"} {
		if code, out, errs := w.run(false, cmd, "gum"); code != 1 || out != "" || errs == "" {
			t.Errorf("%s: exit %d, %q, %q", cmd, code, out, errs)
		}
	}
	if code, out, _ := w.run(true, "status"); code != 0 || !strings.Contains(out, "Problem") {
		t.Errorf("status: exit %d, %s", code, out)
	}
}

func TestNoVault(t *testing.T) {
	w := &world{t: t, data: t.TempDir()}
	for _, cmd := range []string{"list", "status"} {
		if code, _, errs := w.run(false, cmd); code != 1 || !strings.Contains(errs, "Open StarVault to make one.") {
			t.Errorf("%s: exit %d, %s", cmd, code, errs)
		}
	}
	if left, _ := os.ReadDir(w.data); len(left) != 0 {
		t.Errorf("reading made %v", left)
	}
}

// app answers add and update.
type app struct{ text string }

func (a *app) HasVault() bool { return true }
func (a *app) Summary(context.Context) (vault.Summary, *domain.Problem) {
	return vault.Summary{Offline: true}, nil
}
func (a *app) AddNamed(_ context.Context, text string, h domain.History) (vault.NamedResult, *domain.Problem) {
	a.text = text + "|" + string(h)
	res := vault.NamedResult{Added: []string{}, Restored: []string{}, InVault: []string{}}
	for _, n := range strings.Split(text, "\n") {
		switch n {
		case "no/no":
			res.Problems = append(res.Problems, vault.RepoCandidate{Input: n, Problem: domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeInput, "GitHub has no such repo.", "")})
		case "bad":
			res.Problems = append(res.Problems, vault.RepoCandidate{Input: n, Problem: domain.NewProblem(domain.CodeNotARepo, domain.ScopeInput, "That isn't a repo.", "")})
		default:
			res.Added = append(res.Added, n)
		}
	}
	return res, nil
}
func (a *app) UpdateNamed(_ context.Context, repos []string) ([]string, *domain.Problem) {
	return append([]string{}, repos...), nil
}

func TestAskingTheApp(t *testing.T) {
	w := newWorld(t)
	a := &app{}
	s, err := localapi.Serve(w.data, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, c := range []struct {
		args      string
		code      int
		out, errs string
		sent      string
	}{
		{"add x/y z/z --full", 0, "Added x/y.\nAdded z/z.\n", "", "x/y\nz/z|full"},
		{"add x/y no/no", 2, "Added x/y.\n", "no/no: GitHub has no such repo.\n", "x/y\nno/no|"},
		{"add no/no bad --current", 1, "", "no/no: GitHub has no such repo.\nbad: That isn't a repo.\n", "no/no\nbad|current"},
		{"update", 0, "StarVault is checking every repo.\n", "", ""},
		{"update x/y", 0, "StarVault is checking x/y.\n", "", ""},
	} {
		a.text = ""
		if code, out, errs := w.run(false, strings.Fields(c.args)...); code != c.code || out != c.out || errs != c.errs || a.text != c.sent {
			t.Errorf("%s: exit %d, %q, %q, sent %q", c.args, code, out, errs, a.text)
		}
	}
	var got addJSON
	if code, out, _ := w.run(false, "add", "x/y", "no/no", "--json"); code != 2 || json.Unmarshal([]byte(out), &got) != nil ||
		len(got.Added) != 1 || len(got.Problems) != 1 || got.Problems[0].Code != domain.CodeRepoNotFound || got.Problems[0].Repo != "no/no" {
		t.Errorf("exit %d, %s", code, out)
	}
	if _, out, _ := w.run(true, "status"); !strings.Contains(out, "running, offline") {
		t.Errorf("status: %s", out)
	}
}
