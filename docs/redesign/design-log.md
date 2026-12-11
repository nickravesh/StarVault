# Design log

This log records changes, rejected alternatives and cut ideas, each with its reason. Written 2026-12-10, during Phase 4.

The Phase 4 tests and four independent critics (§2) ran against the **first draft** of 01–03 and the decision records. Every change they caused is listed in §3 as a decision (D1–D35), and the docs now reflect the revised design.

## 1. Phase 4 tests

### 1.1 One-sentence test

> "StarVault keeps a copy of every GitHub repo you've starred on your own computer, keeps it up to date, and keeps it even if GitHub loses it."

It passes, in 26 words. But the **draft's first screen didn't say it**. Fixed: the promise is now the welcome screen's first line (D1).

### 1.2 First-five-minutes test

| Step | First draft | Problem found | Revised |
|---|---|---|---|
| Launch | Welcome question only | No value statement, no privacy statement | Promise line and privacy line (D1) |
| Type username | Profile resolved inline | Fine | Lookup only for well-formed logins (D32) |
| Folder line | "needs about 41 GB" | The first number is big, with no breakdown | Breakdown by kind, plus an optional space limit (D2) |
| Press the button | "Keep my stars" | Ambiguous (star? unstar?) | "Start keeping my stars" (D1) |
| Watch | Banner with "Review" | Asks for a decision the user can't make yet | The banner explains, and offers "See which" |
| Open a repo | Depends on the user thinking of it | The magic moment depended on luck | "Try it: press Return…" hint (D4) |
| Keep it open? | Not addressed until close | The user might think 25 min means 25 min of an open window | "You can close this window…" (D3) |
| Close | Sheet; launch at login decided silently | A silent login item | Both choices visible in the sheet (D3) |

Time to the magic moment was about 2–3 minutes in the draft, and only if the user thought to open a repo. Revised target: under 90 s, tested by E1.

### 1.3 Removal test

| Item | Removed? | Outcome |
|---|---|---|
| "Needs you" sidebar group | **Removed** | It contained Gone from GitHub, which needs nothing. Status filters now appear under Library when they have repos (D5). |
| Activity as a sidebar destination | **Removed from the sidebar** | Nobody needs it daily. It's one click on the summary line, or ⌘Y (D6). |
| Preserved version as a concept | Kept, shown only in context | The experience survives without a *destination* for it, but not without the *idea*. The owner's "protected if rewritten" needs a name for what was protected (D6). |
| Open in Terminal button | **Removed from the pane** | Kept as ⌥⌘T and in the context menu (D7). |
| README preview | Kept | Without it, "what was this repo?" needs a trip to the editor. It's the one in-app reading feature. |
| Update now | Kept, as Expert | Needed for "I just starred it and I'm about to board a plane". |
| Settings → Advanced | Kept | The owner's "too large" needs a way to say *how* large. Experts need escape hatches (D13). |
| Removed list | Kept | Backs up Undo after the banner disappears (D22). |
| Grid view, theme toggle, concurrency field, schedule setting | Removed (Not doing) | Unchanged from the first draft |

### 1.4 Bad-day test

Every situation in story §1.4 has a defined state, an action and a recovery (spec §4, §5; system design §4). The critics found bad days the draft didn't handle. Each now has a home:

| Bad day | Now handled by |
|---|---|
| Crash between fetch and preservation | D19 |
| Trash auto-emptied on a gone repo | D22 |
| A GitHub incident truncating star lists | D23 |
| A weekend offline turning everything into "Can't update" | D25 |
| A cloud-synced vault tearing the index | D18 |
| A move interrupted halfway | D26 |
| A decompression bomb | D27 |
| An upstream that force-pushes constantly | D27 |
| A restored vault with hostile `.git/config` | D28 |
| A Linux desktop with no tray | D33 |

### 1.5 Power-user test

The expert critic (4,000 stars, 2 TB external disk, terminal-first) found the draft fast for browsing but hard to script, and with several decisions they'd fight. The result is the CLI moving into v1 (D10), the Find grammar (D11), bulk actions (D12), the Advanced escape hatches (D13), honest fidelity (D14), and external-disk robustness (D15–D18, D26). The full list is in §2.

### 1.6 Coherence test

