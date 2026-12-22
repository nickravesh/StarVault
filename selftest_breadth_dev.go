//go:build !production

package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
	"starvault/core/platform"
	"starvault/core/vault"
)

// The "breadth" self-test (roadmap phase 4) runs last, in the same window:
// more than one profile, repos added by hand, and everything else phase 4
// adds. The fake GitHub's second user, sam-ops, has six repos of their own
// and some of the first user's.
const (
	breadthLogin = "sam-ops"
	breadthOwn   = 6
	breadthTotal = 10 * time.Minute
)

func (t *selfTest) breadth() bool {
	t.note("breadthStarted")
	ok := t.scenario("Breadth", []step{
		{"add a second profile, with what's already in the vault said first", t.breadthFollow},
		{"stop following and keep the repos; Undo follows again", t.breadthStop},
		{"add two repos by address, with one that doesn't exist said", t.breadthAdd},
		{"drop a link on the window, and add it", t.breadthDrop},
		{"add a GitHub token, see whose it is, and remove it", t.breadthToken},
		{"select several repos, act on them together, and undo", t.breadthSelect},
		{"read a README, open a link in it, and see it larger, and find a word in it", t.breadthReadme},
		{"open a preserved version, and close it with changes in it", t.breadthOpened},
		{"show changes in a folder, and add a repo's submodules", t.breadthChanges},
		{"change the advanced settings, and open repos with a command of one's own", t.breadthSettings},
		{"see the diagnostics without names and with them, and export Activity", t.breadthSupport},
		{"read the vault, add a repo and update it from the command line", t.breadthCommand},
	})
	if ok {
		t.note("breadthDone")
	}
	return ok
}

// found returns the full names a Find query matches.
func (t *selfTest) found(ctx context.Context, q string) []string {
	p, prob := t.svc.ListRepos(ctx, index.ListRequest{Query: q, Sort: index.SortName, Limit: 200})
	if prob != nil {
		return nil
	}
	var out []string
	for _, r := range p.Rows {
		out = append(out, r.FullName)
	}
	return out
}

func (t *selfTest) breadthFollow(ctx context.Context) error {
	if err := t.until("nothing is downloading", func() bool {
		s, prob := t.svc.Summary(ctx)
		return prob == nil && s.Counts.ToDownload == 0
	}); err != nil {
		return err
	}
	// The scenario before this one leaves its words in Find.
	if err := t.page(`
	  type(document.querySelector('input[aria-label="Find in vault"]'), "");
	  (await button("All repos", /^All repos/)).click();
	  (await button("Add", /^Add/)).click();
	  (await until("the menu's GitHub profile…", () => [...document.querySelectorAll("[role=menuitem]")].find((m) => /^GitHub profile…/.test(m.innerText.trim())))).click();
	  const sheet = await until("the sheet", () => document.querySelector('dialog[open][aria-labelledby="add-profile-h"]'));
	  type(sheet.querySelector("input"), "@" + $1);
	  await until("what's in the vault already", () => /already in your vault/.test(sheet.innerText));
	  (await button("Keep these stars", /^Keep these stars$/, sheet)).click();
	  await until("the sheet to close", () => !document.querySelector("dialog[open]"));
	  await says("the notice", /Keeping the stars of @sam-ops/);
	  await until("the sidebar's profile", () => [...document.querySelectorAll("nav button")].some((b) => b.innerText.includes("@" + $1)));
	`, breadthLogin); err != nil {
		return err
	}
	return t.until("Sam's own repos are Safe", func() bool {
		return len(t.found(ctx, "owner:samsown is:safe")) == breadthOwn && len(t.found(ctx, "from:@"+breadthLogin)) > breadthOwn
	})
}

// breadthSheet finds the Add repos sheet.
const breadthSheet = `
  const sheet = await until("the sheet", () => document.querySelector('dialog[open][aria-labelledby="add-repos-h"]'));
  const area = sheet.querySelector("textarea");
`

