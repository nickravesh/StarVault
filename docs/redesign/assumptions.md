# Working assumptions

> **Owner decision (2026-12-10):** don't run the experiments now. Write the assumptions down, build on the most probable answer, and verify later.
>
> This file lists every assumption the design rests on that hasn't been tested. For each one it gives the answer the design uses now, how sure I am, what depends on it, what happens if it's wrong, and how to check it later. Wherever the other docs say **[verify]**, the matching entry is here.
>
> Confidence: **High** = documented, or widely relied on. **Medium** = consistent with my knowledge but not documented in detail. **Low** = an educated guess. My knowledge has a cutoff, so anything about GitHub or tool versions should be rechecked when implementation starts.

## 1. Repo sizes (experiment E2)

| # | Working assumption | Confidence | Design depends on it | If it's wrong | Verify later by |
|---|---|---|---|---|---|
| S1 | In a typical star list, the median repo's full history is 5–20 MB. About 90% are under 100 MB, about 1–2% are over 1 GB, and under 0.5% are over 8 GB. | Medium | The 1 GB and 8 GB thresholds (ADR-009). The claim that "nearly all" repos get full history. | Thresholds are two constants in one place. Changing them re-evaluates held repos only, so retuning needs no redesign. | Pull 3–5 real star lists (the owner's plus volunteers'), and plot the distribution of `size` and the cumulative total. |
| S2 | Keeping 1,300 stars needs roughly 20–60 GB in total, with a handful of large repos making up a big share. The stories use 41 GB. | Medium | First-run wording, the space-limit offer (shown when the estimate is over a quarter of free space) | Only the wording and when the offer appears change. | Same data as S1 |
| S3 | GitHub's `size` field (in KB) approximates the packed full history within about ±50%. It can be hours stale, and it excludes Git LFS content. | Medium | Estimates, the 1.5× reservation, and the 4× "much larger than reported" hold | Measured sizes replace estimates after each download, and the factors are constants. | Clone a sample of 30 repos and compare `size` with the measured `.git` size |
| S4 | Estimating rule: full history on disk is about 2 × `size` (history plus checked-out files). Current version only is about 0.6 × `size`. | Low | The first-run breakdown and the "save about 60 GB" notice | The numbers are labelled "about", and measured sizes take over after download (principle 6). | Same sample as S3 |
| S5 | Repos of 1–8 GB are mostly monorepos, game or data repos, and repos with committed binaries. Their current version is 10–40% of the full history. | Low | Whether "current version only" really saves enough space to be worth its trade-off | If the saving is small, raise the 1 GB threshold so more repos get full history. | Same sample as S3 |

## 2. GitHub's behaviour (experiment E3)

