# StarVault, reimagined

> A redesign, from the idea up, for the app in this repository. Nothing here changes the code. It's a proposal, grounded in the verified model of the prototype in [`docs/`](../README.md).

## The vision

**StarVault keeps a copy of every GitHub repo you've starred on your own computer, keeps it up to date, and keeps it even if GitHub loses it.**

You type your GitHub username once. From then on, every repo you star arrives in a plain folder of git repos within the hour and stays current. Nothing is lost when an author deletes a project, rewrites its history or gets it taken down. You never press "Sync". You never fill in settings to get started. The vault is just folders that work with every tool you already have.

## The core experience in 30 seconds

1. **First minute.**
   - Type a username, press **Start keeping my stars**.
   - Your starred repos stream into a library, and the smallest are downloaded first, so repos turn **Safe** within seconds.
   - Press Return and one opens in your editor.
2. **Every day.** Nothing to do. New stars and upstream changes arrive on their own. **Find** (⌘F) searches everything offline, including READMEs.
3. **The day it matters.** A repo vanishes from GitHub, or its history is rewritten. You get one calm sentence. Your copy, with every commit, is untouched.

## Read in this order

| File | What it is |
|---|---|
| [00-idea-brief.md](00-idea-brief.md) | The idea, the job, the users (hypotheses), the owner's answers, and 19 lessons from the prototype, with citations |
| [01-experience.md](01-experience.md) | Stories (first five minutes, everyday loop, rare moments, bad days), the mental model (6 concepts and 7 verbs), and 7 tie-breaker principles |
| [02-product-spec.md](02-product-spec.md) | Feature tiers (Core, Contextual, Expert, Not doing) with every current feature accounted for, structure, flows, states, undo, defaults, accessibility, speed budgets, voice and visual language |
| [prototypes/screens.html](prototypes/screens.html) | A static mock-up of three key screens (open it in a browser) |
| [03-system-design.md](03-system-design.md) | Requirements traced to decisions, domain model, architecture, the git preservation engine, data model, errors, threat model, observability, testing, and where every edge case is handled |
| [decisions/](decisions/) | Ten decision records, each comparing options honestly with the current stack |
| [design-log.md](design-log.md) | Phase 4 critique tests, four independent critics, the changes they caused (D1–D35), the owner's second-round decisions (D36–D42), and rejected and cut ideas |
| [assumptions.md](assumptions.md) | Every untested assumption, with the working answer the design uses, how sure it is, what happens if it's wrong, and how to verify it later |
| [04-roadmap.md](04-roadmap.md) | How the rebuild replaces the prototype (never published, so no user data moves), phases starting from the thinnest slice, and risks with their cheapest experiments |

## The decisions that matter most

- **Updating is automatic; preserving is non-negotiable.** Fetches go into a scratch area and are promoted in one transaction that first preserves anything upstream rewrote or deleted ([ADR-005](decisions/ADR-005-preservation.md)).
- **The folder wins.** Repos are ordinary git folders. StarVault never moves your folder over your own work, or across a rewritten history, without asking.
- **Full history by default.** Repos of 1–8 GB are kept as *current version only*: kept if deleted, not if rewritten. That's said everywhere they appear. Anything bigger waits for your OK ([ADR-009](decisions/ADR-009-history-policy.md)).
- **Status is derived, never stored.** Five words: Safe, Updating, Needs your OK, Can't update, Gone from GitHub ([ADR-010](decisions/ADR-010-derived-status.md)).
- **Same stack family, smallest necessary move.** Go and Svelte stay. Wails v2 becomes Wails v3, for the tray, with Go only. go-git becomes StarVault's own bundled, hardened git on every platform. macOS, Windows and Linux all ship at launch ([ADR-002](decisions/ADR-002-desktop-shell.md), [ADR-003](decisions/ADR-003-git-engine.md)).
- **No account, ever required.** An optional read-only GitHub token helps very large star lists. A sign-in app may come later ([ADR-008](decisions/ADR-008-auth.md)).

## Owner decisions (2026-12-10)

| Question | Decision |
|---|---|
| Current version only for 1–8 GB repos? | Yes, as long as the user is aware of it ([spec §3.9](02-product-spec.md#39-current-version-only-how-you-always-know)) |
| Ship StarVault's own git? | Yes, always used on every platform ([ADR-003](decisions/ADR-003-git-engine.md)) |
| Register a GitHub sign-in app? | Not now, maybe later. An optional token for now ([ADR-008](decisions/ADR-008-auth.md)). |
| Linux at launch? | Yes ([system design §3.10](03-system-design.md#310-platform-services)) |
| Desktop shell | Wails v3, Go only, no Tauri ([ADR-002](decisions/ADR-002-desktop-shell.md)) |
| Size and GitHub experiments | Verify later. The design uses the most probable answers ([assumptions.md](assumptions.md)). |
| Git behaviour | "Do what is best": the design avoids undocumented behaviour, and the fixture suite checks the rest |

**Still open, and not blocking:**
- when to register a GitHub app for a device sign-in;
- when to run E2 and E3 (planned for before release).

**Recommended first step:** start phase 1, the first-minute slice, on the working assumptions. Run the Wails v3 integration checklist in its first days, and keep every assumption-dependent number in one constants file, so the later experiments change numbers, not the design ([04-roadmap.md §4](04-roadmap.md#4-recommended-first-step)).
