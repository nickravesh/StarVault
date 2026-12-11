# Architecture

> Last verified against commit `68c7150` plus the uncommitted working tree on 2026-12-10.

## Components and boundaries

```mermaid
flowchart LR
  subgraph Desktop process [StarVault process: one Go binary]
    direction LR
    subgraph WV [Native webview]
      UI["Svelte 5 SPA<br/>frontend/src"]
      BIND["Generated bindings<br/>frontend/wailsjs"]
    end
    APP["App: bound methods<br/>app.go"]
    CFG["config.Manager<br/>internal/config"]
    DB["database.Service<br/>internal/database"]
    POOL["engine.Pool + workers<br/>internal/engine/pool.go"]
    GIT["engine.SyncRepo (go-git)<br/>internal/engine/git.go"]
  end
  FS1[("~/.starvault/config.json")]
  FS2[("~/.starvault/starvault.db")]
  FS3[("RootPath/owner/repo<br/>clones")]
  GH["api.github.com<br/>/users/:u/starred"]
  REMOTE["Git remotes<br/>(clone_url)"]

  UI -- "calls" --> BIND -- "IPC" --> APP
  APP -- "runtime.EventsEmit" --> UI
  POOL -- "EventEmitter callback" --> UI
  APP --> CFG --> FS1
  APP --> DB --> FS2
  APP -- "AddJob" --> POOL
  POOL --> DB
  POOL --> GIT --> FS3
  GIT --> REMOTE
  APP -- "HTTP GET" --> GH
```

- **Process boundary:** a single process. `main.go → main` builds everything, then blocks in `wails.Run`. The frontend is compiled to `frontend/dist` and embedded into the binary through `//go:embed all:frontend/dist`. A Go build fails if `frontend/dist` doesn't exist (see [development.md](development.md)).
- **UI ↔ Go boundary:** Wails IPC.
  - JS → Go: calls to generated functions in `frontend/wailsjs/go/main/App.js`. Each exported method on `*App` gets one, and arguments are JSON-decoded into the Go parameter types.
  - Go → JS: named events (`runtime.EventsEmit`), subscribed with `EventsOn` in `App.svelte`.
- **External dependencies:** the GitHub REST API (one endpoint, read-only) and git remotes. No database server, no queue, no other service.
- **What depends on StarVault:** nothing. It's an end-user app.

## Startup sequence

`main.go → main`, in order:

1. `os.UserHomeDir()`, then `MkdirAll(~/.starvault)`. A failure to find the home dir is fatal.
2. `database.NewService(dir)` opens `starvault.db` and runs `migrate()` (`CREATE TABLE IF NOT EXISTS`). Fatal on error.
3. `config.NewManager(dir)` loads `config.json` over the defaults, or writes it if missing.
4. `engine.NewPool(db, Settings.MaxWorkers)` then `Start()` launches `MaxWorkers` goroutines **once**.
5. `NewApp(db, pool, cfg)`, then `wails.Run(...)` with a 1200×800 window (min 1024×768). `OnStartup: app.startup` and `Bind: app`.
6. `App.startup(ctx)` stores the Wails context, points `pool.EventEmitter` at `runtime.EventsEmit`, and (working tree only) runs `go a.StartSync()` if `AutoSync && RootPath != ""`.
7. The frontend mounts. `App.svelte → onMount` calls `settings.init()` (`GetSettings`). If `has_onboarded` is false it shows the wizard, otherwise it calls `loadData()`. Then it registers the event listeners.

> **Inferred:** the pool exists and can receive jobs before `startup` sets the emitter. Until then, events go to the no-op default from `NewPool`. Nothing enqueues work before `startup` today, so this doesn't matter in practice.

There's no shutdown hook (`OnShutdown` isn't set). On quit, `wails.Run` returns, `defer dbService.Close()` runs, and in-flight clones are killed with the process.

## Module guide

Dependencies below come from actual imports (`go list -deps` style, checked by reading the `import` blocks). There are no cycles. `models` and `config` are leaves.

```mermaid
flowchart TD
  main["package main<br/>main.go, app.go"] --> config
  main --> database
  main --> engine
  main --> models
  engine --> database
  main --> wails["wails/v2 runtime"]
  engine --> gogit["go-git/v5"]
  database --> sqlite["mattn/go-sqlite3 (cgo)"]
```

### `package main`: `main.go`, `app.go`

- **Responsibility:** process wiring, and the entire backend API exposed to the UI.
- **Public interface (bound to JS):**

