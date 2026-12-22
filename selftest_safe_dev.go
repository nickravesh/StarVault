//go:build !production

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
	"starvault/core/vault"
)

// The "big and safe" self-test (roadmap phase 3) runs after the living vault,
// in the same window: allow a 20 GB repo, get full history, remove, undo and
// restore, a repo that may be the only copy, the space limit, a drive that
// goes away, Rebuild index, Move vault and Verify Vault Now. It works the
// window the way a person would, and checks the vault behind it.
const (
	safeLarge       = "acme-labs/compass" // 20 GB on GitHub: waits for an OK
	safeCurrentOnly = "quietbyte/parser"  // 2.5 GB: kept as current version only
	safeRemoved     = "charmbracelet/bubbletea"
	safeNew         = "newcomer/starling"
	safeTimeout     = 90 * time.Second // for each step
	safeTotal       = 10 * time.Minute
)

// step is one step of a scenario.
type step struct {
	name string
	run  func(context.Context) error
}

func (t *selfTest) safe() bool {
	t.note("safeStarted")
	ok := t.scenario("Big and safe", []step{
		{"a 20 GB repo waits, and downloads its current version when allowed", t.safeAllow},
		{"Get full history on a current-version-only repo", t.safeFullHistory},
		{"Remove, Undo, Remove again, and Restore from View → Removed", t.safeRemove},
		{"removing a repo gone from GitHub asks first", t.safeAsk},
		{"the space limit holds a new star, and lets it in when lifted", t.safeLimit},
		{"a drive that goes away leaves a read-only library, and comes back", t.safeMissing},
		{"Rebuild index loses nothing", t.safeRebuild},
		{"Move vault copies, verifies, and opens repos from the new place", t.safeMove},
		{"Verify Vault Now finds every copy intact", t.safeVerify},
	})
	if ok {
		t.note("safeDone")
	}
	return ok
}

// scenario runs steps in order. It stops at the first that fails: the ones
// after it build on it.
func (t *selfTest) scenario(title string, steps []step) bool {
	ctx := context.Background()
	for _, s := range steps {
		began := time.Now()
		err := s.run(ctx)
		detail := fmt.Sprintf("%.1f s", time.Since(began).Seconds())
		if err != nil {
			detail = err.Error()
			if sum, prob := t.svc.Summary(ctx); prob == nil && sum.Problem != nil {
				detail += " (vault: " + sum.Problem.Sentence + ")"
			}
		}
		log.Printf("self-test: %s: %s", s.name, detail)
		t.mu.Lock()
		t.livingChecks = append(t.livingChecks, check{Name: title + ": " + s.name, Pass: err == nil, Detail: detail})
		t.mu.Unlock()
		if err != nil {
			return false
		}
	}
	return true
}

func (t *selfTest) safeRepo(ctx context.Context, name string) (vault.RepoView, error) {
	id, err := findRepo(ctx, t.svc, name)
	if err != nil {
		return vault.RepoView{}, err
	}
	r, prob := t.svc.Repo(ctx, id)
	if prob != nil {
		return r, prob
	}
	return r, nil
}

// until waits for ok, naming what didn't happen.
func (t *selfTest) until(what string, ok func() bool) error {
	if !t.waitFor(safeTimeout, ok) {
		return fmt.Errorf("not within %s: %s", safeTimeout, what)
	}
	return nil
}

func (t *selfTest) untilRepo(ctx context.Context, name, what string, ok func(vault.RepoView) bool) error {
	var last vault.RepoView
	err := t.until(name+" "+what, func() bool {
		r, err := t.safeRepo(ctx, name)
		last = r
		return err == nil && ok(r)
	})
	if err != nil {
		return fmt.Errorf("%w (it's %s, hold %q, history %s, %s)", err, last.Status, last.Hold, last.History, last.ProblemSentence)
	}
	return nil
}