func (t *selfTest) breadthAdd(ctx context.Context) error {
	if err := t.page(`
	  (await button("Add", /^Add/)).click();
	  (await until("the menu's Repos…", () => [...document.querySelectorAll("[role=menuitem]")].find((m) => /^Repos…/.test(m.innerText.trim())))).click();
	` + breadthSheet + `
	  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value").set.call(area, "https://github.com/loose/lantern/tree/main\ngit clone git@github.com:loose/harbor.git\nloose/nowhere");
	  area.dispatchEvent(new Event("input", { bubbles: true }));
	  await until("the repo that doesn't exist", () => /no public repo called loose\/nowhere/.test(sheet.innerText));
	  [...sheet.querySelectorAll("label")].find((l) => /^Current version only/.test(l.innerText.trim())).querySelector("input").click();
	  (await button("Add 2 repos", /^Add 2 repos$/, sheet)).click();
	  await says("the notice", /Added 2 repos to your vault\. 1 couldn't be added/);
	  await until("Added by you in the sidebar", () => [...document.querySelectorAll("nav button")].some((b) => /Added by you/.test(b.innerText)));
	`); err != nil {
		return err
	}
	return t.until("the two are Safe, as current version only", func() bool {
		return len(t.found(ctx, "from:added is:safe is:current-only")) == 2
	})
}

func (t *selfTest) breadthDrop(ctx context.Context) error {
	if err := t.page(`
	  const data = new DataTransfer();
	  data.setData("text/uri-list", "https://github.com/loose/quarry#readme");
	  for (const type of ["dragover", "drop"]) {
	    const e = new DragEvent(type, { dataTransfer: data, bubbles: true, cancelable: true });
	    list().dispatchEvent(e);
	    if (!e.defaultPrevented) throw new Error(type + " would open the link in the window");
	  }
	` + breadthSheet + `
	  if (!area.value.includes("loose/quarry")) throw new Error("the sheet has " + area.value);
	  (await button("Add repo", /^Add repo$/, sheet)).click();
	  await says("the notice", /Added 1 repo to your vault/);
	`); err != nil {
		return err
	}
	return t.until("it's Safe with full history", func() bool { return len(t.found(ctx, "from:added is:safe")) == 3 })
}

// breadthReadme shows the README of loose/lantern, and finds the repo by a
// word that's only there. The README has a script, a picture of its own and
// one elsewhere (tools/fakegithub). On Windows the page can reach its frame,
// so this clicks a link in it. Elsewhere it can't, so this asks for the link's
// address, and wailscheck clicks a link in such a frame.
func (t *selfTest) breadthReadme(ctx context.Context) error {
	if err := t.page(`
	  await pick("loose/lantern");
	  const frame = await until("the README's frame", () => document.querySelector("aside iframe"));
	  const windows = $1 === "windows";
	  if (frame.getAttribute("sandbox") !== (windows ? "allow-same-origin" : "")) throw new Error("the README's frame isn't sandboxed as it should be");
	  if (!windows && frame.contentDocument) throw new Error("the page can reach into the README's frame");
	  const read = async (f) => (await fetch(f.getAttribute("src"))).text();
	  let html = await read(frame);
	  if (/<script|document\.title/.test(html)) throw new Error("the README's script got through");
	  if (!/<img src="data:image\/png/.test(html)) throw new Error("the README's own picture is missing");
	  if (/<img src="https:/.test(html)) throw new Error("a picture elsewhere loads without asking");
	  if (windows) {
	    (await until("the link in the README", () => frame.contentDocument?.querySelector('main a[href$="/1"]'))).click();
	  } else {
	    const click = await fetch(frame.getAttribute("src") + "/1");
	    if (click.status !== 204) throw new Error("a link answered " + click.status);
	  }
	  const before = frame.getAttribute("src");
	  (await button("Show images", /^Show images$/)).click();
	  await until("the README again", () => document.querySelector("aside iframe")?.getAttribute("src") !== before);
	  html = await read(document.querySelector("aside iframe"));
	  if (!/<img src="https:\/\/ci\.invalid/.test(html)) throw new Error("Show images didn't show them");
	  tap(" ");
	  const large = await until("the larger README", () => [...document.querySelectorAll("section")].find((s) => /^loose\/lantern/.test(s.innerText) && s.querySelector("iframe")));
	  if (document.title !== "StarVault") throw new Error("the title is now " + document.title);
	  tap("Escape");
	  await until("it to close", () => !large.isConnected);
	  // A word that's only in that README.
	  type(document.querySelector('input[aria-label="Find in vault"]'), "zanzibarite");
	  await until("the repo with the word", () => {
	    const rows = [...document.querySelectorAll("[role=option]")];
	    return rows.length === 1 && rows[0].getAttribute("aria-label").startsWith("loose/lantern,");
	  });
	  type(document.querySelector('input[aria-label="Find in vault"]'), "");
	`, runtime.GOOS); err != nil {
		return err
	}
	want := []string{"https://lantern.invalid/"}
	if err := t.until("the README's link opened in the browser", func() bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		return len(t.links) > 0
	}); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !slices.Equal(t.links, want) {
		return fmt.Errorf("opened %q in the browser, want %q", t.links, want)
	}
	return nil
}