- **Old vocabulary.** I searched `01-experience.md`, `02-product-spec.md` and the mock-up for the prototype's words ("sync", "pending", "skipped", "worker", "job"). They appear only where the docs describe the *old* product.
- **Failure 1.** The "Needs you" group contained a status that needs nothing. Fixed (D5).
- **Failure 2.** "Source" in the UI reads as "source code". It's now phrased as where a repo came from (D8).
- **Failure 3.** The draft mock-up showed "Latest files" as a status. A history kind isn't a status. Fixed, and renamed "current version only" (D8).
- **Failure 4.** The spec said "all branches and tags are kept", but latest-files clones were single-branch. Resolved by defining what each history kind keeps (D20).
- **Failure 5.** The system design said "page-1 ETag" but ADR-006 said "per page". Resolved: per page (D24).
- **Failure 6.** "Safe" meant several things. It now has one narrow meaning, plus clauses for the facts it doesn't cover (D14).

### 1.7 Comparison test

Step counts compared with the prototype ([key-flows.md](../key-flows.md)):

| Core task | Prototype | Redesign | Better? |
|---|---|---|---|
| First setup to first repo on disk | **9 actions:** Get Started, Browse, pick folder, Next, username, Next, workers, Next, Launch. Then **Sync All**. With the default 1 MB limit, most repos are skipped anyway. | **2:** type username, press the button. The folder is a default, with Change… optional. | Yes |
| Get a newly starred repo | **Impossible** without editing `config.json` and re-onboarding (about 10 steps) | **0:** within the hour | Yes |
| Keep an archived repo current | **Impossible** (gotchas B18) | **0** | Yes |
| Download a large held-back repo | **3:** Review, tick, Download Selected (which also downloads every pending repo) | **2:** select under Needs your OK, choose full history or current version only | Yes |
| Find a repo by topic, description or README | **Not possible** (name only) | **1** plus typing | Yes |
| Open a repo folder | **Not possible** (the button has no handler) | **1:** Return | Yes |
| Retry a failed repo | **Not possible** | **0** (automatic and daily), or **1** (Try again) | Yes |
| Recover a removed repo | **Not possible** (no remove) | **1:** Undo, or Restore from Removed | New |
| Script against the archive | **Not possible** | `starvault find … --json` | New |
| Change concurrency | **1 field**, which breaks the product if cleared | **Not offered** (adaptive; hidden config ceiling) | Justified: an engineering knob (principle 4) |
| Switch theme | **1 click**, not remembered | **0:** follows the system | Justified |
| Stop background activity | Quit the app | Quit from the tray, or Pause (1–2 clicks) | Same or better |

No core task is worse. The two places with fewer controls are both justified.

## 2. Critic feedback and decisions

Four fresh critics, each with one lens, reviewed the draft. They saw only the design docs, not my reasoning. Their points are input. The decisions are mine, and §3 says what changed.

### 2.1 Skeptical first-time user

| Point | Decision |
|---|---|
| No promise or privacy statement on the first screen | **Accepted** (D1) |
| "41 GB" is alarming, with no breakdown | **Accepted** (D2) |
| "Keep my stars" is ambiguous | **Accepted** (D1) |
| "Review" asks for a decision too early | **Accepted:** explained, with "See which" |
| Launch at login decided silently | **Accepted** (D3) |
| The magic moment depends on luck | **Accepted** (D4) |
| "Latest files" is jargon | **Accepted** (D8) |
| "Source" reads as source code | **Accepted** (D8) |
| "Gone from GitHub" under "Needs you" | **Accepted** (D5) |
| Wants a chosen cap, not a floor | **Partly accepted** (D2): an optional space limit, offered only when the estimate is over a quarter of free space |
| Unstarred repos pile up | **Partly accepted:** `is:unstarred` plus bulk Remove. A monthly nudge was **rejected**, because the archive's purpose is keeping (principle 1). |
| Activity and Preserved versions shouldn't be core concepts | **Partly accepted** (D6) |
| Wants launch at login off by default | **Rejected as stated.** The sheet shows it ticked, so the choice is visible before it applies. A living archive that silently stops after a reboot would break the promise. |

### 2.2 Demanding expert (4,000 stars, 2 TB external disk)