| Method | Returns | Purpose |
|---|---|---|
| `GetSettings()` | `config.Settings` | Current in-memory settings, **including the token**. |
| `UpdateSettings(s)` | status string | Replace all settings, save to disk, set `pool.MaxWorkers`. |
| `CompleteOnboarding(s)` | status string | Set `HasOnboarded=true`, save, `go SyncMetadata()`. |
| `SelectDirectory()` | path or `""` | Native folder picker. |
| `GetVaultStats()` | `VaultStats` | Sums `size_kb`: all rows, and `synced` rows. |
| `SyncMetadata()` | – | Fetch stars from GitHub and upsert rows. Meant to run in a goroutine. |
| `DownloadRepositories(ids)` | status string | Set the given rows to `pending`, then `StartSync()`. |
| `GetRepos()` | `[]models.Repo` | All rows, `ORDER BY id DESC`. Doesn't populate `local_path`, `github_id` or `last_sync`. |
| `StartSync()` | status string | Enqueue every `pending` row as a pool job. |
| `AddTestRepos()` | status string | Debug seed of 3 repos. No UI caller since `68c7150`. |
| `DB()` | `*database.Service` | Accessor. Also exported to JS, where it's meaningless (no caller). |

- **Depends on:** all four internal packages, `wails/v2/pkg/runtime`, `net/http`.
- **Depended on by:** the frontend, through bindings.

### `internal/config`: `config.go`

- **Responsibility:** load and save `~/.starvault/config.json`.
- **Interface:** `type Settings` (8 JSON fields, see [configuration.md](configuration.md)), `NewManager(dir) (*Manager, error)` (never actually returns an error), `(*Manager).Save() error`, and the exported field `Manager.Settings`, which callers mutate directly.
- **Depended on by:** `main`.

### `internal/database`: `sqlite.go`

- **Responsibility:** own the SQLite connection and schema.
- **Interface:** `NewService(dir)`, `Close()`, `UpdateRepoStatus(id, status)` (also sets `last_sync`), plus thin passthroughs `Exec(query, args...) (interface{}, error)` and `Query(...) (*sql.Rows, error)`.
- Note: `Exec` returns `interface{}` rather than `sql.Result`, so callers can't read `RowsAffected` without a type assertion.
- **Depended on by:** `main`, `engine`.

### `internal/engine`: `pool.go`, `git.go`

- **Responsibility:** run clone/pull jobs concurrently and record the outcome.
- **Interface:**
  - `type Job {RepoID, Name, Url, LocalPath}`
  - `NewPool(db, maxWorkers)`, `(*Pool).Start()`, `(*Pool).AddJob(Job)` (blocks when 1000 jobs are queued)
  - exported fields `JobQueue chan Job`, `Wait *sync.WaitGroup` (never waited on), `MaxWorkers int` (read only by `Start`), `EventEmitter func(string, interface{})`
  - `SyncRepo(url, dest) error`
- **Depends on:** `database`, `go-git`.

### `internal/models`: `models.go`

- **Responsibility:** the `Repo` DTO returned to the UI. `Setting` is unused.

### Frontend: `frontend/src`

| File | Responsibility |
|---|---|
| `main.ts` | Mount `App` and import `app.css` (Tailwind 4 and the shadcn theme). |
| `App.svelte` | Shell: sidebar with nav, theme toggle and vault stats; header with search, Review and Sync All; view switch; **all event subscriptions**; `loadData()`. |
| `stores/repoStore.ts` | `repos` writable plus `updateRepoStatus(name, status)` for optimistic patches from events. |
| `stores/settingsStore.ts` | `settings` store. `init()` loads from Go. `setKey()` saves the **whole** object through `UpdateSettings` on every call. `updateLocal()`. |
| `lib/OnboardingWizard.svelte` | 5-step first-run wizard, ending in `CompleteOnboarding`. |
| `lib/SettingsView.svelte` | Root dir, token, workers, size limit, auto-sync. No username field. |
| `lib/RepoGrid.svelte`, `lib/RepoCard.svelte` | Dashboard cards. |
| `lib/RepoTable.svelte` | "Repositories" list view. |
| `lib/LargeRepoModal.svelte` | Lists `skipped` repos. "Download Selected" calls `DownloadRepositories(ids)`. |
| `lib/components/ui/**` | shadcn-svelte primitives (bits-ui). Generated. Don't hand-edit unless you mean to fork them. |
| `wailsjs/**` | **Generated** by `wails build`/`wails dev` from the Go code. Don't edit by hand. |

Layering: components import Go only through `wailsjs/go/main/App` and `wailsjs/runtime/runtime`. Views call bindings directly; there's no API wrapper layer. The settings store is the only store that calls Go.

## How a request moves through the system

Take "Sync All" as the example. The full trace, with failure paths, is in [key-flows.md](key-flows.md#3-download-sync-all).

`Button onclick → App.svelte handleSync → wailsjs StartSync() → IPC → App.StartSync → SELECT pending → Pool.AddJob × N → (worker goroutines) → events sync:start / sync:success|sync:error → App.svelte EventsOn → repoStore.updateRepoStatus → cards re-render`. Separately, `handleSync` reloads everything from the DB 2 s later.