// breadthOpened opens the version of loose/quarry from before its history
// was rewritten (it has its full history), changes a file in it, and closes it.
func (t *selfTest) breadthOpened(ctx context.Context) error {
	const name = "loose/quarry"
	if err := t.control("rewrite", name, nil); err != nil {
		return err
	}
	if err := t.page(`await pick($1); press("r");`, name); err != nil {
		return err
	}
	if err := t.untilRepo(ctx, name, "with a preserved version", func(r vault.RepoView) bool { return r.PreservedCount == 1 && !r.Downloading }); err != nil {
		return err
	}
	if err := t.page(`
	  const versions = () => document.querySelector('section[aria-labelledby="preserved-h"]');
	  await until("the preserved version", versions);
	  (await button("Open", /^Open$/, versions())).click();
	  await until("where it's open", () => /Open as quarry@/.test(versions().innerText));
	`); err != nil {
		return err
	}
	opened := "" // the last thing opened: the version, once it's there
	if err := t.until("the version to open in the editor", func() bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		opened = t.opened
		return strings.Contains(filepath.ToSlash(opened), "/.starvault/opened/quarry@")
	}); err != nil {
		return err
	}
	mine := filepath.Join(opened, "mine.txt")
	if err := os.WriteFile(mine, []byte("mine\n"), 0o644); err != nil {
		return err
	}
	if err := t.page(`
	  const versions = () => document.querySelector('section[aria-labelledby="preserved-h"]');
	  (await button("Close", /^Close$/, versions())).click();
	  const sheet = await until("the question", () => [...document.querySelectorAll("dialog[open]")].find((d) => /You've changed files in this opened version/.test(d.innerText)));
	  (await button("Cancel", /^Cancel$/, sheet)).click();
	  await until("the question to go", () => !document.querySelector("dialog[open]"));
	`); err != nil {
		return err
	}
	if _, err := os.Stat(mine); err != nil {
		return fmt.Errorf("Cancel closed the version: %w", err)
	}
	if err := t.page(`
	  const versions = () => document.querySelector('section[aria-labelledby="preserved-h"]');
	  (await button("Close", /^Close$/, versions())).click();
	  (await button("Close and delete", /^Close and delete$/)).click();
	  await until("it to close", () => !/Open as/.test(versions().innerText));
	`); err != nil {
		return err
	}
	if _, err := os.Stat(opened); !os.IsNotExist(err) {
		return fmt.Errorf("closing left %s (%v)", opened, err)
	}
	return nil
}