// page runs steps in the window, with safeHelpers, and waits until they're
// done. The page answers through its error reports, the one way it has to
// tell the Go side something without a bound method of its own.
func (t *selfTest) page(steps string, args ...string) error {
	for i, a := range args {
		b, _ := json.Marshal(a)
		steps = strings.ReplaceAll(steps, fmt.Sprintf("$%d", i+1), string(b))
	}
	answer := make(chan string, 1)
	t.mu.Lock()
	if t.pages == nil {
		t.pages = map[int]chan string{}
	}
	n := len(t.pages) + 1
	t.pages[n] = answer
	t.mu.Unlock()
	t.win.ExecJS(fmt.Sprintf(`(async () => {
  const answer = (text) => window.dispatchEvent(new ErrorEvent("error", { message: "self-test page %d: " + text + " ~end" }));
  %s
  try {
    %s
    answer("ok");
  } catch (e) {
    answer(String(e?.message ?? e) + "; the window: " + state());
  }
})();`, n, safeHelpers, steps))
	select {
	case a := <-answer:
		if a != "ok" {
			return fmt.Errorf("in the window: %s", a)
		}
		return nil
	case <-time.After(2 * safeTimeout):
		return fmt.Errorf("the window didn't answer within %s", 2*safeTimeout)
	}
}

var pageAnswer = regexp.MustCompile(`(?s)^self-test page (\d+): (.*) ~end`)

// pageDone passes on an answer from page; it's false for a real error.
func (t *selfTest) pageDone(message string) bool {
	if t == nil {
		return false
	}
	m := pageAnswer.FindStringSubmatch(message)
	if m == nil {
		return false
	}
	n, _ := strconv.Atoi(m[1])
	t.mu.Lock()
	answer := t.pages[n]
	t.mu.Unlock()
	if answer != nil {
		answer <- m[2]
	}
	return true
}

// menu runs a menu command, as the native menu does.
func (t *selfTest) menu(name string) { t.app.Event.Emit(eventCommand, name) }

const safeHelpers = `
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const until = async (what, fn, ms = 45000) => {
    const t0 = Date.now();
    for (let tries = 1; ; tries++) {
      const v = fn();
      if (v) return v;
      if (Date.now() - t0 > ms) throw new Error("no " + what + " after " + ms / 1000 + " s (" + tries + " tries)");
      await sleep(100);
    }
  };
  // state describes the window when a step fails, because CI has no screen
  // to look at.
  const state = () => {
    const text = (el, n = 160) => (el ? el.innerText.replace(/\s+/g, " ").trim().slice(0, n) : "none");
    const all = (sel) => [...document.querySelectorAll(sel)];
    const a = document.activeElement;
    return JSON.stringify({
      visible: document.visibilityState, focused: document.hasFocus(),
      active: a ? a.tagName.toLowerCase() + " " + (a.getAttribute("aria-label") ?? text(a, 40)) : "none",
      dialogs: all("dialog[open]").map((d) => text(d)),
      alerts: all("[role=alert]").map((d) => text(d)),
      banner: all("[role=status]").map((d) => text(d)),
      find: document.querySelector('input[aria-label="Find in vault"]')?.value,
      selected: document.querySelector("[role=option][aria-selected=true]")?.getAttribute("aria-label") ?? "none",
      rows: all("[role=option]").length,
      details: text(document.querySelector("aside"), 240),
      summary: text(document.querySelector("footer")),
    });
  };
  const type = (field, text) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(field, text);
    field.dispatchEvent(new Event("input", { bubbles: true }));
  };
  const button = (what, re, root = document) =>
    until(what, () => [...root.querySelectorAll("button")].find((b) => re.test(b.textContent.trim()) && !b.disabled && !b.closest("dialog:not([open])")));
  const says = (what, re) => until(what, () => re.test(document.body.innerText));
  const list = () => document.querySelector("[role=listbox]");
  // pick finds a repo and selects it, then waits for its details.
  const pick = async (full) => {
    type(await until("Find", () => document.querySelector('input[aria-label="Find in vault"]')), full.split("/")[1]);
    const shown = () => {
      const h = document.querySelector("aside h2");
      return h ? h.nextElementSibling.textContent.trim().split(/\s/)[0] + "/" + h.textContent.trim() : "nothing";
    };
    // Click again on each try: the list redraws as Find narrows it, and a
    // click on a row that's just been replaced goes nowhere.
    await until(full + "'s details", () => {
      if (shown() === full) return true;
      [...document.querySelectorAll("[role=option]")].find((o) => o.getAttribute("aria-label").startsWith(full + ","))?.click();
      return false;
    });
  };
  // press is a shortcut: ⌘ and the key on macOS, Ctrl and the key elsewhere.
  const press = (k, more = {}) => {
    const mac = /Mac/.test(navigator.platform);
    document.body.dispatchEvent(new KeyboardEvent("keydown", { key: k, metaKey: mac, ctrlKey: !mac, bubbles: true, cancelable: true, ...more }));
  };
  // tap is a key on its own, in the list.
  const tap = (k) => {
    list().focus();
    list().dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true }));
  };
  const key = (k) => {
    const mac = /Mac/.test(navigator.platform);
    list().focus();
    list().dispatchEvent(new KeyboardEvent("keydown", { key: k, metaKey: mac && k !== "Enter", ctrlKey: !mac && k !== "Enter", bubbles: true, cancelable: true }));
  };
`