| Point | Decision |
|---|---|
| No scripting surface. CLI too late and too thin. | **Accepted** (D10) |
| Search grammar too thin, no README search | **Accepted** (D11) |
| Bulk actions too narrow | **Accepted** (D12) |
| Thresholds would shallow 1–8 GB repos on a 2 TB disk | **Accepted** (D13): "Always keep full history" |
| A margin of 5% reserves 100 GB | **Accepted** (D13): capped at 50 GB, with choices |
| 8 parallel clones thrash a USB HDD | **Accepted** (D25): disk latency is a throttle signal, plus a hidden ceiling. **Not** a UI knob. |
| Pause only in the menu bar. Battery and metered networks. | **Accepted** (D9) |
| Latest files single-branch contradicts "all branches kept" | **Accepted** (D20) |
| No downgrade, so offer "Shrink…" | **Rejected:** destroys history. Remove, then re-add as current version only, is two deliberate steps. |
| Remove with no confirmation is dangerous for gone repos | **Accepted** (D22) |
| LFS pointers shown as "Safe" is false | **Accepted** (D14): stated in the sentence. LFS content is a later opt-in keeper. |
| Metadata lives only in the index | **Accepted** (D14): sidecars |
| Wikis, release assets | **Deferred** to opt-in keepers (Later) |
| Preserved ref names collide on the same day | **Accepted** (D19) |
| Submodules | **Accepted:** "Add these N to your vault" (D14) |
| Preserved-ref noise in Activity | **Accepted:** side-branch deletions collapse into one line (D14) |
| Index on a spun-down external drive breaks the budgets | **Accepted** (D18) |
| `git status` walks and size walks over USB | **Accepted:** dirtiness is checked only before touching a folder, and sizes come from `count-objects` plus one walk after checkout (D21) |
| ETag per page vs page 1 | **Accepted** (D24) |
| "Git isn't limited the same way" wasn't marked [verify] | **Accepted:** now [verify], experiment E3(e) |
| Move vault copies 2 TB, pauses for hours, and restarts on cancel. No "use existing". | **Accepted** (D26) |
| No gc or fsck policy | **Accepted** (D16) |
| Per-source history policy | **Rejected:** it adds a concept. Filters plus bulk Allow or Get full history cover it. |
| Reset behaviour under-specified | **Accepted** (D21) |
| Preserved worktrees pollute the vault namespace | **Accepted** (D15) |
| `git log --all` shows `refs/starvault` | **Accepted:** documented in Help |
| Backups of a live index | **Accepted** (D17, D18) |
| exFAT, NTFS and case problems give a false "changed files" | **Accepted** (D14, D21): `folder_state: incomplete` |
| Isolated config drops my CA and proxy settings | **Partly accepted** (D28): an allowlist of transport keys. `url.*.insteadOf` is **rejected**, because it can silently redirect where code comes from. |
| Folder drift after a rename | **Partly accepted:** CLI `path` resolves former names. Folders still move only on request, because editors may have them open. |
| Command palette, vim keys | **Rejected:** menus and shortcuts cover everything, and single keys conflict with type-to-find. |

### 2.3 Staff engineer

| Point | Severity | Decision |
|---|---|---|
| Preservation not crash-safe or exit-code-safe. Deletions not observed. Tags not moved. Name collisions. Repo prune config. `--porcelain` version. | Blocker | **Accepted** (D19) |
| Trash can destroy the only copy | Blocker | **Accepted** (D22) |
| Disappearance misclassifies (incomplete listings, mass drops, errors) | Major | **Accepted** (D23) |
| Change feed unsound (page 1, volatile fields, 10k anonymous, clock comparison) | Major | **Accepted** (D24) |
| Index in the vault is unsafe on removable and cloud folders. Rebuild gaps. | Major | **Accepted** (D18) |
| Shallow semantics contradictory, and unbounded growth | Major | **Accepted** (D20) |
| Working folder can clobber user data. False "dirty". | Major | **Accepted** (D21) |
| Reconciler under-specified (starvation, retry loop, thundering herd, AIMD, after 24 h) | Major | **Accepted** (D25) |
| Move vault isn't a state machine | Major | **Accepted** (D26) |
| Platform and packaging risks understated | Major | **Accepted** (D31, D33) |
| API contract gaps | Minor | **Accepted** (D34) |
| Folders changed by hand, login renames, same-name new id, Trash space | Minor | **Accepted** (D35, D22) |

### 2.4 Security and privacy reviewer