| # | Working assumption | Confidence | Design depends on it | If it's wrong | Verify later by |
|---|---|---|---|---|---|
| G1 | Conditional requests that get `304 Not Modified` don't count against the primary rate limit. GitHub documents this, and it's assumed to hold for anonymous requests too. | Medium-high | The cost of hourly checks | Little. The governor reads `X-RateLimit-Remaining` from every response and adapts. Budgets already assume the worst case (G4). | Send repeated conditional requests anonymously and watch the remaining count |
| G2 | `GET /users/{login}/starred?per_page=100` with `Accept: application/vnd.github.star+json` returns `starred_at` plus full repo objects: `id`, `node_id`, `full_name`, `size`, `pushed_at`, `description`, `topics`, `language`, `default_branch`, `archived` and `disabled`. | High | The star list as the change feed (ADR-006). No per-repo requests are needed. | Missing fields would need per-repo lookups. That's expensive anonymously, so the token offer would appear sooner. | One request |
| G3 | The starred list is ordered by starred date, newest first, so new stars always appear on page 1. | High | **Page 1 is checked first every hour**, so new stars arrive within the hour even when the rest of the list is round-robined | New stars could take a full pass (hours, anonymously). | One request after starring a repo |
| G4 | Volatile fields (star, fork and issue counts, `updated_at`) change most pages within an hour, so page-level 304s are **rare**. | Medium | The budget: assume every page costs a request, and treat 304s as a bonus | Better than assumed: checks get cheaper. | Fetch the same pages an hour apart and compare ETags |
| G5 | Limits: 60 requests an hour per IP anonymously, and 5,000 an hour with a token. Bursts are subject to secondary limits (concurrency, points per minute), signalled by 403 or 429 with `Retry-After`. | High | The governor, the round-robin, and the ~1,500-star token offer | The governor reads the headers, so only the offer threshold would move. | Read `/rate_limit` |
| G6 | `GET /repositories/{id}` returns:<br>200 for a public repo, with its current `full_name` (no redirect);<br>404 for deleted, private or nonexistent repos;<br>451 with a `block` object (reason `dmca`) for legal takedowns;<br>403 with a `block` object for repos disabled by GitHub. | Medium | The disappearance table (system design §3.2) | A different code would be misclassified as "unknown". It would never become a false "Gone", because unknown codes are retried. The worst case is a late "Gone". | Look up known deleted, DMCA-blocked and disabled repos by id |
| G7 | Repo ids are stable across renames and transfers. `/repos/{old-name}` redirects with 301, and git over HTTPS follows renames for a while. | High | Identity by id (ADR-007) | — | Rename a test repo of the owner's |
| G8 | Fetching a deleted or private repo over HTTPS returns **401** (a credential request), not 404. With prompts disabled, git fails with an authentication error. | Medium-high | Git **authentication failures on a public repo trigger the disappearance check** instead of counting as an ordinary failure. | Some gone repos would show *Can't update* for a day before the daily id check marks them Gone. | Clone a nonexistent repo with `GIT_TERMINAL_PROMPT=0` |
| G9 | `pushed_at` changes on any push, including tag pushes and branch deletions. It may lag by minutes. | Medium | "Changed repos within the hour" covering tags and deletions | Tag and deletion changes wait for the daily check. That's the stated worst case (ADR-006). | Push a tag to a test repo and re-read `pushed_at` |
| G10 | Anonymous git over HTTPS has no published limit. Four to eight concurrent clones from one address are tolerated. Throttling shows as 429, 5xx, or stalled transfers. | Medium-low | Starting concurrency (4) and the ceiling (8) | AIMD backs off on those signals, and low-speed timeouts catch stalls. A first run would just take longer. | Clone 200 small repos at 4, then 8, in parallel, and watch for errors |
| G11 | A **fine-grained personal access token** with "Public repositories (read-only)" access and no extra permissions gives 5,000 requests an hour, and works with GraphQL `nodes(ids:)` for up to 100 repos per query. | Medium. **Not tried yet**: phase 4 ran against the fake GitHub only | The token offer (ADR-008). GraphQL isn't used after all: repos added by hand are checked one by one (system design §13) | Fall back to classic tokens with no scopes, which carry the same public read access. | E3, in phase 5: create such a token and call `/rate_limit` and `/user` |
| G12 | Archived repos can't receive pushes until they're unarchived. | High | **Archived repos are checked weekly instead of daily.** Unarchiving changes `pushed_at` or `archived` in the star list. | One extra fetch a day per archived repo | — |

## 3. Git's behaviour (experiment E5)

Owner decision: *"do what is best."* So the design avoids depending on any git behaviour that isn't documented. The remaining assumptions are documented features. They're verified by the phase 2 git fixture suite (`core/gitengine/*_test.go`), which replaces E5 as a separate experiment. Each test's comment says which assumption it confirms.

**Phase 2 result (2026-12-17):** confirmed, with git 2.54 on macOS and the CI runners' git on Windows and Ubuntu. The bundled, pinned git itself (K1) waits for phase 5. The worktree assumption (K10) was confirmed in phase 4. The pinned version must pass the same suite when it's chosen.

