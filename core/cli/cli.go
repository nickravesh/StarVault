// Package cli is StarVault's command line: list, find, path, open, status,
// add and update (docs/redesign/02-product-spec.md §1, system design §3.4).
//
// The commands that only read work from this computer's index, whether or
// not StarVault is running. add and update ask the running app.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
	"starvault/core/localapi"
	"starvault/core/vault"
)

// Exit codes. Scripts rely on them.
const (
	exitOK         = 0
	exitError      = 1
	exitNotFound   = 2
	exitNotRunning = 3
)

const usage = `StarVault keeps a safe local copy of the GitHub repos you star.
This command reads your vault, and asks StarVault to add and update repos.

  starvault list                 every repo in your vault
  starvault find <words>         the repos that match, as in the window's Find:
                                   starvault find parser lang:go -is:gone
  starvault path <repo>          a repo's folder:
                                   cd "$(starvault path cobra)"
  starvault open <repo>          open a repo in your editor
  starvault status               how your vault is doing
  starvault add <repo>...        keep more repos (StarVault must be running)
  starvault update [<repo>...]   check these repos now, or all of them
                                 (StarVault must be running)

A <repo> is owner/name, its address on GitHub, or only its name.

  --json                         print JSON
  --sort <order>                 list and find: starred, name, updated, size
                                 or status
  --terminal                     open: open a terminal there instead
  --full, --current              add: keep the full history, or only the
                                 current version, whatever the size
  --version, --help

Printed to a file or another program, list and find write one repo a line:
name, status, bytes and time of the last update, with tabs between them.

Exit codes: 0 it worked, 1 it didn't, 2 not found, 3 StarVault isn't running.
`

// Env is what the command runs in.
type Env struct {
	Stdout, Stderr io.Writer
	Terminal       bool // stdout is a terminal
	DataDir        string
	Opener         vault.Opener
	Now            func() time.Time
}

// options are a command's words and flags.
type options struct {
	words                         []string
	json, terminal, full, current bool
	sort                          index.Sort
}

// flags lists which options each command takes besides --json.
var flags = map[string][]string{
	"list": {"--sort"}, "find": {"--sort"}, "path": nil, "open": {"--terminal"},
	"status": nil, "add": {"--full", "--current"}, "update": nil,
}

var sorts = []index.Sort{index.SortStarred, index.SortName, index.SortUpdated, index.SortSize, index.SortStatus}

// Run runs one command and returns its exit code.
func Run(ctx context.Context, args []string, env Env) int {
	c := &command{ctx: ctx, env: env}
	if len(args) == 0 || slices.Contains([]string{"help", "--help", "-h"}, args[0]) {
		fmt.Fprint(env.Stdout, usage)
		return exitOK
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Fprintln(env.Stdout, "starvault "+domain.Version)
		return exitOK
	}
	name := args[0]
	if _, ok := flags[name]; !ok {
		return c.misused(fmt.Sprintf("There's no command called %s.", clean(name)))
	}
	if slices.Contains(args[1:], "--help") {
		fmt.Fprint(env.Stdout, usage)
		return exitOK
	}
	o, err := parse(name, args[1:])
	if err != nil {
		return c.misused(err.Error())
	}
	c.o = o
	switch name {
	case "list":
		return c.list("", false)
	case "find":
		return c.list(strings.Join(o.words, " "), true)
	case "path":
		return c.path()
	case "open":
		return c.open()
	case "status":
		return c.status()
	case "add":
		return c.add()
	default:
		return c.update()
	}
}