func (t *selfTest) safeAllow(ctx context.Context) error {
	r, err := t.safeRepo(ctx, safeLarge)
	if err != nil {
		return err
	}
	if r.Status != domain.StatusNeedsOK {
		return fmt.Errorf("%s should be waiting for an OK, not %s", safeLarge, r.Status)
	}
	if err := t.page(`await pick($1); (await button("Download current version only", /^Download current version only/)).click();`, safeLarge); err != nil {
		return err
	}
	return t.untilRepo(ctx, safeLarge, "Safe as current version only", func(r vault.RepoView) bool {
		return r.Status == domain.StatusSafe && r.History == domain.HistoryCurrent && r.Path != ""
	})
}

func (t *selfTest) safeFullHistory(ctx context.Context) error {
	r, err := t.safeRepo(ctx, safeCurrentOnly)
	if err != nil {
		return err
	}
	if r.History != domain.HistoryCurrent || gitCommits(r.Path) != 1 {
		return fmt.Errorf("%s should start as current version only, with one commit; it's %s with %d", safeCurrentOnly, r.History, gitCommits(r.Path))
	}
	if err := t.page(`await pick($1); (await button("Get full history", /^Get full history/)).click();`, safeCurrentOnly); err != nil {
		return err
	}
	return t.untilRepo(ctx, safeCurrentOnly, "with its full history", func(r vault.RepoView) bool {
		return r.Status == domain.StatusSafe && r.History == domain.HistoryFull && gitCommits(r.Path) > 1
	})
}

func (t *selfTest) safeRemove(ctx context.Context) error {
	r, err := t.safeRepo(ctx, safeRemoved)
	if err != nil {
		return err
	}
	head := gitRef(r.Path, "HEAD")
	gone := func() bool { _, err := os.Stat(r.Path); return os.IsNotExist(err) }
	back := func() bool { return gitRef(r.Path, "HEAD") == head && head != "" }

	if err := t.page(`await pick($1); key("Backspace"); await says("the Undo banner", /Removed .*bubbletea\./);`, safeRemoved); err != nil {
		return err
	}
	if err := t.until("its folder leaves the library", gone); err != nil {
		return err
	}
	if err := t.page(`(await button("Undo", /^Undo$/)).click();`); err != nil {
		return err
	}
	if err := t.until("Undo brings its folder back", back); err != nil {
		return err
	}
	if err := t.page(`await pick($1); (await button("Remove", /^Remove$/)).click();`, safeRemoved); err != nil {
		return err
	}
	if err := t.until("it's removed again", gone); err != nil {
		return err
	}
	t.menu("removed")
	if err := t.page(`
	  const row = await until("the repo in Removed", () =>
	    [...document.querySelectorAll('section[aria-labelledby="removed-h"] li')].find((li) => li.innerText.includes($1)));
	  (await button("Restore", /^Restore$/, row)).click();
	  await until("Removed to be empty", () => /Nothing removed/.test(document.body.innerText));
	  (await button("Back to library", /^Back to library$/)).click();
	`, safeRemoved); err != nil {
		return err
	}
	if err := t.until("Restore brings its folder back", back); err != nil {
		return err
	}
	return t.untilRepo(ctx, safeRemoved, "Safe again", func(r vault.RepoView) bool { return r.Status == domain.StatusSafe })
}