| Finding | Severity | Decision |
|---|---|---|
| No explicit threat model | — | **Accepted** (D28) |
| README XSS could reach the IPC bridge | Critical | **Accepted** (D29) |
| Repo-local `.git/config` and the environment can execute commands | High | **Accepted** (D28) |
| URL injection. Repo-jacking via "auto-resume". | High | **Accepted** (D23, D28) |
| Preservation loss windows. gc. Unbounded growth. | High | **Accepted** (D19, D27) |
| Disk exhaustion despite the guard | High | **Accepted** (D27) |
| Opening untrusted code. Silent reset on rewrite. | High | **Accepted** (D21, D29) |
| Token leakage into git | High | **Accepted** (D30) |
| App integrity unspecified | High | **Accepted** (D31) |
| fsck rejects old repos | Medium | **Accepted** (D28) |
| Working-tree overwrite | Medium | **Accepted** (D21) |
| Folder-name and index trust | Medium | **Accepted** (D28) |
| Avatars and debounced lookups leave the machine | Medium | **Accepted** (D32): avatars disclosed, lookup only for well-formed logins. **Rejected:** lookup only on submit, because the inline profile is part of the first minute. |
| Lock-screen notifications | Medium | **Accepted** (D32): names in the body only |
| Star lists at rest, synced folders, preserved secrets | Medium | **Accepted** (D32): Help text, user-only permissions |
| Diagnostics scrubbing | Medium | **Accepted** (D32) |
| CLI socket | Medium | **Accepted** (D10) |
| Token lifecycle | Medium | **Accepted** (D30) |

## 3. Decisions made in revision