// breadthChanges changes a file in loose/harbor's folder, and adds the repo
// it has as a submodule, loose/quarry.
func (t *selfTest) breadthChanges(ctx context.Context) error {
	const name = "loose/harbor"
	r, err := t.safeRepo(ctx, name)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(r.Path, "my notes.txt"), []byte("mine\n"), 0o644); err != nil {
		return err
	}
	if err := t.control("push", name, nil); err != nil {
		return err
	}
	return t.page(`
	  await pick($1);
	  press("r");
	  (await button("Show changes", /^Show changes$/)).click();
	  await until("the changed file", () => /1 file not committed\s+my notes\.txt\s+new/.test(document.querySelector("aside").innerText));
	  (await button("Hide changes", /^Hide changes$/)).click();
	  (await button("Add it to your vault", /^Add it to your vault$/)).click();
	  const sheet = await until("the sheet", () => document.querySelector('dialog[open][aria-labelledby="add-repos-h"]'));
	  await until("the submodule's repo", () => sheet.querySelector("textarea").value === "loose/quarry");
	  sheet.close();
	  await until("the sheet to close", () => !document.querySelector("dialog[open]"));
	`, name)
}

// breadthSettings changes a setting of the vault and one of this computer
// in the Settings window, and puts both back.
func (t *selfTest) breadthSettings(ctx context.Context) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	advanced := func() vault.Advanced {
		v, _ := t.svc.VaultInfo(ctx)
		return v.Advanced
	}
	was := advanced()
	const open = `
	  press(",");
	  const sheet = await until("the settings", () => document.querySelector('dialog[open][aria-labelledby="settings-h"]'));
	  const more = await until("the advanced settings", () => sheet.querySelector("details"));
	  more.open = true;
	  const box = (re) => [...sheet.querySelectorAll("label")].find((l) => re.test(l.innerText.trim())).querySelector("input");
	  const editor = await until("the choice of apps", () => sheet.querySelector("select"));
	`
	if err := t.page(open+`
	  const full = await until("the size field", () => box(/^Keep only the current version/));
	  type(full, "99");
	  full.dispatchEvent(new Event("change", { bubbles: true }));
	  await until("why that's refused", () => /can't be smaller than/.test(more.innerText));
	  type(full, "2");
	  full.dispatchEvent(new Event("change", { bubbles: true }));
	  await until("no complaint", () => !/can't be smaller than/.test(more.innerText));
	  box(/^Always keep full history/).click();
	  editor.value = "custom";
	  editor.dispatchEvent(new Event("change", { bubbles: true }));
	  const cmd = await until("the command field", () => sheet.querySelector('input[aria-label^="Command"]'));
	  type(cmd, $1);
	  cmd.dispatchEvent(new Event("change", { bubbles: true }));
	  await until("the size field switched off", () => box(/^Keep only the current version/).disabled);
	  await new Promise((r) => setTimeout(r, 300));
	  if (sheet.querySelector("[role=alert]")) throw new Error(sheet.querySelector("[role=alert]").innerText);
	  sheet.close();
	  await until("the Open button with the command's name", () => [...document.querySelectorAll("aside button")].some((b) => b.innerText.trim() === "Open in " + $2));
	`, `"`+self+`" --here {path}`, strings.TrimSuffix(filepath.Base(self), ".exe")); err != nil {
		return err
	}
	if a := advanced(); !a.Limits.AlwaysFull || a.Limits.FullMaxKB != 2<<20 {
		return fmt.Errorf("saved %+v", a)
	}
	if st := t.svc.Settings(); st.Opener != platform.CustomOpener || !strings.HasSuffix(st.OpenCommand, "{path}") {
		return fmt.Errorf("saved opener %q, command %q", st.Opener, st.OpenCommand)
	}
	if err := t.page(open + `
	  box(/^Always keep full history/).click();
	  const full = await until("the size field again", () => { const f = box(/^Keep only the current version/); return !f.disabled && f; });
	  type(full, "1");
	  full.dispatchEvent(new Event("change", { bubbles: true }));
	  editor.value = "selftest";
	  editor.dispatchEvent(new Event("change", { bubbles: true }));
	  await until("the command field to go", () => !sheet.querySelector('input[aria-label^="Command"]'));
	  sheet.close();
	  await until("the first app again", () => [...document.querySelectorAll("aside button")].some((b) => b.innerText.trim() === "Open in the self-test"));
	`); err != nil {
		return err
	}
	return t.until("the settings are as they were", func() bool { return advanced() == was })
}

