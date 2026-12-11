# Agent guide: StarVault

> Dense brief for AI coding sessions. Verified against commit `d915266` (branch `phase-1-first-minute`) on 2026-12-11. Read this first, then the linked docs as you need them.

## What it is, in one paragraph

A Wails v3 desktop app: a Go 1.26 core (`core/`) behind a thin shell (`main.go`, `vaultservice.go`), and a Svelte 5 + TypeScript + Tailwind 4 window (`frontend/src`). It keeps a git copy of every **public repo a GitHub user starred** in a vault folder (`<vault>/<owner>/<repo>`), downloading **smallest first**. Full history up to 1 GB, current version only (a depth-1 clone) up to 8 GB, and anything bigger waits for an OK that phase 1 can't give yet. Facts live in a per-vault SQLite index (`modernc.org/sqlite`, pure Go, WAL, FTS5) in StarVault's data folder. Status is **derived, never stored**. Tests run the whole flow against a fake GitHub and local git fixtures. This is phase 1 of [docs/redesign](redesign/README.md): first downloads only, no updates.

## Where things live

| Need to change… | Go to |
|---|---|
| Anything the window can call | `vaultservice.go` (each exported `VaultService` method is bound), which forwards to `core/vault` (`service.go`, `create.go`, `queries.go`, `estimate.go`) |
| Process wiring, window, single instance | `main.go` |
| Development-only overrides (fake GitHub, git base, disk margin) | `overrides_dev.go`. Its release twin is `overrides_prod.go`. |
| Status words and how they're derived | `core/domain/status.go` **and** its SQL mirror `core/index/status.go`. Change both. |
| History policy, size estimates | `core/domain/history.go` |
| Every tunable number (thresholds, margin, workers, page size) | `core/domain/tuning.go` |
| Problem codes and the `Problem` type | `core/domain/problem.go` |
| Index schema | `core/index/migrations/0001_init.sql`. Add a new numbered file; never edit a shipped one. |
| Index reads (library page, detail, counts, Find compilation) | `core/index/read.go` |
| Index writes (stars upsert, download lifecycle, holds) | `core/index/write.go` |
| Find grammar | `core/query/query.go` (parse) and `core/index/read.go:159` (compile to SQL) |
| GitHub API | `core/github/client.go`, `core/github/login.go` |
| git invocation, hardening, clone | `core/gitengine/engine.go`, `core/gitengine/clone.go` |
| Download scheduling, failures, adoption | `core/vault/scheduler.go` |
| Star list import | `core/vault/listing.go` |
| Disk margin and reservations | `core/diskguard/diskguard.go` |
| Data folder, editors, file manager | `core/platform/dirs.go`, `core/platform/openers.go` |
| Welcome screen | `frontend/src/lib/Welcome.svelte` |
| Library, keyboard, summary line | `frontend/src/lib/Library.svelte`, `RepoList.svelte`, `RepoDetail.svelte`, `summary.ts`, `status.ts` |
| The window's only door to Go | `frontend/src/lib/api.ts` |
| Fake GitHub for tests and dev runs | `core/testsupport/`, `tools/fakegithub/main.go` |
| Generated bindings | `frontend/bindings/` is **gitignored and regenerated** by every build. Never hand-edit it. |

## Invariants: don't break these

