# Claims ledger

Baseline: commit `68c7150` plus the uncommitted working-tree edits present on 2026-12-10, unless a row says **HEAD**.

Status key:
- **VERIFIED**: code read, or behaviour observed.
- **INFERRED**: reasoned from evidence but not directly confirmed.
- **UNVERIFIED**: not checked.

## Where the evidence comes from

- **Probe X#** refers to `docs/_onboarding/probe_test.go.txt`. I ran it as `probe_test.go` in a scratch copy of the repo (see "Re-running the probe" at the bottom). Output IDs (A1, B1, …) match the `fmt.Printf` labels in that file.
- **Live** means the real app started with `wails dev` and driven in a browser at `http://localhost:34115`. `HOME` pointed at a scratch dir, and the seeded DB held three repos whose `url` values were local git paths. No GitHub calls were made.
- **Build** means the commands in [../development.md](../development.md), run in the scratch copy.

## System and boundaries

| ID | Claim | Evidence | Status |
|---|---|---|---|
| L1 | StarVault is a Wails v2 desktop app: a Go backend plus a Svelte 5 SPA embedded through `//go:embed all:frontend/dist`. | `main.go → main`, `go.mod` (`wails/v2 v2.11.0`), `frontend/package.json` (`svelte ^5`). `wails version` printed `v2.11.0`. | VERIFIED |
| L2 | The only external network service is `https://api.github.com/users/{username}/starred`. Git clones go to whatever `clone_url` GitHub returns. | `app.go → SyncMetadata` (URL format string). `engine/git.go → SyncRepo` uses the `url` column. No other `http` usage (grep). | VERIFIED |
| L3 | All persistent state lives in `~/.starvault/` (`config.json`, `starvault.db`) plus clones under `Settings.RootPath`. | `main.go` (`filepath.Join(homeDir, ".starvault")`), `config.go → NewManager`, `sqlite.go → NewService`. Live: the log printed the DB path under the overridden HOME. | VERIFIED |
| L4 | No HTTP server, CLI flags, cron or background scheduler exists. Execution starts at `main()`, from Wails-bound method calls made by the UI, and in goroutines started by those calls. | grep for `flag.`, `http.ListenAndServe`, `time.Ticker`: none. Bound methods are listed in `frontend/wailsjs/go/main/App.d.ts`. | VERIFIED |

## Data model

| ID | Claim | Evidence | Status |
|---|---|---|---|
| L10 | One real table, `repositories`, with `name TEXT UNIQUE`. The `settings` table is created but never read or written. | `sqlite.go → migrate`. grep `FROM settings` / `INTO settings`: none. | VERIFIED |
| L11 | Migration is only `CREATE TABLE IF NOT EXISTS`, so a DB created before commit `299cf4c` (no UNIQUE) keeps its old schema, and every metadata upsert fails on it. | `git show 299cf4c -- internal/database/sqlite.go`. Probe F2: `ON CONFLICT clause does not match any PRIMARY KEY or UNIQUE constraint`. | VERIFIED |
| L12 | Status values: `pending`, `skipped` (set by SyncMetadata), `syncing`, `synced`, `error` (set by pool workers). Nothing ever deletes a row. | `app.go → SyncMetadata`, `pool.go → worker`. grep `DELETE`: none. | VERIFIED |
| L13 | Re-running the metadata upsert updates `size_kb`. It re-evaluates `pending`↔`skipped` but leaves `synced`, `error` and `syncing` alone. It never updates `url`, `local_path` or `github_id`. | Probe B2: url stayed `u`, local_path kept the old root, `o/big` went skipped→pending, `o/mid` stayed error, `o/small` stayed synced. | VERIFIED |
| L14 | `last_sync` is written by `UpdateRepoStatus` (CURRENT_TIMESTAMP) on **every** status change, including `syncing` and `error`, but `GetRepos` never returns it: the JSON is always `0001-01-01T00:00:00Z`. | `sqlite.go → UpdateRepoStatus`, `app.go → GetRepos` (the `lastSync` local is discarded). Probe B1/B2. Live: cards show "2027y ago". | VERIFIED |
| L15 | `GetRepos` doesn't select `local_path` or `github_id`, so the "Local Path" column in the Repositories view is always empty. | `app.go → GetRepos` SELECT list. Probe B1 (`"local_path":""`). Live: column blank. | VERIFIED |
| L16 | `size_kb` is GitHub's `size` field (KB). Vault stats sum it for `synced` rows, so it isn't bytes on disk. | `app.go → GithubRepo.Size`, `GetVaultStats`. | VERIFIED |
| L17 | Vault percentage is truncated by an `int` conversion, so 11 KB of 5913 KB shows 0% and 90300 of 90310 shows 99%. | Probe B3. Live sidebar showed 99%. | VERIFIED |
| L18 | Config is JSON with 8 keys. Missing keys keep the Go defaults (MaxWorkers 5, AutoSync false, MaxAutoDownloadSize 1, Theme "dark"). A corrupt file is silently ignored and defaults are used. | `config.go → NewManager`. Probe A1, A3, A4. | VERIFIED |
| L19 | `config.json` is written with mode 0644 and holds the GitHub token in plaintext. `GetSettings` returns the token to the webview. | `config.go → Save` (`os.WriteFile(..., 0644)`), `app.go → GetSettings`. | VERIFIED |

