# Configuration

> Verified against commit `d915266` (branch `phase-1-first-minute`) on 2026-12-11.

Phase 1 has **no settings screen and no settings file to edit**. What can change is a handful of environment variables, StarVault's own small files, and constants in the code. A GitHub token, the number of downloads, the editor and the size thresholds are all fixed for now ([what phase 1 leaves out](gotchas.md#what-phase-1-leaves-out)).

## Environment variables

Read in **every** build, release builds included:

| Variable | Effect | Where |
|---|---|---|
| `STARVAULT_DATA_DIR` | Replaces StarVault's data folder (settings, indexes, git config). Use it to keep experiments away from your real data. The path isn't validated; the shell creates it with mode `0700`. | `core/platform/dirs.go:19`, `vaultservice.go:48`. Tested by `TestDataDirOverride` (`core/platform/platform_test.go:9`). |
| `STARVAULT_GIT` | The git binary to run, instead of the bundled one. It must exist and not be a folder, or there's no git at all (`git.missing`). It must still be git 2.40 or newer. Meant for packagers ([ADR-003](redesign/decisions/ADR-003-git-engine.md)). Until phase 5 bundles git, it's also the only way a release build can open a vault (root README). | `core/gitengine/engine.go:306`, `core/gitengine/engine.go:87` |
| `XDG_DATA_HOME` | On Linux only, the base of the data folder (`$XDG_DATA_HOME/StarVault`) | `core/platform/dirs.go:22` |
| `HTTPS_PROXY`, `HTTP_PROXY`, `ALL_PROXY`, `NO_PROXY` (and lowercase forms) | Passed through to git (`core/gitengine/engine.go:173`). The GitHub client uses Go's default transport, which also reads them (**Inferred**: `core/github/client.go:70` sets no transport). | |
| `SSL_CERT_FILE`, `SSL_CERT_DIR` | Passed through to git | `core/gitengine/engine.go:175` |

Without `STARVAULT_DATA_DIR`, the data folder is `~/Library/Application Support/StarVault` on macOS, `%AppData%\StarVault` on Windows, and `~/.local/share/StarVault` on Linux (`core/platform/dirs.go:12`).

### Development-only overrides

These exist only in development builds, the ones compiled **without** `-tags production` (`overrides_dev.go:1`). In release builds `overrides()` returns nothing and the variables are ignored (`overrides_prod.go:16`). See [gotchas.md § The production build tag](gotchas.md#the-production-build-tag) for which commands make which build.

| Variable | Effect | Where |
|---|---|---|
| `STARVAULT_GITHUB_API` | The GitHub API base URL instead of `https://api.github.com`, e.g. the fake GitHub's `http://127.0.0.1:<port>` | `overrides_dev.go:27`, `vaultservice.go:52`, `core/github/client.go:63` |
| `STARVAULT_GIT_BASE` | The clone base instead of `https://github.com/`. Repos are cloned from `<base><owner>/<repo>.git`. Setting it also allows `file://` URLs, so it can point at local fixtures. | `overrides_dev.go:69`, `core/gitengine/dev.go:12`, `core/gitengine/engine.go:76`, `core/gitengine/engine.go:162` |
| `STARVAULT_DISK_MARGIN` | A fixed disk margin instead of max(10 GB, 5%) capped at 50 GB. Accepts `1GB`, `500MB`, `2 TB` or a plain byte count; units are binary (`KB` = 1,024 bytes) and the value must be positive. **A bad value stops the app at startup** with `log.Fatalf`. | `overrides_dev.go:28`, `overrides_dev.go:50`, `core/diskguard/diskguard.go:50` |

The self-test reads three more (`selftest_dev.go:29`). It also needs `STARVAULT_DATA_DIR`, and refuses to start without it, so it never touches real data:

| Variable | Effect |
|---|---|
| `STARVAULT_SELFTEST` | Turns the self-test on and names its results file. In the real window it types the username, presses Start, waits for the first Safe repo and presses Return, then writes `<name>.json` and `<name>.md` and quits. It exits 1 if a step fails or is over budget. Open is recorded, not performed. |
| `STARVAULT_SELFTEST_VAULT` | The vault folder the welcome screen offers. Required. |
| `STARVAULT_SELFTEST_LOGIN` | The username to type. Default `maya-dev`, the fake GitHub's user. |

When any of them is set, the app logs `development overrides: GitHub API …, git base …, disk margin … bytes` (`overrides_dev.go:35`). Development builds also fall back to the git on your `PATH`, and say so on stderr (`core/gitengine/engine.go:325`, `core/gitengine/dev.go:7`).

`tools/fakegithub` prints the first two values to use ([development.md](development.md#running-against-the-fake-github)).

### Build and dev-server variables

| Variable | Effect | Where |
|---|---|---|
| `WAILS_VITE_PORT` | The Vite dev server's port, 9245 by default | `Taskfile.yml:7`, `frontend/vite.config.ts:10` |
| `GOOS` | Target platform for `wails3 build`, `package` and `run` | `Taskfile.yml:11` |

## Files StarVault writes

| File | Contents | Notes |
|---|---|---|
| `<data>/settings.json` | `{"lastVault": "<absolute path>"}` | The only setting. Rewritten on every create and open. Deleting it brings back the welcome screen (**Inferred** from `core/vault/create.go:245`). |
| `<data>/git/config` | `[safe] directory = "<vault>/*"` for the open vault | Rewritten whenever a vault opens, so hand edits are lost (`core/gitengine/engine.go:66`) |
| `<vault>/.starvault/vault.json` | Format, id, creation time, sources, thresholds | See [data-model.md](data-model.md#the-vault-folder). The thresholds are recorded but not read back. |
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
| `DownloadWorkers` | 4 | Concurrent downloads (adaptive concurrency is phase 2) | G10 |
| `StarsPerPage` | 100 | Star list page size, GitHub's maximum | G2 |
| `TokenOfferStars` | 1,500 | When to offer a token. Unused in phase 1. | G5 |

The thresholds are applied when a repo is first seen, so changing them doesn't reclassify repos already in an index (`core/index/write.go:114`).

### Other fixed values

These live next to the code that uses them:

| Value | Where |
|---|---|
| Scheduler recheck: 30 s. Change-event coalescing: 100 ms. Event queue: 256. | `core/vault/service.go:87`, `:90`, `:96` |
| Retry backoff after a failed download: 1 min, 5 min, 30 min, 2 h, 6 h, then 24 h | `core/vault/scheduler.go:21` |
| Smallest disk reservation: 1 MiB | `core/vault/scheduler.go:69` |
| Profile cache: 10 min. HTTP timeout: 30 s. API version header: `2022-11-28`. User-Agent: `StarVault/0.2.0`. | `core/github/client.go:87`, `:70`, `:242`; `vaultservice.go:20` |
| Oldest accepted git: 2.40.0 | `core/gitengine/engine.go:27` |
| git gives up on a transfer slower than 1,000 bytes/s for 60 s | `core/gitengine/engine.go:129` |
| Library page: 200 rows by default, at most 1,000 | `core/index/read.go:77` |
| Index: up to 4 reader connections, 10 s busy timeout | `core/index/db.go:40`, `:55` |
| Window: 1100 × 720, at least 760 × 480. Single-instance id: `com.starvault.app`. | `main.go:43`, `main.go:32` |
| Username lookup waits for a 600 ms pause in typing | `frontend/src/lib/Welcome.svelte:69` |
| Library rows: 28 px, fetched in blocks of 100 | `frontend/src/lib/RepoList.svelte:27` |
| Relative times refresh every 30 s | `frontend/src/lib/clock.svelte.ts:5` |