// parse reads a command's words and flags. Only what starts with two dashes
// is a flag: Find uses one to leave repos out (-is:gone).
func parse(name string, args []string) (options, error) {
	o := options{sort: index.SortStarred}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.words = append(o.words, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "--") {
			o.words = append(o.words, a)
			continue
		}
		a, value, hasValue := strings.Cut(a, "=")
		if a != "--json" && !slices.Contains(flags[name], a) {
			return o, fmt.Errorf("%s doesn't have an option %s.", name, clean(a))
		}
		if a != "--sort" && hasValue {
			return o, fmt.Errorf("%s doesn't take a value.", a)
		}
		switch a {
		case "--json":
			o.json = true
		case "--terminal":
			o.terminal = true
		case "--full":
			o.full = true
		case "--current":
			o.current = true
		case "--sort":
			if !hasValue && i+1 < len(args) {
				i++
				value = args[i]
			}
			o.sort = index.Sort(value)
			if !slices.Contains(sorts, o.sort) {
				return o, errors.New("--sort takes starred, name, updated, size or status.")
			}
		}
	}
	switch n := len(o.words); {
	case (name == "list" || name == "status") && n > 0:
		return o, fmt.Errorf("%s takes no words. To search, use find.", name)
	case (name == "path" || name == "open") && n != 1:
		return o, fmt.Errorf("%s takes one repo.", name)
	case name == "find" && n == 0:
		return o, errors.New("Say what to find, or use list for every repo.")
	case name == "add" && n == 0:
		return o, errors.New("Say which repos to add.")
	case o.full && o.current:
		return o, errors.New("Choose --full or --current, not both.")
	}
	return o, nil
}

// command is one run.
type command struct {
	ctx context.Context
	env Env
	o   options
}

func (c *command) misused(sentence string) int {
	fmt.Fprintf(c.env.Stderr, "%s\nSee starvault --help.\n", sentence)
	return exitError
}

// fail says what went wrong and returns the exit code for it.
func (c *command) fail(prob *domain.Problem) int {
	if c.o.json {
		c.writeJSON(c.env.Stderr, problemOf(prob))
	} else {
		fmt.Fprintln(c.env.Stderr, clean(prob.Sentence))
		if prob.Code == domain.CodeInternal && prob.Detail != "" {
			fmt.Fprintln(c.env.Stderr, clean(prob.Detail))
		}
	}
	return exitFor(prob)
}

func exitFor(prob *domain.Problem) int {
	switch prob.Code {
	case domain.CodeRepoNotFound:
		return exitNotFound
	case codeNotRunning:
		return exitNotRunning
	}
	return exitError
}

const codeNotRunning = "app.notRunning"

func (c *command) reader() (*vault.Reader, *domain.Problem) {
	return vault.OpenReader(c.env.DataDir, c.env.Opener, c.env.Now)
}

func (c *command) app() (*localapi.Client, *domain.Problem) {
	a, err := localapi.Dial(c.env.DataDir)
	if err != nil {
		return nil, domain.NewProblem(codeNotRunning, domain.ScopeVault, "StarVault isn't running. Open it, then try again.", "")
	}
	return a, nil
}

func (c *command) list(query string, mustFind bool) int {
	r, prob := c.reader()
	if prob != nil {
		return c.fail(prob)
	}
	defer r.Close()
	repos, notes, prob := r.Find(c.ctx, query, c.o.sort)
	if prob != nil {
		return c.fail(prob)
	}
	for _, n := range notes {
		fmt.Fprintln(c.env.Stderr, clean(n))
	}
	switch {
	case c.o.json:
		out := make([]repoJSON, len(repos))
		for i, repo := range repos {
			out[i] = repoOf(repo)
		}
		c.writeJSON(c.env.Stdout, out)
	case c.env.Terminal:
		c.table(repos)
	default:
		for _, repo := range repos {
			updated := ""
			if !repo.UpdatedAt.IsZero() {
				updated = repo.UpdatedAt.Format(time.RFC3339)
			}
			fmt.Fprintf(c.env.Stdout, "%s\t%s\t%d\t%s\n", repo.FullName, repo.Status, repo.SizeBytes, updated)
		}
	}
	if mustFind && len(repos) == 0 {
		if !c.o.json {
			fmt.Fprintln(c.env.Stderr, "Nothing in your vault matches that.")
		}
		return exitNotFound
	}
	return exitOK
}

