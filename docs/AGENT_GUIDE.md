# Agent guide: StarVault

> Dense brief for AI coding sessions. Last verified against commit `68c7150` plus the uncommitted working tree on 2026-12-10. Read this first, then go to the linked docs as you need them.

## What it is, in one paragraph

A Wails v2 desktop app (Go 1.24+ and a Svelte 5/TS/Tailwind 4/shadcn-svelte UI) that archives a GitHub user's **public starred repos** as **shallow clones** into a local folder. State lives in SQLite (`~/.starvault/starvault.db`, one real table, `repositories`) and JSON (`~/.starvault/config.json`). There's no server and no tests. The total app code is about 2.5k lines.

## Where things live

| Need to change… | Go to |
|---|---|
| Anything the UI can call | `app.go` (every exported `*App` method is bound to JS). The SQL is inline here too. |
| Process wiring, window, embed | `main.go` |
| Settings shape and defaults | `internal/config/config.go → Settings`, `NewManager` |
| Schema | `internal/database/sqlite.go → migrate` (`CREATE TABLE IF NOT EXISTS` only; there's no migration system) |
| Clone/pull logic | `internal/engine/git.go → SyncRepo` |
| Concurrency, status updates, per-repo events | `internal/engine/pool.go` |
| Event handling and top-level UI | `frontend/src/App.svelte` |
| Settings UI and persistence | `frontend/src/lib/SettingsView.svelte`, `frontend/src/stores/settingsStore.ts` |
| First-run flow | `frontend/src/lib/OnboardingWizard.svelte`, `App.CompleteOnboarding` |
| Large-repo approval | `frontend/src/lib/LargeRepoModal.svelte`, `App.DownloadRepositories` |
| Generated bindings | `frontend/wailsjs/**`. **Regenerate, never hand-edit.** |

## Invariants: don't break these

1. **`repositories.name` is the identity key and is `UNIQUE`.** The `ON CONFLICT(name)` upsert in `SyncMetadata`, event payloads and `repoStore.updateRepoStatus` all depend on it.
2. **Status vocabulary is exactly `pending | skipped | syncing | synced | error`.** Only `pending` rows are ever enqueued (`StartSync`), and the UI's Review modal relies on `skipped`. If you add a status, update `StartSync`, the upsert `CASE`, `RepoCard` `statusVariant`, and the `repoStore` comment.
3. **`internal/engine` must not import Wails.** UI notification goes through the injected `Pool.EventEmitter`. This keeps the pool testable.
4. **Never call `runtime.*` with a nil or non-Wails context.** Wails `log.Fatal`s. Code that emits must run after `App.startup` has set `a.ctx`.
5. **The event contract** (`sync:start`, `sync:success`, `sync:error`, `metadata:complete`, with payloads `{name}` / `{name,msg}` / `{msg}`) is consumed in `App.svelte`. The magic names `"Fetching GitHub Stars..."`, `"System"` and `"GitHub API"` change how the UI handles an event, so keep them or change both sides together.
6. **Changing a bound method's signature or a returned struct** requires regenerating `frontend/wailsjs` (`wails dev` or `wails build`) and committing it.
7. **The `frontend/dist` embed:** don't rename the folder without changing `//go:embed all:frontend/dist` in `main.go`.
8. **Don't put secrets in logs.** `SyncMetadata` logs only `len(token)`. Keep it that way.

## Commands that verify a change

```bash
cd frontend && npm ci && npm run build   # must succeed before any go build
go vet ./... && go build ./...
go test ./...                             # no tests exist yet; passes trivially
cd frontend && npx svelte-check --output machine | grep ' ERROR ' | grep -vc wailsjs   # expect 0
wails build -clean                        # end-to-end packaging check (~25 s)
```
`npm run check` on its own reports 99 errors, all in generated `wailsjs` JS. Treat only non-`wailsjs` errors as real.

For manual testing, run `wails dev` with an overridden `HOME`, so you don't touch the real `~/.starvault` or hit GitHub. Seed the DB with rows whose `url` is a local git repo path. See [development.md](development.md#running-the-app).

## Traps (each one has bitten, or will)

- `GetRepos` doesn't return `last_sync`, `local_path` or `github_id`. The frontend shows "2027y ago" and a blank path. (B5 in [gotchas.md](gotchas.md#known-bugs))
- The default size limit is **1 MB**, not 50. (B1)
- `StartSync` enqueues duplicates for rows still `pending`. (B3)
- `max_workers` is read once at startup, and a cleared input saves `0`, which means no workers and a hang. (B4, B7)
- Nothing re-runs `SyncMetadata` after onboarding, and Settings has no username field. (B2)
- `syncing` and `error` rows are never retried (B6), and `synced` rows are never pulled again (B18). Only `pending` rows are ever queued.
- Bound methods return status strings, not errors, and the frontend ignores them. Surface failures through events if the user needs to see them.
- `settingsStore.setKey` saves the whole config on every keystroke.
- `local_path` is fixed at row insert. `RootPath` changes don't propagate.
- `.gitignore`'s `coverage.*` swallows any file named `coverage.*`, including `docs/_onboarding/coverage.md`.
- The repo may carry uncommitted user edits. Check `git status` before assuming `HEAD` is what runs. AutoSync, for example, exists only in the working tree as of 2026-12-10.

## Recipes

These are assembled from the code. Neither has been done in this repo yet.

**Add a repo field from GitHub (e.g. `description`):**
1. `app.go → GithubRepo` (JSON tag).
2. `sqlite.go → migrate`. `CREATE TABLE IF NOT EXISTS` won't alter existing DBs, so add an `ALTER TABLE … ADD COLUMN` guarded by a column check, or accept that existing users must delete the DB.
3. `SyncMetadata` upsert: the INSERT columns, plus `DO UPDATE SET` if the field should refresh.
4. `GetRepos` SELECT **and** Scan into the struct. Don't repeat the `last_sync` mistake.
5. `models.Repo` (snake_case tag).
6. Regenerate `frontend/wailsjs`.
7. `repoStore.ts → Repo`.
8. `RepoCard.svelte` / `RepoTable.svelte`.

Existing rows get values only on the next `SyncMetadata`, which currently has no UI trigger.

**Add a backend action (e.g. "retry failed" or "refresh stars"):**
1. Add an exported method on `App` in `app.go`. Return a status string to match the existing style, or `error` if you also make the UI handle rejections.
2. Run long work in a goroutine and report through events.
3. Regenerate the bindings.
4. Call it from `App.svelte`, which owns the header buttons and the event handlers.

For a retry, `DownloadRepositories(ids)` already moves any rows to `pending` and syncs, so a UI-only button can call it with the ids of `error` rows. Mind duplicate enqueueing (B3). For a refresh, `SyncMetadata` is already bound, so `go`-wrap it in a new method and add a button.

## Before claiming a fix works

There are no tests, so add one. The pool, `config` and the DB-only bound methods (`GetRepos`, `StartSync`, `DownloadRepositories`, `GetVaultStats`) can be tested in plain `go test` with `t.TempDir()`. Construct them through `database.NewService(dir)`, `config.NewManager(dir)`, `engine.NewPool(db, n)` and `NewApp(...)`, as `docs/_onboarding/probe_test.go.txt` does. Use local `git init` repos as clone sources.

## More

[README.md](README.md) · [architecture.md](architecture.md) · [data-model.md](data-model.md) · [key-flows.md](key-flows.md) · [principles.md](principles.md) · [configuration.md](configuration.md) · [gotchas.md](gotchas.md)