// breadthSupport looks at what a problem report would say, without copying
// it, and saves Activity to a file.
func (t *selfTest) breadthSupport(ctx context.Context) error {
	t.menu("diagnostics")
	if err := t.page(`
	  const sheet = await until("the diagnostics", () => document.querySelector('dialog[open][aria-labelledby="diag-h"]'));
	  const report = () => sheet.querySelector("pre").innerText;
	  await until("the report", () => /StarVault:/.test(report()) && /"msg":"operation"/.test(report()));
	  const said = ["loose/", "samsown", $1, $2].filter((s) => report().includes(s));
	  if (said.length) throw new Error("the report says " + said.join(", "));
	  sheet.querySelector("input[type=checkbox]").click();
	  await until("the names", () => report().includes("@" + $1) || report().includes($1 + ":"));
	  if (report().includes($2)) throw new Error("the report has the vault's folder");
	  sheet.close();
	  await until("the sheet to close", () => !document.querySelector("dialog[open]"));
	`, breadthLogin, t.vaultDir); err != nil {
		return err
	}
	file := filepath.Join(filepath.Dir(t.vaultDir), "selftest activity.csv")
	t.mu.Lock()
	t.saveAs = file
	t.mu.Unlock()
	defer os.Remove(file)
	t.menu("exportActivity")
	if err := t.page(`await says("that it's saved", /Exported \d+ lines of Activity\./);`); err != nil {
		return err
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(b), "\uFEFF"))).ReadAll()
	if err != nil {
		return fmt.Errorf("the export isn't a CSV file: %w", err)
	}
	all := 0
	for next := int64(0); ; {
		p, prob := t.svc.Activity(ctx, next, 200)
		if prob != nil {
			return prob
		}
		all += len(p.Entries)
		if next = p.Next; next == 0 {
			break
		}
	}
	if len(rows) < 10 || len(rows) > all+1 || len(rows[0]) != 4 || !strings.Contains(string(b), "@"+breadthLogin) {
		return fmt.Errorf("%d rows for %d entries, starting with %q", len(rows), all, rows[0])
	}
	return nil
}

// breadthCommand runs the command line beside the app. CI runs it again
// after the app has quit.
func (t *selfTest) breadthCommand(ctx context.Context) error {
	program := os.Getenv("STARVAULT_SELFTEST_CLI")
	if program == "" {
		return errors.New("set STARVAULT_SELFTEST_CLI to the command line's program (go build ./cmd/starvault)")
	}
	run := func(want int, into any, args ...string) error {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, program, append(args, "--json")...)
		var errs strings.Builder
		cmd.Stderr = &errs
		out, err := cmd.Output()
		if cmd.ProcessState == nil {
			return err
		}
		if code := cmd.ProcessState.ExitCode(); code != want {
			return fmt.Errorf("%v: exit %d, want %d: %s%s", args, code, want, out, errs.String())
		}
		if into == nil {
			return nil
		}
		if err := json.Unmarshal(out, into); err != nil {
			return fmt.Errorf("%v: %w: %s", args, err, out)
		}
		return nil
	}
	var status struct {
		Vault   string
		Running bool
		Repos   int
	}
	if err := run(0, &status, "status"); err != nil {
		return err
	}
	if sum, _ := t.svc.Summary(ctx); !status.Running || status.Vault != t.vaultDir || status.Repos != sum.Counts.Total {
		return fmt.Errorf("status says %+v", status)
	}
	var repos []struct{ Name, Status, Path string }
	if err := run(0, &repos, "find", "owner:samsown"); err != nil {
		return err
	}
	if len(repos) != breadthOwn {
		return fmt.Errorf("find found %d repos, want %d", len(repos), breadthOwn)
	}
	// Removed first, so adding it brings it back.
	const name = "loose/quarry"
	r, err := t.safeRepo(ctx, name)
	if err != nil {
		return err
	}
	if _, prob := t.svc.Remove(ctx, []int64{r.ID}, true); prob != nil {
		return prob
	}
	if err := run(2, nil, "path", name); err != nil {
		return err
	}
	var added struct{ Added, Restored, Problems []any }
	if err := run(2, &added, "add", "https://github.com/"+name, "loose/nowhere"); err != nil {
		return err
	}
	if len(added.Restored) != 1 || len(added.Problems) != 1 {
		return fmt.Errorf("add says %+v", added)
	}
	if r, err = t.safeRepo(ctx, name); err != nil {
		return err
	}
	var at struct{ Name, Path string }
	if err := run(0, &at, "path", "quarry"); err != nil {
		return err
	}
	if at.Name != name || at.Path != r.Path {
		return fmt.Errorf("path says %+v, want %s", at, r.Path)
	}
	if err := t.control("push", name, nil); err != nil {
		return err
	}
	if err := run(0, nil, "update", name); err != nil {
		return err
	}
	return t.untilRepo(ctx, name, "updated from the command line", func(rv vault.RepoView) bool {
		return rv.UpdatedAt.After(r.UpdatedAt) && !rv.Downloading
	})
}

