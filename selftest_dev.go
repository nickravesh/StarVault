//go:build !production

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"starvault/core/domain"
	"starvault/core/platform"
	"starvault/core/vault"
)

// selfTest runs the first minute end to end in the real window, the way a
// person would: type a username, press Start, wait for the first Safe repo,
// press Return. It times each step and writes the results, then quits.
// CI runs it on every OS against tools/fakegithub. Development builds only.
//
//	STARVAULT_SELFTEST=<results.json>  turns it on
//	STARVAULT_SELFTEST_VAULT=<folder>  the vault folder to create (required)
//	STARVAULT_SELFTEST_LOGIN=<login>   the username to type (default maya-dev)
//	STARVAULT_DATA_DIR=<folder>        required, so real data is never touched
//
// With STARVAULT_FAKE_CONTROL and STARVAULT_TIMESCALE set, it goes on to the
// living vault (selftest_living_dev.go) and "big and safe"
// (selftest_safe_dev.go) before writing the results.
type selfTest struct {
	out, vaultDir, login string
	app                  *application.App
	win                  *application.WebviewWindow
	svc                  *vault.Service
	controlURL           string
	started              time.Time

	mu           sync.Mutex
	marks        map[string]int64 // step → ms since launch
	opened       string
	links        []string // addresses opened in the browser
	errors       []string
	notified     []string
	choose       string // what the folder dialog answers
	saveAs       string // what the save dialog answers
	pages        map[int]chan string
	livingChecks []check
	finished     bool
}

