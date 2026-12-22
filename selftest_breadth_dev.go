//go:build !production

package main

import (
	"context"
	"fmt"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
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
	if err := t.page(`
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