func (t *selfTest) safeAsk(ctx context.Context) error {
	r, err := t.safeRepo(ctx, livingDeleted)
	if err != nil {
		return err
	}
	if err := t.page(`
	  await until("the library", list);
	  await pick($1);
	  (await button("Remove", /^Remove$/)).click();
	  const ask = await until("the question", () => [...document.querySelectorAll("dialog[open]")].find((d) => /only copy/.test(d.innerText)));
	  (await button("Cancel", /^Cancel$/, ask)).click();
	  await until("the question to close", () => !document.querySelector("dialog[open]"));
	`, livingDeleted); err != nil {
		return err
	}
	after, err := t.safeRepo(ctx, livingDeleted)
	if err != nil {
		return err
	}
	if after.Status != domain.StatusGone || gitRef(r.Path, "HEAD") == "" {
		return fmt.Errorf("%s was removed without an answer", livingDeleted)
	}
	return nil
}

func (t *selfTest) safeLimit(ctx context.Context) error {
	// 0.01 GB is less than the vault already uses.
	const settings = `
	  const sheet = await until("Settings", () => [...document.querySelectorAll("dialog[open]")].find((d) => /Limit the vault to/.test(d.innerText)));
	  const box = await until("the limit's checkbox", () => sheet.querySelector('label:has(input[type=number]) input[type=checkbox]'));
	`
	limit := func(on bool) error {
		t.menu("settings")
		if on {
			if err := t.page(settings + `type(sheet.querySelector('input[aria-label="Space limit in GB"]'), "0.01"); if (!box.checked) box.click();`); err != nil {
				return err
			}
		} else {
			if err := t.page(settings + `if (box.checked) box.click();`); err != nil {
				return err
			}
		}
		if err := t.until("Settings changes the limit", func() bool {
			info, prob := t.svc.VaultInfo(ctx)
			return prob == nil && (info.SpaceLimit > 0) == on
		}); err != nil {
			return err
		}
		if err := t.page(settings + `(await button("Done", /^Done$/, sheet)).click();`); err != nil {
			return err
		}
		return nil
	}
	if err := limit(true); err != nil {
		return err
	}
	if err := t.control("add", safeNew, url.Values{}); err != nil {
		return err
	}
	t.svc.UpdateNow(ctx, nil)
	if err := t.untilRepo(ctx, safeNew, "held by the space limit", func(r vault.RepoView) bool { return r.Hold == domain.HoldSpaceLimit }); err != nil {
		return err
	}
	if err := limit(false); err != nil {
		return err
	}
	return t.untilRepo(ctx, safeNew, "Safe once there's no limit", func(r vault.RepoView) bool { return r.Status == domain.StatusSafe })
}

// safeMissing hides vault.json, which is how StarVault tells the drive is
// there. (Windows can't rename the vault's folder while it's in use.)
func (t *selfTest) safeMissing(ctx context.Context) error {
	file := filepath.Join(t.vaultDir, ".starvault", "vault.json")
	if err := renameRetry(file, file+".away"); err != nil {
		return err
	}
	mode := func(m string) func() bool {
		return func() bool { s, p := t.svc.Summary(ctx); return p == nil && s.Mode == m }
	}
	err := t.until("the vault is noticed missing", mode("missing"))
	if err == nil {
		// Whatever goes wrong here, the vault comes back below.
		err = t.page(`
		  await says("the missing drive in the summary line", /Updates resume when/);
		  await until("Remove to be disabled", () => [...document.querySelectorAll("aside button")].some((b) => /^Remove$/.test(b.textContent.trim()) && b.disabled));
		`)
		if prob := t.svc.UpdateNow(ctx, nil); err == nil && (prob == nil || prob.Code != domain.CodeVaultMissing) {
			err = fmt.Errorf("a missing vault still takes changes: %v", prob)
		}
	}
	if e := renameRetry(file+".away", file); e != nil {
		return e
	}
	if err != nil {
		return err
	}
	return t.until("the vault is back", mode(""))
}

