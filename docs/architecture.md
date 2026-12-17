# Architecture

> Verified against commit `1e733d8` (branch `phase-2-living-vault`) on 2026-12-17. The design these layers implement is [system design §3](redesign/03-system-design.md#3-architecture).

## The layering: core first, the window as a thin shell

```mermaid
flowchart LR
  subgraph Proc ["StarVault process: one Go binary"]
    direction LR
    subgraph WV ["Native webview"]
      UI["Svelte 5 window<br/>frontend/src"]
      B["Generated bindings<br/>frontend/bindings (gitignored)"]
    end
    SH["Wails v3 shell<br/>main.go, vaultservice.go<br/>shell.go (tray, close), menu.go<br/>overrides_dev.go | overrides_prod.go"]
    TRAY["Tray and OS<br/>notifications, start at login"]
    subgraph Core ["core/ (never imports Wails)"]
      V["vault<br/>Vault API, reconciler, executor,<br/>listings, probes, notifications"]
      IDX["index<br/>SQLite: 1 writer, 4 readers"]
      Q["query<br/>Find grammar"]
      GH["github<br/>REST client, governor"]
      GE["gitengine<br/>hardened git: clone,<br/>fetch, promote, preserve"]
      DG["diskguard<br/>margin, reservations"]
      PL["platform<br/>data folder, openers"]
      D["domain<br/>types, rules, constants"]
    end
  end
  API["api.github.com<br/>/users/:login, /users/:login/starred,<br/>/repositories/:id"]
  GIT["github.com<br/>git over HTTPS"]
  DATA[("Data folder<br/>settings.json, vaults/ID/index.db, git/config")]
  VAULT[("Vault folder<br/>.starvault/, OWNER/REPO/")]

  UI --> B -- "Wails calls" --> SH --> V
  SH --> TRAY
  V -- "vault:change, vault:progress" --> SH -- "events" --> UI
  V --> IDX --> Q
  V --> GH --> API
  V --> GE --> GIT
  V --> DG
  V --> PL
  IDX --> DATA
  GE --> VAULT
  V --> VAULT
```

- **`core/` is the application.** It holds every rule and every side effect, and imports no Wails package (`go list -deps ./core/...` lists no `wailsapp` module; **Ran**). The tray already sits on the same `vault.Service` as the window, and a CLI is meant to later (`core/vault/service.go:1`).
- **The shell wires, forwards, and owns what's native.** `main.go` creates the Wails application with one service and one window (`main.go:18`, `main.go:46`), then the shell (`main.go:54`). `VaultService` builds the core in `ServiceStartup` (`vaultservice.go:45`), and each bound method calls one `vault.Service` method and turns its `*domain.Problem` into the returned error (`vaultservice.go:90`). The shell's own logic is native-only:
  - the folder dialog (`vaultservice.go:137`) and opening a GitHub page in the browser (`vaultservice.go:217`);
  - the tray, the close button, start at login and notifications (`shell.go`, [below](#the-shell-tray-close-and-quit));
  - the app menu, whose commands go to the window as `shell:command` events (`menu.go:23`).
- **The window is a view.** It renders pages of the index on request and re-queries when told the index changed. It holds no repo state of its own beyond the rows it's showing ([UI ↔ core boundary](#ui--core-boundary)).
- **One process, no servers.** The frontend is built into `frontend/dist` and embedded with `//go:embed all:frontend/dist` (`main.go:12`). The only external dependencies are GitHub's API and git over HTTPS (clone and fetch).

### Module guide

Dependencies are from the `import` blocks, checked with `go list` (**Ran**). There are no cycles.

```mermaid
flowchart TD
  main["package main<br/>main.go, vaultservice.go, shell.go, menu.go,<br/>trayicon.go, overrides_*.go, selftest_*.go"] --> vault
  main --> github
  main --> index
  main --> platform
  main --> gitengine
  main --> diskguard
  main --> wails["wails/v3"]
  vault --> index
  vault --> github
  vault --> gitengine
  vault --> diskguard
  vault --> platform
  index --> query
  index --> sqlite["modernc.org/sqlite"]
  index --> domain
  github --> domain
  gitengine --> domain
  diskguard --> domain
  vault --> domain
  fakegithub["tools/fakegithub"] --> testsupport
  soak["tools/soak"] --> vault
  soak --> testsupport
```

| Package | Responsibility | Key entry points |
|---|---|---|
| `core/domain` | Types and pure rules: history policy, status derivation, problems, every tunable constant. No I/O (`core/domain/doc.go:5`). | `DeriveStatus` (`core/domain/status.go:54`), `ClassifyHistory` (`history.go:14`), `Problem` (`problem.go:50`), `tuning.go` |
| `core/query` | Parses the Find grammar into terms. Never fails: unknown tokens become words, and bad values become notes for the UI (`query.go:50`). | `Parse` (`query.go:52`) |
| `core/index` | The vault's SQLite index: migrations, the write transaction that bumps the revision, library pages, details and counts with status computed in SQL, the work queues, gone probes, preserved versions and Activity. | `Open` (`db.go:36`), `ListRepos` (`read.go:88`), `UpsertStars` (`write.go:191`), `ApplyCompleteListing` (`write.go:310`), `NextDownloads` / `ChangedRepos` / `RoutineChecks` (`work.go:84`, `:93`, `:102`), `DueProbes` (`probes.go:26`), `Activity` (`activity.go:97`) |
| `core/github` | GitHub REST client: profile lookup, star pages (`star+json`), ETags, the by-id lookup that tells present, renamed, gone and blocked apart, and a rate-limit governor that stops before GitHub would refuse. Validates logins and repo names. | `LookupProfile` (`client.go:91`), `Stars` (`client.go:159`), `Repository` (`client.go:249`), `NormalizeLogin` (`login.go:19`) |
| `core/gitengine` | Runs git with an allowlisted environment, StarVault's own global config and `-c` overrides for every risky key. Clones into a staging folder, records baseline refs, checks the tree size before checkout, writes and reads sidecars. Updates: fetches into `refs/starvault/incoming/*`, promotes into the authoritative refs while preserving what upstream dropped, and moves the working folder only when that can't touch the user's work. | `New` (`engine.go:56`), `Clone` (`clone.go:53`), `Update` (`update.go:139`), `SwitchToUpstream` (`update.go:660`), `PreserveGone` (`update.go:701`), `WriteSidecar` / `ReadSidecar` |
| `core/diskguard` | Keeps the disk margin free and reserves space for each download. | `Margin` (`diskguard.go:20`), `Reserve` (`diskguard.go:89`), `Fits` (`diskguard.go:107`) |
| `core/platform` | OS conventions: where StarVault keeps its data, the default vault folder, and a closed list of apps to open a folder with. | `DataDir` (`dirs.go:18`), `Openers` (`openers.go:47`), `Open` (`openers.go:86`), `Reveal` (`openers.go:121`) |
| `core/vault` | The Vault API: create, open and adopt vaults, the welcome-screen estimate, the reconciler (listings, gone probes, the work queues), the executor (download and update), notifications, commands (Update now, pause, switch, move, settings), and the summary, library and Activity queries. Every side effect goes through an interface (`GitHub`, `Git`, `Disk`, `Opener`, `Notifier`) or `Config.Now`, so tests swap in fakes. Plain file operations call `os` directly. | `New` (`service.go:112`), `CreateVault` (`create.go:210`), `OpenLastVault` (`create.go:279`), `run` / `pass` (`reconcile.go:45`, `:87`), `update` (`executor.go:161`), `Summary` (`queries.go:49`) |
| `core/testsupport` | A fake GitHub API on `httptest` and bare git fixture repos served as `file://` URLs, both able to change (push, rewrite, delete, rename, block). `World` changes both together. Used by tests, `tools/fakegithub` and `tools/soak`. | `NewFakeGitHub`, `GitFixtures.Add` (`gitfixtures.go:51`), `NewWorld` / `World.Churn` (`world.go`) |
| `tools/fakegithub` | A command that serves a fake user with 60 starred fixture repos, for running the app offline. A control URL changes repos on request, and `-churn` changes them at random. | `main` (`tools/fakegithub/main.go`) |
| `tools/soak` | Runs the core against a churning fake GitHub at 60× and checks no lost refs, no stuck repos and no runaway growth. | `main` (`tools/soak/main.go`) |
| `package main` | Wails v3 shell: one window, one bound service, four events, the tray and app menu, and the build-tag-selected overrides and self-test. | `main` (`main.go:15`), `VaultService` (`vaultservice.go:37`), `newShell` (`shell.go:60`) |

## UI ↔ core boundary

**Window → Go.** `wails3 generate bindings -ts` writes one function per exported `VaultService` method to `frontend/bindings/starvault/vaultservice.ts`, 28 in all (**Ran**: the generator reports "1 Service, 28 Methods"). A `context.Context` first parameter is supplied by Wails, not by the caller. The window imports them only through `frontend/src/lib/api.ts:5`, as `VS`.

| Bound method | What it does | Core call |
|---|---|---|
| `LookupProfile(input)` | Finds a GitHub user and starts the space estimate | `core/vault/estimate.go:38` |
| `Estimate(login)` | The estimate so far | `core/vault/estimate.go:103` |
| `DefaultFolder()` | `~/StarVault` | `core/platform/dirs.go:40` |
| `CheckFolder(path)` | Validates a candidate vault folder and reports free space and margin | `core/vault/estimate.go:143` |
| `ChooseFolder(current)` | Native folder dialog; `""` when cancelled | `vaultservice.go:126` (shell only) |
| `CreateVault(path, login)` | Creates the vault and starts work | `core/vault/create.go:210` |
| `OpenVault(path)` | "I already have a vault…" | `core/vault/create.go:292` |
| `OpenLastVault()` | Reopens the last vault, or fails with `vault.none` | `core/vault/create.go:279` |
| `Summary()` | Counts (including `toDownload`), active work, listings, the vault problem, disk, rate limit, offline, pause, "catching up" and the full-pass time | `core/vault/queries.go:49` |
| `ListRepos(req)` | One page of the library for a Find query and sort | `core/vault/queries.go:91` |
| `Repo(id)` | One repo's details: path, activity, folder state, gone reason, previous name, preserved versions | `core/vault/queries.go:115` |
| `Activity(before)` | One page of Activity, newest first | `core/vault/queries.go:235` |
| `Openers()` | Installed editors, then the file manager | `core/platform/openers.go:47` |
| `Open(id, opener)` / `Reveal(id)` | Opens a kept repo's folder in an app / the file manager | `core/vault/queries.go:191`, `:203` |
| `OpenOnGitHub(id)` | Opens `https://github.com/<full_name>` after validating the name | `vaultservice.go:217` (shell only) |
| `UpdateNow(ids)` | Updates the given repos, or everything when `ids` is empty; resumes a pause first | `core/vault/commands.go:24` |
| `Pause(choice)` / `Resume()` | Pauses for an hour, until local midnight, or until resumed / resumes | `core/vault/commands.go:67`, `:89` |
| `SwitchToGitHubsVersion(id)` | Moves a rewritten folder to GitHub's version (the old one is already preserved) | `core/vault/commands.go:152` |
| `MoveFolder(id)` | Moves a renamed repo's folder to its new name | `core/vault/commands.go:179` |
| `Settings()` / `UpdateSettings(patch)` | Keep updating with the window closed, start at login, notifications | `core/vault/commands.go:268`, `:275`; the shell applies start at login (`vaultservice.go:268`) |
| `AnswerFirstClose(keepRunning, startAtLogin)` | Saves the first-close choice, then hides or quits | `vaultservice.go:279` (shell only) |
| `Shell()` / `HideWindow()` / `Quit()` | Whether there's a tray; hide the window; quit | `vaultservice.go:295`, `:303`, `:310` (shell only) |
| `ReportError(message)` | Writes a window error to the Go log | `vaultservice.go:318` |

**Errors.** Core methods return `*domain.Problem` (code, scope, user sentence, redacted detail, retry, actions; `core/domain/problem.go:50`). The shell returns it as the method's error through `fail()`, which avoids Go's typed-nil trap and logs `internal` problems (`vaultservice.go:90`). The window reads it back from the rejection's `cause` with `asProblem`, falling back to a generic `internal` problem (`frontend/src/lib/api.ts:13`). That the problem arrives as `cause` is stated by the comments in `vaultservice.go` and `frontend/src/lib/api.ts:1`, and the window shows those sentences when run (for example the gone and rewritten clauses in phase 2's hand checks).

**Go → window.** Four typed events are registered: two for the vault (`vaultservice.go:30`, `:31`), forwarded from the core's subscriber (`vaultservice.go:69`), and two from the shell (`shell.go:28`, `menu.go:17`):

| Event | Payload | Meaning |
|---|---|---|
| `vault:change` | `vault.Change{revision, repoIds, estimate}` (`core/vault/service.go:157`) | The index moved to `revision`. `repoIds` lists repos known to have changed; empty means "re-query what you show". `estimate` names a login whose welcome-screen estimate changed. |
| `vault:progress` | `vault.Progress{repoId, phase, percent, bytes}` (`core/vault/service.go:165`) | One download's or update's progress from git's `--progress` output. Never stored. |
| `shell:firstClose` | `true` | The window was closed for the first time with a vault: show the first-close sheet. |
| `shell:command` | a command name: `settings`, `updateSelected`, `updateAll` or `activity` | An app-menu item that needs the window was chosen; the window carries it out as if its shortcut were pressed. (Pause and Resume in the menu call the core directly.) |

The core coalesces changes on one dispatcher goroutine: at most one `Change` per `Coalesce` interval (100 ms by default), with the highest revision and the union of repo ids (`core/vault/service.go:197`). Progress is sent straight through, and dropped rather than queued when the channel is full (`core/vault/service.go:180`).

**How the window uses them.** `Library.svelte` calls `Summary()` on every change and reloads the selected repo when its id is in `repoIds` or `repoIds` is empty. `Activity.svelte` reloads its newest page on every change. `RepoList.svelte` is a virtual list: 28 px rows fetched in blocks of 100 by offset, so the scrollbar can jump anywhere. A new revision re-fetches only the visible blocks, and a new query or sort starts over (`frontend/src/lib/RepoList.svelte:27`, `:61`, `:75`). Progress goes into a map keyed by repo id, cleaned when a repo leaves `Summary.active`.

### Frontend structure

| File | Role |
|---|---|
| `src/main.ts` | Sends uncaught errors and rejections to `ReportError`, then mounts `App` (`frontend/src/main.ts:7`) |
| `src/App.svelte` | Calls `OpenLastVault`: `vault.none` shows `Welcome`, success shows `Library`, any other problem shows `VaultProblem`. Always mounts `FirstClose`. |
| `lib/Welcome.svelte` | First run: username lookup, folder, estimate, **Start keeping my stars**, **I already have a vault…** |
| `lib/Library.svelte` | Header with Find, sidebar filters, list or Activity, detail pane, the summary line (a button that opens Activity) with its action and the Pause pop-up, keyboard shortcuts, `shell:command` handling, first-run hint |
| `lib/RepoList.svelte`, `lib/RepoDetail.svelte` | The virtual list and the detail pane: status sentence and clauses, Switch to GitHub's version, Move folder, Try again, Update now, preserved versions with Copy commit ID |
| `lib/Activity.svelte`, `lib/activity.ts` | Activity grouped by day, each line linking to its repo; the wording for each kind of entry |
| `lib/FirstClose.svelte`, `lib/Settings.svelte` | The first-close sheet, and the Settings dialog (Behaviour only) |
| `lib/VaultProblem.svelte` | Full-window explanation when the last vault can't be opened |
| `lib/api.ts` | The only module that imports the service bindings and events |
| `lib/status.ts`, `lib/summary.ts`, `lib/format.ts` | Status words, glyphs, sentences and clauses; the summary line's states; formatting |
| `lib/login.ts`, `lib/platform.ts`, `lib/clock.svelte.ts` | Login check mirroring Go, ⌘/Ctrl conventions, a shared 30 s clock |
| `lib/components/ui/button`, `lib/components/ui/input` | The two shadcn-svelte primitives in use |

## Startup sequence

1. `main` creates `VaultService`, then the Wails application with that service, the embedded assets, "keep running when the last window closes" on all three systems, and single-instance handling that shows and focuses the running window on a second launch (`main.go:18`). It creates one 1100 × 720 window (minimum 760 × 480) (`main.go:46`).
2. `newShell` sets the app menu, makes the tray if there's a tray host, and hooks the close button and shutdown (`main.go:54`, `shell.go:60`). Then `app.Run()` (`main.go:57`).
3. Wails calls `ServiceStartup` (`vaultservice.go:45`):
   1. `platform.DataDir()`, honouring `STARVAULT_DATA_DIR`, then `MkdirAll(dataDir, 0o700)`.
   2. `overrides()`: read the development overrides (empty in release builds).
   3. `github.New` with the User-Agent `StarVault/<version>` and, in development, `STARVAULT_GITHUB_API` (`vaultservice.go:54`).
   4. `vault.New`, with factories for the git engine and disk guard, because both need the vault path, and the OS notifier. In development, `overrides.apply` speeds up the schedules for `STARVAULT_TIMESCALE`. `New` fills defaults (4 workers growing to 8, 30 s recheck, 100 ms coalescing, the schedules in `core/domain/tuning.go`) and starts the dispatcher and notifier goroutines (`core/vault/service.go:112`). No vault is open yet.
   5. Subscribes a function that emits each `Change` and `Progress` as a Wails event, and starts the tray's refresh (`shell.go:168`).
4. The window loads. `App.svelte` calls `OpenLastVault()` (`frontend/src/App.svelte:18`). With no `settings.json` entry, that's `vault.none` and the welcome screen. Otherwise the core opens the vault ([key-flows.md § 3](key-flows.md#3-quit-and-resume)).

## Shutdown

`ServiceShutdown` calls `Service.Close` (`vaultservice.go:82`). `Close` cancels every running estimate, then closes the open vault: it cancels the vault's context, **waits** for the reconciler, listings, probes and operations to return, and closes the index (`core/vault/service.go:252`, `core/vault/create.go:459`). Cancelling a download kills git's whole process group, so no helper keeps writing into staging (`core/gitengine/proc_unix.go:13`, `core/gitengine/proc_windows.go:12`). A cancelled download records nothing, and its staging folder is swept at the next open (`core/vault/create.go:468`). A cancelled update leaves the authoritative refs where they were, so the next update promotes again. Finally `Close` stops the dispatcher. `TestQuitMidDownloadAndResume` checks that no half copy is left behind (`core/vault/vault_test.go:245`; **Ran**).

### The shell: tray, close and quit

Closing the window doesn't quit. The shell cancels the close (`shell.go:72`) and decides in `closeRequested` (`shell.go:86`):

| Situation | Closing the window |
|---|---|
| No vault yet (the welcome screen) | Quits |
| First close with a vault (`keepRunning` not yet chosen) | Shows the window's first-close sheet: **Keep updating** (with "Also start StarVault when I log in" ticked) or **Quit when I close the window** |
| `keepRunning` is true | Hides the window. Without a tray host (Linux without StatusNotifierWatcher, `shell_linux.go:10`), it minimises instead, so the app never disappears. |
| `keepRunning` is false | Quits |

**Quitting** is Quit StarVault in the tray or app menu, or ⌘Q. Wails closes the windows during shutdown, which would hit the close hook, so an `OnShutdown` task marks the shell as quitting first (`shell.go:71`).

**The tray** (`shell.go`, icons drawn in `trayicon.go`): the summary line (disabled), Open StarVault, Update now, Resume updates (only when paused), Pause updates ▸ and Quit StarVault. It refreshes on every change (debounced 200 ms) and every minute (`shell.go:168`). Its line and icon come from `trayLine` and `trayIconFor` (`shell.go:229`, `:262`): the icon changes only for *Needs your OK*, *Can't update* and *Paused*.

**Notifications** go through `osNotifier` (`shell.go:287`), which starts Wails' notification service on first use and logs failures. The core decides what to send and batches it (`core/vault/notify.go:29`).

## Concurrency

| Goroutine | Started by | Lifetime |
|---|---|---|
| Event dispatcher | `vault.New` (`core/vault/service.go:97`) | Until `Close` |
| Estimate, one per looked-up login | `startEstimate` (`core/vault/estimate.go:63`) | Until the list is read, a problem occurs, or `CreateVault` takes its pages |
| Notifier, batches notifications | `vault.New` | Until `Close` |
| Reconciler, one per open vault: a pass on launch, every `Recheck` (30 s), on a kick and on wake | `start` (`core/vault/create.go:398`) → `run` (`core/vault/reconcile.go:45`) | Until the vault closes |
| Listing, one per source that's due (hourly, page 1 first) | `startListings` (`core/vault/listing.go:25`) | One listing pass |
| Gone probe, one per repo that's due a by-id check | `startProbes` (`core/vault/probes.go:18`) | One lookup |
| Operation (download or update), 4 at first, up to 8 (AIMD) | `fill` → `start` (`core/vault/reconcile.go:144`, `:246`) | One repo |
| Tray refresh | `watch` (`shell.go:168`) | Until quit |

Shared state is guarded by `Service.mu` (open vault, subscribers, estimates), `openVault.mu` (vault problem, listings, probes, jobs in flight, disk holds, offline pause, AIMD), `Guard.mu` (reservations) and `Client.mu` (rate limit, profile cache). The index allows **one writer** connection, opened with `_txlock=immediate`, and up to **four readers** opened `query_only`, in WAL mode, so library reads aren't blocked by downloads recording results (`core/index/db.go:40`). `TestReadersSeeWrites` checks that readers see committed writes (`core/index/index_test.go:348`).
