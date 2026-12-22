# Glossary

> Verified against commit `5849a1e` (branch `phase-4-breadth`) on 2026-12-22. The words the user sees are fixed and the same everywhere ([system design §2](redesign/03-system-design.md)); this list adds the terms the code uses.

## Words the user sees

| Term | Meaning | In code |
|---|---|---|
| **Vault** | The folder that holds the repos, `~/StarVault` by default. One vault is open at a time. | `vault.Service`, `openVault` (`core/vault/service.go`), `<vault>/.starvault/vault.json` |
| **Safe** | A copy exists and nothing is wrong. Gone from GitHub repos also count as safe in the summary line. | `domain.StatusSafe` (`core/domain/status.go:14`) |
| **Updating** | Being downloaded or updated, or with no copy yet: waiting its turn, or retrying after a failure less than 24 hours old | `domain.StatusUpdating` |
| **Needs your OK** | Held: too big to download without asking, no room on the disk yet, or its preserved versions grew too fast (runaway) | `domain.StatusNeedsOK` |
| **Can't update** | Its current problem started more than 24 hours ago | `domain.StatusCantUpdate`, `CantUpdateAfter` (`core/domain/tuning.go`) |
| **Gone from GitHub** | GitHub no longer has it (two 404s at least an hour apart), or blocks it (DMCA, disabled). The copy is kept and frozen. | `domain.StatusGone`, [key-flows.md § 10](key-flows.md#10-stars-that-change-new-unstarred-renamed-gone) |
| **Full history** | Every commit, as an ordinary clone. Repos up to 1 GiB on GitHub. | `domain.HistoryFull` |
| **Current version only** | Today's files without earlier commits (`--depth 1 --single-branch`). Repos from 1 to 8 GiB. | `domain.HistoryCurrent` |
| **Summary line** | The one sentence at the foot of the library that changes with the situation, such as "Finding your stars…" or "1,204 repos · 38 GB · all safe · checked 12 min ago". Clicking it opens Activity. The tray shows the same line. | `summaryLine` (`frontend/src/lib/summary.ts`), `trayLine` (`shell.go:230`) |
| **Activity** | What StarVault did and noticed, newest first, grouped by day: new stars, rewrites preserved, gone repos, renames, Can't update. Routine updates collapse into one line a day. ⌘Y. | `Activity.svelte`, `activity.ts`, table `activity` |
| **Preserved version** | An old tip that upstream rewrote, deleted or moved, or every branch of a repo that's gone, kept under `refs/starvault/preserved/`. Listed in the detail pane with Copy commit ID. | `gitengine.Preserved`, table `preserved_versions` |
| **Switch to GitHub's version** | Moves a folder that still shows a rewritten version to GitHub's version. The old one is already preserved. | `SwitchToGitHubsVersion` (`core/vault/commands.go:163`) |
| **No longer starred** | Unstarred on GitHub, still kept and still updated | `memberships.left_at`, `is:unstarred` |
| **Now called** | Renamed on GitHub. **Move folder** renames the folder to match. | `repos.previous_name`, `MoveFolder` |
| **Update now** | Checks the selected repos (⌘R) or everything (⇧⌘R) at once, ahead of everything else. Resumes a pause. | `UpdateNow` (`core/vault/commands.go:25`) |
| **Pause updates** | Stops all network work for an hour, until tomorrow (local midnight) or until resumed. Survives a relaunch. | `Pause`, `settings.json` `pausedUntil` |
| **First-close sheet** | The question the first close of the window asks: keep updating in the background (and start at login), or quit when the window closes | `FirstClose.svelte`, `AnswerFirstClose` |
| **Find** | The search box. Plain words search names, descriptions, topics, language and READMEs; keys such as `is:`, `lang:`, `owner:` and `size:` filter (`core/query/query.go:40`). | `core/query`, [data-model.md](data-model.md#find) |
| **Estimate** | The welcome screen's guess of how much space the stars will take, and how it splits by history | `vault.Estimate` (`core/vault/estimate.go:135`), `domain.SpaceBreakdown` |
| **Opener** | An app that can open a repo folder: an editor from a fixed list, the file manager, or the user's own command | `core/platform/openers.go`, `command.go` |
| **No longer followed** | Repos that only profiles the user stopped following still list. They stay and keep updating. | `is:unfollowed`, `unfollowedSQL` (`core/index/read.go`) |
| **Added by you** | Repos added by address, not from anyone's stars | the `added` source, `from:added` |
| **Opened version** | A preserved version checked out into a folder of its own, until it's closed | `.starvault/opened/`, `core/vault/opened.go` |
| **Token** | An optional read-only GitHub token, for more requests an hour. Kept in the system's secret store. | `core/vault/token.go`, `core/platform/secret_*.go` |
| **Diagnostics** | The text of a problem report, shown before it's copied, without names unless the user ticks them | `core/vault/diagnostics.go` |

The status words are derived, never stored: see [data-model.md § Derived status](data-model.md#derived-status).

## Terms in the code

| Term | Meaning | In code |
|---|---|---|
| **Data folder** | StarVault's own folder: `settings.json`, one index per vault, and its git config. Not the vault. | `platform.DataDir` (`core/platform/dirs.go:18`), `STARVAULT_DATA_DIR` |
| **Index** | A vault's SQLite database, kept in the data folder, not in the vault. It can be rebuilt from the vault folder and GitHub. | `core/index`, `<data>/vaults/<id>/index.db` |
| **Source** | Where repos come from: a GitHub user's stars, or the user's own additions. | table `sources`, `domain.SourceKind` |
| **Membership** | That a source includes a repo, with when it was starred, when it left (unstarred) and how many complete listings in a row it was missing from | table `memberships` |
| **Listing** | Reading a source's star list from GitHub: the first listing of a new vault, then hourly, page 1 first, all pages or round-robin as the API budget allows | `list` (`core/vault/listing.go:146`), `ListingState` |
| **Complete listing** | A listing in which every page was answered, ending on a page that isn't full. Only a complete listing may judge which repos are missing. | `ApplyCompleteListing` (`core/index/write.go:540`) |
| **Circuit breaker** | A listing from which at least 5 repos and more than 5% (or more than 50) vanish at once is suspect and changes nothing | `domain.BreakerTrips` (`core/domain/tuning.go:138`) |
| **Probe** | `GET /repositories/{id}`, to tell unstarred, renamed, gone and blocked apart; also daily for gone repos | `probe` (`core/vault/probes.go:77`), `Client.Repository` |
| **Reconciler** | The per-vault loop that recomputes what's due from facts and starts work: on launch, every 30 s, on a kick, on wake | `run`, `pass`, `fill` (`core/vault/reconcile.go`) |
| **Priority class** | The order work starts in: 1 requested, 2 changed upstream, 3 first downloads, 4 routine checks. One slot is kept for classes 1–2. | `classCommand`… (`core/vault/reconcile.go`) |
| **AIMD** | Adaptive concurrency: 4 operations at first, one more every 5 min up to 8, halved on a throttle signal | `aimd` (`core/vault/reconcile.go:418`) |
| **Routine check** | The daily update of every kept repo (24 h ± 2 h; weekly for archived repos), for changes the star list didn't show | `repos.next_check_at`, `RoutineChecks` |
| **Lookup** | Asking about one repo by its id because no followed star list shows it: daily, or hourly with a token | `DueLookups` (`core/index/probes.go:59`) |
| **README words** | Which words each README has, in a file of their own beside the index | `readme.db`, `core/index/readmes.go` |
| **Local API, socket** | How the command line asks the running app: HTTP over a Unix socket in the data folder | `core/localapi`, `<data>/app.sock` |
| **Command line** | `starvault list`, `find`, `path`, `open`, `status`, `add` and `update`: a second small program | `cmd/starvault`, `core/cli` |
| **Repo** | One GitHub repository, identified by its GitHub id, not its name, so renames don't duplicate it | table `repos`, `github_id` |
| **History** | Which history a repo is kept with: `full` or `current`. Decided when the repo is first seen, by limits the user can change. | `domain.History`, `HistoryLimits.Classify` (`core/domain/history.go:43`) |
| **Hold** | Why a repo is waiting: `size` (too big), `oversized` (far more files than GitHub said), `spaceLimit` (the vault is at its limit), `disk` (no room) or `runaway` (preserved versions grew too fast). | `domain.Hold` (`core/domain/types.go:20`) |
| **Runaway guard** | Holds a repo whose preserved versions grew by more than max(1 GiB, its size) in 24 h. Everything already preserved stays. | `executor.go:196`, `RunawayMinBytes` |
| **Allowed** | The user's OK for a held repo, with the history they chose. A `disk` hold can't be allowed. | `repos.allowed`, `Allow` (`core/vault/allow.go:14`) |
| **Get full history, upgrade** | Turning a current-version-only copy into a full one, as an update that fetches every earlier version | `GetFullHistory` (`core/vault/allow.go:48`), `repos.upgrade_requested_at` |
| **Space limit** | An optional cap on the vault's size. New downloads past it wait for an OK; updates continue. | `vault.json`, `core/vault/space.go` |
| **Removed area** | `<vault>/.starvault/removed/<github id>/`: where a removed repo's folder waits. Undo and Restore rename it back. Ordinary repos go to the system Trash after 30 days. | `core/vault/remove.go`, table column `removed_at` |
| **Irreplaceable** | A copy that may be the only one: gone from GitHub, with preserved versions, or with the user's changes. Removing it asks first, and only Delete permanently deletes it. | `irreplaceableSQL` (`core/index/removed.go`) |
| **Purged** | A removed repo whose files are gone from the Removed area | `repos.purged_at` |
| **Vault lock** | One computer uses a vault at a time | `.starvault/lock`, `core/vault/lock.go` |
| **Mode** | `""` normally. `missing` (the drive isn't connected), `lockedElsewhere` (in use on another computer) and `moving` make the vault read-only. | `Summary.mode`, `checkMode` (`core/vault/lock.go`) |
| **Snapshot** | The copy of the index inside the vault, for opening it on another computer | `.starvault/index-snapshot.db`, `core/index/rebuild.go` |
| **Rebuild index** | Build the index again from the snapshot and the folders' sidecars. The old index is moved aside, never deleted. | `RebuildIndex` (`core/vault/rebuild.go:271`) |
| **Upkeep** | The background care of kept repos: a connectivity check monthly, a full check quarterly, a repack weekly | `core/vault/verify.go`, `core/index/verify.go` |
| **Damaged** | Objects in a copy that a check found broken and GitHub couldn't replace. The repo shows Can't update. | `repos.damaged` |
| **Upstream** | What StarVault last confirmed about the repo on GitHub: `present`, `gone`, `blocked` or `unknown` | `domain.Upstream` |
| **Problem** | A typed error with a code, a scope, one plain sentence, a technical detail, a retry hint and actions. Every failure the window sees is one. | `domain.Problem` (`core/domain/problem.go:89`) |
| **Operation** | A download or update in progress. Rows are cleared at every launch and work is recomputed from facts. | table `operations` |
| **Revision** | A counter in the index that grows whenever something the user can see changes. The window refetches when it moves. | table `meta`, `DB.Revision` |
| **Change event** | `vault:change`: the new revision, the repos that changed and, during first run, the estimate | `vault.Change` (`core/vault/service.go:255`) |
| **Progress event** | `vault:progress`: one download's or update's phase and percent. Never stored. | `vault.Progress` (`core/vault/service.go:263`) |
| **Staging** | `<vault>/.starvault/staging/<github id>`: where a download happens before it's renamed into place. Emptied at every open. | `place` (`core/vault/executor.go:98`), `sweepStaging` |
| **Sidecar** | `.git/starvault/meta.json` inside each kept repo: its GitHub id, name, history and when it was kept. It lets a vault folder be recognised without the index. | `gitengine.Sidecar` (`core/gitengine/clone.go:309`) |
| **Authoritative refs** | `refs/starvault/heads/*` and `refs/starvault/tags/*`: what StarVault holds of upstream. Written after a clone (the baseline) and by each promotion. | `recordBaseline`, `promote` (`core/gitengine/update.go:335`) |
| **Incoming refs** | `refs/starvault/incoming/*`: where a fetch lands before promotion | `fetch` (`core/gitengine/update.go:195`) |
| **Promotion** | Comparing incoming with authoritative refs and applying the difference in two ordered transactions, preserving whatever upstream dropped. Only after a fetch that succeeded. | `promote` |
| **Folder state** | Why a repo's working folder doesn't show GitHub's version: `rewritten`, `yourChanges`, `otherBranch` (or `updatesOff`). Empty when it does. | `repos.folder_state`, `advanceFolder` (`core/gitengine/update.go:566`) |
| **Adopt** | Recognise a copy already in the vault folder, by its sidecar's GitHub id, instead of downloading it again | `adopt` (`core/vault/executor.go:141`) |
| **Disk margin** | Space StarVault always leaves free: the larger of 10 GiB and 5% of the disk, at most 50 GiB | `diskguard.Margin` (`core/diskguard/diskguard.go:20`) |
| **Reservation** | Space set aside for one operation until it finishes: 1.5 × the estimate for a download, a tenth of the repo's size for an update | `diskguard.Reservation` (`core/diskguard/diskguard.go:85`) |
| **Bundled git** | The git a release build will ship with. Not bundled until phase 5. | `bundledCandidates` (`core/gitengine/engine.go:304`) |
| **Development build, release build** | Built without or with `-tags production`. Only development builds have the overrides and use the system git. | [gotchas.md](gotchas.md#the-production-build-tag) |
| **Fake GitHub** | A local stand-in for the GitHub API and git hosting, used by the tests and by `tools/fakegithub` | `core/testsupport/fakegithub.go`, [development.md](development.md#running-against-the-fake-github) |
| **Fixtures** | Local bare git repos that stand in for GitHub's, and can be pushed to, rewritten, renamed and deleted | `core/testsupport/gitfixtures.go`, `gitchanges.go` |
| **World, churn** | `World` changes the fake GitHub and its fixtures together; `Churn` changes random repos at an interval | `core/testsupport/world.go` |
| **Control URL** | `tools/fakegithub`'s endpoint for changing repos on demand (`STARVAULT_FAKE_CONTROL`) | `tools/fakegithub/main.go` |
| **Timescale** | `STARVAULT_TIMESCALE`: how much faster the hourly and daily schedules run in a development build | `overrides_dev.go:79` |
| **Self-test** | The development build checking itself in the real window: the first minute, the living vault, big and safe, then breadth | `selftest_dev.go`, `selftest_living_dev.go`, `selftest_safe_dev.go`, `selftest_breadth_dev.go` |
| **Soak** | The core run for a set time against a churning fake GitHub, checking no lost refs, no stuck repos and no runaway growth | `tools/soak` |
| **Shell** | The native part of `package main`: tray, close button, app menu, start at login, notifications | `shell.go`, `menu.go` |
| **Bound service** | `VaultService`, the one Go type whose methods the window can call | `vaultservice.go`, [architecture.md](architecture.md#ui--core-boundary) |
| **Bindings** | The TypeScript classes Wails generates for the bound service, its models and events. Gitignored. | `frontend/bindings/`, [gotchas.md](gotchas.md#bindings-are-classes-not-interfaces) |