type check struct {
	Name   string `json:"name"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
}

// Budgets for the machine's part of the first minute (experiment E1 allows
// 90 s for a person to open their first repo).
const (
	budgetFirstSafe = 15 * time.Second // Start → first Safe repo
	budgetOpen      = 20 * time.Second // Start → opened in the editor
	selfTestTimeout = 3 * time.Minute
)

func startSelfTest(app *application.App, win *application.WebviewWindow, vs *VaultService) {
	out := os.Getenv("STARVAULT_SELFTEST")
	if out == "" {
		return
	}
	t := &selfTest{
		out: out, vaultDir: os.Getenv("STARVAULT_SELFTEST_VAULT"), login: os.Getenv("STARVAULT_SELFTEST_LOGIN"),
		app: app, win: win, started: time.Now(), marks: map[string]int64{},
	}
	timeout := selfTestTimeout
	if control, ok := livingEnabled(); ok {
		t.controlURL = control
		timeout += livingTimeout*2 + 5*time.Minute + safeTotal + breadthTotal
	}
	if t.vaultDir == "" || os.Getenv("STARVAULT_DATA_DIR") == "" {
		log.Fatal("self-test: set STARVAULT_SELFTEST_VAULT and STARVAULT_DATA_DIR, so it never touches real data")
	}
	if t.login == "" {
		t.login = "maya-dev"
	}
	// As StarVault will show it: CI on Windows mixes / and \ in the path.
	t.vaultDir = filepath.Clean(t.vaultDir)
	vs.test = t
	log.Printf("self-test: vault %s, user %s, results %s", t.vaultDir, t.login, t.out)

	driven := false
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		t.note("page")
		if !driven {
			driven = true
			login, _ := json.Marshal(t.login)
			go func() {
				if err := t.offline(); err != nil {
					t.finish("offline on first run: " + err.Error())
					return
				}
				win.ExecJS(strings.ReplaceAll(selfTestDriver, "__LOGIN__", string(login)))
			}()
		}
	})
	time.AfterFunc(timeout, func() { t.finish(fmt.Sprintf("gave up after %s", timeout)) })
}

// offline is the welcome screen without a connection (story 1.4): it offers
// to start once there is one, and can be told not to. The first minute then
// begins as usual, with the button.
func (t *selfTest) offline() error {
	if t.controlURL == "" {
		return nil
	}
	if err := t.control("offline", "", nil); err != nil {
		return err
	}
	err := t.page(`
	  type(await until("the username field", () => document.getElementById("login")), $1);
	  (await button("Start when online", /^Start when online$/)).click();
	  await says("that it will start", /will start keeping the stars of @.* as soon as you're back online/);
	  (await button("Don't start", /^Don't start$/)).click();
	  await button("Start when online again", /^Start when online$/);
	`, t.login)
	if back := t.control("online", "", nil); err == nil {
		err = back
	}
	if err != nil {
		return err
	}
	return t.page(`
	  await button("Start, once GitHub answers", /^Start keeping my stars$/);
	  type(document.getElementById("login"), "");
	`)
}

// selfTestDriver acts on the page the way a person would. A thrown error
// reaches ReportError through the page's error handlers.
const selfTestDriver = `(async () => {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const until = async (what, fn, ms = 90000) => {
    const t0 = Date.now();
    for (;;) {
      const v = fn();
      if (v) return v;
      if (Date.now() - t0 > ms) throw new Error("self-test: no " + what + " after " + ms / 1000 + " s");
      await sleep(50);
    }
  };
  const field = await until("username field", () => document.getElementById("login"));
  field.focus();
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(field, __LOGIN__);
  field.dispatchEvent(new Event("input", { bubbles: true }));
  const start = await until("enabled Start button", () =>
    [...document.querySelectorAll("button[type=submit]")].find((b) => /Start keeping/.test(b.textContent) && !b.disabled));
  start.click();
  await until("selected Safe repo", () =>
    [...document.querySelectorAll('[role=option][aria-selected=true]')].find((o) => /, Safe(,|$)/.test(o.getAttribute("aria-label") || "")));
  document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
})();`

// note records the first time a step happens.
func (t *selfTest) note(step string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.marks[step]; !ok {
		t.marks[step] = time.Since(t.started).Milliseconds()
		log.Printf("self-test: %s at %d ms", step, t.marks[step])
	}
}

func (t *selfTest) windowError(msg string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.errors = append(t.errors, msg)
	t.mu.Unlock()
	t.finish("the window reported an error")
}

// folder is the vault folder the welcome screen offers.
func (t *selfTest) folder() string {
	if t == nil {
		return ""
	}
	return t.vaultDir
}

// chosen answers the native folder dialog, which nobody is there to use.
func (t *selfTest) chosen() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.choose
}

// saveTo answers the native save dialog.
func (t *selfTest) saveTo() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.saveAs
}

// opener records Open instead of launching an editor on the test machine.
func (t *selfTest) opener(o vault.Opener) vault.Opener {
	if t == nil {
		return o
	}
	return testOpener{t: t, Opener: o}
}

// browser records links instead of opening them in the test machine's browser.
func (t *selfTest) browser(open func(string) error) func(string) error {
	if t == nil {
		return open
	}
	return func(url string) error {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.links = append(t.links, url)
		return nil
	}
}

// notifier records notifications instead of showing them, so the
// self-test never asks the OS for permission.
func (t *selfTest) notifier(n vault.Notifier) vault.Notifier {
	if t == nil {
		return n
	}
	return testNotifier{t: t}
}

type testNotifier struct{ t *selfTest }

func (n testNotifier) Notify(title, body string) error {
	n.t.mu.Lock()
	n.t.notified = append(n.t.notified, title+": "+body)
	n.t.mu.Unlock()
	log.Printf("self-test: notification %q", title)
	return nil
}

type testOpener struct {
	t *selfTest
	vault.Opener
}

func (o testOpener) Openers() []platform.Opener {
	return []platform.Opener{{ID: "selftest", Name: "the self-test"}}
}

func (o testOpener) Open(_, dir string) error {
	o.t.mu.Lock()
	o.t.opened = dir
	o.t.mu.Unlock()
	o.t.note("opened")
	go o.t.afterOpen()
	return nil
}

func (o testOpener) Run(c platform.Command, dir string) error { return o.Open(c.Program, dir) }
func (o testOpener) Terminal(string, string) error            { return nil }
func (o testOpener) Reveal(string) error                      { return nil }

// afterOpen ends the first minute: on to the living vault, or the results.
func (t *selfTest) afterOpen() {
	t.mu.Lock()
	again := t.marks["livingStarted"] != 0
	t.mu.Unlock()
	if again {
		return // Open again, from the living vault's window steps
	}
	if t.controlURL != "" {
		t.note("livingStarted")
		// STARVAULT_SELFTEST_ONLY=breadth goes straight to that scenario,
		// while working on it.
		if os.Getenv("STARVAULT_SELFTEST_ONLY") == "breadth" || t.living() && t.safe() {
			t.breadth()
		}
	}
	t.finish("")
}

// watch notes when the first repo turns Safe.
func (t *selfTest) watch(svc *vault.Service) {
	if t == nil {
		return
	}
	t.svc = svc
	svc.Subscribe(func(e vault.Event) {
		if e.Change == nil {
			return
		}
		go func() {
			s, prob := svc.Summary(context.Background())
			if prob == nil && s.Counts.ByStatus[domain.StatusSafe] > 0 {
				t.note("firstSafe")
			}
		}()
	})
}

// finish writes the results once and quits; failure is set when it gave up.
func (t *selfTest) finish(failure string) {
	t.mu.Lock()
	if t.finished {
		t.mu.Unlock()
		return
	}
	t.finished = true
	m := t.marks
	since := func(a, b string) (time.Duration, bool) {
		x, ok1 := m[a]
		y, ok2 := m[b]
		return time.Duration(y-x) * time.Millisecond, ok1 && ok2
	}
	var checks []check
	add := func(name string, pass bool, detail string) { checks = append(checks, check{name, pass, detail}) }
	add("opened a repo", t.opened != "", firstNonEmpty(failure, t.opened))
	add("no window errors", len(t.errors) == 0, firstNonEmpty(strings.Join(t.errors, " | "), "none"))
	if d, ok := since("start", "firstSafe"); ok {
		add("Start → first Safe repo", d <= budgetFirstSafe, fmt.Sprintf("%.1f s (budget %s)", d.Seconds(), budgetFirstSafe))
	} else {
		add("Start → first Safe repo", false, "didn't happen")
	}
	if d, ok := since("start", "opened"); ok {
		add("Start → opened", d <= budgetOpen, fmt.Sprintf("%.1f s (budget %s)", d.Seconds(), budgetOpen))
	}
	if t.controlURL != "" {
		checks = append(checks, t.livingChecks...)
		if len(t.livingChecks) == 0 {
			add("Living vault", false, firstNonEmpty(failure, "didn't run"))
		}
	}
	failed := false
	var b strings.Builder
	title := "First minute"
	if t.controlURL != "" {
		title = "First minute, living vault, big and safe, and breadth"
	}
	fmt.Fprintf(&b, "%s on %s/%s, as the user %s\n", title, runtime.GOOS, runtime.GOARCH, t.login)
	for _, c := range checks {
		mark := "PASS"
		if !c.Pass {
			mark, failed = "FAIL", true
		}
		fmt.Fprintf(&b, "%s  %s: %s\n", mark, c.Name, c.Detail)
	}
	fmt.Fprintf(&b, "ms since launch: page %d, profile shown %d, Start pressed %d, first Safe %d, opened %d\n",
		m["page"], m["profile"], m["start"], m["firstSafe"], m["opened"])
	if t.controlURL != "" {
		fmt.Fprintf(&b, "living vault, ms since launch: all safe %d, changed upstream %d, all noticed %d, switched %d\n",
			m["allSafe"], m["changed"], m["noticed"], m["switched"])
	}
	res, _ := json.MarshalIndent(map[string]any{
		"os": runtime.GOOS + "/" + runtime.GOARCH, "login": t.login, "marksMs": m,
		"opened": t.opened, "windowErrors": t.errors, "checks": checks, "failed": failed,
	}, "", "  ")
	t.mu.Unlock()

	fmt.Print(b.String())
	if err := os.WriteFile(t.out, res, 0o644); err != nil {
		log.Printf("self-test: %v", err)
		failed = true
	}
	_ = os.WriteFile(strings.TrimSuffix(t.out, ".json")+".md", []byte(b.String()), 0o644)
	// Wails may end the process as it quits, so a failure exits here.
	if failed {
		os.Exit(1)
	}
	t.app.Quit()
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
