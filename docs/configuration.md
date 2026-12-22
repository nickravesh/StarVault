# Configuration

> Verified against commit `d2ddda2` (branch `phase-3-big-and-safe`) on 2026-12-21.

What the user can change is in **Settings** (⌘,), which has the Behaviour and Vault sections, plus **Pause updates**. Everything else is a handful of environment variables, StarVault's own small files, and constants in the code. A GitHub token, the editor and the size thresholds are fixed for now ([what isn't built yet](gotchas.md#what-isnt-built-yet)).

## Settings the user can change

The first four are saved in `<data>/settings.json` ([data-model.md](data-model.md#starvaults-data-folder)). The space limit belongs to the vault, so it's in `vault.json`.

| Setting | Where | Default |
|---|---|---|
| Keep updating when the window is closed (`keepRunning`) | The first-close sheet, then Settings | Asked the first time the window is closed with a vault |
| Start StarVault when I log in (`startAtLogin`) | The first-close sheet ("Also start StarVault when I log in"), then Settings | Ticked on the sheet |
| Notifications (`notifications`) | Settings | On |
| Pause updates (`pausedUntil`) | The tray, the Repo menu, the pop-up beside the summary line | Not paused |
| Space limit (`spaceLimitBytes` in `vault.json`) | The welcome screen (**Set a space limit…**, offered when the estimate is over a quarter of the free space), then Settings → Vault | None |

## Environment variables

Read in **every** build, release builds included:

| Variable | Effect | Where |
|---|---|---|
| `STARVAULT_DATA_DIR` | Replaces StarVault's data folder (settings, indexes, git config). Use it to keep experiments away from your real data. The path isn't validated; the shell creates it with mode `0700`. | `core/platform/dirs.go:19`, `vaultservice.go:45`. Tested by `TestDataDirOverride` (`core/platform/platform_test.go:9`). |
| `STARVAULT_GIT` | The git binary to run, instead of the bundled one. It must exist and not be a folder, or there's no git at all (`git.missing`). It must still be git 2.40 or newer. Meant for packagers ([ADR-003](redesign/decisions/ADR-003-git-engine.md)). Until phase 5 bundles git, it's also the only way a release build can open a vault (root README). | `core/gitengine/engine.go:306`, `core/gitengine/engine.go:87` |
| `XDG_DATA_HOME` | On Linux only, the base of the data folder (`$XDG_DATA_HOME/StarVault`) | `core/platform/dirs.go:22` |
| `HTTPS_PROXY`, `HTTP_PROXY`, `ALL_PROXY`, `NO_PROXY` (and lowercase forms) | Passed through to git (`core/gitengine/engine.go:173`). The GitHub client uses Go's default transport, which also reads them (**Inferred**: `core/github/client.go:70` sets no transport). | |
| `SSL_CERT_FILE`, `SSL_CERT_DIR` | Passed through to git | `core/gitengine/engine.go:175` |

Without `STARVAULT_DATA_DIR`, the data folder is `~/Library/Application Support/StarVault` on macOS, `%AppData%\StarVault` on Windows, and `~/.local/share/StarVault` on Linux (`core/platform/dirs.go:12`).

### Development-only overrides

These exist only in development builds, the ones compiled **without** `-tags production` (`overrides_dev.go:1`). In release builds `overrides()` returns nothing and the variables are ignored (`overrides_prod.go`). See [gotchas.md § The production build tag](gotchas.md#the-production-build-tag) for which commands make which build.

| Variable | Effect | Where |
|---|---|---|
| `STARVAULT_GITHUB_API` | The GitHub API base URL instead of `https://api.github.com`, e.g. the fake GitHub's `http://127.0.0.1:<port>` | `overrides_dev.go:41`, `vaultservice.go:54`, `core/github/client.go:63` |
| `STARVAULT_GIT_BASE` | The clone base instead of `https://github.com/`. Repos are cloned and fetched from `<base><owner>/<repo>.git`. Setting it also allows `file://` URLs, so it can point at local fixtures. | `overrides_dev.go:145`, `core/gitengine/dev.go:12`, `core/gitengine/engine.go:76`, `core/gitengine/engine.go:162` |
| `STARVAULT_DISK_MARGIN` | A fixed disk margin instead of max(10 GB, 5%) capped at 50 GB. Accepts `1GB`, `500MB`, `2 TB` or a plain byte count; units are binary (`KB` = 1,024 bytes) and the value must be positive. **A bad value stops the app at startup** with `log.Fatalf`. | `overrides_dev.go:42`, `overrides_dev.go:128`, `core/diskguard/diskguard.go:50` |
| `STARVAULT_DISK_EXTRA` | Adds this much to the disk's real free space, in the same format, so a small disk can allow the fake "20 GB" repo. A bad value stops the app at startup. | `overrides_dev.go:49` |
| `STARVAULT_MOVE_COPY` | `1` makes Move vault copy and verify even on the same volume, where it would otherwise be one rename, so the self-test covers the copy | `overrides_dev.go:63`, `core/vault/move.go` |
| `STARVAULT_TIMESCALE` | Makes time pass faster for the schedules: `60` turns the hourly star check into a minute and the daily check into 24 minutes. It divides `ListEvery`, `CheckEvery`, `CheckJitter`, the gone confirmation and daily probe, and the AIMD step; the reconciler's recheck becomes 30 s ÷ scale, at least 200 ms. A number of at least 1; anything else stops the app at startup. Retry backoff isn't scaled. | `overrides_dev.go:56`, `overrides_dev.go:78` |
| `STARVAULT_VAULT_DIR` | The vault folder the welcome screen offers instead of `~/StarVault`, so trying the app never creates a folder in your home | `overrides_dev.go:74`, `vaultservice.go:116` |
| `STARVAULT_AUTOSTART` | `1` lets a development build really register itself to start at login. Without it, turning start at login on only logs *development build: start at login not registered*, so test runs don't leave login items behind. | `overrides_dev.go:98` |

The self-test reads more (`selftest_dev.go:71`, `selftest_living_dev.go:39`). It also needs `STARVAULT_DATA_DIR`, and refuses to start without it, so it never touches real data:

| Variable | Effect |
|---|---|
| `STARVAULT_SELFTEST` | Turns the self-test on and names its results file. In the real window it types the username, presses Start, waits for the first Safe repo and presses Return, then writes `<name>.json` and `<name>.md` and quits. It exits 1 if a step fails or is over budget. Open is recorded, not performed. |
| `STARVAULT_SELFTEST_VAULT` | The vault folder the welcome screen offers. Required. |
| `STARVAULT_SELFTEST_LOGIN` | The username to type. Default `maya-dev`, the fake GitHub's user. |
| `STARVAULT_FAKE_CONTROL` | The fake GitHub's control URL, printed by `tools/fakegithub`. With it **and** `STARVAULT_TIMESCALE`, the self-test goes on to the living vault: it changes repos upstream through the control URL and checks the app notices and keeps everything, then drives Activity and Switch to GitHub's version in the window. If that passes, it goes on to big and safe ([development.md](development.md#verifying-a-change)). |

When any of them is set, the app logs `development overrides: GitHub API …, git base …, disk margin … bytes, timescale …` (`overrides_dev.go:65`). Development builds also fall back to the git on your `PATH`, and say so on stderr (`core/gitengine/engine.go:325`, `core/gitengine/dev.go:7`).

`tools/fakegithub` prints `STARVAULT_GITHUB_API`, `STARVAULT_GIT_BASE` and `STARVAULT_FAKE_CONTROL` ([development.md](development.md#running-against-the-fake-github)).

One variable belongs to the tests: `STARVAULT_TEST_TRASH=1` lets `TestTrash` put a folder in the **real** system Trash (`core/platform/trash_test.go:12`). Only CI sets it, so test runs never fill your Trash.

### Build and dev-server variables

| Variable | Effect | Where |
|---|---|---|
| `WAILS_VITE_PORT` | The Vite dev server's port, 9245 by default | `Taskfile.yml:7`, `frontend/vite.config.ts:10` |
| `GOOS` | Target platform for `wails3 build`, `package` and `run` | `Taskfile.yml:11` |

## Files StarVault writes

| File | Contents | Notes |
|---|---|---|
| `<data>/settings.json` | `lastVault`, `lastVaultId`, `keepRunning`, `startAtLogin`, `notifications`, `pausedUntil` | Rewritten on every create and open and on every change of a setting. Deleting it brings back the welcome screen and the first-close sheet (**Inferred** from `core/vault/create.go:342`). |
| `<data>/git/config` | `[safe] directory = "<vault>/*"` for the open vault | Rewritten whenever a vault opens, so hand edits are lost (`core/gitengine/engine.go:66`) |
| `<vault>/.starvault/vault.json` | Format, id, creation time, sources, thresholds, space limit, last computer to use it, where it moved to | See [data-model.md](data-model.md#the-vault-folder). The thresholds are recorded but not read back. |
| `<vault>/.starvault/index-snapshot.db`, `<vault>/.starvault/lock` | A copy of the index, written daily and on quit; which computer has the vault open | See [data-model.md](data-model.md#the-vault-folder) |
| `<vault>/<owner>/<repo>/.git/starvault/meta.json` | The sidecar | See [data-model.md](data-model.md#the-vault-folder) |

The prototype's `~/.starvault/config.json` is never read by this code.

## What StarVault takes from your git setup

Almost nothing, on purpose ([system design §3.6](redesign/03-system-design.md#36-git-engine)). Every git call runs with `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL` pointing at StarVault's own file, `GIT_TERMINAL_PROMPT=0`, `LC_ALL=C` and a few more, and with an allowlisted environment: `PATH`, home and temp folders, proxies and certificate paths only (`core/gitengine/engine.go:173`, `core/gitengine/engine.go:177`). `TestEnvironmentIsAllowlisted` checks that other variables don't leak (`core/gitengine/engine_test.go:226`).

The only keys read from your own global git config are `http.proxy`, `http.sslCAInfo`, `http.sslCAPath` and `http.sslBackend`, which are passed on as `-c` overrides (`core/gitengine/engine.go:198`). Everything else, including credential helpers, hooks, `url.*.insteadOf` and LFS filters, is ignored or explicitly overridden (`core/gitengine/engine.go:110`).

## Constants

Every number that depends on an untested assumption lives in `core/domain/tuning.go`, so that checking an assumption later changes a constant, not the design (`core/domain/tuning.go:5`). The assumption ids refer to [assumptions.md](redesign/assumptions.md).

| Constant | Value | Meaning | Assumption |
|---|---|---|---|
| `FullHistoryMaxKB` | 1,048,576 KB (1 GiB) | Largest GitHub `size` kept with full history | S1 |
| `CurrentOnlyMaxKB` | 8 GiB | Largest `size` kept automatically as current version only; above it, the repo waits for an OK | S1 |
| `FullDiskFactor`, `CurrentDiskFactor` | 2.0, 0.6 | GitHub `size` → estimated disk use | S3, S4 |
| `ReserveFactor` | 1.5 | Share of the estimate reserved before a download | S3 |
| `MarginMinBytes`, `MarginMaxBytes`, `MarginFraction` | 10 GiB, 50 GiB, 5% | The disk margin | — |
| `CantUpdateAfter` | 24 h | How long a problem lasts before Can't update | ADR-010 |
| `StartWorkers`, `MaxWorkers`, `AIMDStep` | 4, 8, 5 min | Adaptive concurrency: start at 4, add one every 5 min without a throttle signal, halve on one | G10 |
| `UpdateReserveFraction` | 0.1 | Share of a repo's size an update reserves | S3 |
| `ListEvery` | 1 h | How often each star list is checked | G3 |
| `CheckEvery`, `CheckJitter` | 24 h, ±2 h | The routine check of every kept repo (weekly for archived ones) | G9, G12 |
| `GoneConfirmAfter`, `GoneProbeEvery` | 1 h, 24 h | A second 404 at least this long after the first confirms Gone; gone repos are probed this often | G6 |
| `BreakerMinAbsent`, `BreakerPercent`, `BreakerMaxAbsent` | 5, 5%, 50 | The listing circuit breaker | G2, G3 |
| `ListingReserve` | 5 | API requests kept back from star checks for probes and lookups | G5 |
| `RunawayMinBytes`, `RunawayWindow` | 1 GiB, 24 h | The runaway guard: preserved versions growing by more than max(1 GiB, the repo's size) in 24 h hold the repo | — |
| `OversizeFactor`, `OversizeMinBytes` | 4.0, 1 GiB | A download whose files are more than this many times the estimate (and more than the floor) stops and waits for an OK | S3 |
| `SpaceLimitOfferFraction` | 0.25 | The welcome screen offers a space limit when the estimate is over this share of free space | — |
| `DiskWatchEvery` | 2 s | How often free space is checked while an operation runs | — |
| `SnapshotEvery` | 24 h | How often the vault's copy of the index is written, besides on quit | — |
| `RemovedKeep` | 30 days | How long an ordinary removed repo stays in Removed before it goes to the system Trash | — |
| `VerifyEvery`, `VerifyFullEvery`, `RepackEvery` | 30, 90 and 7 days, each ±10% | The connectivity check, the full check and the repack of each copy | — |
| `LockStaleAfter`, `LockRetry` | 5 min, 1 min | When another computer's lock heartbeat (written every 30 s) counts as abandoned, and how often a vault in use elsewhere is tried again | — |
| `MissingPoll` | 5 s | How often a missing vault is looked for | — |
| `RetryBackoff` | 1 min, 5 min, 15 min, 1 h, 3 h, 6 h | Waits after failures in a row, ±10%; after `CantUpdateAfter`, daily | — |
| `StarsPerPage` | 100 | Star list page size, GitHub's maximum | G2 |
| `TokenOfferStars` | 1,500 | When to offer a token. Unused before phase 4. | G5 |

The thresholds are applied when a repo is first seen, so changing them doesn't reclassify repos already in an index (`core/index/write.go:114`).

### Other fixed values

These live next to the code that uses them:

| Value | Where |
|---|---|
| Reconciler recheck: 30 s. Change-event coalescing: 100 ms. Notifications combined within 2 s. | `core/vault/service.go:164`, `:165`, `:174` |
| At most 2 gone probes at once | `core/vault/probes.go:13` |
| Smallest disk reservation: 1 MiB | `core/vault/reconcile.go:311` |
| Tray refresh: on change (200 ms debounce) and every minute | `shell.go:168` |
| Profile cache: 10 min. HTTP timeout: 30 s. API version header: `2022-11-28`. User-Agent: `StarVault/0.2.0`. | `core/github/client.go`; `vaultservice.go:21` |
| Oldest accepted git: 2.40.0 | `core/gitengine/engine.go:27` |
| git gives up on a transfer slower than 1,000 bytes/s for 60 s | `core/gitengine/engine.go:129` |
| Library page: 200 rows by default, at most 1,000 | `core/index/read.go:77` |
| Index: up to 4 reader connections, 10 s busy timeout | `core/index/db.go:41`, `:66` |
| Window: 1100 × 720, at least 760 × 480. Single-instance id: `com.starvault.app`. | `main.go:48`, `main.go:35` |
| Username lookup waits for a 600 ms pause in typing | `frontend/src/lib/Welcome.svelte:69` |
| Library rows: 28 px, fetched in blocks of 100 | `frontend/src/lib/RepoList.svelte:29` |
| Relative times refresh every 30 s | `frontend/src/lib/clock.svelte.ts:5` |