| # | Change | Where |
|---|---|---|
| D1 | The welcome screen states the promise and the privacy guarantee. The button reads "Start keeping my stars". | 01 §1.1, 02 §3.1, mock-up |
| D2 | The first run shows a space breakdown, and offers an optional **space limit** when the estimate is over a quarter of free space. | 01 §1.1, 02 §3.1, 03 §3.7, ADR-009 |
| D3 | Background behaviour is asked at first close, with **start at login** visible. "You can close this window" during the first download. | 01 §1.1, 02 §3.1, ADR-001 |
| D4 | A "Try it" hint when the first repo is safe. | 01 §1.1, 02 §3.1 |
| D5 | The "Needs you" group is gone. Status filters appear under Library. Only actionable statuses badge the menu-bar icon. | 02 §2, mock-up |
| D6 | Concepts are tiered: four met in the first minute, two in context. Activity moved to ⌘Y and the summary line. | 01 §2, 02 §2 |
| D7 | Open in Terminal moved to ⌥⌘T and the context menu. | 02 §1 |
| D8 | "Latest files" became **Current version only** (code: `current`). "Source" is phrased as "Stars from" or "Added by you" on screen. | All docs |
| D9 | Metered networks and Low Power Mode defer downloads over 100 MB. | 02 §6, 03 §3.8 |
| D10 | The **CLI** moved into phase 4, with `--json`, exit codes and a user-only socket. | 02 §1, 03 §3.4, roadmap |
| D11 | Find grammar (`owner:`, `topic:`, `lang:`, `from:`, `is:`, `size:`, `starred:`, `pushed:`, negation) and README full-text search. | 02 §3.2, ADR-004 |
| D12 | Bulk actions: ⌘A over the filter, and bulk Get full history and Remove. | 02 §1 |
| D13 | Advanced escape hatches: "Always keep full history", margin choices with a 50 GB cap, "Update working folders: never", custom opener command, and a hidden concurrency ceiling. | 02 §1, §6; 03 §3.7, §3.8 |
| D14 | "Safe" has one narrow meaning. Folder, LFS and filesystem facts become sentence clauses. Per-repo metadata sidecars. Submodule "Add these". Side-branch deletions are collapsed in Activity. | 03 §2, §3.3, §6 |
| D15 | Opened preserved versions live under `.starvault/opened/`, with Close, disk accounting and `worktree repair`. | 03 §3.5, §3.9 |
| D16 | StarVault owns maintenance: git's automatic gc is off, it repacks weekly, verifies monthly, and offers **Verify vault now**. | 03 §3.6 |
| D17 | A daily index snapshot in the vault. `staging/` and `opened/` are excluded from backups. Help on backups. | 03 §3.3, §3.5 |
| D18 | **The index moved to the local disk.** The vault carries `vault.json`, sidecars and the snapshot. A reconcile rule for opening unknown vaults. | 03 §3.3, ADR-004 |
| D19 | **Preservation redesigned:** fetch into a scratch namespace, promote and preserve in one transaction, fail closed, unique preserved names, and an honest "preserves what it observed". | 03 §3.6, ADR-005 |
| D20 | Current-version-only repos keep the default branch's latest version only. Earlier versions and rewrite protection need full history, and the UI says so. | 03 §3.6, ADR-005, ADR-009 |
| D21 | Working-folder contract: fast-forward only when the folder is untouched. Never move across a rewrite. **Switch to GitHub's version.** | 01 §1.3, 02 §3.8, 03 §3.6 |
| D22 | **Removal goes to a Removed area in the vault**: instant restore, 30-day retention, confirmation and no automatic purge for irreplaceable repos, Delete permanently, Empty removed. | 01 §1.4, 02 §3.6, 03 §3.9 |
| D23 | Disappearance rules: complete listings only, two absences, a circuit breaker, errors mean unknown, reappearance by id only. | 03 §3.2, ADR-006, ADR-007 |
| D24 | Change feed: per-page ETags, an equality check on `pushed_at`, the Connect offer at about 1,500 stars, and an honest anonymous round-robin. | 03 §3.8, ADR-006 |
| D25 | Scheduler: priority classes with a reserved slot, gated retries, jitter, offline failures count at vault level, Can't update keeps retrying daily, AIMD on throttle and disk-latency signals. | 03 §3.8, ADR-010 |
| D26 | Move vault as a resumable state machine with a commit point. **Use existing vault folder.** Vault lock. | 02 §3.7, 03 §3.9 |
| D27 | Disk guard: reservation, tree-size check before checkout, hold above 4× the estimate, 2-second monitoring. **Runaway guard.** | 03 §3.7, ADR-009 |
| D28 | **Threat model.** Git hardening: allowlisted environment, overrides for executable config, protocol limits, fsck downgrades for legacy objects, clone URLs only from the API, strict path validation. | 03 §3.6, §5 |
| D29 | **Sandboxed README** with no API bridge, a sanitiser allowlist, CSP-enforced image blocking, contained relative links, text-only metadata, and a closed list of openers. | 03 §5.2 |
| D30 | The token is used for the API only, and git stays anonymous. Scope check for pasted tokens. No plaintext fallback on Linux. Revoke link. GitHub App tokens [verify]. | 03 §5.2, ADR-008 |
| D31 | App integrity: signing and notarisation, a signed update manifest with a separate key, pipeline hardening, a git CVE commitment. | 03 §5.2, ADR-003 |
| D32 | Privacy details: every host disclosed, lookup only for well-formed logins, names only in notification bodies, diagnostics preview and scrubbing, user-only permissions, the cloud-folder warning. | 03 §5.2 |
| D33 | Platform: Linux no-tray fallback, macOS Command Line Tools check, GPL wording corrected, Windows long paths and antivirus retries, cgo CI matrix, wider spike scope. | ADR-001, 002, 003 |
| D34 | API contract: persistent revision, Resync, keyset cursors, an ephemeral progress stream, coalescing, Undo as restore. | 03 §3.4 |
| D35 | Folders deleted or renamed by hand. Sources keyed by user id. A re-registered name gets a new folder. | 03 §3.9, ADR-007 |

## 4. Rejected alternatives

| Alternative | Why rejected |
|---|---|
| Keep the prototype and fix its bugs | The model itself is wrong: identity by name, stored status, pull-based updates, no background presence (brief §Accidental). |
| Window-only app; separate daemon in v1 | ADR-001: window-only fails freshness. A daemon adds a protocol and service installs for little gain over a tray process. |
| Electron; native UIs per platform | ADR-002: footprint, or three UIs. |
| go-git; libgit2 | ADR-003 |
| Index inside the vault (first draft) | D18: cloud-sync clients, spun-down drives and unplugging |
| Fetch into `origin/*`, classify from `--porcelain` (first draft) | D19: not crash-safe, and misses deletions and tags |
| System Trash for removal (first draft) | D22: auto-emptied or missing on some volumes, and the only copy of a gone repo could vanish |
| Preserve every update of a current-version-only repo | D20: every shallow update looks like a rewrite, so growth would be unbounded |
| Partial (blobless) clones | ADR-005: incomplete exactly when the repo disappears |
| Required sign-in; token in the wizard | ADR-008: friction, and the prototype's untrue promise (gotchas B9) |
| A confirmation for every removal | Undo is better. Confirmation is kept for irreplaceable repos only (D22). |
| "Shrink to current version only" | Destroys history (principle 1) |
| Per-profile history policy; bandwidth cap; schedule setting; command palette; vim keys | §2.2 |
| Honour `url.*.insteadOf` from the user's git config | It can redirect where code comes from. Transport keys only (D28). |
| Profile lookup only on submit | The inline profile is part of the first minute. Well-formed logins and a pause are enough (D32). |
| Launch at login off by default | A living archive that silently stops after a reboot breaks its promise. Shown, not hidden (D3). |
| A monthly nudge to prune unstarred repos | The archive's purpose is keeping. |

