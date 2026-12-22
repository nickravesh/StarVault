# Development guide

> Verified against commit `5849a1e` (branch `phase-4-breadth`) on 2026-12-22, on macOS (darwin/arm64) with Go 1.26 and git 2.54.0. Each result says whether it was **Ran**, **Inferred** or **Not verified** (see [README § Evidence](README.md#evidence)). The app was run against the fake GitHub, by hand and through the self-test.

## Toolchain

| Tool | Version | Why |
|---|---|---|
| Go | 1.26 (`go.mod:3`) | Everything outside `frontend/` |
| Node.js and npm | 24 in CI (`.github/workflows/ci.yml:44`) | The Svelte window |
| Wails 3 CLI | v3.1.0, the same as the library (`go.mod:8`, `ci.yml:62`) | `wails3 dev`, `wails3 build`, the bindings |
| git | 2.40 or newer on your `PATH` (`core/gitengine/engine.go:28`) | Development builds download with it, and the tests build their fixture repos with it (`core/testsupport/gitfixtures.go`) |
| Linux only | `build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev` (`ci.yml:56`) | The webview. Wails 3.1 builds against GTK 4 and WebKitGTK 6.0 unless you build with `-tags gtk3`. CI also installs `xvfb dbus` to open windows without a display. |

SQLite is `modernc.org/sqlite`, which is pure Go, so the core needs no C compiler. The Wails window does use cgo on macOS and Linux, so you need the platform's C toolchain (**Inferred**: CI's stock runners have one).

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

## Running the app

```bash
wails3 dev
```

This builds a **development** build (`wails3 build DEV=true`, `build/config.yml:55`), starts Vite on port 9245 (`frontend/vite.config.ts:32`, change it with `WAILS_VITE_PORT`) and runs the binary directly (`build/darwin/Taskfile.yml:209`, `build/linux/Taskfile.yml:183`, `build/windows/Taskfile.yml:165`). `wails3 task dev` does the same with the port and config spelled out (`Taskfile.yml:35`). **Not verified** here: the app wasn't launched.

Without any variables, a dev run is real:

- it uses your **real data folder** (`~/Library/Application Support/StarVault` on macOS; [configuration.md](configuration.md#environment-variables)), so it opens the last vault you used;
- it calls the **real GitHub API**, without a token, so 60 requests an hour;
- it suggests `~/StarVault` as the vault folder (`core/platform/dirs.go:40`) and downloads real repos into whatever folder you pick; set `STARVAULT_VAULT_DIR` to suggest a throwaway folder instead;
- it downloads with the git on your `PATH`, and says so on stderr (`core/gitengine/engine.go:329`);
- closing the window doesn't quit once there's a vault: the first time, it asks whether to keep updating in the background. Quit with ⌘Q or Quit StarVault in the tray or app menu;
- turning on start at login only logs a line, unless `STARVAULT_AUTOSTART=1`;
- notifications go through the OS. On macOS they need an app bundle with a bundle identifier, so an unbundled dev binary logs a failure instead (see [gotchas.md](gotchas.md#notifications-need-an-app-bundle-on-macos)). To avoid an OS permission prompt while testing, turn notifications off in Settings, or set `"notifications": false` in the throwaway `settings.json`.

The app is single-instance (`main.go:38`). If another StarVault with the same id is already open, a dev run just brings that one forward (**Inferred** from Wails' single-instance option; not tried).

To keep a dev run away from your real data, set `STARVAULT_DATA_DIR` to a throwaway folder. This replaces the prototype's trick of overriding `HOME`. To stay off the network as well, use the fake GitHub below.

## Running against the fake GitHub

`tools/fakegithub` serves a fake GitHub API on `127.0.0.1` and a folder of local bare git repos, so you can watch the whole first run, and then the vault living, without the network (`tools/fakegithub/main.go:1`). **Ran**: with the default 60 repos, by hand and under the self-test.

```bash
go run ./tools/fakegithub -root /tmp/sv-fixtures
```

| Flag | Default | Meaning |
|---|---|---|
| `-root` | none; required | Folder for the fixture repos, created if missing. Repos are bare, at `<root>/<owner>/<repo>.git` (`core/testsupport/gitfixtures.go:13`). Use a fresh folder; reusing one wasn't tried. |
| `-n` | 60 | Number of starred repos |
| `-login` | `maya-dev` | The fake user's login |
| `-delay` | 400 ms | Delay per API request, so the streaming list is visible |
| `-churn` | 0 (never) | Change a random repo this often, the way a real star list changes: mostly pushes, sometimes a rewrite, a new or deleted branch, an unstar, a rename or a deletion (`core/testsupport/world.go`) |
| `-seed` | 1 | Random seed for `-churn` |

It prints what to copy, then waits for Ctrl-C (`tools/fakegithub/main.go:186`):

```text
STARVAULT_GITHUB_API=http://127.0.0.1:<port>
STARVAULT_GIT_BASE=file:///tmp/sv-fixtures/
STARVAULT_FAKE_CONTROL=http://127.0.0.1:<port>
A token it accepts: github_pat_fake0fake0fake0fake0fake
Fake users: maya-dev (60 stars) and sam-ops (11).
Repos nobody starred: loose/lantern, loose/harbor, loose/quarry. Ctrl-C to stop.
```

In a second terminal, start the app with them, a throwaway data folder and vault folder, and faster schedules:

```bash
STARVAULT_DATA_DIR=/tmp/sv-data STARVAULT_VAULT_DIR=/tmp/sv-vault STARVAULT_TIMESCALE=60 STARVAULT_GITHUB_API=<printed> STARVAULT_GIT_BASE=<printed> wails3 dev
```

With `STARVAULT_TIMESCALE=60` an hour passes in a minute: star lists are checked every minute and every repo every 24 minutes, and a deleted repo is confirmed gone a minute after the first 404.

**Changing repos on demand.** The control URL takes `POST /<action>?repo=<owner/name>` (`tools/fakegithub/main.go:207`):

| Action | Extra | What changes upstream |
|---|---|---|
| `push` | | A new commit on the default branch, and `pushed_at` |
| `rewrite` | | A force-push that replaces the last commit |
| `branch`, `delete-branch` | `name=<branch>` | A new branch, or a deleted one |
| `unstar`, `star` | | The fake user unstars or stars it again |
| `add` | | A new repo, starred by the fake user |
| `rename` | `to=<owner/name>` | A rename; the old clone URL stops working |
| `delete` | | The repo is deleted (API 404, git not found) |
| `block` | `reason=dmca` (default) or `tos` | GitHub blocks it (API 451) |
| `restore` | | Undoes `delete` or `block` |
| `offline`, `online` | no `repo` | The API can't be reached: every connection is closed without an answer. `online` ends it. |
| `log` (GET) | | Every change made so far |

For example `curl -X POST "$STARVAULT_FAKE_CONTROL/rewrite?repo=toolsmith/fastjson"`, then watch the repo's detail pane offer **Switch to GitHub's version** within a minute at 60×.

Then type `maya-dev`, choose a throwaway vault folder with **Change…**, and start. The variables reach the app because the run step starts the binary directly from the same environment (**Inferred** from the Taskfiles above).

Some fixtures are there to show particular behaviour (`tools/fakegithub/main.go:102`). The names below are for the default `-n 60`; the numbers are the fixture's position in the list, counting from 0.

| Fixture | Size the fake API reports | What you should see |
|---|---|---|
| 3 `maya-dev/dotfiles`, 17 `spf13/summit`, 29 `acme-labs/atlas-2` | 41 MiB | A real 40 MiB file, slow enough to watch the progress bar |
| 7 `quietbyte/parser` | 2,500 MiB | Kept as current version only (the repo on disk is tiny) |
| 13 `acme-labs/compass` | 20 GiB | Waits for your OK. To allow it on a disk without 20 GB to spare, add `STARVAULT_DISK_EXTRA=200GB`. |
| the rest | 20 KB to about 9 MB | Ordinary small repos, downloaded smallest first |

To see the disk margin pause, add `STARVAULT_DISK_MARGIN` with more than your free space, for example `STARVAULT_DISK_MARGIN=100TB`. To get past a nearly full disk, use a small one such as `1GB` ([configuration.md](configuration.md#development-only-overrides)). None of these overrides exist in release builds ([gotchas.md](gotchas.md#the-production-build-tag)).

**Looking at screens without a window.** `go build -tags server -o /tmp/starvault-server .` makes a development build that serves the app over HTTP (Wails' server mode; `WAILS_SERVER_PORT` sets the port), to look at a screen in a browser. Shortcuts are Ctrl there, native menus and dialogs are missing, and a README's frame can stay blank. It's for looking only: the self-test uses the real window.

## The command line

```bash
wails3 task cli
```

This builds `bin/starvault-cli` from `cmd/starvault` (`Taskfile.yml`). `go run ./cmd/starvault status` works too. It uses the same `STARVAULT_DATA_DIR` as the app, so point both at the same throwaway folder. `add` and `update` need the app to be running ([architecture.md](architecture.md#the-command-line)).

## Building a release

```bash
wails3 build
```

This builds with `-tags production` (`build/darwin/Taskfile.yml:50`, `build/linux/Taskfile.yml:62`, `build/windows/Taskfile.yml:60`) into `bin/starvault` (`build/darwin/Taskfile.yml:51`). The `package` task makes the platform package (`Taskfile.yml:25`). `go build -tags production .` was **Ran** locally; CI runs `wails3 build` on all three platforms.

A release build ignores the development overrides and never uses the git on your `PATH`. StarVault doesn't bundle a git yet (phase 5), so a release build can't open a vault unless `STARVAULT_GIT` names a git binary ([gotchas.md](gotchas.md#release-builds-never-use-the-system-git)).

## Verifying a change

| Command | Result on 2026-12-22 | Notes |
|---|---|---|
| `cd frontend && npm ci && npm run check` | **Ran**: 0 errors, 0 warnings | `svelte-check --fail-on-warnings`, so a warning fails it. Needs the bindings first (below). |
| `cd frontend && npm run build` | **Ran**: ok | Writes `frontend/dist/`, which the Go binary embeds. `go build`, `go vet` and `go test` of the root package fail without it: `pattern all:frontend/dist: no matching files found`. |
| `go vet ./...` | **Ran**: clean | `GOOS=windows go vet ./...` too. For Linux, `GOOS=linux go vet ./core/... ./cmd/...`: the window needs cgo, so CI checks it. For release builds, `go vet -tags production . ./core/... ./cmd/...`: `tools/soak` uses a development-only hook and doesn't compile there. |
| `go test ./...` | **Ran**: all packages ok | `vault` (about 80 s) and `gitengine` (about 35 s) are the slow ones: they build real git repos in temp folders. |
| `go test -race ./core/vault/ ./core/index/ ./core/github/` | **Ran**: ok, `vault` about 2 min per run | Give it `-timeout 20m`. Now and then a run times out because a forked git child hung before git ran (last seen on 2026-12-22; the tests it cut off passed when run again). After a timeout, stop the orphaned `vault.test` it leaves ([gotchas.md](gotchas.md#other-traps)). |
| `go test -tags production ./core/gitengine/` | **Ran**: ok | Checks that release builds refuse the system git (`core/gitengine/prod_test.go`) |
| `go run ./tools/soak -for 10m` | Ran on 2026-12-21, before phase 4: pass, 857 upstream changes, 60 preserved versions | Below. CI runs it on Ubuntu. |

`wails3 generate bindings -clean=true -ts` (**Ran**) reported 1 service, 66 methods, 48 models, 9 enums and 4 events. The bindings go to `frontend/bindings/`, which is gitignored (`.gitignore:47`), so regenerate them after changing anything bound; don't commit them. They must be classes, not interfaces ([gotchas.md](gotchas.md#bindings-are-classes-not-interfaces)).

CI runs on macOS, Windows and Ubuntu in this order: install the Wails CLI, `npm ci`, generate bindings, `npm run check`, `npm run build`, `go vet ./...`, `go test ./...`, the production test, the system's real secret store, `wails3 build` and `wails3 task cli` (`.github/workflows/ci.yml`). Then it opens real windows (under Xvfb on Ubuntu) for two more runs, and Ubuntu runs the soak:

- **The Wails checklist** (`tools/wailscheck`): ADR-002's integration checks without anyone at the keyboard. It covers the page and bindings, single instance, hide on close, the tray, notifications, launch at login, a sandboxed frame, a README whose links open without leaving it, a drop handler, and a 10,000-row list and Find on the real index, READMEs included. It exits 1 if a required check fails. Run it here with `go run ./tools/wailscheck -out /tmp/wc.json`; outside CI it doesn't toggle launch at login or send a notification. Run it with the screen unlocked: on a locked Mac the window didn't come back after hiding, so "hide on close" and the page's checks failed (2026-12-22).
- **The first minute, the living vault, big and safe, and breadth, end to end** (`selftest_dev.go`, `selftest_living_dev.go`, `selftest_safe_dev.go`, `selftest_breadth_dev.go`): a development build of the app with `STARVAULT_SELFTEST`, `STARVAULT_FAKE_CONTROL` and `STARVAULT_TIMESCALE=60` set ([configuration.md](configuration.md#development-only-overrides)), against the fake GitHub.
  1. **The first minute** (the machine's part of experiment E1): in the real window it sees **Start when online** while the fake GitHub is offline, then types the username, presses Start, waits for the first Safe repo and presses Return. It fails if Start → first Safe takes over 15 s or Start → opened over 20 s.
  2. **The living vault**, once everything is downloaded: through the control URL it pushes to `spf13/cobra`, rewrites `toolsmith/fastjson`, creates and then deletes a branch on `orbit/engine`, unstars `fernlab/viper` and deletes `acme-labs/lipgloss`. It checks that the push is downloaded, the rewrite and the deleted branch are preserved **on disk** (`git for-each-ref refs/starvault/preserved/`), the unstarred repo is kept, the deleted repo is Gone and preserved, and a Gone notification was composed with the name in the body only. Then, in the window, it clicks the summary line to open Activity, waits for its lines, follows the rewrite's line to the repo and presses **Switch to GitHub's version**, and checks the folder moved.

  3. **Big and safe**, if the living vault passed: in the window it allows the "20 GB" repo as current version only, gets a repo's full history, removes a repo with the keyboard, undoes, removes it again and restores it from View → Removed, checks that removing the gone repo asks first, sets a space limit, stars a new repo and sees it wait, then lifts the limit. It makes the vault look unplugged by hiding `vault.json` for a moment, rebuilds the index, moves the vault (copying, with `STARVAULT_MOVE_COPY=1`), opens a repo from the new place, and runs Verify Vault Now. Each step also checks the vault on disk or in the index.

  4. **Breadth**, if big and safe passed: it follows `sam-ops` too, stops following them, keeps their repos and undoes that; adds repos by address and by dropping a link; adds and removes a token; selects several repos and acts on them; reads a README, clicks a link in it and finds a word that's only there; opens a preserved version, changes it and closes it; shows changes and adds submodules; changes the advanced settings; reads the diagnostics and exports Activity. Then it runs the command line beside the app (`STARVAULT_SELFTEST_CLI`). CI runs that again once the app has quit. `STARVAULT_SELFTEST_ONLY=breadth` skips from the first minute straight to this scenario.

  A step that fails says what the window showed: the view, the focused element, open dialogs, the selected repo and any problem.

  Locally (**Ran**, macOS): everything passes, with the upstream changes noticed about 66 s after they were made. To run it yourself, start `tools/fakegithub` and then:

  ```bash
  export $(grep '^STARVAULT_' fake.log | xargs)
  STARVAULT_DATA_DIR=/tmp/st-data STARVAULT_DISK_MARGIN=1GB STARVAULT_DISK_EXTRA=200GB STARVAULT_MOVE_COPY=1 STARVAULT_TIMESCALE=60 STARVAULT_SELFTEST=/tmp/selftest.json STARVAULT_SELFTEST_VAULT=/tmp/st-vault STARVAULT_SELFTEST_CLI=bin/starvault-cli bin/starvault-dev
  ```

  where `fake.log` is the fake GitHub's output and `bin/starvault-dev` a development build (`go build -o bin/starvault-dev .` after `npm run build`). It writes `/tmp/selftest.md` and exits 1 on failure. A higher timescale is faster while you work on it: 900 takes a bit over a minute, 60 (CI's) about three. On macOS a bare binary can't show notifications; the self-test records them instead of sending.
- **The soak** (`tools/soak`, Ubuntu only): ten minutes of a fake GitHub that keeps changing, at 60×, so ten hours of schedules, with checks and repacks far more often than in real life. It runs the core in-process (no window) and checks three promises over time: **no lost refs** (every commit ever seen in a repo's `refs/starvault/` is still reachable from them), **no stuck repos** (after the churn stops and deleted repos are restored, every repo catches up with GitHub with no problem) and **no runaway growth**. It stands in for the week of dogfooding until the live run in phase 5. Flags: `-for`, `-n` (40 repos), `-timescale` (60), `-churn` (700 ms), `-seed` (random; printed, so a failure can be replayed), `-dir` (kept on failure, with the upstream changes in `changes.log`), `-summary`.

Every step runs through `tools/cirun`, which turns a failure into an annotation, one per failing test (`tools/cirun/main.go`). **Job logs need a signed-in GitHub user, even on a public repo; annotations don't.** Read a run's results without signing in through `https://api.github.com/repos/<owner>/<repo>/actions/runs/<run>/jobs` and then `…/check-runs/<job id>/annotations`. The self-test and the soak also post their summary as a notice there.

## What the tests cover

| Package | Main tests |
|---|---|
| `core/vault` | Scenarios against the fake GitHub and fixture repos. The first minute: `TestFirstMinute`, `TestSmallestFirst`, `TestQuitMidDownloadAndResume`, `TestDiskMarginPausesAndResumes`, `TestRateLimitedListingKeepsDownloading`, `TestCreateVaultValidation`, `TestReopenExistingVaultFolder`, `TestFolderNames` (`core/vault/vault_test.go`). The living vault: new stars and pushes within the hour, the daily check, rewrites, unstarring, gone and blocked repos, suspect listings, git not found, renames, the runaway guard, round-robin listings, paused while quit, notifications, pause, Switch to GitHub's version, Move folder and settings (`core/vault/living_test.go`). Big and safe: allowing, upgrades, the space limit and the disk watch (`safe_test.go`), removal (`remove_test.go`), the snapshot and rebuilding (`rebuild_test.go`), the lock and a missing drive (`lock_test.go`), moving, with a kill at every step (`move_test.go`), checks and repair (`verify_test.go`) |
| `core/vault`, phase 4 | More profiles and stopping (`sources_test.go`), adding repos (`added_test.go`), the token (`token_test.go`), selection (`selection_test.go`), README words (`words_test.go`), opened versions (`opened_test.go`), the advanced settings (`advanced_test.go`), diagnostics (`diagnostics_test.go`), and what the command line asks for (`named_test.go`) |
| `core/index` | Migrations (including from phase 1, 2 and 3 indexes), the SQL status mirror against every combination (`TestStatusSQLMatchesDerive`), Find, sorting and paging, the work queues, the disappearance rules, gone and back, Activity collapsing and paging, star pages (`core/index/index_test.go`, `living_test.go`) |
| `core/gitengine` | Clones; updates with every kind of upstream change, the working-folder contract, a kill at every promotion step, a killed fetch, hostile config, legacy commits; checks, and repair of a damaged object and pack (`verify_test.go`); the hardening flags and the environment allowlist. Each test that confirms a git assumption names it (K1–K10, [assumptions.md](redesign/assumptions.md#3-gits-behaviour-experiment-e5)). |
| `core/github` | Profile lookup, star paging and ETags, lookups by id and by name, repo addresses in pasted text, the token and where it's sent, rate limits, offline |
| `core/readme` | Finding, rendering and sanitising READMEs, with a corpus of attacks (`testdata/attacks.md`) |
| `core/applog`, `core/localapi`, `core/cli` | Secrets kept out of the log, and its rotation; the socket and who may use it; every command, its output and its exit code |
| `core/testsupport` | The fake GitHub, the fixtures' changes, and `World` |
| `core/diskguard`, `core/domain`, `core/query`, `core/platform` | Margin maths, status rules, Find parsing, the data folder and openers, file locks, cloud-folder names. `TestTrash` runs only with `STARVAULT_TEST_TRASH=1` and `TestSystemSecret` only with `STARVAULT_TEST_SECRETS=1`, which CI sets. |
| `package main` | The tray's line and icons (`shell_test.go`). The rest of the shell and the Svelte window are covered by `npm run check` and the self-test in CI. |

`.gitignore` covers `coverage.*` (`.gitignore:21`), so `go test -coverprofile=coverage.out ./core/...` leaves nothing to commit.

## Inspecting state

Each vault's index is a SQLite file at `<data>/vaults/<vault id>/index.db` ([data-model.md](data-model.md#starvaults-data-folder)). With a throwaway `STARVAULT_DATA_DIR`, open it read-only:

```bash
sqlite3 -readonly /tmp/sv-data/vaults/*/index.db "SELECT full_name, history, hold, upstream_size_kb FROM repos ORDER BY upstream_size_kb LIMIT 20;"
```

**Not verified**: this wasn't run against a live index. While the app is running, the index is in WAL mode, so a read-only reader sees committed rows.

## Resetting

- Back to the welcome screen and the first-close sheet: quit and delete `<data>/settings.json`. **Inferred** from `core/vault/create.go:387`.
- A clean slate: quit and delete the whole throwaway data folder and vault folder. Don't do this to your real data folder unless you mean it; the repos in a vault are ordinary git folders and nothing else holds a copy.
