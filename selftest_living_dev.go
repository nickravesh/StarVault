//go:build !production

package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/index"
	"starvault/core/vault"
)

// The living-vault self-test runs after the first minute when the fake
// GitHub's control URL is set (STARVAULT_FAKE_CONTROL) and the schedules are
// sped up (STARVAULT_TIMESCALE, 60 in CI). It changes repos upstream the way
// GitHub does, waits for StarVault to notice, checks what it kept, then uses
// the window the way a person would: open Activity, follow the rewritten
// repo's line, press Switch to GitHub's version.
const (
	livingPushed    = "spf13/cobra"
	livingRewritten = "toolsmith/fastjson"
	livingBranched  = "orbit/engine"
	livingUnstarred = "fernlab/viper"
	livingDeleted   = "acme-labs/lipgloss"
	livingBranch    = "selftest"
	livingTimeout   = 5 * time.Minute
)

func livingEnabled() (control string, ok bool) {
	control = os.Getenv("STARVAULT_FAKE_CONTROL")
	if control == "" {
		return "", false
	}
	if os.Getenv("STARVAULT_TIMESCALE") == "" {
		log.Printf("self-test: STARVAULT_FAKE_CONTROL is set without STARVAULT_TIMESCALE; skipping the living vault")
		return "", false
	}
	return control, true
}

// living runs the scenario and records its checks; finish reports them. It
// returns false if the window's part of it failed.
func (t *selfTest) living() bool {
	ctx := context.Background()
	svc := t.svc
	failed := func(name, detail string) { t.addLiving(name, false, detail) }

	if !t.waitFor(3*time.Minute, func() bool {
		s, p := svc.Summary(ctx)
		return p == nil && s.Counts.ToDownload == 0 && len(s.Active) == 0
	}) {
		failed("every repo downloaded", "downloads didn't finish within 3 min")
		return false
	}
	t.note("allSafe")

	ids := map[string]int64{}
	for _, n := range []string{livingPushed, livingRewritten, livingBranched, livingUnstarred, livingDeleted} {
		id, err := findRepo(ctx, svc, n)
		if err != nil {
			failed("fixture repos present", err.Error())
			return false
		}
		ids[n] = id
	}
	before, _ := svc.Repo(ctx, ids[livingPushed])

	t.note("changed")
	for _, c := range [][2]string{
		{"push", livingPushed}, {"rewrite", livingRewritten}, {"unstar", livingUnstarred}, {"delete", livingDeleted},
	} {
		if err := t.control(c[0], c[1], nil); err != nil {
			failed("change repos on the fake GitHub", err.Error())
			return false
		}
	}
	if err := t.control("branch", livingBranched, url.Values{"name": {livingBranch}}); err != nil {
		failed("change repos on the fake GitHub", err.Error())
		return false
	}

	// Update now (⇧⌘R) speeds up what the hourly and daily schedules would
	// do; confirming a repo is gone still waits ConfirmAfter between checks.
	nudge := time.NewTicker(5 * time.Second)
	defer nudge.Stop()
	go func() {
		for range nudge.C {
			svc.UpdateNow(ctx, nil)
		}
	}()
	svc.UpdateNow(ctx, nil)

	repo := func(name string) vault.RepoView {
		r, _ := svc.Repo(ctx, ids[name])
		return r
	}
	branched := t.waitFor(livingTimeout, func() bool {
		return gitRef(repo(livingBranched).Path, "refs/starvault/heads/"+livingBranch) != ""
	})
	t.addLiving("a new branch is kept", branched, livingBranched+" "+livingBranch)
	if branched {
		if err := t.control("delete-branch", livingBranched, url.Values{"name": {livingBranch}}); err != nil {
			failed("change repos on the fake GitHub", err.Error())
			return false
		}
	}

	expect := []struct {
		name string
		ok   func() (bool, string)
	}{
		{"a push is downloaded", func() (bool, string) {
			r := repo(livingPushed)
			return r.UpdatedAt.After(before.UpdatedAt), livingPushed
		}},
		{"a rewrite keeps the old version and leaves the folder", func() (bool, string) {
			r := repo(livingRewritten)
			return r.FolderState == gitengine.FolderRewritten && preservedOnDisk(r, "rewritten"), livingRewritten
		}},
		{"a deleted branch is preserved", func() (bool, string) {
			return branched && preservedOnDisk(repo(livingBranched), "deletedRef"), livingBranched + " " + livingBranch
		}},
		{"an unstarred repo is kept", func() (bool, string) {
			r := repo(livingUnstarred)
			return r.Unstarred && r.Path != "", livingUnstarred
		}},
		{"a deleted repo is Gone from GitHub and kept", func() (bool, string) {
			r := repo(livingDeleted)
			return r.Status == domain.StatusGone && preservedOnDisk(r, "repoGone"), livingDeleted
		}},
	}
	t.waitFor(livingTimeout, func() bool {
		for _, e := range expect {
			if ok, _ := e.ok(); !ok {
				return false
			}
		}
		return true
	})
	for _, e := range expect {
		ok, detail := e.ok()
		t.addLiving(e.name, ok, detail)
	}
	t.note("noticed")
	nudge.Stop()

	// One notification for the deletion, the name only in its body (the OS
	// hides bodies on the lock screen).
	noted := t.waitFor(10*time.Second, func() bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		for _, n := range t.notified {
			title, body, _ := strings.Cut(n, ": ")
			if strings.Contains(title, "gone from GitHub") && !strings.Contains(title, livingDeleted) && strings.Contains(body, livingDeleted) {
				return true
			}
		}
		return false
	})
	t.mu.Lock()
	sent := strings.Join(t.notified, " | ")
	t.mu.Unlock()
	t.addLiving("Gone is notified, the name in the body only", noted, firstNonEmpty(sent, "no notification"))

	// The window: Activity shows what happened, and its line leads to the
	// repo, whose folder the user moves to GitHub's version.
	t.win.ExecJS(livingDriver)
	switched := t.waitFor(2*time.Minute, func() bool { return repo(livingRewritten).FolderState == "" })
	t.addLiving("Activity → Switch to GitHub's version, in the window", switched, livingRewritten)
	if switched {
		t.note("switched")
	}
	return switched
}