| # | Working assumption | Confidence | How the design uses it | Checked by (phase 2) |
|---|---|---|---|---|
| K1 | **StarVault always uses its own bundled, pinned git** (the current stable release when implementation starts), on every platform. It never uses the system git. | Decision | One tested version means no version matrix, no macOS install pop-ups, and predictable hardening. A hidden `git_path` override exists for distribution packagers. | `TestReleaseBuildRefusesSystemGit`: release builds refuse the system git. Development builds and tests use the system git and say so. Bundling: phase 5. |
| K2 | The features needed exist in that version: `GIT_CONFIG_GLOBAL` (2.32+), `update-ref --stdin` transactions (2.27+), `fetch.fsck.<msg>` (2.20+), `worktree repair` (2.29+), `safe.directory` (2.35.2+). | High | — | **Confirmed** for everything phase 2 uses: every promotion test runs `update-ref --stdin`, and every test runs under StarVault's own global config with `safe.directory`. `worktree repair` since phase 4: `TestRelinkVersion`. |
| K3 | `--prune` only touches refs matching the fetch's destination refspec. Forced (`+`) refspecs update moved tags and rewritten branches. | High | The scratch `incoming` namespace observes deletions, rewrites and moved tags (ADR-005). | **Confirmed:** `TestUpdateFastForward`, `TestUpdateRewritePreservesAndKeepsFolder`, `TestMovedTag`, `TestDeletedTagAndUserTags` (the user's own tags survive pruning). |
| K4 | Deleting `foo` and creating `foo/bar` in the *same* ref transaction may fail. | Medium | **Not relied on:** promotion always uses two ordered transactions. The first creates preserved refs and applies deletes and updates. The second creates new refs. A crash between them is safe, because the next pass creates the missing refs. | **Confirmed not relied on:** `TestDeletedBranchThenNestedBranch`, and `TestKillAtEveryStep` kills promotion after each step, including between the two transactions. |
| K5 | A killed fetch leaves no partial refs, and its half-downloaded pack is discarded. So progress survives only per completed fetch. | High | Large repos deepen in steps (by date, a year at a time), so an interruption loses at most one step. | **Confirmed:** `TestKilledFetchLeavesNoPartialRefs`, `TestCancelKillsClone`. |
| K6 | Cloning an empty repo succeeds with a warning. | High | Shown as Safe with the note "This repo is empty on GitHub". | **Confirmed:** `TestEmptyRepo`, and in updates `TestRepoBecomesEmpty` and `TestEmptyRepoGetsCommits`. |
| K7 | `fetch.fsck.<msg-id>=ignore` downgrades named legacy problems (such as `badTimezone`, `missingSpaceBeforeDate` and `zeroPaddedFilemode`) while other checks stay fatal, including the security-relevant `.git` path and `.gitmodules` checks. | Medium | Old repos still archive without weakening safety (system design §3.6). | **Confirmed:** `TestLegacyCommitsStillDownload` (a commit with a bad timezone and no space before the date downloads; without the setting git refuses it) and `TestFsckRejectsDotGit` (a `.git` tree entry is still refused). |
| K8 | `safe.directory` is honoured only in global or system config. Repos on exFAT or NTFS external drives can look as if another user owns them. | Medium-high | `GIT_CONFIG_GLOBAL` points to **StarVault's own config file**, which holds the hardening defaults and `safe.directory` for the vault. The user's global config is never read, except for the allowlisted transport keys. | **Confirmed** for StarVault's own config: `TestHardeningOverridesRepoConfig`, `TestHostileConfigDuringUpdate`, `TestEnvironmentIsAllowlisted`. Drives owned by another user: E6 (phase 5). |
| K9 | Unreachable objects are removed only by gc and prune, which StarVault disables (`gc.auto=0`, `gc.pruneExpire=never`). | High | Preserved commits are safe as long as their refs exist. | **Confirmed:** `TestUpdateRewritePreservesAndKeepsFolder` runs `gc --auto` and the old commit stays. The soak (`tools/soak`) checks that every commit ever seen in a vault's refs stays reachable. |
| K10 | Worktrees store absolute paths and need `git worktree repair` after a move. | High | Run after Move vault and Move folder (system design §3.9). | **Confirmed** (phase 4): `TestRelinkVersion` moves the repo and the opened version, and repair connects them again. |

## 4. Platform