## 5. Cut ideas

Ideas from the first draft that were removed in revision:

- **The "Needs you" sidebar group.** It mixed actionable and non-actionable statuses (D5).
- **Activity in the sidebar** (D6).
- **The Open in Terminal button** in the detail pane (D7).
- **The words "Keep my stars", "latest files" and "Sources"** (D1, D8).
- **Date-only preserved-ref names** (D19).
- **Preserved worktrees beside the repo** (`orbit/engine @ 2 March/`) (D15).
- **Disk polling every 30 s** (D27).
- **A page-1-only ETag, and the "newer than" `pushed_at` check** (D24).
- **The 2,500-star threshold for the Connect offer.** Lowered to about 1,500 (D24).
- **"Can't update" as a dead end.** It now keeps retrying daily (D25).
- **Resetting a clean folder to a rewritten history automatically** (D21).

## 6. Owner decisions, round two (2026-12-10)

After reading the final report, the owner answered the open questions. Each answer and its consequences:

| # | Owner's answer | Change | Where |
|---|---|---|---|
| D36 | Bundled git: "yes definitely" | **Always** use StarVault's own pinned git, not "system git if new enough". This removes the version matrix, the macOS developer-tools install pop-up and version detection. Git runs with StarVault's own global config file, which also carries `safe.directory` for repos on external drives. | ADR-003, system design §3.6, assumptions K1, K8 |
| D37 | Sign-in app: "not right now, but maybe later" | The device sign-in is replaced by an **optional read-only token**, offered in context with guided creation. Expiry is handled gracefully. `setToken` is the single way a credential enters the core, so a sign-in app can be added later without other changes. | ADR-008, spec §3.5, system design §3.4, §5.2, story 1.4 |
| D38 | Linux: "yes it should also support linux" | Linux is a launch platform. New platform-services table. AppImage, `.deb` and `.rpm`, but no Flatpak or Snap at launch, because their sandboxes block arbitrary vault folders and launching editors. | System design §3.10, ADR-001, ADR-002, roadmap phase 5 |
| D39 | Current version only: "ok, but the user should be aware of it" | The trade-off ("kept if deleted, not if rewritten") is said at five levels: first-run breakdown, notice, row label, repo sentence, and filter. It's still not a status or a warning, because nothing is wrong. | Spec §3.9, story 1.1, mock-up, ADR-009 |
| D40 | "Wails 3 is ready … no Tauri, I want it with golang" | Wails v3 is accepted with no fallback stack. The go/no-go spike becomes a phase 1 integration checklist. Gaps get filled in Go behind the same interfaces. | ADR-002, roadmap |
| D41 | E2 and E3: "save your assumption … verify it later … go with what is the most probable" | New [assumptions.md](assumptions.md) with 36 entries, each giving its working answer, confidence, what depends on it, what happens if it's wrong, and how to verify. The experiments move to before release. Four details changed to match the most probable answers: page 1 is checked first every hour, the budget assumes every page costs a request, git authentication failures trigger the disappearance check, and archived repos are checked weekly. | assumptions.md, system design §3.2, §3.8, ADR-006, roadmap §3 |
| D42 | E5: "do what is best" | No separate git experiment. Promotion always uses two ordered transactions (no reliance on same-transaction directory/file handling). Large repos deepen in yearly steps (progress survives per step). The phase 2 fixture suite checks the documented features relied on. | System design §3.6, assumptions §3 |

**Rejected while applying these:** keeping Tauri as a silent fallback ("no Tauri"); a plaintext token file on Linux when there's no keyring (it would repeat the prototype's B10); making "current version only" a sixth status or a warning colour (it's a choice, not a problem, so awareness comes from words, not alarm).