func (t *selfTest) safeRebuild(ctx context.Context) error {
	before, prob := t.svc.Summary(ctx)
	if prob != nil {
		return prob
	}
	t.menu("rebuildIndex")
	if err := t.page(`(await button("Rebuild", /^Rebuild$/)).click();`); err != nil {
		return err
	}
	if err := t.until("the index is rebuilt", func() bool { return t.hasActivity(ctx, "indexRebuilt") }); err != nil {
		return err
	}
	var after vault.Summary
	if err := t.until("every repo is back in the index", func() bool {
		after, prob = t.svc.Summary(ctx)
		return prob == nil && after.Counts.Total == before.Counts.Total &&
			after.Counts.ByStatus[domain.StatusGone] == before.Counts.ByStatus[domain.StatusGone] && after.Counts.ToDownload == 0
	}); err != nil {
		return fmt.Errorf("%w (%d repos before, %d after)", err, before.Counts.Total, after.Counts.Total)
	}
	r, err := t.safeRepo(ctx, livingDeleted)
	if err != nil {
		return err
	}
	if !preservedOnDisk(r, "repoGone") {
		return fmt.Errorf("%s lost its preserved version", livingDeleted)
	}
	return nil
}

func (t *selfTest) safeMove(ctx context.Context) error {
	from, dest := t.vaultDir, t.vaultDir+"-moved"
	t.mu.Lock()
	t.choose, t.opened = dest, ""
	t.mu.Unlock()
	t.menu("settings")
	if err := t.page(`(await button("Move vault…", /^Move vault…$/)).click();`); err != nil {
		return err
	}
	if err := t.until("the vault is at "+dest, func() bool {
		s, p := t.svc.Summary(ctx)
		_, err := os.Stat(from)
		return p == nil && s.Mode == "" && s.Vault.Path == dest && os.IsNotExist(err)
	}); err != nil {
		s, p := t.svc.Summary(ctx)
		if p != nil {
			return fmt.Errorf("%w (%v)", err, p)
		}
		left, _ := os.ReadDir(from)
		return fmt.Errorf("%w (it's at %s, mode %q; %d entries left in the old folder; moved: %t, leftovers: %t)",
			err, s.Vault.Path, s.Mode, len(left), t.hasActivity(ctx, "vaultMoved"), t.hasActivity(ctx, "moveLeftovers"))
	}
	t.vaultDir = dest // for the steps after this one
	if !t.hasActivity(ctx, "vaultMoved") {
		return fmt.Errorf("the move isn't in Activity")
	}
	if err := t.page(`await until("the library", list); await pick($1); key("Enter");`, livingPushed); err != nil {
		return err
	}
	return t.until("a repo opens from the new place", func() bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		return strings.HasPrefix(t.opened, dest+string(filepath.Separator)) && gitRef(t.opened, "HEAD") != ""
	})
}

func (t *selfTest) safeVerify(ctx context.Context) error {
	t.menu("verifyVault")
	var data map[string]any
	if err := t.until("every copy is verified", func() bool {
		page, prob := t.svc.Activity(ctx, 0, 50)
		if prob != nil {
			return false
		}
		for _, e := range page.Entries {
			if e.Kind == "verified" {
				data = e.Data
				return true
			}
		}
		return false
	}); err != nil {
		return err
	}
	if n, _ := data["damaged"].(float64); n != 0 {
		return fmt.Errorf("%v damaged of %v", data["damaged"], data["count"])
	}
	sum, prob := t.svc.Summary(ctx)
	if prob != nil {
		return prob
	}
	if n, _ := data["count"].(float64); int(n) != sum.Counts.Total {
		return fmt.Errorf("checked %v of %d repos", data["count"], sum.Counts.Total)
	}
	bad, prob := t.svc.ListRepos(ctx, index.ListRequest{Query: "is:cant-update", Limit: 10})
	if prob != nil {
		return prob
	}
	if len(bad.Rows) > 0 {
		return fmt.Errorf("%s can't update", bad.Rows[0].FullName)
	}
	return nil
}

func (t *selfTest) hasActivity(ctx context.Context, kind string) bool {
	page, prob := t.svc.Activity(ctx, 0, 100)
	if prob != nil {
		return false
	}
	for _, e := range page.Entries {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

// renameRetry renames a file that Windows may briefly refuse to, while
// something reads it.
func renameRetry(from, to string) error {
	var err error
	for range 50 {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func gitCommits(dir string) int {
	var n int
	fmt.Sscan(gitOut(dir, "rev-list", "--count", "HEAD"), &n)
	return n
}
