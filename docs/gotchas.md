# Gotchas

> Verified against commit `d915266` (branch `phase-1-first-minute`) on 2026-12-11. **Ran**, **Inferred** and **Not verified** are explained in [README § Evidence](README.md#evidence). Nothing here has been fixed; the latent issues at the end are for a later change.

## Bindings are classes, not interfaces

The TypeScript bindings are generated with `wails3 generate bindings … -ts`, **without `-i`** (`build/Taskfile.yml:191`). The comment above the command says why: the core sends empty lists, never null, and the window relies on the non-null list types.

With classes, every model has a `createFrom` that the generated method wrappers and the typed events call. It turns a missing or null array into `[]`. **Ran**: generated the bindings and read them; `Problem` is a class whose `actions` defaults to `[]`, and events are typed through `Change.createFrom`. With `-i` the models become plain interfaces, nothing is converted, and a null would reach the window's code as is (**Inferred**).

The bindings live in `frontend/bindings/`, which is gitignored (`.gitignore:47`). Regenerate them after changing anything bound (`wails3 task common:generate:bindings`) and don't commit them.

## Lists must reach the window as `[]`, never null

A nil Go slice becomes JSON `null`. The core avoids that:

- `domain.NewProblem` sets `Actions: []string{}` (`core/domain/problem.go:68`);
- `ListRepos` turns a nil notes list into an empty one (`core/index/read.go:110`), and `TestUpsertStars` checks it (`core/index/index_test.go:79`).

The class bindings above are a second safety net, but only for method results and events. **A rejection's `cause` isn't converted**: `asProblem` returns it as it arrives (`frontend/src/lib/api.ts:13`). So a `*domain.Problem` built as a literal, without `NewProblem`, reaches the window with `actions: null`. The git engine does exactly that (`core/gitengine/engine.go:88`, `core/gitengine/engine.go:258`). Nothing breaks today because the window never reads `actions` (**Ran**: searched `frontend/src`; the only use is `asProblem`'s own fallback at `frontend/src/lib/api.ts:25`).

When you add a list to anything that crosses to the window, initialise it with `[]T{}` or `make`, and build problems with `NewProblem`.

## The production build tag

Two kinds of build come from the same code:

| Command | Build | Why |
|---|---|---|
| `wails3 dev` | development | runs `wails3 build DEV=true` (`build/config.yml:55`) |
| `wails3 build` | **release** | adds `-tags production` unless `DEV=true` (`build/darwin/Taskfile.yml:50`, `build/linux/Taskfile.yml:62`, `build/windows/Taskfile.yml:60`) |
| `go run .`, `go build .`, `go test ./...` | development | no tag |
| `go test -tags production ./core/gitengine/` | release behaviour | the one release-only test (`core/gitengine/prod_test.go:11`) |

The files that differ:

| Development (`//go:build !production`) | Release (`//go:build production`) |
|---|---|
| `overrides_dev.go`: reads `STARVAULT_GITHUB_API`, `STARVAULT_GIT_BASE`, `STARVAULT_DISK_MARGIN` | `overrides_prod.go`: returns nothing (`overrides_prod.go:16`) |
| `core/gitengine/dev.go`: `allowSystemGit = true`, `UseDevBase` (which also allows `file://`) | `core/gitengine/prod.go`: `allowSystemGit = false` |

Two consequences:

- `go vet ./...` and `go test ./...` only compile the development files. A mistake in a `production` file shows up in the production test and in `wails3 build`, which CI runs (`.github/workflows/ci.yml:66`, `ci.yml:69`).
- A release build can't be pointed at another GitHub or at local fixtures, on purpose. Anything that lets it be is a security bug.

## Release builds never use the system git

`resolveGit` looks for git in this order (`core/gitengine/engine.go:305`):

1. `STARVAULT_GIT`, in every build. It must exist and not be a folder.
2. A git bundled next to the app (`core/gitengine/engine.go:293`): on macOS `../Resources/git/bin/git` or `git/bin/git` beside the binary; on Windows `git\cmd\git.exe` or `git\bin\git.exe`; on Linux `git/bin/git` or `../lib/starvault/git/bin/git`.
3. The git on your `PATH`, **development builds only**, with a warning on stderr (`core/gitengine/engine.go:325`).
4. Otherwise `ErrNoGit`.

This is deliberate: StarVault's safety depends on a git version and setup it controls ([ADR-003](redesign/decisions/ADR-003-git-engine.md)), and `TestReleaseBuildRefusesSystemGit` checks it (`core/gitengine/prod_test.go:11`).

Phase 1 bundles no git; packaging with a bundled git is phase 5 ([roadmap](redesign/04-roadmap.md#2-roadmap)). So a release build from this branch **can't create or open a vault** unless `STARVAULT_GIT` is set. Creating one writes `vault.json` and `settings.json` and then fails in `start` with *StarVault couldn't start its git.* (`core/vault/create.go:200`, `:232`, `:346`), and every later launch shows that problem for the last vault (**Inferred** from the code; not run). To try a release build anyway:

```bash
STARVAULT_GIT="$(command -v git)" ./bin/starvault
```

(**Not verified**.)

## What phase 1 leaves out

Phase 1 is the "first minute" ([roadmap](redesign/04-roadmap.md#2-roadmap)): welcome, a streaming star list, smallest-first downloads, derived status, Open and Show in Finder, the summary line. It has **no background work and no updates**: once a repo is downloaded, StarVault doesn't fetch it again.

Pulled forward from phase 3 and present in the code:

- the history policy: full history, current version only, and Needs your OK ([data-model.md](data-model.md#history-policy));
- the disk guard with reservations and the tree-size check ([key-flows.md](key-flows.md#5-disk-margin-pause));
- sidecars, opening an existing vault folder and adopting copies already in it ([key-flows.md](key-flows.md#4-adopting-existing-copies)).

Not in phase 1:

| Phase | Missing |
|---|---|
| 2. Living vault | Updates (fetch, promote, preserve), hourly star checks, disappearance rules and the Gone status, the runaway guard, the Activity view, notifications, the tray, the first-close sheet, start at login, adaptive download concurrency |
| 3. Big and safe | The space limit, the Removed area and Restore, vault snapshots, Move vault, the vault lock, verification, the prototype importer |
| 4. Breadth | More than one profile in the UI, Add repos, a GitHub token and the keychain, bulk actions, README preview, Settings, the CLI |
| 5. For other people | Packaging with a bundled git, signing, auto-update |
| Later | Git LFS content, wikis, release assets, private repos, star lists as a source |

Some of this already has a place in the schema or the types but is never set or read in phase 1 (**Ran**: searched the code):

- `repos.allowed`, the upstream states `gone` and `blocked`, `repos.removed_at`, `memberships.left_at`;
- the holds `spaceLimit` and `runaway`, and the source kind for added repos;
- `TokenOfferStars` (`core/domain/tuning.go:46`) and `platform.OpenTerminal` (`core/platform/openers.go:136`);
- the stored page ETags (kept "for the hourly checks of phase 2", `core/vault/listing.go:30`), the thresholds in `vault.json`, the sidecar's `starredBy`, and the activity log, which is written but never shown;
- `repos.pushed_at_seen` is written but not read.

## Other traps

- **`go test ./...` fails on a fresh checkout.** The root package embeds `frontend/dist` (`main.go:12`), which only exists after `npm run build`. Test the core with `go test ./core/... ./tools/...` ([development.md](development.md#verifying-a-change)).
- **The size thresholds apply once.** A repo's history is decided when it's first seen and never reclassified (`core/index/write.go:114`). Changing `FullHistoryMaxKB` affects new repos only.
- **Sizes are shown in decimal units, the limits are binary.** `humanBytes` and the window's `bytes()` divide by 1,000 (`core/vault/queries.go:165`, `frontend/src/lib/format.ts:14`), while the constants are GiB. So the 1 GiB full-history limit reads as "1.1 GB", the 10 GiB margin floor as "11 GB" and the 50 GiB cap as "54 GB".
- **The status SQL has exactly one `?`.** `statusSQL` is pasted into queries by text replacement (`core/index/status.go:13`, `core/index/read.go:86`). Change it and `DeriveStatus` together; `TestStatusSQLMatchesDerive` compares them on all 480 combinations (`core/index/index_test.go:104`).
- **Forgetting the revision.** The window refetches only when `vault:change` brings a new revision. A write that changes what the user sees must go through `db.write` and return `changed = true`, which bumps the revision in the same transaction (`core/index/db.go:148`; [data-model.md](data-model.md#meta-0001_initsql4)). Otherwise the screen goes stale.
- **A bad `STARVAULT_DISK_MARGIN` stops the app** with `log.Fatalf` before the window opens (`overrides_dev.go:28`).
- **Dev and release share a single-instance id** (`com.starvault.app`, `main.go:32`), so a dev run while another StarVault is open brings that one forward instead of starting (**Inferred**).
- **Closing the window quits the app.** That's set explicitly for macOS (`main.go:25`); on Windows and Linux it relies on Wails' default (**Not verified**). There's no tray yet.

## Latent issues

Found while writing these docs. None is fixed.

| Issue | Where | Effect |
|---|---|---|
| Problems built without `Actions` | `core/gitengine/engine.go:88`, `:258` | `actions: null` in the window; harmless until something reads it |
| A stale comment says stored ETags make resumed pages cheap | `core/vault/create.go:337` | Misleading: no ETag is sent when resuming (`core/vault/listing.go:30`) |
| `CreateVault` always asks for one page past the pages the welcome screen read | `core/vault/create.go:236` | One extra API request on every first run; `TestFirstMinute` allows it (`core/vault/vault_test.go:157`) |
| A release build has no git | see above | It can't open a vault without `STARVAULT_GIT` (**Inferred**) |
| Adopting a copy waits for a disk reservation first | `core/vault/scheduler.go:72`, `:146` | On a nearly full disk, a copy that's already there isn't recognised until space frees up (**Inferred**) |
| The failed-attempt count is kept in memory | `core/vault/create.go:359` | After a relaunch, backoff starts again at 1 minute (**Inferred**) |