## Entry points

| ID | Claim | Evidence | Status |
|---|---|---|---|
| L20 | Bound methods (every exported method on `*App`): `GetSettings`, `UpdateSettings`, `CompleteOnboarding`, `SelectDirectory`, `GetVaultStats`, `SyncMetadata`, `DownloadRepositories`, `GetRepos`, `AddTestRepos`, `StartSync`, `DB`. | `app.go`. The generated `App.d.ts` matches: `wails build` regenerated bindings and `diff -r` showed no changes. | VERIFIED |
| L21 | Frontend callers: `GetRepos`, `GetVaultStats`, `StartSync` (App.svelte). `GetSettings`, `UpdateSettings` (settingsStore). `SelectDirectory`, `CompleteOnboarding` (wizard). `SelectDirectory` (Settings). `DownloadRepositories` (LargeRepoModal). `AddTestRepos` is imported but unused. `SyncMetadata` and `DB` have no frontend caller. | grep in `frontend/src`. | VERIFIED |
| L22 | Goroutines: N pool workers (`Pool.Start`), `go a.SyncMetadata()` (onboarding), `go a.StartSync()` (startup when AutoSync is on and RootPath is set; working tree only). | `pool.go`, `app.go → CompleteOnboarding`, `startup`. `git diff app.go`. | VERIFIED |
| L23 | Events backend→UI: `sync:start`, `sync:error`, `sync:success`, `metadata:complete`. `sync:start` and `sync:error` are overloaded: the magic names `"Fetching GitHub Stars..."`, `"System"` and `"GitHub API"` separate metadata events from per-repo ones. | grep `EventsEmit` / `EventEmitter` / `EventsOn`. `App.svelte` handlers. | VERIFIED |

## Flows

| ID | Claim | Evidence | Status |
|---|---|---|---|
| L30 | `SyncMetadata` pages through 100 stars per request until an empty page comes back, up to 101 pages. A non-200 status emits `sync:error` and aborts (rows already upserted stay). A JSON decode error just `break`s and still emits `metadata:complete`. | `app.go → SyncMetadata`. | VERIFIED (code) |
| L31 | `/users/{u}/starred` returns only public stars even with a token, and clones carry no auth, so the wizard's "Required for private repos" isn't true. | Clone without auth: `git.go` (`CloneOptions` has no `Auth`). Endpoint semantics: external GitHub API knowledge, not tested (no calls to production). | INFERRED |
| L32 | `StartSync` enqueues every `pending` row on each call, with no deduplication (3 calls → 9 jobs). | Probe C4. | VERIFIED |
| L33 | The job queue is a buffered channel of 1000. `AddJob` blocks when it's full, and `StartSync` holds an open `*sql.Rows` while blocked. | `pool.go → NewPool`, `AddJob`. Probe D1 (blocked at queue len 1000). | VERIFIED |
| L34 | Worker: emit `sync:start` → status `syncing` → `SyncRepo` → status `synced`/`error` and emit `sync:success`/`sync:error`. DB errors from `UpdateRepoStatus` are ignored. | `pool.go → worker`. Probe E9 event sequence. | VERIFIED |
| L35 | `SyncRepo` makes a shallow clone (`Depth:1`) if the dir is missing, otherwise `Pull` origin with `Depth:1`. `NoErrAlreadyUpToDate` counts as success. A local fast-forward pull works. | `git.go`. Probe E4/E7. Live: alpha and huge-repo cloned. | VERIFIED |
| L36 | A clone that returns an error leaves no directory, because go-git cleans up. | Probe E3. `go-git repository.go → PlainCloneContext`. | VERIFIED |
| L37 | Repos stuck in `syncing` (app quit mid-clone) or `error` are never picked up again from the UI. `StartSync` only reads `pending`, and the Review modal only lists `skipped`. | `app.go → StartSync`, `App.svelte → skippedRepos`. | VERIFIED (code) |
| L38 | `DownloadRepositories(ids)` sets those rows to `pending` and calls `StartSync`, which also re-enqueues every other pending row. | `app.go`. Probe C3. Live: the Review modal download cloned huge-repo. | VERIFIED |
| L39 | `CompleteOnboarding` saves the config with `has_onboarded=true` **before** fetching stars. If the fetch fails, nothing in the UI retries it. | `app.go → CompleteOnboarding`. No other caller of `SyncMetadata` (L21). | VERIFIED |
| L40 | `UpdateSettings` changes `pool.MaxWorkers` but doesn't start or stop workers. It only takes effect at the next launch. | `app.go → UpdateSettings`, `pool.go → Start` is called only from `main.go`. | VERIFIED |
| L41 | Clearing a numeric Settings field persists `0` (`parseInt("")` → NaN → JSON null → Go int 0). | Node: `JSON.stringify({max_workers: parseInt("")})` gives `{"max_workers":null}`. Probe A2. Live: `config.json` showed `"max_workers": 0`. | VERIFIED |
| L42 | With `max_workers: 0` at startup, no workers run. A sync never progresses, and `StartSync` blocks after 1000 queued jobs, so the UI's `await StartSync()` never resolves. | Probe D1 (`Engine started with 0 workers`, blocked). | VERIFIED (backend). UI hang INFERRED. |
| L43 | The settings store calls `UpdateSettings` (saving the full JSON to disk) on every keystroke in Settings inputs. | `settingsStore.ts → setKey`, `SettingsView.svelte` `oninput`. | VERIFIED (code) |
| L45 | No UI action re-queues a `synced` row. The pull branch of `SyncRepo` runs only for duplicate jobs, or for pending rows whose dir already exists. | `StartSync` (pending only), the `skippedRepos` filter, the upsert `CASE` (keeps synced). The exam (Q17) raised it, and I then checked the code. | VERIFIED (code) |
| L46 | Jobs queued but not started when the app quits keep status `pending`, so they're re-queued later. | `pool.go → worker` sets `syncing` only after receiving the job. | VERIFIED (code) |
| L44 | `handleSync` sets `isSyncing` for 1 s and reloads data at 2 s. The spinner doesn't reflect real progress. | `App.svelte → handleSync`. | VERIFIED |

