# Agent guide: StarVault

> Dense brief for AI coding sessions. Verified against commit `5849a1e` (branch `phase-4-breadth`) on 2026-12-22. Read this first, then the linked docs as you need them.

## What it is, in one paragraph

A Wails v3 desktop app: a Go 1.26 core (`core/`) behind a thin shell (`main.go`, `vaultservice.go`, `shell.go`, `menu.go`), and a Svelte 5 + TypeScript + Tailwind 4 window (`frontend/src`). It keeps a git copy of every **public repo a GitHub user starred** in a vault folder (`<vault>/<owner>/<repo>`), downloading **smallest first**, then keeps it current: star lists hourly, every repo daily, and **every upstream rewrite, deleted branch, moved tag or vanished repo preserved** under `refs/starvault/preserved/`. Full history up to 1 GB, current version only (a depth-1 clone) up to 8 GB, and anything bigger waits for the user's OK. Removed repos wait in a Removed area, the vault can be moved or opened on another computer, and copies are checked and repaired in the background. Facts live in a per-vault SQLite index (`modernc.org/sqlite`, pure Go, WAL, FTS5) in StarVault's data folder. Status is **derived, never stored**. It keeps running from the tray with the window closed. Tests run the whole flow against a fake GitHub and local git fixtures. This is phases 1 to 3 of [docs/redesign](redesign/README.md).

## Where things live

| Need to change… | Go to |
|---|---|
| Anything the window can call | `vaultservice.go` (each exported `VaultService` method is bound), which forwards to `core/vault` (`service.go`, `create.go`, `queries.go`, `estimate.go`) |
| Process wiring, window, single instance | `main.go` |
| Tray, close button, first close, start at login, notifications | `shell.go` (`shell_linux.go` for the tray-host check, `trayicon.go` for the icons) |
| App menu and its shortcuts | `menu.go`; the window mirrors the shortcuts in `Library.svelte` |
| Development-only overrides (fake GitHub, git base, disk margin and extra space, timescale, vault folder, copying moves, start at login) | `overrides_dev.go`. Its release twin is `overrides_prod.go`. |
| The self-test (first minute, living vault, big and safe, breadth) | `selftest_dev.go`, `selftest_living_dev.go`, `selftest_safe_dev.go`, `selftest_breadth_dev.go` |
| Status words and how they're derived | `core/domain/status.go` **and** its SQL mirror `core/index/status.go`. Change both. |
| History policy, size estimates | `core/domain/history.go` |
| Every tunable number (thresholds, margin, workers, schedules, breaker, runaway guard, backoff) | `core/domain/tuning.go` |
| Problem codes and the `Problem` type | `core/domain/problem.go` |
| Index schema | `core/index/migrations/0001_init.sql`, `0002_living.sql`, `0003_safe.sql`, `0004_breadth.sql`. Add a new numbered file; never edit a shipped one. |
| Index reads (library page, detail, counts, Find compilation) | `core/index/read.go`; the ordered ids behind every page, Select All and totals: `core/index/selection.go`; README words: `core/index/readmes.go`; read-only for the command line: `core/index/readonly.go` |
| Index writes: stars upsert, pages, complete listings | `core/index/write.go` |
| Work queues, operation lifecycle, holds, folder state | `core/index/work.go` |
| Gone probes, preserved versions | `core/index/probes.go` |
| Allow, upgrades, vault size; removal; snapshot and adoption; upkeep; the move in progress | `core/index/safe.go`, `removed.go`, `rebuild.go`, `verify.go`, `move.go` |
| Activity, with daily collapsing | `core/index/activity.go` |
| Find grammar | `core/query/query.go` (parse) and `core/index/read.go:176` (compile to SQL) |
| GitHub API | `core/github/client.go`, `core/github/login.go` |
| git invocation, hardening, clone | `core/gitengine/engine.go`, `core/gitengine/clone.go` |
| Fetch, promote, preserve, the working-folder contract, Switch to GitHub's version | `core/gitengine/update.go` |
| The reconciler: passes, priority classes, AIMD, retries, pause, wake | `core/vault/reconcile.go` |
| Download, update, adoption, failures, the runaway guard | `core/vault/executor.go` |
| Allow, Cancel, Get full history, the oversized hold | `core/vault/allow.go` |
| The space limit, the disk watch | `core/vault/space.go` |
| Remove, Restore, the Removed area, the 30-day Trash, folders changed by hand | `core/vault/remove.go` |
| The snapshot, opening an unknown vault, Rebuild index | `core/vault/rebuild.go` |
| The vault lock, read-only modes, a missing drive | `core/vault/lock.go` |
| Move vault | `core/vault/move.go`, `copytree.go` |
| Checks, repair, repacks, Verify Vault Now | `core/vault/verify.go`, `core/gitengine/verify.go` |
| Star lists: first listing, hourly page-1-first, round-robin, absences | `core/vault/listing.go` |
| Gone probes and preserving a gone repo | `core/vault/probes.go` |
| Notifications (what and when; batching) | `core/vault/notify.go` |
| Commands: Update now, pause, switch, move folder, settings | `core/vault/commands.go` |
| Disk margin and reservations | `core/diskguard/diskguard.go` |
| Following and stopping profiles; the hourly budget they share | `core/vault/sources.go` |
| Add repos: parsing, looking up, adding | `core/vault/added.go`, `core/github/reporef.go` |
| The GitHub token | `core/vault/token.go`, `core/github/token.go`, `core/platform/secret_*.go` |
| Opened preserved versions, Show changes, submodules | `core/vault/opened.go`, `core/gitengine/opened.go` |
| Advanced settings; which app opens a folder | `core/vault/advanced.go`, `opening.go` |
| README rendering, sanitising and serving | `core/readme/` |
| The log; diagnostics | `core/applog/`, `core/vault/log.go`; `core/vault/diagnostics.go` |
| The command line and its socket | `core/cli/`, `cmd/starvault/`; `core/localapi/`; what it asks the vault: `core/vault/reader.go`, `named.go` |
| Data folder, editors, terminals, file manager | `core/platform/dirs.go`, `core/platform/openers.go`, `terminals_*.go`, `command.go` |
| The system Trash, file locks, cloud and network folders | `core/platform/trash_*.go`, `lock*.go`, `folderkind.go`, `network_*.go` |
| Welcome screen | `frontend/src/lib/Welcome.svelte` |
| Library, keyboard, summary line | `frontend/src/lib/Library.svelte`, `RepoList.svelte`, `RepoDetail.svelte`, `summary.ts`, `status.ts` |
| Activity, first-close sheet, Settings, Removed, confirmations | `frontend/src/lib/Activity.svelte`, `activity.ts`, `FirstClose.svelte`, `Settings.svelte`, `Removed.svelte`, `Confirm.svelte` |
| Sidebar, Add dialogs, token sheet, several selected repos, README, diagnostics | `frontend/src/lib/Sidebar.svelte`, `AddProfile.svelte`, `AddRepos.svelte`, `TokenSheet.svelte`, `BulkDetail.svelte`, `Readme.svelte`, `Diagnostics.svelte` |
| The window's only door to Go | `frontend/src/lib/api.ts` |
| Fake GitHub for tests and dev runs; changing it | `core/testsupport/` (`World` changes API and git together), `tools/fakegithub/main.go` |
| The soak | `tools/soak/main.go` |
| Generated bindings | `frontend/bindings/` is **gitignored and regenerated** by every build. Never hand-edit it. |

