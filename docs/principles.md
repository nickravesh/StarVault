# Principles and conventions

> Last verified against commit `68c7150` plus the uncommitted working tree on 2026-12-10.

Each rule below is written as a falsifiable claim, followed by how I checked it and the exceptions I found. Where a rule has many exceptions, it describes **what the code does today**. That isn't necessarily what you want it to do.

## Architecture

**P1. Only `internal/database` opens or holds a `*sql.DB`.**
Checked with grep for `sql.Open` and `*sql.DB`: both appear only in `internal/database/sqlite.go`. **0 exceptions.**
However, the "layer" is a passthrough. `Service.Exec` and `Service.Query` accept arbitrary SQL, and **7 of the 8 SQL statements live in `app.go`** (`GetVaultStats` ×2, `SyncMetadata`, `DownloadRepositories`, `GetRepos`, `AddTestRepos`, `StartSync`). Only `UpdateRepoStatus` lives in `sqlite.go`. Treat `app.go` as the data-access layer.

**P2. The UI talks to Go only through the generated Wails bindings, and Go talks to the UI only through events.**
Checked with grep in `frontend/src`: the only Go-facing imports are `wailsjs/go/main/App` (5 files) and `wailsjs/runtime/runtime` (`App.svelte`, for `EventsOn`). In Go, `runtime.EventsEmit` appears only in `app.go`, and the pool reaches the UI only through its injected `EventEmitter` callback. **0 exceptions.**

**P3. `internal/engine` doesn't import Wails.** UI notification is injected (`Pool.EventEmitter`, wired in `App.startup`).
Checked with `go list -f '{{.Imports}}' ./internal/engine`: `database`, `go-git` and stdlib only. **0 exceptions.** Keep it this way: the pool and `SyncRepo` can be tested without Wails, as the onboarding probe does.

**P4. Long-running work happens off the IPC call: in a goroutine or in the worker pool.**
Exceptions:
- `StartSync` can block on `AddJob` when more than 1000 jobs are queued (probe D1).
- `SyncMetadata` is synchronous if JS calls it directly, but no JS does.
- `SelectDirectory` blocks on the native dialog, which is intended.

**P5. Background code never calls `runtime.EventsEmit` with a nil or non-Wails context.**
Wails `log.Fatal`s otherwise (`wails/v2 pkg/runtime/runtime.go → getEvents`). `SyncMetadata` uses `a.ctx`, so calling it before `startup` would kill the process. Today it's only reachable after startup. **0 violations**, but this is why `SyncMetadata` can't be unit-tested as written.

## Data

**P6. The DB is the source of truth for repo status. The UI store is a cache that's patched optimistically and periodically replaced through `GetRepos()`.**
Checked: every `repos.set` call is in `loadData()`. `updateRepoStatus` only patches. Exception: the store's local `last_sync` timestamp (working tree) has no backing value from `GetRepos` and is overwritten on the next reload.

**P7. A repo is identified by `name` (`owner/repo`) across the DB upsert, events and UI patches. `id` is used only for list keys and `DownloadRepositories`.**
Checked: `ON CONFLICT(name)`, every `EventEmitter` and `EventsEmit` payload, and `updateRepoStatus(name, …)` all use `name`. **0 exceptions.**

**P8. Every status write after insert goes through `Service.UpdateRepoStatus`.**
**False. 3 exceptions:** `SyncMetadata`'s upsert `CASE`, `DownloadRepositories` (`UPDATE … 'pending'`), and `AddTestRepos` (schema default). Only worker transitions use `UpdateRepoStatus`, which is also the only writer of `last_sync`.

**P9. Rows are append-or-update only. Nothing deletes repos from the DB or disk.**
Checked with grep for `DELETE`, `os.Remove` and `RemoveAll` in the Go code: none. **0 exceptions.**

## Error handling

**P10. Bound methods never return a Go `error`.** They return a human-readable status string (prefixed `"Error"` on failure) or a zero value, and they log to stdout.
Checked every exported `*App` method signature: none returns `error`. Consequences:
- JS promises never reject because of backend failures.
- The frontend **ignores every returned status string** (`StartSync`, `UpdateSettings`, `CompleteOnboarding`, `DownloadRepositories`). The user sees backend failures only through `sync:error` events.

**P11. Errors from DB writes, scans and filesystem setup are commonly ignored.**
I count **14 sites** where an error return is discarded:
- `main.go` (MkdirAll)
- `sqlite.go` (MkdirAll)
- `config.go` (Unmarshal, Save)
- `pool.go` (3× UpdateRepoStatus)
- `app.go`: 2× Scan in `GetVaultStats`, `DownloadRepositories` Exec, `AddTestRepos` Exec and `UserHomeDir`, `StartSync` Scan, `http.NewRequest`

Errors are handled (logged or propagated) only in `NewService`/`migrate`, `SyncMetadata` (HTTP and upsert), `GetRepos` (query), and `SyncRepo`.

## Validation

**P12. Input validation happens only in the UI, and only in the wizard.**
The wizard disables "Next" without `root_path` (step 2) and without `github_username` (step 3). The backend checks only `RootPath != ""` (`StartSync`) and a non-empty username (`SyncMetadata`). Nothing validates `max_workers` or `max_auto_download_size` (clearing a field persists `0`, L41). Settings doesn't validate anything.

## Concurrency

**P13. Shared mutable state isn't synchronised, apart from `config.Manager.Save`.**
`App.config.Settings`, `Pool.MaxWorkers` and `Pool.EventEmitter` are read and written from multiple goroutines without locks. SQLite serialises writes itself (busy timeout 5 s by default in go-sqlite3). **Inferred:** `go test -race` would flag `UpdateSettings` against `SyncMetadata`. Not run.

## Conventions

**P14. JSON is snake_case through Go struct tags, and the TypeScript interfaces mirror it by hand.** `config.Settings`, `models.Repo` and `VaultStats` all have tags. `frontend/src/stores/*.ts` re-declares the shapes instead of importing `wailsjs/go/models.ts`. **Drift exists:** `repoStore.Repo` lacks `github_id`, and types `last_sync` as `string`, where the generated type is `any` (Go `time.Time`).

**P15. Event names are `domain:verb`.** All 4 names (`sync:start`, `sync:success`, `sync:error`, `metadata:complete`) follow it.

**P16. Svelte 5 runes everywhere in app components.** `$state`, `$derived` and `$props` are used, and grep for `export let` (Svelte 4 props) in `src/lib/*.svelte` and `App.svelte` finds 0 hits. Shared state uses `svelte/store` writables (`repos`, `settings`), read with `$store` auto-subscription.

**P17. UI primitives come from shadcn-svelte** (`$lib/components/ui/*`, generated through `components.json`). App components compose them and don't restyle them.

**P18. Commit messages follow `[type]: summary`** (`feat`, `fix`, `init`). 8 of 9 commits follow it. The exception is the GitHub-generated "Initial commit".

**P19. Logging is `fmt.Print*` with emoji prefixes** (🔥 SyncMetadata, 🚀 engine and auto-sync, ✅ success, ❌ error, 📂 DB path). There are no levels and no file sink. 17 call sites.
