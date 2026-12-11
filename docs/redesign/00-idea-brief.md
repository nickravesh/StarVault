# Idea brief

> Phase 1 of the redesign, dated 2026-12-10. It was written from the onboarding docs (`docs/`), the git history, and the prototype's own on-screen wording. **The owner confirmed it on 2026-12-10, with the answers below.** Those answers override anything later in this file that conflicts with them.

## Owner's answers (binding)

| Question | Answer | What it changes |
|---|---|---|
| Scope | Stars of the given GitHub **profile(s)**, plus repos **added by hand** later. | More than one profile can feed the vault, and manual additions are a first-class way in. |
| Living archive or snapshot | Copies **stay up to date**, and are **protected** if the original is deleted or rewrites its history. | Staying current and never losing what you had are both core. |
| Fidelity | **Prefer full history**, except for repos that are too large, and **tell the user the state of each repo**. The design decides the details. | A size policy picks full history or current version only for each repo, and the result is always visible. |
| Private repos | Focus on **public**. Private may come **later** as a feature. | Out of scope for now, but the design leaves room for it. |
| Audience | Mainly the owner, but **other people should be able to use it** too. | Must install and run cleanly on other people's machines. The cross-platform cost is accepted. |
| Form | A **full application window** is required. | The window is the primary surface. A background presence may supplement it but never replaces it. |

**Second round (after Phases 2–5, 2026-12-10):**

| Question | Answer | What it changes |
|---|---|---|
| Ship StarVault's own git? | "yes definitely" | StarVault always uses its own pinned git on every platform (ADR-003). |
| Register a GitHub sign-in app? | "not right now, but maybe later" | v1 offers an optional read-only token instead. A device sign-in comes later (ADR-008). |
| Linux at launch? | "yes it should also support linux" | macOS, Windows and Linux are all launch platforms (system design §3.10). |
| "Current version only" for 1–8 GB repos? | "yes for that size, its ok, but the user should be aware of it" | The trade-off is stated at every level (spec §3.9). |
| Desktop shell | "Wails 3 is ready, and also no Tauri, i want it with golang" | Wails v3, Go only, with no fallback stack (ADR-002). |
| Size and GitHub experiments (E2, E3) | "save your assumption in a doc file, we will verify it later … go with what is the most probable" | [assumptions.md](assumptions.md). The design builds on the most probable answers. |
| Git behaviour experiment (E5) | "do what is best" | The design avoids undocumented git behaviour. The git fixture suite checks the rest. |

Assumption A2 below now reads "own projects are out of scope, *except* by manual addition". Open questions 1–6 are answered by the table above.
>
> Labels used below:
> - **[evidence]** points at the repo.
> - **[hypothesis]** is a claim about users that nothing in the repo proves yet. Each one says how to test it.

## The idea in one sentence

**A private, always-current copy of every open-source project you've starred (and any you add), kept on your own machine, so the code you value can't disappear and is always within reach.**

## The idea in one paragraph

Starring a project feels like keeping it, but it isn't. A star is a bookmark to someone else's property, and projects get deleted, taken down, made private, renamed, or rewritten. StarVault turns your stars into things you actually own. It quietly keeps a working copy of each starred project in a folder on your computer, refreshes those copies as the projects change, and keeps your copy when the original goes away. You don't have to maintain a list or remember to run anything, and nobody else is involved. You star things the way you already do, and the vault keeps up.

**Evidence for this reading:**
- The first commit's description is "Your Personal GitHub Repository Archiver" (`9847dcb`).
- The name joins *stars* and *vault*.
- The welcome screen promises a "local fortress for GitHub repositories" (`OnboardingWizard.svelte`).
- The first screen was titled "Your Stars" (`f3c047e`).

## Who it's for

These are **[hypothesis]**: the repo has no user research. Ranked by how central I think they are:

1. **The collector-developer.** A working developer who has starred hundreds or thousands of projects over the years, as bookmarks, references, or "I'll need this someday". They reach for StarVault when they realise a starred project has vanished, or worry that one could. They want insurance that costs no ongoing effort.
2. **The offline developer.** Someone who travels, has unreliable connectivity, or works in a restricted network, and wants reference code available locally to read, search and build from.
3. **The preservationist.** Someone who archives deliberately and cares about completeness and history. They're more tolerant of disk use, and more demanding about fidelity.

