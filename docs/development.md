# Development guide

> Verified against commit `d915266` (branch `phase-1-first-minute`) on 2026-12-11, on macOS (darwin/arm64) with Go 1.26.0 and git 2.54.0. Each result says whether it was **Ran**, **Inferred** or **Not verified** (see [README § Evidence](README.md#evidence)). The desktop app itself wasn't launched, and `npm ci`, `npm run check` and `npm run build` weren't run; CI runs them on every push.

## Toolchain

| Tool | Version | Why |
|---|---|---|
| Go | 1.26 (`go.mod:3`) | Everything outside `frontend/` |
| Node.js and npm | 24 in CI (`.github/workflows/ci.yml:44`) | The Svelte window |
| Wails 3 CLI | v3.1.0, the same as the library (`go.mod:6`, `ci.yml:62`) | `wails3 dev`, `wails3 build`, the bindings |
| git | 2.40 or newer on your `PATH` (`core/gitengine/engine.go:27`) | Development builds download with it, and the tests build their fixture repos with it (`core/testsupport/gitfixtures.go`) |
| Linux only | `build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev` (`ci.yml:56`) | The webview. Wails 3.1 builds against GTK 4 and WebKitGTK 6.0 unless you build with `-tags gtk3`. CI also installs `xvfb dbus` to open windows without a display. |

SQLite is `modernc.org/sqlite`, which is pure Go, so the core needs no C compiler. The Wails window does use cgo on macOS and Linux, so you need the platform's C toolchain (**Inferred**: CI's stock runners have one).

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

## Running the app

```bash
wails3 dev
```

This builds a **development** build (`wails3 build DEV=true`, `build/config.yml:55`), starts Vite on port 9245 (`frontend/vite.config.ts:10`, change it with `WAILS_VITE_PORT`) and runs the binary directly (`build/darwin/Taskfile.yml:209`, `build/linux/Taskfile.yml:183`, `build/windows/Taskfile.yml:165`). `wails3 task dev` does the same with the port and config spelled out (`Taskfile.yml:35`). **Not verified** here: the app wasn't launched.

Without any variables, a dev run is real:

- it uses your **real data folder** (`~/Library/Application Support/StarVault` on macOS; [configuration.md](configuration.md#environment-variables)), so it opens the last vault you used;
- it calls the **real GitHub API**, without a token, so 60 requests an hour;
- it suggests `~/StarVault` as the vault folder (`core/platform/dirs.go:40`) and downloads real repos into whatever folder you pick;
- it downloads with the git on your `PATH`, and says so on stderr (`core/gitengine/engine.go:325`).

The app is single-instance (`main.go:29`). If another StarVault with the same id is already open, a dev run just brings that one forward (**Inferred** from Wails' single-instance option; not tried).

To keep a dev run away from your real data, set `STARVAULT_DATA_DIR` to a throwaway folder. This replaces the prototype's trick of overriding `HOME`. To stay off the network as well, use the fake GitHub below.

## Running against the fake GitHub

`tools/fakegithub` serves a fake GitHub API on `127.0.0.1` and a folder of local bare git repos, so you can watch the whole first run without the network (`tools/fakegithub/main.go:1`). **Ran**: built and started it with `-n 3 -delay 0`; it printed the two variables, and its starred-repos endpoint answered with an ETag, a `Link` header and star entries.

```bash
go run ./tools/fakegithub -root /tmp/sv-fixtures
```

| Flag | Default | Meaning |
|---|---|---|
| `-root` | none; required | Folder for the fixture repos, created if missing. Repos are bare, at `<root>/<owner>/<repo>.git` (`core/testsupport/gitfixtures.go:13`). Use a fresh folder; reusing one wasn't tried. |
| `-n` | 60 | Number of starred repos |
| `-login` | `maya-dev` | The fake user's login |
| `-delay` | 400 ms | Delay per API request, so the streaming list is visible |

It prints two lines to copy, then waits for Ctrl-C (`tools/fakegithub/main.go:75`):

```text
STARVAULT_GITHUB_API=http://127.0.0.1:<port>
STARVAULT_GIT_BASE=file:///tmp/sv-fixtures/
Fake user: maya-dev (60 stars). Ctrl-C to stop.
```

In a second terminal, start the app with them and a throwaway data folder:

```bash
STARVAULT_DATA_DIR=/tmp/sv-data STARVAULT_GITHUB_API=<printed> STARVAULT_GIT_BASE=<printed> wails3 dev
```

Then type `maya-dev`, choose a throwaway vault folder with **Change…**, and start. The variables reach the app because the run step starts the binary directly from the same environment (**Inferred** from the Taskfiles above).

Some fixtures are there to show particular behaviour (`tools/fakegithub/main.go:54`). The names below are for the default `-n 60`; the numbers are the fixture's position in the list, counting from 0.

| Fixture | Size the fake API reports | What you should see |
|---|---|---|
| 3 `maya-dev/dotfiles`, 17 `spf13/summit`, 29 `acme-labs/atlas-2` | 41 MiB | A real 40 MiB file, slow enough to watch the progress bar |
| 7 `quietbyte/parser` | 2,500 MiB | Kept as current version only (the repo on disk is tiny) |
| 13 `acme-labs/compass` | 20 GiB | Waits for your OK, so it stays Needs your OK |
| the rest | 20 KB to about 9 MB | Ordinary small repos, downloaded smallest first |

To see the disk margin pause, add `STARVAULT_DISK_MARGIN` with more than your free space, for example `STARVAULT_DISK_MARGIN=100TB`. To get past a nearly full disk, use a small one such as `1GB` ([configuration.md](configuration.md#development-only-overrides)). None of these overrides exist in release builds ([gotchas.md](gotchas.md#the-production-build-tag)).

## Building a release

```bash
wails3 build
```

This builds with `-tags production` (`build/darwin/Taskfile.yml:50`, `build/linux/Taskfile.yml:62`, `build/windows/Taskfile.yml:60`) into `bin/starvault` (`build/darwin/Taskfile.yml:51`). The `package` task makes the platform package (`Taskfile.yml:25`). **Not verified** locally; CI runs `wails3 build` on all three platforms (`ci.yml:89`).

A release build ignores the development overrides and never uses the git on your `PATH`. Phase 1 doesn't bundle a git yet, so a release build can't open a vault unless `STARVAULT_GIT` names a git binary ([gotchas.md](gotchas.md#release-builds-never-use-the-system-git)).

## Verifying a change

| Command | Result on 2026-12-11 | Notes |
|---|---|---|
| `go vet ./core/... ./tools/...` | **Ran**: clean | |
| `go test ./core/... ./tools/...` | **Ran**: all 8 core packages ok, about 22 s | `gitengine` (9 s) and `vault` (21 s) are the slow ones. They build real git repos in temp folders. |
| `go test -tags production ./core/gitengine/` | **Ran**: ok | Checks that release builds refuse the system git (`core/gitengine/prod_test.go:11`) |
| `go test ./...`, `go vet ./...`, `go build .` | **Ran**: fail without a built frontend | `main.go:12:12: pattern all:frontend/dist: no matching files found`. The root package embeds `frontend/dist`, so build the frontend first. `task test` runs `go test ./...` (`Taskfile.yml:40`) and has the same need. |
| `wails3 task common:generate:bindings` then `cd frontend && npm run check` | **Not run** here (needs `npm ci`) | `svelte-check --fail-on-warnings`, so a warning fails it. CI runs it (`ci.yml:68`, `ci.yml:71`). |
| `cd frontend && npm run build` | **Not run** here | Writes `frontend/dist/`, which the Go binary embeds. CI runs it (`ci.yml:75`). |

`wails3 generate bindings -clean=true -ts` (**Ran**) reported 1 service, 16 methods, 6 enums, 20 models and 2 events. The bindings go to `frontend/bindings/`, which is gitignored (`.gitignore:47`), so regenerate them after changing anything bound; don't commit them. They must be classes, not interfaces ([gotchas.md](gotchas.md#bindings-are-classes-not-interfaces)).

CI runs on macOS, Windows and Ubuntu (`ci.yml:26`) in this order: install the Wails CLI, `npm ci`, generate bindings, `npm run check`, `npm run build`, `go vet ./...`, `go test ./...`, the production test, `wails3 build` (`ci.yml:61` to `ci.yml:89`). Then it opens real windows (under Xvfb on Ubuntu) for two more runs:

- **The Wails checklist** (`tools/wailscheck`, `ci.yml:93`): ADR-002's integration checks without anyone at the keyboard. It covers the page and bindings, single instance, hide on close, the tray, notifications, launch at login, a sandboxed frame, a drop handler, and a 10,000-row list and Find on the real index. It exits 1 if a required check fails. Run it here with `go run ./tools/wailscheck -out /tmp/wc.json`; outside CI it doesn't toggle launch at login or send a notification.
- **The first minute, end to end** (`selftest_dev.go`, `ci.yml:106`): a development build of the app with `STARVAULT_SELFTEST` set ([configuration.md](configuration.md#development-only-overrides)). In the real window it types the username, presses Start, waits for the first Safe repo and presses Return, against the fake GitHub. It fails if Start → first Safe takes over 15 s or Start → opened over 20 s (`selftest_dev.go:48`). This is the machine's part of experiment E1.

Every step runs through `tools/cirun`, which turns a failure into an annotation, one per failing test (`tools/cirun/main.go`). **Job logs need a signed-in GitHub user, even on a public repo; annotations don't.** Read a run's results without signing in through `https://api.github.com/repos/<owner>/<repo>/actions/runs/<run>/jobs` and then `…/check-runs/<job id>/annotations`. Both runs above also post their summary as a notice there.

## What the tests cover

| Package | Main tests |
|---|---|
| `core/vault` | The phase 1 scenarios against the fake GitHub and fixture repos: `TestFirstMinute` (`core/vault/vault_test.go:123`), `TestSmallestFirst` (`:221`), `TestQuitMidDownloadAndResume` (`:245`), `TestDiskMarginPausesAndResumes` (`:294`), `TestRateLimitedListingKeepsDownloading` (`:318`), `TestCreateVaultValidation` (`:336`), `TestReopenExistingVaultFolder` (`:354`), `TestFolderNames` (`:401`) |
| `core/index` | Migrations, the SQL status mirror against every combination (`TestStatusSQLMatchesDerive`, `core/index/index_test.go:104`), Find, sorting and paging, the download lifecycle, readers seeing writes |
| `core/gitengine` | Full and current-only clones, empty repos, no room, fsck failures, missing repos, cancelling, the hardening flags and the environment allowlist (`core/gitengine/engine_test.go`) |
| `core/github` | Profile lookup, star paging and ETags, rate limits (`core/github/github_test.go:125`), offline (`:165`) |
| `core/diskguard`, `core/domain`, `core/query`, `core/platform` | Margin maths, status rules, Find parsing, the data folder and openers |

There are no tests for the shell (`main.go`, `vaultservice.go`) or the Svelte window; `npm run check` is the only check the window gets. `.gitignore` covers `coverage.*` (`.gitignore:21`), so `go test -coverprofile=coverage.out ./core/...` leaves nothing to commit.

## Inspecting state

Each vault's index is a SQLite file at `<data>/vaults/<vault id>/index.db` ([data-model.md](data-model.md#starvaults-data-folder)). With a throwaway `STARVAULT_DATA_DIR`, open it read-only:

```bash
sqlite3 -readonly /tmp/sv-data/vaults/*/index.db "SELECT full_name, history, hold, upstream_size_kb FROM repos ORDER BY upstream_size_kb LIMIT 20;"
```

**Not verified**: this wasn't run against a live index. While the app is running, the index is in WAL mode, so a read-only reader sees committed rows.

## Resetting

- Back to the welcome screen: quit and delete `<data>/settings.json`. **Inferred** from `core/vault/create.go:245`.
- A clean slate: quit and delete the whole throwaway data folder and vault folder. Don't do this to your real data folder unless you mean it; the repos in a vault are ordinary git folders and nothing else holds a copy.