1. **`core/` never imports Wails** (`go list -deps ./core/...` has no `wailsapp`; **Ran**). UI concerns stay in `vaultservice.go` and `frontend/`.
2. **Status is never stored.** If you change `domain.DeriveStatus` (`core/domain/status.go:54`), change `statusSQL` (`core/index/status.go:13`) the same way, and keep `TestStatusSQLMatchesDerive` (`core/index/index_test.go:104`) passing. `NextDownloads` (`core/index/write.go:174`) and `Counts` (`core/index/read.go:353`) repeat the "held" condition too.
3. **Identity is GitHub's numeric id**, never the name: `repos.github_id` and `sources.github_user_id` are the unique keys (`core/index/migrations/0001_init.sql:14`, `:24`). Names are updated on rename.
4. **Lists cross to the window as `[]`, never `null`.** Initialise slices you return (see `core/index/read.go:110`, `core/vault/queries.go:50`). See [gotchas.md](gotchas.md#lists-must-reach-the-window-as--never-null).
5. **Bindings are generated as classes** (`build/Taskfile.yml:191`). Don't add `-i`.
6. **Bound methods return `*domain.Problem` through `fail()`** (`vaultservice.go:80`), never a bare `error` string, so the window gets a code and a sentence.
7. **Release builds never fall back to the system git** (`core/gitengine/prod.go:5`, `core/gitengine/engine.go:325`). Don't add a PATH lookup outside `!production` files.
8. **Development overrides exist only under `//go:build !production`** (`overrides_dev.go:1`, `core/gitengine/dev.go:1`). A release build must not be pointable at another GitHub.
9. **Nothing in a vault is deleted except staging.** `os.RemoveAll` is only called on `.starvault/staging` entries (`core/vault/create.go:414`, `core/vault/scheduler.go:149`, `:171`).
10. **git gets argv, never a shell, and URLs built from GitHub's `full_name`**, which is validated first (`core/gitengine/engine.go:105`, `core/github/login.go:52`).

## Commands that verify a change

```bash
go vet ./core/... ./tools/... && go test ./core/... ./tools/...   # ~25 s; needs git ≥ 2.40 on PATH
go test -tags production ./core/gitengine/                         # release-only behaviour
cd frontend && npm ci && cd .. && wails3 task common:generate:bindings && (cd frontend && npm run check && npm run build)
go vet ./... && go test ./...                                      # needs frontend/dist from npm run build
wails3 build                                                       # release build into bin/
```

`go test ./...` and `go vet ./...` fail with `pattern all:frontend/dist: no matching files found` until the frontend is built (**Ran**). CI runs the steps in this order (`.github/workflows/ci.yml:44`). See [development.md](development.md#verifying-a-change).

To try the app without the network or your real data, run it against the fake GitHub: [development.md § Running against the fake GitHub](development.md#running-against-the-fake-github).

## Traps

- `go run .` and plain `go build` make a **development** build: the overrides are compiled in and the system git is used. Only `-tags production` (which `wails3 build` adds) makes a release build ([gotchas.md](gotchas.md#the-production-build-tag)).
- A release build from this branch has no bundled git yet, so it can't create or open a vault unless `STARVAULT_GIT` names one: `start` fails with `git.missing` (`core/vault/create.go:346`; **Inferred**, not run; [gotchas.md](gotchas.md#release-builds-never-use-the-system-git)).
- `wails3 dev` with no overrides uses the **real GitHub** (anonymous, 60 requests an hour) and your **real data folder**. Set `STARVAULT_DATA_DIR` for experiments.
- `statusSQL` contains exactly one `?`, which callers replace by text with a named parameter (`core/index/read.go:86`). Don't add another.
- Change events are coalesced for up to 100 ms, and an empty `repoIds` means "anything may have changed" (`core/vault/service.go:149`, `frontend/src/lib/Library.svelte:56`).
- Progress events are dropped when the event queue is full; never rely on seeing every one (`core/vault/service.go:133`).
- Disk holds are remembered only in memory, and every disk hold is released at the next launch (`core/vault/create.go:326`).
- `allowed`, `upstream = 'gone'`, the `spaceLimit` and `runaway` holds, `added` sources and the activity log exist in the schema, but phase 1 never sets or reads them. Don't assume a code path exercises them ([gotchas.md](gotchas.md#what-phase-1-leaves-out)).
- A second launch focuses the running instance and exits (`main.go:31`), including a dev run while another StarVault is open (**Inferred**).

## Recipes

**Add a repo fact from GitHub (e.g. `homepage`):**
1. `core/domain/types.go → UpstreamRepo`, and `core/github/client.go → apiRepo` and `toDomain`.
2. A new migration `core/index/migrations/0002_….sql` with `ALTER TABLE repos ADD COLUMN …`. `migrate` applies it at the next open (`core/index/db.go:89`). If the column is searchable, rebuild the FTS triggers too.
3. `UpsertStars` (`core/index/write.go:110`): the INSERT columns, `DO UPDATE SET`, and the `WHERE … IS NOT` change check, or a changed value won't bump the revision.
4. `RepoRow` or `RepoDetail`, plus the SELECT and `Scan` in `ListRepos` and `Repo` (`core/index/read.go`).
5. The fake GitHub's JSON (`core/testsupport/fakegithub.go:164`), and a test.
6. Regenerate bindings; use the field in `RepoDetail.svelte`.

**Add a bound action (e.g. "Retry now"):**
1. A method on `vault.Service` that returns `*domain.Problem` and does its work on the vault's goroutines, then calls `v.kick()` and `s.changed(rev, ids...)`.
2. A one-line forwarder on `VaultService` that wraps the result in `fail()`.
3. Regenerate bindings, call it through `VS` in `frontend/src/lib/api.ts`, and show `asProblem(e).sentence` on failure.

**Add a Find key:** add it to `keys` (`core/query/query.go:40`) and to `parseValue`, compile it in `compileTerm` (`core/index/read.go:159`), and extend `TestFind` (`core/index/index_test.go:213`).

## Before claiming a fix works

Write or extend a test against the fakes. `core/vault/vault_test.go:53` (`newWorld`) builds a fake GitHub user with git fixtures, a temp data folder and a fake disk, and `waitFor` polls `Summary` until a condition holds. Most flows already have a test to copy: `TestFirstMinute`, `TestSmallestFirst`, `TestQuitMidDownloadAndResume`, `TestDiskMarginPausesAndResumes`, `TestRateLimitedListingKeepsDownloading`, `TestReopenExistingVaultFolder`.

## More

[README.md](README.md) · [architecture.md](architecture.md) · [data-model.md](data-model.md) · [key-flows.md](key-flows.md) · [principles.md](principles.md) · [configuration.md](configuration.md) · [development.md](development.md) · [gotchas.md](gotchas.md) · [glossary.md](glossary.md)