## Cross-cutting

| ID | Claim | Evidence | Status |
|---|---|---|---|
| L50 | Logging is `fmt.Print*` to stdout (17 call sites) with emoji prefixes. There's no log levels or log file. git progress also goes to stdout. | grep count. `git.go` (`Progress: os.Stdout`). Live log. | VERIFIED |
| L51 | `config.Manager.mu` only guards `Save`. `Settings` is read and written without locks from the Wails call goroutines and from `SyncMetadata`/`StartSync` goroutines. | `config.go`, `app.go`. | VERIFIED (code). Actual race not run under `-race` (INFERRED). |
| L52 | SQLite is opened with driver defaults. go-sqlite3 sets a 5000 ms busy timeout by default. There are no transactions. | `sqlite.go → NewService`. `go-sqlite3@v1.14.32/sqlite3.go` (`busyTimeout := 5000`). | VERIFIED |
| L53 | No graceful shutdown: no `OnShutdown`, and the job channel is never closed. In-flight clones die with the process. | grep `OnShutdown`, `close(`: none. | VERIFIED (code) |
| L54 | The theme setting is persisted but not applied. The sidebar toggle flips a local `isDark` that isn't saved. | `App.svelte → toggleTheme`. grep `theme` in the frontend: store only. | VERIFIED |
| L55 | No tests exist. `go test ./...` reports `[no test files]` for all 5 packages. | Build. | VERIFIED |
| L56 | `svelte-check` reports 99 errors, all in `frontend/wailsjs/**` (generated). App source has 0 errors. | `npx svelte-check --output machine`, grouped by file. | VERIFIED |

## Dead code and leftovers

| ID | Claim | Evidence | Status |
|---|---|---|---|
| L60 | Unused: `models.Setting`, the `settings` table, `App.DB()`, `AddTestRepos` (UI button removed in `68c7150`), `ui/scroll-area`, `ui/skeleton`, `src/style.css`, `assets/images/logo-universal.png`, and `copyUrl`/`Copy`/`Check`/`Button` in `RepoCard.svelte` (button removed in the working tree). The "Open in Finder" and "…" buttons in `RepoTable` have no handlers. | grep. | VERIFIED |
| L61 | Two icon packages: `lucide-svelte` (app code) and `@lucide/svelte` (only `ui/checkbox`). | grep. | VERIFIED |
| L62 | The branch label "master" on cards is hard-coded. | `RepoCard.svelte`. | VERIFIED |
| L63 | The root `package.json` and `node_modules` hold only `@types/node`. Nothing in the build uses them. | `package.json`. `wails.json` points the frontend commands at `frontend/`. | INFERRED (unused) |

## Re-running the probe

```bash
# from the repo root; nothing is written inside the repo
S=$(mktemp -d)
rsync -a --exclude .git --exclude node_modules --exclude frontend/node_modules ./ "$S/sv/"
cp docs/_onboarding/probe_test.go.txt "$S/sv/probe_test.go"
(cd "$S/sv/frontend" && npm ci && npm run build)
(cd "$S/sv" && go test -count=1 -v -run . .)
```

It needs `git` and `sqlite3` on PATH. On 2026-12-10 I ran the full recipe from a fresh `mktemp -d`: all 6 probe tests passed (they print observations and assert nothing), with C4=9, D1 blocked, and the F2 error reproduced. Delete the temp dir afterwards.
