# Architecture

> Verified against commit `d915266` (branch `phase-1-first-minute`) on 2026-12-11. The design these layers implement is [system design §3](redesign/03-system-design.md#3-architecture).

## The layering: core first, the window as a thin shell

```mermaid
flowchart LR
  subgraph Proc ["StarVault process: one Go binary"]
    direction LR
    subgraph WV ["Native webview"]
      UI["Svelte 5 window<br/>frontend/src"]
      B["Generated bindings<br/>frontend/bindings (gitignored)"]
    end
    SH["Wails v3 shell<br/>main.go, vaultservice.go<br/>overrides_dev.go | overrides_prod.go"]
    subgraph Core ["core/ (never imports Wails)"]
      V["vault<br/>Vault API, scheduler, listing"]
      IDX["index<br/>SQLite: 1 writer, 4 readers"]
      Q["query<br/>Find grammar"]
      GH["github<br/>REST client"]
      GE["gitengine<br/>hardened git"]
      DG["diskguard<br/>margin, reservations"]
      PL["platform<br/>data folder, openers"]
      D["domain<br/>types, rules, constants"]
    end
  end
  API["api.github.com<br/>/users/:login, /users/:login/starred"]
  GIT["github.com<br/>git over HTTPS"]
  DATA[("Data folder<br/>settings.json, vaults/ID/index.db, git/config")]
  VAULT[("Vault folder<br/>.starvault/, OWNER/REPO/")]

  UI --> B -- "Wails calls" --> SH --> V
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

- **`core/` is the application.** It holds every rule and every side effect, and imports no Wails package (`go list -deps ./core/...` lists no `wailsapp` module; **Ran**). The tray and a CLI are meant to sit on the same `vault.Service` later (`core/vault/service.go:1`).
- **The shell only wires and forwards.** `main.go` creates the Wails application with one service and one window (`main.go:16`, `main.go:43`). `VaultService` builds the core in `ServiceStartup` (`vaultservice.go:42`), and each bound method calls one `vault.Service` method and turns its `*domain.Problem` into the returned error (`vaultservice.go:80`). The few lines of logic in the shell are native-only: the folder dialog (`vaultservice.go:118`) and opening a GitHub page in the browser (`vaultservice.go:197`).
- **The window is a view.** It renders pages of the index on request and re-queries when told the index changed. It holds no repo state of its own beyond the rows it's showing ([UI ↔ core boundary](#ui--core-boundary)).
- **One process, no servers.** The frontend is built into `frontend/dist` and embedded with `//go:embed all:frontend/dist` (`main.go:12`). The only external dependencies are GitHub's API and `git clone` over HTTPS.

### Module guide

Dependencies are from the `import` blocks, checked with `go list` (**Ran**). There are no cycles.

```mermaid
flowchart TD
  main["package main<br/>main.go, vaultservice.go, overrides_*.go"] --> vault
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
```

| Package | Responsibility | Key entry points |
|---|---|---|
| `core/domain` | Types and pure rules: history policy, status derivation, problems, every tunable constant. No I/O (`core/domain/doc.go:5`). | `DeriveStatus` (`core/domain/status.go:54`), `ClassifyHistory` (`history.go:14`), `Problem` (`problem.go:50`), `tuning.go` |
| `core/query` | Parses the Find grammar into terms. Never fails: unknown tokens become words, and bad values become notes for the UI (`query.go:50`). | `Parse` (`query.go:52`) |
| `core/index` | The vault's SQLite index: migrations, the write transaction that bumps the revision, library pages, details and counts, with status computed in SQL. | `Open` (`db.go:36`), `ListRepos` (`read.go:76`), `UpsertStars` (`write.go:100`), `NextDownloads` (`write.go:168`) |
| `core/github` | GitHub REST client: profile lookup, star pages (`star+json`), ETags, and a rate-limit governor that stops before GitHub would refuse. Validates logins and repo names. | `LookupProfile` (`client.go:90`), `Stars` (`client.go:158`), `NormalizeLogin` (`login.go:19`) |
| `core/gitengine` | Runs git with an allowlisted environment, StarVault's own global config and `-c` overrides for every risky key. Clones into a staging folder, records baseline refs, checks the tree size before checkout, writes and reads sidecars. | `New` (`engine.go:56`), `Clone` (`clone.go:53`), `WriteSidecar` / `ReadSidecar` (`clone.go:313`, `clone.go:332`) |
| `core/diskguard` | Keeps the disk margin free and reserves space for each download. | `Margin` (`diskguard.go:20`), `Reserve` (`diskguard.go:89`), `Fits` (`diskguard.go:107`) |
| `core/platform` | OS conventions: where StarVault keeps its data, the default vault folder, and a closed list of apps to open a folder with. | `DataDir` (`dirs.go:18`), `Openers` (`openers.go:47`), `Open` (`openers.go:86`), `Reveal` (`openers.go:121`) |
| `core/vault` | The Vault API: create, open and adopt vaults, the welcome-screen estimate, star listing, the smallest-first scheduler, summary and library queries, opening repos. Every side effect goes through an interface (`GitHub`, `Git`, `Disk`, `Opener`) or `Config.Now` (`service.go:23`), so tests swap in fakes. Plain file operations call `os` directly. | `New` (`service.go:80`), `CreateVault` (`create.go:175`), `OpenLastVault` (`create.go:241`), `Summary` (`queries.go:37`) |
| `core/testsupport` | A fake GitHub API on `httptest` and bare git fixture repos served as `file://` URLs. Used by tests and by `tools/fakegithub`. | `NewFakeGitHub` (`fakegithub.go:59`), `GitFixtures.Add` (`gitfixtures.go:51`) |
| `tools/fakegithub` | A command that serves a fake user with 60 starred fixture repos, for running the app offline. | `main` (`tools/fakegithub/main.go:26`) |
| `package main` | Wails v3 shell: one window, one bound service, two events, and the build-tag-selected overrides. | `main` (`main.go:15`), `VaultService` (`vaultservice.go:36`) |

## UI ↔ core boundary

**Window → Go.** `wails3 generate bindings -ts` writes one function per exported `VaultService` method to `frontend/bindings/starvault/vaultservice.ts`, 16 in all (**Ran**: the generator reports "1 Service, 16 Methods"). A `context.Context` first parameter is supplied by Wails, not by the caller. The window imports them only through `frontend/src/lib/api.ts:5`, as `VS`.

| Bound method | What it does | Core call |
|---|---|---|
| `LookupProfile(input)` | Finds a GitHub user and starts the space estimate | `core/vault/estimate.go:38` |
| `Estimate(login)` | The estimate so far | `core/vault/estimate.go:103` |
| `DefaultFolder()` | `~/StarVault` | `core/platform/dirs.go:40` |
| `CheckFolder(path)` | Validates a candidate vault folder and reports free space and margin | `core/vault/estimate.go:143` |
| `ChooseFolder(current)` | Native folder dialog; `""` when cancelled | `vaultservice.go:118` (shell only) |
| `CreateVault(path, login)` | Creates the vault and starts work | `core/vault/create.go:175` |
| `OpenVault(path)` | "I already have a vault…" | `core/vault/create.go:254` |
| `OpenLastVault()` | Reopens the last vault, or fails with `vault.none` | `core/vault/create.go:241` |
| `Summary()` | Counts, active downloads, listings, the vault problem, disk and rate limit | `core/vault/queries.go:37` |
| `ListRepos(req)` | One page of the library for a Find query and sort | `core/vault/queries.go:69` |
| `Repo(id)` | One repo's details, its absolute path and whether it's downloading | `core/vault/queries.go:91` |
| `Openers()` | Installed editors, then the file manager | `core/platform/openers.go:47` |
| `Open(id, opener)` / `Reveal(id)` | Opens a kept repo's folder in an app / the file manager | `core/vault/queries.go:141`, `:153` |
| `OpenOnGitHub(id)` | Opens `https://github.com/<full_name>` after validating the name | `vaultservice.go:197` (shell only) |
| `ReportError(message)` | Writes a window error to the Go log | `vaultservice.go:210` |

**Errors.** Core methods return `*domain.Problem` (code, scope, user sentence, redacted detail, retry, actions; `core/domain/problem.go:50`). The shell returns it as the method's error through `fail()`, which avoids Go's typed-nil trap and logs `internal` problems (`vaultservice.go:80`). The window reads it back from the rejection's `cause` with `asProblem`, falling back to a generic `internal` problem (`frontend/src/lib/api.ts:13`). That the problem arrives as `cause` is stated by the comments at `vaultservice.go:33` and `frontend/src/lib/api.ts:1`; **Not verified** by running the app.

**Go → window.** Two typed events are registered (`vaultservice.go:23`, `vaultservice.go:28`) and forwarded from the core's subscriber (`vaultservice.go:59`):

| Event | Payload | Meaning |
|---|---|---|
| `vault:change` | `vault.Change{revision, repoIds, estimate}` (`core/vault/service.go:109`) | The index moved to `revision`. `repoIds` lists repos known to have changed; empty means "re-query what you show". `estimate` names a login whose welcome-screen estimate changed. |
| `vault:progress` | `vault.Progress{repoId, phase, percent, bytes}` (`core/vault/service.go:117`) | One download's progress from git's `--progress` output. Never stored. |

The core coalesces changes on one dispatcher goroutine: at most one `Change` per `Coalesce` interval (100 ms by default), with the highest revision and the union of repo ids (`core/vault/service.go:149`). Progress is sent straight through, and dropped rather than queued when the 256-slot channel is full (`core/vault/service.go:96`, `core/vault/service.go:133`).

**How the window uses them.** `Library.svelte` calls `Summary()` on every change and reloads the selected repo when its id is in `repoIds` or `repoIds` is empty (`frontend/src/lib/Library.svelte:54`). `RepoList.svelte` is a virtual list: 28 px rows fetched in blocks of 100 by offset, so the scrollbar can jump anywhere. A new revision re-fetches only the visible blocks, and a new query or sort starts over (`frontend/src/lib/RepoList.svelte:27`, `:61`, `:75`). Progress goes into a map keyed by repo id, cleaned when a repo leaves `Summary.active` (`frontend/src/lib/Library.svelte:58`, `:72`).

### Frontend structure

| File | Role |
|---|---|
| `src/main.ts` | Sends uncaught errors and rejections to `ReportError`, then mounts `App` (`frontend/src/main.ts:7`) |
| `src/App.svelte` | Calls `OpenLastVault`: `vault.none` shows `Welcome`, success shows `Library`, any other problem shows `VaultProblem` (`frontend/src/App.svelte:16`) |
| `lib/Welcome.svelte` | First run: username lookup, folder, estimate, **Start keeping my stars**, **I already have a vault…** |
| `lib/Library.svelte` | Header with Find, sidebar filters, list, detail pane, summary line, keyboard handling, first-run hint |
| `lib/RepoList.svelte`, `lib/RepoDetail.svelte` | The virtual list and the detail pane |
| `lib/VaultProblem.svelte` | Full-window explanation when the last vault can't be opened |
| `lib/api.ts` | The only module that imports the service bindings and events |
| `lib/status.ts`, `lib/summary.ts`, `lib/format.ts` | Status words and glyphs, the summary sentence, formatting |
| `lib/login.ts`, `lib/platform.ts`, `lib/clock.svelte.ts` | Login check mirroring Go, ⌘/Ctrl conventions, a shared 30 s clock |
| `lib/components/ui/button`, `lib/components/ui/input` | The two shadcn-svelte primitives in use |

## Startup sequence

1. `main` creates `VaultService`, then the Wails application with that service, the embedded assets, "quit when the last window closes" on macOS, and single-instance handling that shows and focuses the running window on a second launch (`main.go:16`). It creates one 1100 × 720 window (minimum 760 × 480) and calls `app.Run()` (`main.go:43`, `main.go:52`).
2. Wails calls `ServiceStartup` (`vaultservice.go:42`):
   1. `platform.DataDir()`, honouring `STARVAULT_DATA_DIR`, then `MkdirAll(dataDir, 0o700)`.
   2. `overrides()`: read the development overrides (empty in release builds).
   3. `github.New` with the User-Agent `StarVault/0.2.0` and, in development, `STARVAULT_GITHUB_API`.
   4. `vault.New`, with factories for the git engine and disk guard, because both need the vault path (`core/vault/service.go:52`). `New` fills defaults (4 workers, 30 s recheck, 100 ms coalescing) and starts the dispatcher goroutine (`core/vault/service.go:80`). No vault is open yet.
   5. Subscribes a function that emits each `Change` and `Progress` as a Wails event.
3. The window loads. `App.svelte` calls `OpenLastVault()` (`frontend/src/App.svelte:18`). With no `settings.json` entry, that's `vault.none` and the welcome screen. Otherwise the core opens the vault ([key-flows.md § 3](key-flows.md#3-quit-and-resume)).

## Shutdown

`ServiceShutdown` calls `Service.Close` (`vaultservice.go:72`). `Close` cancels every running estimate, then closes the open vault: it cancels the vault's context, **waits** for the scheduler, listings and downloads to return, and closes the index (`core/vault/service.go:204`, `core/vault/create.go:402`). Cancelling a download kills git's whole process group, so no helper keeps writing into staging (`core/gitengine/proc_unix.go:13`, `core/gitengine/proc_windows.go:12`). A cancelled download records nothing, and its staging folder is swept at the next open (`core/vault/scheduler.go:177`). Finally `Close` stops the dispatcher. `TestQuitMidDownloadAndResume` checks that no half copy is left behind (`core/vault/vault_test.go:245`; **Ran**).

Closing the window quits the app in phase 1. The tray arrives in phase 2 (`main.go:25`).

## Concurrency

| Goroutine | Started by | Lifetime |
|---|---|---|
| Event dispatcher | `vault.New` (`core/vault/service.go:97`) | Until `Close` |
| Estimate, one per looked-up login | `startEstimate` (`core/vault/estimate.go:63`) | Until the list is read, a problem occurs, or `CreateVault` takes its pages |
| Scheduler, one per open vault | `start` (`core/vault/create.go:379`) | Until the vault closes |
| Listing, one per source whose star list is incomplete | `start` (`core/vault/create.go:375`) | Until the last page is read |
| Download, at most `Workers` (4) | `fill` (`core/vault/scheduler.go:96`) | One repo |

Shared state is guarded by `Service.mu` (open vault, subscribers, estimates), `openVault.mu` (vault problem, listings, active downloads, attempts, disk needs, offline pause), `Guard.mu` (reservations) and `Client.mu` (rate limit, profile cache). The index allows **one writer** connection, opened with `_txlock=immediate`, and up to **four readers** opened `query_only`, in WAL mode, so library reads aren't blocked by downloads recording results (`core/index/db.go:40`). `TestReadersSeeWrites` checks that readers see committed writes (`core/index/index_test.go:348`).