// livingDriver acts on the page; a thrown error reaches ReportError.
const livingDriver = `(async () => {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const until = async (what, fn, ms = 60000) => {
    const t0 = Date.now();
    for (;;) {
      const v = fn();
      if (v) return v;
      if (Date.now() - t0 > ms) throw new Error("self-test: no " + what + " after " + ms / 1000 + " s");
      await sleep(100);
    }
  };
  const summary = await until("summary line", () => document.querySelector('footer button[title^="Show Activity"]'));
  summary.click();
  await until("Activity lines for the rewrite, the unstar and the deletion", () => {
    const t = document.body.innerText;
    return t.includes("history rewritten on GitHub") && t.includes("is no longer starred") && t.includes("is gone from GitHub");
  });
  const link = await until("link to the rewritten repo", () =>
    [...document.querySelectorAll("li")].find((li) => li.innerText.includes("history rewritten on GitHub"))?.querySelector("button"));
  link.click();
  const sw = await until("Switch to GitHub's version", () =>
    [...document.querySelectorAll("button")].find((b) => /Switch to GitHub.s version/.test(b.textContent) && !b.disabled));
  sw.click();
})();`

func (t *selfTest) addLiving(name string, pass bool, detail string) {
	t.mu.Lock()
	t.livingChecks = append(t.livingChecks, check{Name: "Living vault: " + name, Pass: pass, Detail: detail})
	t.mu.Unlock()
}

// waitFor polls ok until it holds or the time is up.
func (t *selfTest) waitFor(limit time.Duration, ok func() bool) bool {
	deadline := time.Now().Add(limit)
	for {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// control asks the fake GitHub to change a repo.
func (t *selfTest) control(action, repo string, extra url.Values) error {
	q := url.Values{"repo": {repo}}
	for k, v := range extra {
		q[k] = v
	}
	res, err := http.Get(t.controlURL + "/" + action + "?" + q.Encode())
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s: %s", action, repo, res.Status)
	}
	log.Printf("self-test: %s %s", action, repo)
	return nil
}

func findRepo(ctx context.Context, svc *vault.Service, fullName string) (int64, error) {
	_, short, _ := strings.Cut(fullName, "/")
	page, prob := svc.ListRepos(ctx, index.ListRequest{Query: short, Sort: index.SortStarred, Limit: 100})
	if prob != nil {
		return 0, prob
	}
	for _, r := range page.Rows {
		if strings.EqualFold(r.FullName, fullName) {
			return r.ID, nil
		}
	}
	return 0, fmt.Errorf("no repo %s in the vault", fullName)
}

// preservedOnDisk reports whether the repo lists a preserved version of the
// kind and its ref is in the repo's folder, pointing at the recorded commit.
func preservedOnDisk(r vault.RepoView, kind string) bool {
	for _, p := range r.Preserved {
		if p.Kind == kind && gitRef(r.Path, p.PreservedRef) == p.Commit {
			return true
		}
	}
	return false
}

// gitRef is the commit a ref names in a repo folder, or "".
func gitRef(dir, ref string) string {
	if dir == "" {
		return ""
	}
	return gitOut(dir, "rev-parse", "-q", "--verify", ref+"^{commit}")
}

// gitOut is what a git command prints in a folder, or "" if it fails.
func gitOut(dir string, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