// breadthSelect selects with ⇧, ⌘ and Select All, then removes three repos
// at once and brings them back.
func (t *selfTest) breadthSelect(ctx context.Context) error {
	for _, m := range []string{menuRepo, menuWaiting, menuNew, menuRepos} {
		if _, ok := t.app.ContextMenu.Get(m); !ok {
			return fmt.Errorf("there's no %q context menu", m)
		}
	}
	names := t.found(ctx, "owner:samsown")
	if len(names) != breadthOwn {
		return fmt.Errorf("found %d of Sam's repos, want %d", len(names), breadthOwn)
	}
	if err := t.page(`
	  const chosen = () => document.querySelectorAll("[role=option][aria-selected=true]").length;
	  const rows = () => [...document.querySelectorAll("[role=option]")];
	  const mac = /Mac/.test(navigator.platform);
	  const click = (i, more = {}) => rows()[i].dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, ...more }));
	  (await button("All repos", /^All repos/)).click();
	  type(document.querySelector('input[aria-label="Find in vault"]'), "owner:samsown");
	  await until("Sam's six repos", () => rows().length === 6 && rows().every((r) => /samsown/.test(r.getAttribute("aria-label"))));
	  click(1);
	  await until("one selected", () => chosen() === 1);
	  click(3, { shiftKey: true });
	  await until("the range of three", () => chosen() === 3 && /3 repos selected/.test(document.querySelector("aside").innerText));
	  if (getComputedStyle(rows()[2]).getPropertyValue("--custom-contextmenu").trim() !== "repos") throw new Error("the wrong context menu on a selection");
	  if (getComputedStyle(rows()[0]).getPropertyValue("--custom-contextmenu").trim() !== "repo") throw new Error("the wrong context menu on a repo");
	  click(2, mac ? { metaKey: true } : { ctrlKey: true });
	  await until("two after taking one out", () => chosen() === 2);
	  list().focus();
	  press("a");
	  await until("all six", () => /6 repos selected/.test(document.querySelector("aside").innerText));
	  document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
	  await until("one again", () => chosen() === 1);
	  click(0);
	  click(2, { shiftKey: true });
	  await until("three to remove", () => /3 repos selected/.test(document.querySelector("aside").innerText));
	  press("Backspace");
	  await says("what was removed", /Removed 3 repos\./);
	  await until("three rows left", () => rows().length === 3);
	`); err != nil {
		return err
	}
	if n := len(t.found(ctx, "owner:samsown")); n != breadthOwn-3 {
		return fmt.Errorf("%d of Sam's repos are left, want %d", n, breadthOwn-3)
	}
	if err := t.page(`
	  (await button("Undo", /^Undo$/)).click();
	  await until("they're back and selected", () => document.querySelectorAll("[role=option]").length === 6 && /3 repos selected/.test(document.querySelector("aside").innerText));
	  type(document.querySelector('input[aria-label="Find in vault"]'), "");
	  await until("one selected with a new Find", () => !/repos selected/.test(document.querySelector("aside").innerText));
	`); err != nil {
		return err
	}
	return t.until("they're Safe again", func() bool { return len(t.found(ctx, "owner:samsown is:safe")) == breadthOwn })
}