## Invariants: don't break these

1. **`core/` never imports Wails** (`go list -deps ./core/...` has no `wailsapp`; **Ran**). UI concerns stay in `vaultservice.go` and `frontend/`.
2. **Status is never stored.** If you change `domain.DeriveStatus` (`core/domain/status.go:57`), change `statusSQL` (`core/index/status.go:17`) the same way, and keep `TestStatusSQLMatchesDerive` (`core/index/index_test.go:104`) passing. `NextDownloads` (`core/index/work.go:91`) and `Counts` (`core/index/read.go:385`) repeat the "held" condition too.
3. **Identity is GitHub's numeric id**, never the name: `repos.github_id` and `sources.github_user_id` are the unique keys (`core/index/migrations/0001_init.sql:14`, `:24`). Names are updated on rename.
4. **Lists cross to the window as `[]`, never `null`.** Initialise slices you return (see `ListRepos` in `core/index/read.go`, `core/vault/queries.go:67`). See [gotchas.md](gotchas.md#lists-must-reach-the-window-as--never-null).
5. **Bindings are generated as classes** (`build/Taskfile.yml:191`). Don't add `-i`.
6. **Bound methods return `*domain.Problem` through `fail()`** (`vaultservice.go:147`), never a bare `error` string, so the window gets a code and a sentence.
7. **Release builds never fall back to the system git** (`core/gitengine/prod.go:5`, `core/gitengine/engine.go:336`). Don't add a PATH lookup outside `!production` files.
8. **Development overrides exist only under `//go:build !production`** (`overrides_dev.go:1`, `core/gitengine/dev.go:1`). A release build must not be pointable at another GitHub.
9. **Nothing in a vault is deleted except staging and what the user deletes, and no commit StarVault held is ever lost.** `os.RemoveAll` is called only on `.starvault/staging` entries and, in `purge` (`core/vault/remove.go`), on a `.starvault/removed/<github id>` folder the user deleted with Delete permanently or Empty removed (which skips irreplaceable repos), and on an opened version's folder the user closed. The only other way a copy leaves the vault is `platform.Trash` after 30 days in Removed, and never for an irreplaceable repo (gone from GitHub, with preserved versions, or with the user's changes). Move vault (`core/vault/move.go`) deletes the old vault folder only after every repo was copied and verified, the new `vault.json` read back, StarVault reopened there, and the old `vault.json` says `movedTo` the new place, and even then keeps anything that changed since it was copied (`deleteOld`); cancelling deletes only a destination carrying this vault's `moving.json` marker. Promotion preserves an old tip before moving or deleting a ref, and fails closed if it can't (`core/gitengine/update.go:335`). Never delete under `refs/starvault/preserved/`; gc stays off (K9). Repacking (`core/gitengine/verify.go`) deletes a pack only once every object in it is in a new one, and never prunes. The soak checks that every commit ever seen stays reachable.
10. **git gets argv, never a shell, and URLs built from GitHub's `full_name`**, which is validated first (`core/gitengine/engine.go:106`, `core/github/login.go:52`).
11. **The working folder moves only when it can't touch the user's work** (`advanceFolder`, `core/gitengine/update.go:566`). A rewrite never moves it silently; the user chooses Switch to GitHub's version.
12. **A gone repo is preserved before it's marked gone, and only after two 404s at least an hour apart**, never from a listing alone (`core/vault/probes.go:77`). A listing that trips the breaker changes nothing.
13. **The GitHub token never leaves `core/github`** except into the system's secret store. Not to git, the window, a log, a file or another host.
14. **README content is hostile.** It's shown only through `core/readme`, in its sandboxed frame. Never put any of it into the app's own page, not even as text that's parsed as HTML.
15. **The command line writes nothing.** It reads the index read-only and asks the running app for changes, so there's one writer.