| # | Working assumption | Confidence | Design depends on it | If it's wrong | Verify later by |
|---|---|---|---|---|---|
| P1 | **Wails v3 is ready** for production: tray, multiple windows, hide on close, notifications, and native dialogs on macOS, Windows and Linux. | **Owner-confirmed. Checked on macOS (2026-12-10), and on Windows and Ubuntu in CI (2026-12-11)** (Wails v3.1.0, see §7). Every automatic check passes on all three. Phase 2 built the tray, hide on close, start at login and notifications on it (§8). | ADR-002 (no fallback stack) | Fill gaps with Go libraries behind the same interfaces, never a different stack | Runs in CI on every push (`tools/wailscheck`). Still by hand: KDE, and what needs a person (phase 5) |
| P2 | On Linux the tray uses StatusNotifierItem. KDE, Cinnamon, XFCE (with its plugin) and GNOME with the AppIndicator extension show it. Stock GNOME doesn't. | Medium-high | The no-tray fallback (ADR-001) | The fallback already covers the "no tray" case. | CI's Ubuntu has no tray host: creating the tray logs "org.kde.StatusNotifierWatcher was not provided" and the app carries on, so the app can't assume a tray exists. **Phase 2:** StarVault asks D-Bus whether `org.kde.StatusNotifierWatcher` has an owner before making a tray (`shell_linux.go`). Without one, closing the window minimises it instead of hiding it, so the app never disappears. Still to run on stock Ubuntu, Fedora and KDE desktops. |
| P3 | `modernc.org/sqlite` includes FTS5, and handles 10,000 rows within the 30 ms Find budget. | **Confirmed on macOS** (§7, §10): 2.9 ms at worst over 10,000 rows, 18.3 ms with their READMEs | Find (ADR-004) | Use a trigram table or an in-memory index, behind the same query API | Phase 1 integration checklist |
| P4 | Linux desktops with GNOME Keyring or KWallet (5.97+) provide Secret Service. Minimal setups often don't. | Medium | Token storage (ADR-008) | Already designed: no plaintext fallback, the token lasts for the session only | **Built in phase 4.** CI runs `TestSystemSecret` against a real GNOME Keyring on Ubuntu, and against the Keychain and Credential Manager. KWallet: phase 5 Linux test matrix |
| P5 | Cloud-synced folders can be detected by path:<br>macOS `~/Library/Mobile Documents/` and `~/Library/CloudStorage/`;<br>Windows OneDrive environment variables and known folders;<br>Linux `~/Dropbox`.<br>Network volumes can be detected by filesystem type (smbfs, nfs, cifs, webdav, fuse.sshfs). | Medium | The cloud and network folder warning (system design §5.2) | A missed folder only means a missing warning. The index is local regardless (ADR-004). | **Built in phase 3** (`core/platform/folderkind.go`), with unit tests of the paths and of Linux mount types. Not yet seen on a real synced folder or network drive: E6, phase 5. See §9. |
| P6 | A bundled git signed with the hardened runtime passes macOS notarisation, as in other apps that bundle git. | Medium-high | Phase 5 packaging | Sign each binary separately, with entitlements | E7, during phase 5 |
| P7 | Shipping git as a separate executable, with its licence and a source offer, satisfies GPL-2.0 next to StarVault's GPL-3.0. | High | ADR-003 (owner-approved) | — | A licence check before release |
| P8 | Go handles Windows long paths for absolute paths, and git needs `core.longpaths=true`. | High | Deep repo paths on Windows | — | E7 |
| P9 | The OS reports metered networks and power saving:<br>macOS: expensive or constrained network path, and Low Power Mode;<br>Windows: network cost and Battery Saver;<br>Linux: NetworkManager's `Metered` property and power-profiles-daemon over D-Bus. | Medium | Deferring big downloads (system design §3.8) | Without a signal, downloads proceed, and Pause still works. | Phase 5 platform matrix |
| P10 | Wails 3.1 builds against **GTK 4 and WebKitGTK 6.0** on Linux. Ubuntu 24.04 and current Fedora and Debian ship them; Ubuntu 22.04 doesn't. | Medium-high | Which Linux versions can run StarVault (phase 5 packages already depend on GTK 4) | Build with `-tags gtk3` (WebKitGTK 4.1) for older systems | Phase 5 Linux test matrix |

## 5. Assumptions about users