// breadthToken pastes the token the fake GitHub accepts. A development build
// keeps it in memory only.
func (t *selfTest) breadthToken(ctx context.Context) error {
	if err := t.page(`
	  press(",");
	  const settings = await until("Settings", () => document.querySelector('dialog[open][aria-labelledby="settings-h"]'));
	  (await button("Add a token…", /^Add a token…$/, settings)).click();
	  const sheet = await until("the token sheet", () => document.querySelector('dialog[open][aria-labelledby="token-h"]'));
	  type(sheet.querySelector("input"), "ghp_wrongwrongwrongwrongwrong");
	  (await button("Check and save", /^Check and save$/, sheet)).click();
	  await until("GitHub's refusal", () => /doesn't accept that token/.test(sheet.innerText));
	  if (sheet.querySelector("input").type !== "password") throw new Error("the token field shows the token");
	  type(sheet.querySelector("input"), "github_pat_fake0fake0fake0fake0fake");
	  (await button("Check and save", /^Check and save$/, sheet)).click();
	  await until("whose it is", () => /Connected as @maya-dev · checks every hour · expires /.test(sheet.innerText));
	  (await button("Done", /^Done$/, sheet)).click();
	  await until("the line in Settings", () => /Connected as @maya-dev/.test(settings.innerText));
	`); err != nil {
		return err
	}
	if err := t.until("GitHub's bigger limit is used", func() bool {
		s, prob := t.svc.Summary(ctx)
		return prob == nil && s.RateLimit.Limit == 5000 && s.Token.Status == vault.TokenOK
	}); err != nil {
		return err
	}
	if err := t.page(`
	  const settings = document.querySelector('dialog[open][aria-labelledby="settings-h"]');
	  (await button("Remove", /^Remove$/, settings)).click();
	  await until("it's removed", () => /Removed from this computer/.test(settings.innerText));
	  (await button("Done", /^Done$/, settings)).click();
	  await until("Settings to close", () => !document.querySelector("dialog[open]"));
	`); err != nil {
		return err
	}
	if st := t.svc.Token(); st.Status != vault.TokenNone {
		return fmt.Errorf("a token is still there: %s", st.Status)
	}
	return nil
}

func (t *selfTest) breadthStop(ctx context.Context) error {
	total := func() int { s, _ := t.svc.Summary(ctx); return s.Counts.Total }
	before := total()
	if err := t.page(`
	  (await button("Stop following", /^$/, await until("the stop button", () => document.querySelector('button[aria-label^="Stop following @' + $1 + '"]')?.parentElement))).click();
	  const ask = await until("the question", () => [...document.querySelectorAll("dialog[open]")].find((d) => /Stop following @/.test(d.innerText)));
	  if (!/6 repos/.test(ask.innerText)) throw new Error("the question should name 6 repos: " + ask.innerText);
	  (await button("Keep them", /^Keep them$/, ask)).click();
	  (await until("No longer followed in the sidebar", () => [...document.querySelectorAll("nav button")].find((b) => /No longer followed/.test(b.innerText)))).click();
	  await until("the six repos", () => document.querySelectorAll("[role=option]").length === 6);
	`, breadthLogin); err != nil {
		return err
	}
	if n := len(t.found(ctx, "is:unfollowed")); n != breadthOwn || total() != before {
		return fmt.Errorf("%d repos no longer followed, %d in all; want %d and %d", n, total(), breadthOwn, before)
	}
	if err := t.page(`
	  (await button("Undo", /^Undo$/)).click();
	  await until("the profile back in the sidebar", () => [...document.querySelectorAll("nav button")].some((b) => b.innerText.includes("@" + $1)));
	`, breadthLogin); err != nil {
		return err
	}
	return t.until("Sam's repos are followed again", func() bool {
		s, prob := t.svc.Summary(ctx)
		return prob == nil && s.Counts.Unfollowed == 0 && s.Counts.ByStatus[domain.StatusCantUpdate] == 0
	})
}