All three are on their own machine, working alone, and comfortable with the idea of a code project, but they shouldn't need to know version-control internals to use the product.

**How to test it:** ask 5–10 heavy starrers (for example, people with more than 300 stars) what they would do if a starred project vanished, and whether they've lost one before. Count how many name each of the three situations.

## The job

**"Keep the code I've chosen safe and on hand, without me having to manage it."**

| | Before | After |
|---|---|---|
| Where the code lives | On someone else's server | On my disk, in a folder I chose |
| If the project is deleted or taken down | Gone | My copy remains, clearly marked as lost upstream |
| Offline | Unavailable | Available |
| Effort | None, but nothing is protected | None after setup. New stars join on their own. |
| Confidence | "I think I starred that…" | "It's in my vault, current as of this morning" |

## The magic moment

**[hypothesis]** The magic moment comes in the first minute. You type only your username, and your **entire star collection appears**: recognisable names, years of your own curation. Copies start landing on disk at once, and you open one in your editor or file browser.

**[hypothesis]** The second, deeper magic moment is rarer. One day the vault tells you "*This project no longer exists on GitHub. Your copy is safe, last updated 3 days ago.*" That's when the product proves it was worth having.

The prototype delivers neither. Onboarding fetches the list but downloads nothing until you press a button ([key-flows §1](../key-flows.md#1-first-run-onboarding)). A 1 MB default sends most projects to a review list (gotchas B1). And the prototype never notices that a project has disappeared.

**How to test it:** time from launch to the first copy opened, in five first-run sessions. Then ask afterwards what moment made them "get it".

## What success looks like for the user

- Setup takes under a minute, and after that **they never have to open the app to stay protected**.
- They can answer "is X safe, and how current is it?" in seconds.
- When something goes wrong (a project gone, disk full, network down, a download refused), they hear about it once, in plain words, with what to do next. Otherwise the product is silent.
- The copies are ordinary project folders they can use with any tool, and they keep working if the app is deleted.
- Their disk is never filled by surprise.

## Essential, accidental, missing

### Essential (part of the idea; any good version has these)

- **Your stars are the input.** No manual list. Starring on GitHub is the gesture of "keep this". [evidence: everything comes from the user's starred list]
- **Real, usable copies on your own disk,** in a predictable, human-readable place (one folder per owner, one per project). [evidence: "Repositories will be stored as root/owner/repo", `SettingsView.svelte`]
- **Private and local:** no account with us, no server, nothing leaves the machine except talking to the code host.
- **Awareness of disk cost.** Some starred projects are enormous, and the user must stay in control of space. [evidence: the size-limit and Review feature, commit `8de5b72`]
- **Visible state per project:** safe, in progress, problem, or held back.
- **Working in the background,** several at a time, without blocking the person.
- **An optional personal access credential,** because anonymous access to the host is heavily rate-limited. [evidence: the wizard copy "higher API limits"]

### Accidental (left over from how it was built)

- **A manual "Sync All" button** as the only way anything gets downloaded, and a separate one-time "fetch stars" step that can't be repeated. That's how the code happened to be split, not something users need. [key-flows §2–3]
- **Exposing internal states** ("pending", "syncing", "skipped") as the user's vocabulary.
- **Asking the user how many simultaneous downloads to allow.** That's an engineering parameter, and it was broken in practice (gotchas B4, B7).
- **Size limit as a megabyte number in settings,** with a confusing default (1 vs 50) and no explanation of what it protects. [surprises S1]
- **Two views (grid and table) of the same list,** a theme toggle that isn't remembered, a hard-coded branch label, and an "Open in Finder" button that does nothing. [gotchas, dead code]
- **The "percentage of vault" meter,** based on the host's size estimate rather than real disk use. [gotchas B14]
- **Latest-snapshot-only copies.** Chosen to save space, it trades away the history a preservationist might want. It's a valid choice, but it was never presented as one. [`git.go`, `Depth: 1`]
- **Pretending to be a web browser** when talking to the host. [`app.go → SyncMetadata`, "CRITICAL: Mimic Browser"] See lesson 3.
- **The on-screen wording "a database to seed"** and other debugging leftovers.

### Missing (the idea implies these; they were never built)

1. **Staying current.** Noticing new stars, and refreshing existing copies on a schedule without being asked. Today a copy is a one-time snapshot (gotchas B18) and new stars never arrive (B2).
2. **Surviving the original's loss.** Detecting that a project was deleted, made private, taken down, renamed or moved, and **keeping your copy** with a clear label.
3. **Never letting an upstream change destroy your copy.** A history rewrite or force-push upstream must not wipe what you had.
4. **Unstarring policy.** Decide what happens to the copy when you unstar a project. The prototype keeps it silently (gotchas B12).
5. **Finding things.** Search your vault by name, description, language and topic. Open a project in your editor, terminal or file browser.
6. **Honest disk accounting:** what the vault really uses, and what each project costs.
7. **Recovering from interruption.** Quitting mid-download, sleeping, losing the network. The prototype leaves projects stuck (gotchas B6).
8. **A clear report of problems,** with retry. Today failures show a red badge and no reason (key-flows event table).
9. **Changing your mind:** a different username, moving the vault folder, re-including something you held back. Not possible today (gotchas #2, #4).
10. **Keeping the access credential safe**, rather than in a plain file readable by anyone on the machine (gotchas B10).
11. **Private projects you have access to,** if they're in scope (open question Q4).

## What the first version taught us

### What it got right (keep the insight)

- **Starting from the username is enough.** Asking only for the username, with a credential as an option, is the right weight of setup. [wizard steps 2–3]
- **The folder layout** (`<vault>/<owner>/<project>`) is legible and works with every tool.
- **Large projects need consent, not a silent download.** The Review idea is sound. Its trigger, wording and default were wrong. [commit `8de5b72`]
- **Per-project live progress** makes background work feel trustworthy. [the per-repo events in the event contract]
- **A partly downloaded copy should never be left behind as if it were complete.** The prototype got this for free on download failures. [ledger L36]
- **Re-fetching the list must not disturb copies that are already safe.** [the upsert `CASE`, data-model]

### What it got wrong

- It made the user drive. Nothing happens unless they press a button, and some things (re-fetching stars) can't be done at all.
- The default threshold held back nearly everything on first run.
- Problems were invisible. Errors were shown as a colour with no words, or as a blocking alert.
- Settings exposed implementation knobs, and a bad value silently broke the product (zero downloads).
- Some of what it displayed was false: "last updated" read nonsense, the meter used estimates, and the branch label was invented.
- Interrupted work had no recovery path.

### Hard-won knowledge: problems the odd code was solving

Each of these problems still exists, and the new design must handle it.

| # | Odd code or special case in the prototype | The real problem behind it | Status |
|---|---|---|---|
| 1 | The username and credential are trimmed of whitespace [`app.go → SyncMetadata`] | People paste values with stray spaces and newlines. | VERIFIED code |
| 2 | Fetching stops after about 100 pages [`app.go`, `page > 100`] | Some people have thousands of stars (a page holds 100). The list fetch must scale and show progress. | VERIFIED code |
| 3 | "CRITICAL: Mimic Browser" User-Agent [`app.go`] | The fetch probably failed in early testing, and the likely cause is the host's **rate limit** for anonymous access (60 requests/hour). The browser disguise was a misdiagnosis. | INFERRED. Needs the owner (onboarding Q6). |
| 4 | Unique-name fix plus "update if exists" [commit `299cf4c`, data-model] | Re-running must be safe and not create duplicates. **But the name isn't a stable identity:** projects get renamed and transferred. | VERIFIED code; renames inferred |
| 5 | Re-evaluating "held back" when the size limit changes [the upsert `CASE`] | The user's choice about large projects must be revisitable without disturbing safe copies. | VERIFIED code |
| 6 | The magic "Fetching GitHub Stars…" event name [`App.svelte`] | There are two kinds of progress: building the collection, and downloading individual projects. Both need showing. | VERIFIED code |
| 7 | Size limit plus the Review screen [commit `8de5b72`] | Some stars are many gigabytes. The disk and the time are the user's to spend. | VERIFIED code |
| 8 | Latest-snapshot copies [`git.go`, `Depth: 1`] | Full histories can be many times larger than the current files. Fidelity versus space is a real trade-off. | VERIFIED code |
| 9 | "Already up to date" treated as success [`git.go`] | Most refreshes find nothing new. That's the normal case, not an event. | VERIFIED code |
| 10 | Clone failure cleans up after itself [ledger L36] | A broken half-copy is worse than none. This must hold across quits and crashes too, which it currently doesn't (gotchas B16). | VERIFIED / INFERRED |
| 11 | Projects stuck "in progress" after quitting [gotchas B6] | The app will be quit, slept and killed mid-work. Work must resume. | VERIFIED code |
| 12 | Duplicate downloads from repeated clicks [gotchas B3] | Requests must be idempotent: asking twice must not do the work twice. | VERIFIED probe |
| 13 | Cleared settings field saves zero [gotchas B4] | Free-form numeric settings invite invalid states. Prefer choices to numbers, and validate everything. | VERIFIED live |
| 14 | Changing the vault folder doesn't move anything [gotchas #4] | People run out of space and move vaults to other disks. | VERIFIED probe |
| 15 | Pulls fail on local changes (code path) [key-flows §3] | People will edit, build in, or tidy their copies. The vault must not fight them, or lose their edits. | INFERRED |
| 16 | The host's size field ≠ the space on disk [gotchas B14] | Estimates must be labelled, and real usage measured. | VERIFIED code |
| 17 | Settings saved before the first fetch succeeded [key-flows §1] | First-run failures (wrong username, offline) must be recoverable in place. | VERIFIED code |
| 18 | No schema evolution [gotchas B8] | Stored state outlives versions of the app. Upgrades must carry it forward. | VERIFIED probe |
| 19 | Unauthenticated private-repo promise [gotchas B9] | Users will expect a credential to unlock private projects. Either deliver that or don't imply it. | VERIFIED code; API behaviour inferred |

### Edge cases the new design must handle

The list combines the table above with cases the prototype never met. The ones marked **[inferred]** need testing.

- The username doesn't exist, has zero stars, or has 10,000+ stars.
- No credential: rate limited partway through the first fetch. Credential invalid or expired.
- First run offline. Network lost mid-download. Laptop asleep mid-download.
- A project that is enormous (multiple GB), empty (no commits) **[inferred]**, archived, or a fork.
- Upstream deleted, made private, blocked by a takedown, renamed, or transferred to a new owner.
- Upstream history rewritten (force-push), or its default branch renamed.
- The user unstars, then re-stars.
- The disk is full or nearly full. The vault folder lives on an external disk that's unplugged.
- The user changes, moves, or deletes files inside a copy.
- Two projects whose names differ only by letter case collide on a case-insensitive disk **[inferred]**.
- Projects with large-file storage or submodules: what counts as "the copy"? **[inferred]**
- The app is updated, and its stored state is from an older version.

## Assumptions

- **A1.** One person, one machine, one code host (GitHub), one starred list. (The prototype supports exactly this.)
- **A2.** The user's own projects and organisations are out of scope. It's *stars*. (Needs confirmation: Q1.)
- **A3.** "Copy" means a normal project folder that works without StarVault.
- **A4.** It's acceptable for the product to run in the background, as a menu-bar presence, after setup.
- **A5.** Losing an upstream project is rare, but it's the reason the product exists. Freshness is the everyday value.

## Open questions (for the owner)

1. **Scope of "your repositories":** only stars, or also your own projects and your organisations'?
2. **Living archive or snapshot:** should copies stay current automatically? When upstream rewrites history or disappears, must the old content always survive? I'm assuming yes and yes.
3. **Fidelity:** latest files only (small), or full history (faithful but larger), or a choice per project?
4. **Private projects** you have access to: in or out?
5. **Audience:** a tool for you, or a product for other people to install? This changes how much polish and portability matter, for example Windows and Linux.
6. **Form:** is a full app window essential to you, or would a background presence with a small window (or a command line) be closer to the ideal?