## Commands that verify a change

```bash
go vet ./core/... ./tools/... && go test ./core/... ./tools/...   # ~90 s; needs git ≥ 2.40 on PATH
go test -tags production ./core/gitengine/                         # release-only behaviour
cd frontend && npm ci && cd .. && wails3 task common:generate:bindings && (cd frontend && npm run check && npm run build)
go vet ./... && go test ./...                                      # needs frontend/dist from npm run build
wails3 build                                                       # release build into bin/
```

`go test ./...` and `go vet ./...` fail with `pattern all:frontend/dist: no matching files found` until the frontend is built (**Ran**). CI runs the steps in this order, then the Wails checklist, the self-test (first minute, living vault, big and safe, breadth), the command line, and on Ubuntu a 10-minute soak (`.github/workflows/ci.yml`). See [development.md](development.md#verifying-a-change).

To try the app without the network or your real data, run it against the fake GitHub: [development.md § Running against the fake GitHub](development.md#running-against-the-fake-github).

## Traps

- `go run .` and plain `go build` make a **development** build: the overrides are compiled in and the system git is used. Only `-tags production` (which `wails3 build` adds) makes a release build ([gotchas.md](gotchas.md#the-production-build-tag)).
- A release build from this branch has no bundled git yet, so it can't create or open a vault unless `STARVAULT_GIT` names one: `start` fails with `git.missing` (`core/vault/create.go:615`; **Inferred**, not run; [gotchas.md](gotchas.md#release-builds-never-use-the-system-git)).
- `wails3 dev` with no overrides uses the **real GitHub** (anonymous, 60 requests an hour) and your **real data folder**. Set `STARVAULT_DATA_DIR` for experiments.
- `statusSQL` contains exactly one `?`, which callers replace by text with a named parameter (`core/index/read.go:132`). Don't add another.
- Change events are coalesced for up to 100 ms, and an empty `repoIds` means "anything may have changed" (`core/vault/service.go:295`).
- Progress events are dropped when the event queue is full; never rely on seeing every one (`core/vault/service.go:278`).
- Disk holds are remembered only in memory, and every disk hold is released at the next launch.
- "Updating" isn't "downloading": routine updates make kept repos Updating for a moment. Use `Counts.toDownload` for anything that says downloading.
- Promotion runs only after a fetch that succeeded; don't change that ([gotchas.md](gotchas.md#other-traps)).
- `STARVAULT_TIMESCALE=60` makes an hour a minute in dev runs and the self-test; retry backoff isn't scaled.
- Closing the window doesn't quit once there's a vault. `OnShutdown` sets a quitting flag because Wails closes windows during shutdown (`shell.go:72`).
- Inside `FakeGitHub.Change(fn)`, don't call the fake's other methods: same lock, deadlock.
- A command that changes the vault starts with `writableVault()`, and code that reads the vault folder checks `present()` before concluding that something is gone or damaged ([gotchas.md](gotchas.md#other-traps)).
- There can be several sources, and ones no longer followed stay in the index. A query about what the vault follows now needs `followedSQL` ([gotchas.md](gotchas.md#other-traps)).
- Moving a repo's folder or the vault must be followed by `checkOpened`, or its opened versions lose their repo.
- A second launch focuses the running instance and exits (`main.go:38`), including a dev run while another StarVault is open (**Inferred**).

## Recipes

**Add a repo fact from GitHub (e.g. `homepage`):**
1. `core/domain/types.go → UpstreamRepo`, and `core/github/client.go → apiRepo` and `toDomain`.
2. A new migration `core/index/migrations/0005_….sql` with `ALTER TABLE repos ADD COLUMN …`. `migrate` applies it at the next open (`core/index/db.go:125`). If the column is searchable, rebuild the FTS triggers too.
3. `UpsertStars` (`core/index/write.go:391`): the INSERT columns, `DO UPDATE SET`, and the `WHERE … IS NOT` change check, or a changed value won't bump the revision.
4. `RepoRow` or `RepoDetail`, plus the SELECT and `Scan` in `ListRepos` and `Repo` (`core/index/read.go`). In `ListRepos` that's the second query, the one for the page's ids; the first only pages.
5. The fake GitHub's JSON (`core/testsupport/fakegithub.go`), and a test.
6. Regenerate bindings; use the field in `RepoDetail.svelte`.

**Add a bound action (e.g. "Retry now"):**
1. A method on `vault.Service` in `core/vault/commands.go` that returns `*domain.Problem` and does its work on the vault's goroutines, then calls `v.kick()` and `s.changed(rev, ids...)`. `UpdateNow` is a model (`commands.go:25`).
2. A one-line forwarder on `VaultService` that wraps the result in `fail()`.
3. Regenerate bindings, call it through `VS` in `frontend/src/lib/api.ts`, and show `asProblem(e).sentence` on failure.

**Add a command to the command line:** a method on `vault.Reader` if it only reads, or an endpoint in `core/localapi` if it changes something; a case in `core/cli/cli.go`, its JSON shape in `json.go`, the help text, and a test in `core/cli`.

**Add a Find key:** add it to `keys` (`core/query/query.go:40`) and to `parseValue`, compile it in `compileTerm` (`core/index/read.go:176`), and extend `TestFind` (`core/index/index_test.go:215`).

## Before claiming a fix works

Write or extend a test against the fakes. `core/vault/vault_test.go:63` (`newWorld`) builds a fake GitHub user with git fixtures, a temp data folder and a fake disk, and `waitFor` polls `Summary` until a condition holds. `world.living` (`core/vault/living_test.go:46`) shortens the hourly and gone schedules to milliseconds and records notifications. Most flows already have a test to copy: `TestFirstMinute`, `TestSmallestFirst`, `TestQuitMidDownloadAndResume`, `TestDiskMarginPausesAndResumes`, `TestReopenExistingVaultFolder`, `TestRewriteIsPreservedAndTheFolderKept`, `TestGoneFromGitHubIsConfirmedPreservedAndAnnounced`, `TestPauseStopsUpdatesUntilResumed`, `TestRemoveAndRestore`, `TestSpaceLimit`, `TestVaultGoesMissing`, `TestMoveResumesAfterKill`, `TestVerifyVaultRepairs`. Git behaviour: copy a test in `core/gitengine/update_test.go`. For anything the window shows, also run the self-test ([development.md](development.md#verifying-a-change)).

## More

[README.md](README.md) · [architecture.md](architecture.md) · [data-model.md](data-model.md) · [key-flows.md](key-flows.md) · [principles.md](principles.md) · [configuration.md](configuration.md) · [development.md](development.md) · [gotchas.md](gotchas.md) · [glossary.md](glossary.md)