func (c *command) table(repos []vault.ReaderRepo) {
	if len(repos) == 0 {
		return
	}
	w := tabwriter.NewWriter(c.env.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATUS\tSIZE\tUPDATED")
	for _, r := range repos {
		size := domain.HumanBytes(r.SizeBytes)
		if r.SizeIsEstimate {
			size = "about " + size
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", clean(r.FullName), statusWord(r.Status), size, ago(r.UpdatedAt, c.env.Now()))
	}
	w.Flush()
}

func (c *command) path() int {
	r, prob := c.reader()
	if prob != nil {
		return c.fail(prob)
	}
	defer r.Close()
	repo, prob := r.FindRepo(c.ctx, c.o.words[0])
	if prob != nil {
		return c.fail(prob)
	}
	path, prob := r.Path(c.ctx, repo.ID)
	if prob != nil {
		return c.fail(prob)
	}
	if c.o.json {
		c.writeJSON(c.env.Stdout, map[string]string{"name": repo.FullName, "path": path})
	} else {
		fmt.Fprintln(c.env.Stdout, path)
	}
	return exitOK
}

func (c *command) open() int {
	r, prob := c.reader()
	if prob != nil {
		return c.fail(prob)
	}
	defer r.Close()
	repo, prob := r.FindRepo(c.ctx, c.o.words[0])
	if prob != nil {
		return c.fail(prob)
	}
	app := "a terminal"
	if c.o.terminal {
		prob = r.OpenTerminal(c.ctx, repo.ID)
	} else {
		app, prob = r.Open(c.ctx, repo.ID)
	}
	if prob != nil {
		return c.fail(prob)
	}
	if c.o.json {
		c.writeJSON(c.env.Stdout, map[string]string{"name": repo.FullName, "app": app})
	} else {
		fmt.Fprintf(c.env.Stdout, "Opened %s in %s.\n", clean(repo.FullName), clean(app))
	}
	return exitOK
}

func (c *command) status() int {
	r, prob := c.reader()
	if prob != nil {
		return c.fail(prob)
	}
	defer r.Close()
	st, prob := r.Status(c.ctx)
	if prob != nil {
		return c.fail(prob)
	}
	// What only the app knows. One that runs without answering is reported
	// as a problem, not as an app that's closed.
	var live *localapi.Status
	problem := st.Missing
	if a, _ := c.app(); a != nil {
		defer a.Close()
		ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
		defer cancel()
		got, prob := a.Status(ctx)
		live = &got
		if prob == nil {
			prob = got.Problem
		}
		if prob != nil {
			problem = prob
		}
	}
	if c.o.json {
		c.writeJSON(c.env.Stdout, statusOf(st, live, problem))
		return exitOK
	}
	w := tabwriter.NewWriter(c.env.Stdout, 0, 0, 3, ' ', 0)
	row := func(label, text string) { fmt.Fprintf(w, "%s\t%s\n", label, clean(text)) }
	row("Vault", st.Vault)
	for _, s := range st.Sources {
		if s.Kind == domain.SourceStars {
			row("Stars from", "@"+s.Login)
		}
	}
	row("Repos", fmt.Sprintf("%d, %s", st.Counts.Total, domain.HumanBytes(st.Counts.KeptBytes)))
	for _, s := range []domain.Status{domain.StatusSafe, domain.StatusUpdating, domain.StatusNeedsOK, domain.StatusCantUpdate, domain.StatusGone} {
		if n := st.Counts.ByStatus[s]; n > 0 || s == domain.StatusSafe {
			row("  "+statusWord(s), strconv.Itoa(n))
		}
	}
	row("Checked", ago(st.Counts.LastCheckedAt, c.env.Now()))
	switch {
	case live == nil:
		row("StarVault", "not running, so nothing updates")
	case !st.PausedUntil.IsZero() && st.PausedUntil.Year() == 9999:
		row("StarVault", "running, updates paused")
	case !st.PausedUntil.IsZero():
		row("StarVault", "running, updates paused until "+st.PausedUntil.Local().Format("Mon 15:04"))
	case live.Offline:
		row("StarVault", "running, offline")
	case live.Running > 0:
		row("StarVault", fmt.Sprintf("running, working on %d", live.Running))
	default:
		row("StarVault", "running")
	}
	if problem != nil {
		row("Problem", problem.Sentence)
	}
	w.Flush()
	return exitOK
}

func (c *command) add() int {
	a, prob := c.app()
	if prob != nil {
		return c.fail(prob)
	}
	defer a.Close()
	req := localapi.AddRequest{Text: strings.Join(c.o.words, "\n")}
	switch {
	case c.o.full:
		req.History = domain.HistoryFull
	case c.o.current:
		req.History = domain.HistoryCurrent
	}
	res, prob := a.Add(c.ctx, req)
	if prob != nil {
		return c.fail(prob)
	}
	if c.o.json {
		out := addJSON{Added: res.Added, Restored: res.Restored, InVault: res.InVault, Problems: []notAddedJSON{}}
		for _, p := range res.Problems {
			out.Problems = append(out.Problems, notAddedJSON{Repo: p.Input, problemJSON: problemOf(p.Problem)})
		}
		c.writeJSON(c.env.Stdout, out)
	} else {
		for _, g := range []struct {
			names []string
			text  string
		}{{res.Added, "Added %s.\n"}, {res.Restored, "Brought %s back from Removed.\n"}, {res.InVault, "%s is in your vault already.\n"}} {
			for _, n := range g.names {
				fmt.Fprintf(c.env.Stdout, g.text, clean(n))
			}
		}
		for _, p := range res.Problems {
			fmt.Fprintf(c.env.Stderr, "%s: %s\n", clean(p.Input), clean(problemOf(p.Problem).Sentence))
		}
	}
	code := exitOK
	for _, p := range res.Problems {
		if p.Problem == nil || exitFor(p.Problem) != exitNotFound {
			return exitError
		}
		code = exitNotFound
	}
	return code
}

func (c *command) update() int {
	a, prob := c.app()
	if prob != nil {
		return c.fail(prob)
	}
	defer a.Close()
	res, prob := a.Update(c.ctx, localapi.UpdateRequest{Repos: c.o.words})
	if prob != nil {
		return c.fail(prob)
	}
	switch {
	case c.o.json:
		c.writeJSON(c.env.Stdout, updateJSON{All: len(c.o.words) == 0, Repos: res.Repos})
	case len(c.o.words) == 0:
		fmt.Fprintln(c.env.Stdout, "StarVault is checking every repo.")
	default:
		fmt.Fprintf(c.env.Stdout, "StarVault is checking %s.\n", clean(strings.Join(res.Repos, ", ")))
	}
	return exitOK
}

// writeJSON prints v. Control characters that JSON leaves as they are would
// be commands to a terminal; what's in a repo's description is up to its
// owner.
func (c *command) writeJSON(w io.Writer, v any) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(c.env.Stderr, err)
		return
	}
	var out strings.Builder
	for _, r := range b.String() {
		if r >= 0x7f && r <= 0x9f {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.WriteRune(r)
		}
	}
	io.WriteString(w, out.String())
}

// clean takes control characters out of text that came from elsewhere.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f && r <= 0x9f {
			return -1
		}
		return r
	}, s)
}

func statusWord(s domain.Status) string {
	switch s {
	case domain.StatusSafe:
		return "Safe"
	case domain.StatusUpdating:
		return "Updating"
	case domain.StatusNeedsOK:
		return "Needs your OK"
	case domain.StatusCantUpdate:
		return "Can't update"
	case domain.StatusGone:
		return "Gone from GitHub"
	}
	return string(s)
}

// ago says how long ago t was, as the window does.
func ago(t, now time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return t.Local().Format("2006-01-02")
}