These are hypotheses about people, not technology. They're listed in [00-idea-brief.md](00-idea-brief.md) (A1–A5) and marked **[hypothesis]** in [01-experience.md](01-experience.md). The main one is that the first repo opens in under 90 seconds. They're verified by watching people use a release candidate, in experiment E1 (phase 5) ([04-roadmap.md](04-roadmap.md#3-risks-and-experiments)), not by reasoning.

## 6. Design changes made because of these assumptions

Taking the most probable answers changed four details. Each is reflected in the system design.

1. **Page 1 first, every hour** (G3). New stars arrive within the hour even when the rest of a large list is checked round-robin.
2. **Budget as if every page costs a request** (G4). 304s become a bonus, not a requirement.
3. **Git authentication failures trigger the disappearance check** (G8).
4. **Archived repos are checked weekly** (G12).

## 7. Phase 1 integration checklist results

Run on 2026-12-10 with a throwaway harness (not committed): Wails v3.1.0, Go 1.26, `modernc.org/sqlite` v1.64.0, macOS 27.2 on Apple silicon. The harness ran as a signed `.app` bundle, because macOS notifications need a bundle identifier.

| Check | Result |
|---|---|
| Tray icon with a menu | Created without errors. Its appearance is checked when the tray is built in phase 2. |
| Hide on close | **Pass.** Closing hid the window, the app kept running, and **Show** brought it back. |
| Single instance | **Pass.** A second launch exited and was reported to the first. |
| Notifications | The service starts inside a bundle and fails outside one ("notifications require a valid bundle identifier"), so dev runs need the bundle too. Permission wasn't requested, to avoid a system prompt. Delivery is checked in phase 2. |
| Launch at login | API present (`AutostartManager`). Checked in phase 2. |
| Native folder dialog | API present (`Dialog.OpenFile().CanChooseDirectories(true)`). Exercised by **Change…** on the welcome screen. |
| Dropping a URL | The page's drop handler receives `text/uri-list`. A real drag from a browser still needs a manual check. |
| SQLite FTS5 | **Pass.** 10,000 rows inserted in 52 ms. Worst prefix search 2.9 ms. A 60-row page at offset 5,000 took 4.6 ms. |
| 10,000-row virtual list | **Pass.** Scrolling end to end in 3 s: median frame 17 ms, 95th percentile 18 ms, no frames over 50 ms. First rows painted 78 ms after the page asked. |
| Sandboxed README frame | **Pass.** With `sandbox=""` and `srcdoc`, the frame's script didn't run, and the parent couldn't reach the frame's document. |
| Start-up | 0.4 s from process start to the page's first script. |

### Windows and Ubuntu, in CI (2026-12-11)

The harness is now committed as `tools/wailscheck` and runs in GitHub Actions on every push, on all three systems ([development.md](../development.md#verifying-a-change)). Its results appear as notices on each run. These are from run 48800588430 (commit `c0cc31a`).

| Check | Windows Server 2025, WebView2 158 | Ubuntu 24.04, WebKitGTK 6.0 under Xvfb |
|---|---|---|
| Page loads and talks to Go | **Pass.** 10.0 s to the first script: a cold WebView2 start on the runner | **Pass.** 1.6 s |
| Single instance | **Pass.** The second launch exited in 52 ms and was reported | **Pass.** 25 ms |
| Hide on close | **Pass** | **Pass** |
| Tray icon with a menu | Created without errors | Created; Wails logged that there's no StatusNotifierWatcher (no tray host), see P2 |
| Notifications | **Pass.** The service started and a notification was sent | The service started; sending failed because the runner has no notification daemon |
| Launch at login | **Pass.** Enabled, then disabled | **Pass** |
| Sandboxed README frame | **Pass.** No script, no access from the parent | **Pass** |
| Drop handler (synthetic) | **Pass** | **Pass** |
| SQLite FTS5 on the real index | **Pass.** Slowest Find 15.8 ms; a page at offset 5,000 took 28.4 ms | **Pass.** 11.7 ms; 23.5 ms |
| 10,000-row list | **Pass.** First rows 19 ms; frames p50 16 ms, p95 16 ms | **Pass.** 39 ms; p50 8 ms, p95 16 ms |

Find stays well under its 30 ms budget, but a library page deep in a 10,000-row list (offset paging) comes close to 30 ms on the Windows runner. Phase 4 replaced offset paging with a kept list of ids (§10).

The same CI job also runs the first minute end to end in the real app against the fake GitHub. Start → first Safe repo took 0.5 s on Ubuntu and 1.0 s on Windows. On Windows it found a bug: Return pressed before the selected repo's details had loaded was ignored. Return now waits for them.

**Still by hand:** KDE and stock-GNOME desktops (P2), and what needs a person: a real drag from a browser, the folder dialog, seeing the tray icon and a notification. These are in phase 5's platform matrix.

## 8. Phase 2 results

Run on 2026-12-17: macOS 27.2 on Apple silicon, by hand and with the self-test; Windows and Ubuntu in CI.

- **The git assumptions** K1–K10: see §3.
- **Tray** (macOS, by hand): a template star in the menu bar, with a dot for attention and bars when paused. Its menu shows the summary line, Open StarVault, Update now, Pause updates ▸ and Quit StarVault. On Linux it's made only when a tray host is present (P2).
- **Hide on close and the first-close sheet** (macOS, by hand): the first close asks; **Keep updating** saves the choice and hides the window, and the app keeps updating.
- **Start at login:** turned on from the first-close sheet and Settings through Wails' `AutostartManager`. Development builds only log it unless `STARVAULT_AUTOSTART=1`, so test runs never register themselves.
- **Notifications:** sent through Wails' notifications service; a failure is logged, never fatal. The self-test checks what would be sent, with the repo's name in the body only. Development runs leave notifications off, so nobody gets an OS permission prompt.
- **The living vault in the real window** (`selftest_living_dev.go`): a push, a rewrite, a new and then deleted branch, an unstar and a deleted repo on the fake GitHub are each noticed, preserved on disk where needed, shown in Activity and, for the rewrite, switched to GitHub's version from the window. Locally, everything was noticed about 66 s after the changes at 60× (`STARVAULT_TIMESCALE=60`).
- **The soak** (`tools/soak`): 10 minutes of a churning fake GitHub at 60×, 40 repos. It ends with no stuck repos, no lost refs and no runaway growth.
- **CI** (run 50104877385, commit `f7acf75`): Ubuntu and Windows passed the tests, the Wails checklist, the first minute and the living vault, and Ubuntu passed the soak (857 changes, 53 preserved versions). macOS didn't run because GitHub had no macOS runner free; it passes locally.
- **The library's deep pages** (P3): in that run a page at offset 5,000 was slower than in phase 1: 41.5 ms on Ubuntu (was 28.4) and 29.3 ms on Windows (was 23.5). The "No longer starred" subqueries ran for every row the offset skipped. `ListRepos` now pages on ids and selects the columns for that page only: 6.2 ms locally, against 17.2 ms on master and 22.5 ms before the fix. The checklist now holds the page to the 30 ms budget as well as Find. In the next run (50109652883, commit `04744f6`) a page took 12.1 ms on Ubuntu and Windows.
- **The first-run hint** (that run, Windows): the self-test waited 90 s for a selected Safe repo. The hint looked in the list before the list had refetched, so it didn't see the new Safe repo. It then selected it without scrolling, and the repo was off-screen. It shows only when an off-screen repo finishes first; forcing that locally failed the old window and passes the fixed one.
- **All three green** (run 50118629838, commit `0e3ff53`): macOS, Windows and Ubuntu passed the tests, the Wails checklist, the first minute and the whole living vault, and Ubuntu passed the soak (857 changes, 62 preserved versions, no lost refs). Start → first Safe repo took 1.7 s on macOS, 1.2 s on Windows and 0.5 s on Ubuntu, and a page at offset 5,000 took 9.7, 13.8 and 10.5 ms. The checklist's warnings are the expected ones: on macOS a bare binary can't send notifications ([gotchas.md](../gotchas.md#notifications-need-an-app-bundle-on-macos)), and the Ubuntu runner has no notification service or tray host.

**Not checked by a machine:** what the tray and a notification look like on Windows and Linux desktops, and whether a notification is actually shown. These join the phase 5 platform matrix.

## 9. Phase 3 results

Run on 2026-12-21 on macOS 27.2 (Apple silicon), and on 2026-12-22 in CI on Windows and Ubuntu, where everything passes at `ed71e6b`. The macOS CI job hasn't run for this branch: GitHub had no Mac free, three times.

- **Big and safe in the real window** (`selftest_safe_dev.go`): Allow, Get full history, Remove, Undo and Restore, the question before removing a gone repo, the space limit, a missing drive, Rebuild index, Move vault by copying, and Verify Vault Now all pass, after the first minute and the living vault.
- **Move vault** survives a kill at nine points of the copy and the commit. Writing these docs found a gap that no test covered: work done in a repo after it was copied was deleted with the old folder. It's fixed, and `TestMoveKeepsChangesMadeMeanwhile` and `TestMoveNeverDeletesWhatChanged` cover it.
- **Repair** works for a damaged loose object and a damaged pack, with git 2.54. `git fetch --refetch` doesn't: it fails on the damaged object it already holds.
- **Repacking** (K9): a geometric repack keeps every object, unreachable ones included, and a soak with frequent repacks and checks lost no refs.
- **The folder warning** (P5) recognises iCloud Drive, `~/Library/CloudStorage`, OneDrive, Dropbox and Google Drive by path, and network drives by filesystem. **One rule is a guess:** when macOS syncs Desktop and Documents, iCloud Drive is expected to hold an entry for each, and that's how the warning recognises them. It hasn't been checked on a Mac with that setting on. If it's wrong, those two folders get no warning.
- **Windows and read-only files.** git makes its packs and objects read-only. Windows won't rename over such a file, and won't recycle a folder that holds one (`0x78`). CI caught both, in repair and in the Recycle Bin. Clearing the mark first fixed them.
- **The system Trash** is tested only in CI (`STARVAULT_TEST_TRASH=1`), so nobody's own Trash is filled. It passes on Windows and Ubuntu in CI, and passed on macOS 27.2 on 2026-12-22, run once by hand with the owner's OK.

**Not checked:** a real external drive being unplugged, two real computers sharing a vault, and vaults on exFAT, SMB or synced folders. These are E6, in phase 5.

## 10. Phase 4 results

Run on 2026-12-22 on macOS 27.2 (Apple silicon), against the fake GitHub. **CI passes on Windows, Ubuntu and macOS** (`6f158ea`, the fourth run); what the first three found is under "Found by CI".

**Every story in [01-experience.md](01-experience.md) was walked.** "Self-test" means a step of it in the real window, which CI repeats. "By eye" means looked at in the app, in a browser through Wails' server mode.

| Story | How it was walked | Result |
|---|---|---|
| 1.1 A pasted profile address, the count, the folder and the space it takes | By eye | Works. The address becomes the name. Found here: it used to stay an address. **The avatar hasn't been seen**: the fake GitHub's picture address doesn't load, so the line shows without one. |
| 1.1 Start, rows streaming in, the smallest first, Return opens the first Safe repo | Self-test, timed | First Safe repo after 0.3 s, opened after 1.0 s, on this Mac |
| 1.1 The current-version-only banner, a very large repo waiting, "You can close this window" | By eye, self-test | Works. The line says only that the window can be closed, not that StarVault stays in the menu bar; the sheet at the first close says that. |
| 1.1 The first-close sheet | By hand in phase 2 | Works |
| 1.2 New stars arrive on their own | Self-test, `TestNewStarsAndPushesArriveWithinTheHour` | Works |
| 1.2 Find offline, the README, opening in an editor or a terminal | Self-test, by eye | Works. Find also looks in READMEs. |
| 1.3 A repo disappears: one notification, the filter, the reason, asking before it's removed | Self-test | Works. The repo's name is in the notification's body, not its title (system design §5.2). |
| 1.3 A rewritten history, Switch to GitHub's version, opening the preserved version | Self-test | Works |
| 1.3 A second profile, with what the vault already has said first; both sources in the detail pane | Self-test, by eye | Works |
| 1.3 Adding repos by address, and by dropping a link | Self-test | Works with a made-up drop. **A real drag from a browser needs a person.** |
| 1.4 A mistyped username | By eye | Works |
| 1.4 Offline on first run | Self-test, by eye | Works. Found here: **Start when online** had never been built. |
| 1.4 GitHub's anonymous limit, and the offer of a token | `TestRateLimitedListingKeepsDownloading`, `TestShortBudgetReadsRoundRobin`, `TestTokenNotices`; the token itself in the self-test | Works against the fake. The real token page and limits are E3, in phase 5. |
| 1.4 A nearly full disk | `TestDiskMarginPausesAndResumes`, `TestDiskWatchStopsOperations` | Works |
| 1.4 The vault's drive unplugged | Self-test, by hiding the vault | Works. A real drive is E6, in phase 5. |
| 1.4 Quitting in the middle of a download | `TestQuitMidDownloadAndResume` | Works. The download starts again; it isn't resumed part-way. |
| 1.4 An edited copy, and Show changes | Self-test | Works |
| 1.4 A repo that keeps failing | `TestCantUpdateIsAnnouncedOnce`, `TestTryAgainIgnoresTheRetryWait` | Works |
| 1.4 Remove, Undo, Restore | Self-test | Works |

**The rest:**

- **Worktrees (K10):** confirmed with git 2.54. An opened version follows Move vault and Move folder, and a rebuilt index finds the ones that were open.
- **Hostile READMEs:** the corpus in `core/readme/testdata/attacks.md` comes out with nothing that runs or loads. READMEs built to be slow stop being parsed after a second.
- **Library and Find speed (P3):** the first CI run failed here: the slowest Find took 37 ms on Ubuntu (18 ms on this Mac), against a budget of 30 ms. After eight searches in a row the library's own order was forgotten, so the ninth sorted all 10,000 repos again. Now it's kept, and the sort itself is a third faster. The slowest Find now takes 11.1 ms on this Mac.
- **The token's stores (P4)** are tested only in CI, so nobody's own Keychain is touched.
- **The command line** works beside the app and after it quits. CI runs it on all three systems, so its socket works on Windows too.

**Found by CI.** The first run (`f7aa504`):

- **Ubuntu:** the slow Find above. It stopped the job before the self-test and the soak, which now run anyway.
- **Windows:** Remove failed with "folder busy" just after a vault was opened. The likely cause is StarVault itself, which had the folder open to read its README. Moving a folder now waits for a short hold to end.
- **Windows:** opening PowerShell or Command Prompt in a repo ran nothing (`TestStartConsole`).

The second run (`2f75a25`) confirmed those three fixes. Ubuntu passed everything, with the slowest Find at 20.8 ms; it was 26.4 ms on Windows and 18.1 ms on macOS. Windows passed every test and the whole self-test. Two things failed:

- **macOS:** ⌘⌫ did nothing in the self-test, the failure CI has had there since phase 3. The likely cause: on a slow start the window didn't know yet that it was on a Mac, and ignored every ⌘ shortcut. Making the window believe that gives the same failure on this Mac. Fixed; the fourth run confirmed it.
- **Windows:** in the Wails checklist, a click on a link in a README frame didn't reach the app within 0.7 s.

The third run (`65b30ef`): Ubuntu passed everything again. **macOS didn't run**: GitHub had no machine free for 15 minutes and gave up, so it said nothing about the ⌘ fix. Windows passed everything but the README link, which now had 15 s and a second click and still never arrived.

- **Windows:** so **README links did nothing there**. The likely cause is WebView2's older request filter, which Wails uses and Microsoft calls deprecated because of how it treats frames. On Windows the README's frame now has the app's origin, and still no scripts. The checklist tries that frame, and the self-test clicks a link in the real README there.

The fourth run (`6f158ea`) passed on all three systems: every test, the checklist, the 33 self-test steps on each, and the soak on Ubuntu (857 upstream changes, no lost refs). The slowest Find took 14.6 ms on Ubuntu, 16.1 ms on Windows and 18.1 ms on macOS. On Windows, a click in a frame without an origin still never arrived, and one in the new frame took 113 ms. The checklist keeps measuring both, so it shows when the stricter frame can come back.

**Not checked:** a token made on the real GitHub (G11), a real avatar, terminals other than macOS's own, and the save dialog of Export Activity, which the self-test answers by itself.
