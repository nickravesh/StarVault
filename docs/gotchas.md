# Gotchas

> Verified against commit `5849a1e` (branch `phase-4-breadth`) on 2026-12-22. **Ran**, **Inferred** and **Not verified** are explained in [README § Evidence](README.md#evidence). The latent issues at the end are for a later change.

## Bindings are classes, not interfaces

The TypeScript bindings are generated with `wails3 generate bindings … -ts`, **without `-i`** (`build/Taskfile.yml:191`). The comment above the command says why: the core sends empty lists, never null, and the window relies on the non-null list types.

With classes, every model has a `createFrom` that the generated method wrappers and the typed events call. It turns a missing or null array into `[]`. **Ran**: generated the bindings and read them; `Problem` is a class whose `actions` defaults to `[]`, and events are typed through `Change.createFrom`. With `-i` the models become plain interfaces, nothing is converted, and a null would reach the window's code as is (**Inferred**).

The bindings live in `frontend/bindings/`, which is gitignored (`.gitignore:47`). Regenerate them after changing anything bound (`wails3 task common:generate:bindings`) and don't commit them.

## Lists must reach the window as `[]`, never null

A nil Go slice becomes JSON `null`. The core avoids that:

- `domain.NewProblem` sets `Actions: []string{}` (`core/domain/problem.go:99`);
- `ListRepos` turns a nil notes list into an empty one (`core/index/read.go:125`), and `TestUpsertStars` checks it (`core/index/index_test.go:79`).

The class bindings above are a second safety net, but only for method results and events. **A rejection's `cause` isn't converted**: `asProblem` returns it as it arrives (`frontend/src/lib/api.ts:13`). So a `*domain.Problem` built as a literal, without `NewProblem`, would reach the window with `actions: null`. Build every problem with `domain.NewProblem` (`core/domain/problem.go:100`), which sets `actions` to `[]`; all of `core` does. Nothing reads `actions` in the window yet (**Ran**: searched `frontend/src`; the only use is `asProblem`'s own fallback at `frontend/src/lib/api.ts:25`).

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
| `overrides_dev.go`: reads `STARVAULT_GITHUB_API`, `STARVAULT_GIT_BASE`, `STARVAULT_DISK_MARGIN`, `STARVAULT_TIMESCALE`, `STARVAULT_VAULT_DIR`; start at login only logs unless `STARVAULT_AUTOSTART=1`; the GitHub token stays in memory | `overrides_prod.go`: returns nothing, start at login uses Wails' `AutostartManager`, and the token goes to the system's secret store |
| `selftest_dev.go`, `selftest_living_dev.go`, `selftest_safe_dev.go`, `selftest_breadth_dev.go`: the self-test | `selftest_prod.go`: no self-test |
| `core/gitengine/dev.go`: `allowSystemGit = true`, `UseDevBase` (which also allows `file://`) | `core/gitengine/prod.go`: `allowSystemGit = false` |

Two consequences:

- `go vet ./...` and `go test ./...` only compile the development files. A mistake in a `production` file shows up in the production test and in `wails3 build`, which CI runs (`.github/workflows/ci.yml`).
- A release build can't be pointed at another GitHub or at local fixtures, on purpose. Anything that lets it be is a security bug.

## Release builds never use the system git

`resolveGit` looks for git in this order (`core/gitengine/engine.go:316`):

1. `STARVAULT_GIT`, in every build. It must exist and not be a folder.
2. A git bundled next to the app (`core/gitengine/engine.go:304`): on macOS `../Resources/git/bin/git` or `git/bin/git` beside the binary; on Windows `git\cmd\git.exe` or `git\bin\git.exe`; on Linux `git/bin/git` or `../lib/starvault/git/bin/git`.
3. The git on your `PATH`, **development builds only**, with a warning on stderr (`core/gitengine/engine.go:336`).
4. Otherwise `ErrNoGit`.

This is deliberate: StarVault's safety depends on a git version and setup it controls ([ADR-003](redesign/decisions/ADR-003-git-engine.md)), and `TestReleaseBuildRefusesSystemGit` checks it (`core/gitengine/prod_test.go:11`).

No git is bundled yet; packaging with a bundled git is phase 5 ([roadmap](redesign/04-roadmap.md#2-roadmap)). So a release build from this branch **can't create or open a vault** unless `STARVAULT_GIT` is set. Creating one writes `vault.json` and `settings.json` and then fails in `start` with *StarVault couldn't start its git.* (`core/vault/create.go:615`), and every later launch shows that problem for the last vault (**Inferred** from the code; not run). To try a release build anyway:

```bash
STARVAULT_GIT="$(command -v git)" ./bin/starvault
```

(**Not verified**.)

## What isn't built yet

Phases 1 to 4 are built ([roadmap](redesign/04-roadmap.md#2-roadmap)): the first minute (welcome, a streaming star list, smallest-first downloads, derived status, Open and Show in Finder, the summary line) and the living vault (hourly star checks, updates with fetch, promote and preserve, the working-folder contract, the disappearance rules and Gone from GitHub, the runaway guard, Activity, notifications, the tray, the first-close sheet, start at login, Pause, and adaptive concurrency), and big and safe (Allow and Get full history, the space limit, the disk watch, Remove, Restore and the Trash, the snapshot and Rebuild index, the vault lock, a missing drive, Move vault, checks and repair, and the cloud-folder warning), and breadth (several profiles, Add repos, the GitHub token, bulk actions and context menus, the README and its words in Find, opened versions, all of Settings, the log and diagnostics, and the command line).

Not built yet:

| Phase | Missing |
|---|---|
| 5. For other people | Holding big downloads back on battery or metered networks (moved from phase 3), the live run against real GitHub and the dogfood week, packaging with a bundled git and the command line on the `PATH`, signing, auto-update, the full accessibility audit |
| Later | Git LFS content, wikis, release assets, private repos, star lists as a source |

## Other traps

- **`go test ./...` fails on a fresh checkout.** The root package embeds `frontend/dist` (`main.go:13`), which only exists after `npm run build`. Test the core with `go test ./core/... ./tools/...` ([development.md](development.md#verifying-a-change)).
- **The window's list lags the summary by one fetch.** A change event refreshes the summary first, and the summary's new revision then makes the list refetch its rows. Code that reacts to the summary and then looks in the list sees the old rows. The first-run hint once did, and selected a repo it couldn't scroll to (CI caught it on Windows). Compare revisions: every page carries the one it was read at (`onpage` in `RepoList.svelte`), and a late, older page never replaces newer rows.
- **The library selects its columns for one page of ids.** `orderedIDs` (`core/index/selection.go:86`) works out every id of a query in order and keeps that list per revision; `ListRepos` selects the columns for one slice of it. Add a new list column to `ListRepos`, not to `orderedIDs`, which runs over the whole library. The list is shared, so never change it. `TestPagesMatchOneBigPage` checks every sort.
- **`go test -race ./core/vault/` needs a longer timeout.** About 2 min per run, so it's near Go's 10-minute default with `-count` above 1, or on a slow machine. Pass `-timeout 20m`.
- **Under `-race` on macOS, starting git can crash by itself.** Now and then a child forked to start git crashes before git runs, inside the race detector (`__tsan::TraceSwitchPartImpl`, *crashed on child side of fork pre-exec* in `~/Library/Logs/DiagnosticReports/vault.test-*.ips`). A test then fails with `signal: segmentation fault`, or times out because an update has to be retried. No `DATA RACE` is printed. Check the crash report, then run the failed test again; if it isn't this crash, it's a real failure.
- **A race run that times out can leave a process behind.** On macOS, once in about six race runs, a child forked to start git hung before git ran: the stack ends in `syscall.forkExec` → `syscall.readlen`. The test then timed out, and the orphaned child kept spinning a CPU core, still named `vault.test`, with its parent gone (ppid 1). After a timeout, look for one with `ps -axo pid,ppid,command | grep '[.]test '` and stop it by pid. Its temp folder (`$TMPDIR/Test…`) also stays, because a timeout skips cleanup.
- **An Activity line comes just after the change it's about.** A test that waits for a repo's new state and then looks in Activity at once can miss it, above all under `-race`. Use `noted` (`core/vault/living_test.go`), which gives the line a moment.
- **Don't ask Wails which system it is while the page starts.** On macOS, Wails tells the page once it has finished loading, so on a slow start `System.IsMac()` answers no without an error. `isMac` did, and every ⌘ shortcut handled by the page was ignored for as long as the window lived. It now asks the webview (`frontend/src/lib/platform.ts`).
- **On Windows, Wails doesn't hear of requests from a frame that has no origin.** It uses WebView2's older request filter, which Microsoft calls deprecated because it "does not behave as expected for iframes", and so does the newest Wails (checked 2026-12-22). A click on a README link did nothing, without an error. So on Windows only, the README's frame has the app's origin, and still no scripts (`frontend/src/lib/Readme.svelte`). Never add `allow-scripts` to it: together they'd let a README act as the app.
- **On Windows, a console program needs a console of its own.** `os/exec` always hands a program its own input and output, and a shell with empty input ends at once, so no window opens. `startConsole` calls `CreateProcess` itself (`core/platform/terminals_windows.go`).
- **The size limits apply to repos without a copy.** A repo's history is decided when it's first seen. Settings → Advanced also reclassifies repos that aren't downloaded and that the user hasn't decided about, never copies. The rule exists twice, in Go (`HistoryLimits.Classify`) and in SQL (`Repolicy`); `TestRepolicyMatchesClassify` compares them.
- **Sizes are shown in decimal units, the limits are binary.** `humanBytes` and the window's `bytes()` divide by 1,000 (`core/vault/queries.go:204`, `frontend/src/lib/format.ts:14`), while the constants are GiB. So the 1 GiB full-history limit reads as "1.1 GB", the 10 GiB margin floor as "11 GB" and the 50 GiB cap as "54 GB".
- **The status SQL has exactly one `?`.** `statusSQL` is pasted into queries by text replacement (`core/index/status.go:17`, `core/index/read.go:107`). Change it and `DeriveStatus` together; `TestStatusSQLMatchesDerive` compares them on all 576 combinations (`core/index/index_test.go:104`).
- **Forgetting the revision.** The window refetches only when `vault:change` brings a new revision. A write that changes what the user sees must go through `db.write` and return `changed = true`, which bumps the revision in the same transaction (`core/index/db.go:185`; [data-model.md](data-model.md#meta-0001_initsql4)). Otherwise the screen goes stale. Activity counts as visible: `AddActivity` bumps it.
- **"Updating" doesn't mean "downloading".** A routine update makes a kept repo Updating for a moment. Anything that says "downloading" (the summary line, the tray) must use `Counts.toDownload`, repos with no copy yet, or it flickers every time a check runs.
- **Promotion only after a fetch that succeeded.** A fetch that fails early leaves `refs/starvault/incoming/` stale or empty; promoting from it would read as deleted branches. Don't "simplify" `Update` to promote regardless ([system design §11](redesign/03-system-design.md#11-where-phase-2-differs-from-this-design)).
- **`git fetch --refetch` can't repair a damaged copy.** git reads the damaged object it already holds and fails. `Repair` fetches into a clean scratch repository and moves the pack in (`core/gitengine/verify.go:110`).
- **An update that succeeds doesn't mean the copy is intact.** It clears the problem columns, so damage has its own column, `repos.damaged`. Only a check or a new download clears it.
- **A missing vault looks like every folder was deleted.** Before anything concludes that a folder is gone or an object is damaged, it asks `present()`, which reads `vault.json` and compares the id (`core/vault/remove.go:440`). Do the same in new code that reads the vault folder.
- **Changing commands start with `writableVault()`**, not `vault()`, so they're refused while the vault is missing, moving or in use elsewhere (`core/vault/lock.go:163`).
- **Files change while the vault moves.** Repos stay usable during a copy. Never delete anything from the old folder without comparing its signature first (`deleteOld`, `core/vault/move.go`).
- **Windows can't rename a folder that's open, or has an open file in it.** `os.OpenRoot` counts, so StarVault reading a README is enough. Move a repo's folder with `platform.Rename`, which tries again for about 2.5 s, not `os.Rename` (`core/platform/rename_windows.go`). A same-volume move lets go of the vault lock before the rename, and Remove or Restore may refuse with *If a file in it is open in another app, close it and try again.*
- **Windows treats read-only files differently, and git's packs and objects are read-only.** It won't rename over a read-only file, and won't recycle a folder that holds one. `Repair` and `platform.Trash` clear the mark first. macOS and Linux don't mind either, so only Windows CI catches this.
- **Preserve before marking gone.** `probe` writes the `repoGone` preserved refs before the index says Gone, so a crash in between can't leave a gone repo without them (`core/vault/probes.go:77`). Keep that order.
- **A bad `STARVAULT_DISK_MARGIN` or `STARVAULT_TIMESCALE` stops the app** with `log.Fatalf` before the window opens (`overrides_dev.go:43`, `:57`).
- **`STARVAULT_TIMESCALE` doesn't scale retry backoff**, so a failing repo still waits a real minute, then five, and so on. It also doesn't scale the API's rate-limit reset.
- **Dev and release share a single-instance id** (`com.starvault.app`, `main.go:39`), so a dev run while another StarVault is open brings that one forward instead of starting (**Inferred**).
- **Closing the window doesn't quit** once there's a vault: the first time it asks, then it hides (or minimises on Linux without a tray host). Quit with ⌘Q or Quit StarVault. Wails closes every window while shutting down, which fires the close hook again, so the shell sets a "quitting" flag in `OnShutdown` first (`shell.go:72`). Keep that, or quitting from the tray turns into hiding.
- **The default Wails app menu binds ⌘R to Reload**, which would reload the page instead of Update now. StarVault sets its own menu (`menu.go:24`); a menu change that drops it brings Reload back.
- **A file name in a SQLite address needs escaping.** `file:` addresses end at `?` or `#`, and a user's folder can hold either. Use `uriPath` (`core/index`) for every one.
- **`return st, c.call(&st)` returns the old `st`.** Go doesn't say whether `st` is read before or after the call that fills it. Call first, then return.
- **A nearly full disk breaks test runs in confusing ways.** Fixture repos and vaults take a few hundred MB per run, and git's messages rarely name the disk. Check `df -h` first when many unrelated tests fail.
- **Opened versions are worktrees, and git keeps absolute paths in them.** Anything that moves a repo's folder or the vault must be followed by `checkOpened`, which relinks them. On Windows a file open in one stops its folder from being moved.
- **Queries about "now" must skip profiles no longer followed.** Their memberships stay in the index. Use `followedSQL` (`core/index/read.go`), not `left_at IS NULL` alone.
- **The command line's JSON is a promise.** Scripts read the shapes in `core/cli/json.go`. Add fields, never rename or remove them.
- **An index from an older version can't be read by the command line.** It opens the index read-only, so it can't migrate it; it says to open StarVault once (`index.older`).
- **Windows and Linux windows show no menu bar** (Wails only shows the app menu there with `UseApplicationMenu`). The window handles ⌘/Ctrl+R, ⇧R, Y and , itself, so the shortcuts work everywhere.

## Notifications need an app bundle on macOS

macOS sends notifications only for an app with a bundle identifier. A bare binary (`go build`, `wails3 dev`'s binary) can't: the service fails to start, and StarVault logs it and carries on (`shell.go:288`). To see real notifications on macOS, run the app from a `.app` bundle. The first notification asks the OS for permission, which shows a system prompt; development runs can turn notifications off in Settings, or with `"notifications": false` in a throwaway `settings.json`, to avoid it. The self-test records notifications instead of sending them.

## Changing the fake GitHub from a test

`FakeGitHub.Change(fn)` runs `fn` with the fake's lock held. **Calling another `FakeGitHub` method inside `fn` deadlocks** (they take the same lock): look the repo up with `Repo(id)` first, then change it inside `fn`. `World` (`core/testsupport/world.go`) changes the API and the git fixtures together and gets this right; prefer it.

## Latent issues

Phase 3 ended the hold that could never be allowed. What's left:

| Issue | Where | Effect |
|---|---|---|
| A release build has no git | [above](#release-builds-never-use-the-system-git) | It can't open a vault without `STARVAULT_GIT` until phase 5 bundles one (**Inferred**) |
| A move doesn't repair the user's own git worktrees | `core/vault/move.go` | `git worktree` folders the user made from a vault repo keep the old path after Move vault; `git worktree repair` in the repo fixes them. StarVault relinks the ones it makes itself for opened versions. |
| Only macOS's Terminal was tried by hand | `core/platform/terminals*.go` | The other terminals start with the arguments their documentation gives (**Inferred**) |
| A full disk during checkout reads as `git.failed` | `core/gitengine/clone.go` | git says *unable to write file* without naming the disk, so the sentence is a general one. It's tried again by itself, and the disk margin normally stops the download first. |
| The iCloud Desktop & Documents warning is a guess | `core/platform/folderkind.go` | It assumes iCloud Drive holds an entry for each synced folder. Not checked on a Mac with that setting on; if it's wrong, there's no warning. |
| No network-change hook | `core/vault/reconcile.go` | After an offline spell, work resumes on the next 30 s pass (or at once after sleep), not the moment the network returns |
| A forked git child can hang before git runs | `cmd.Start` in `runWithProgress`, which clones and fetches use (`core/gitengine/clone.go:188`), and every other git start | Seen once, under the race detector on macOS: a child forked for `git clone` hung on a lock before running git (one thread, working directory already the staging folder). `Start` waits for the child to run git, and a context can't cancel it, so that download hung and the test timed out. Never seen without `-race`, and the crash above is in the same place, so the race detector is the likely cause. If it happened in the app, that one operation would wait until quit. |
