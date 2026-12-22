# Principles and conventions

> Verified against commit `5849a1e` (branch `phase-4-breadth`) on 2026-12-22.

Each rule is a claim you can check, followed by how I checked it and the exceptions I found. They describe what the code does today. The reasons behind them are in the [redesign](redesign/03-system-design.md) and its [decision records](redesign/decisions/).

## Architecture

**1. The core doesn't know about Wails.** Nothing under `core/` imports Wails, so all of it can be tested with `go test` alone.
*Checked:* `go list -deps ./core/... | grep -c wailsapp` prints `0` (**Ran**).

**2. The shell holds no logic of its own.** Every method of `VaultService` passes its arguments to `vault.Service` and turns a `*domain.Problem` into the error Wails sends (`fail`, `vaultservice.go:147`).
*Exceptions:* the parts that need Wails or are too small to move: `ChooseFolder` opens the native dialog and starts it at the nearest folder that exists (`vaultservice.go:194`); `OpenOnGitHub` checks the name and opens the browser (`vaultservice.go:448`); `DefaultFolder` calls `platform` directly (`vaultservice.go:173`); `SaveActivity` opens the save dialog, `OpenTokenPage` opens GitHub's token page, and `Readme` hands a repo's README to the server of its frame (`core/readme`); `ReportError` logs (`vaultservice.go:646`). The shell (`shell.go`, `menu.go`) owns what only exists natively: the tray and its line, the close button and the first-close choice, start at login and sending notifications. What to notify and when stays in the core (`core/vault/notify.go`), and the tray's line mirrors the window's summary.

**3. Side effects go through interfaces.** `vault.Service` reaches GitHub, git, the disk and other apps only through the `GitHub`, `Git`, `Disk`, `Opener`, `Notifier` and `SecretStore` interfaces and a `Now` function (`core/vault/service.go`). The tests swap in the fake GitHub, fixture repos and a fake disk.
*Exception:* plain file operations in the vault folder (`vault.json`, renames out of staging, reading sidecars) use `os` directly; the tests run them against temp folders.

**4. `domain` and `query` do no I/O.** They're pure functions over values.
*Checked:* `core/domain` imports only `fmt strconv strings time unicode`, and `core/query` only `fmt strconv strings time unicode` (**Ran**: `go list -f '{{.Imports}}'`).

**5. Only `index` talks to SQL.**
*Checked:* `sql.Open` appears only in `core/index`: `db.go`, `readmes.go` and `readonly.go` (**Ran**).

**6. The window talks to Go only through `api.ts`.** Every call goes through the `VS` re-export, and problems are read with `asProblem` (`frontend/src/lib/api.ts:1`).
*Exceptions:* other files import the generated *types and enums* directly, which makes no call. `frontend/src/lib/platform.ts:3` uses the Wails runtime's `System` to tell macOS from the rest.

## Data

**7. Status is never stored.** It's derived from facts every time, in Go by `DeriveStatus` (`core/domain/status.go:57`) and in SQL by `statusSQL` (`core/index/status.go:17`).
*Checked:* the schema has no status column (**Ran**: `grep -i status core/index/migrations/*.sql` finds nothing). `TestStatusSQLMatchesDerive` keeps the two versions equal (`core/index/index_test.go:104`).

**8. A repo is identified by its GitHub id.** `repos.github_id` is unique (`core/index/migrations/0001_init.sql:24`), upserts match on it (`core/index/write.go:391`), adoption matches a folder's sidecar on it (`core/vault/executor.go:141`), and a gone repo comes back only if the **same id** is served again (`core/vault/probes.go:77`). Names are only for display and folders, so a rename doesn't create a second repo.

**9. One writer, and the revision moves with every visible change.** The index has one write connection and up to four read-only ones (`core/index/db.go:61`). Every write goes through `db.write`, which bumps the revision in the same transaction when something changed (`core/index/db.go:185`). The window refetches when the revision moves, and keeps no copy of its own.

**10. The window gets lists as `[]`, never null.** See [gotchas.md](gotchas.md#lists-must-reach-the-window-as--never-null). Every problem is built with `domain.NewProblem`, which sets `Actions` to `[]` (`core/domain/problem.go:100`).

**11. Thresholds and tuning live in one file.** Every number that rests on an untested assumption is in `core/domain/tuning.go` ([configuration.md](configuration.md#constants)).
*Exceptions:* timings and limits that rest on no assumption sit next to their code ([configuration.md § Other fixed values](configuration.md#other-fixed-values)).

## Safety

**12. Nothing is deleted unless the user asked, and nothing StarVault held is lost.** A download happens in `.starvault/staging/<github id>` and is renamed into place only when complete. An update preserves every tip upstream rewrote, deleted or moved before it moves or deletes StarVault's own ref, in the same transaction, and fails closed if it can't (`core/gitengine/update.go:335`). A gone repo is preserved before it's marked gone. git's gc is off. These are the only ways anything else leaves the vault folder:

| What | When | Where |
|---|---|---|
| A removed repo's files | The user chose Delete permanently, or Empty removed (which skips irreplaceable repos) | `purge` (`core/vault/remove.go:384`), only inside `.starvault/removed/<github id>` |
| A removed repo's files, to the system Trash | 30 days after Remove, never for an irreplaceable repo | `trashOld` (`core/vault/remove.go:402`) |
| The old folder of a vault that moved | Every repo was copied and verified, the new `vault.json` was read back, and StarVault reopened there. Anything that changed after it was copied stays. | `deleteOld` (`core/vault/move.go`) |
| A move's destination | The move was cancelled or failed, and the folder carries this vault's marker | `removeDestination` (`core/vault/move.go`) |
| An opened preserved version's folder | The user pressed Close, or removed its repo. If its files were changed it asks first, or refuses. The version itself stays preserved. | `setAside` (`core/vault/opened.go`) |
| A pack that a repack replaced | Every object in it is in a new pack | `Repair`, `Maintain` (`core/gitengine/verify.go`) |

*Checked:* outside tests, `os.RemoveAll` is called only for the rows above and for staging folders (`core/vault/create.go`, `core/vault/executor.go`, `core/gitengine/verify.go`'s scratch repository) and a repo folder a move had half copied (**Ran**: `grep -rn RemoveAll core`). Other `os.Remove` calls take away empty folders, temporary files, or an index this run had just created. Ref deletions in `update.go` are the authoritative ref after its preserved copy is created, current-version-only repos (which never preserve, by design), and the plain-git copies (`refs/remotes/origin/*`, and tags upstream deleted). The soak checks that every commit seen in a vault's refs stays reachable (`tools/soak`), with repacks and checks running.

**12a. The user's own work in a folder is never overwritten.** The working folder moves only if HEAD is StarVault's branch, the folder has no changes or commits of the user's, there's no `index.lock`, and the move is a fast-forward (`core/gitengine/update.go:566`). A rewrite upstream never moves it; the user chooses **Switch to GitHub's version**, which refuses if the folder has changes.
That includes work done while the vault is moving: a repo that changed after it was copied is copied again, or left in the old folder.
*Checked:* `TestFolderContract` (`core/gitengine/update_test.go`), `TestMoveKeepsChangesMadeMeanwhile` and `TestMoveNeverDeletesWhatChanged` (`core/vault/move_test.go`).

**13. git runs hardened.** Every git command is built by `Engine.command` (`core/gitengine/engine.go:232`), with StarVault's own global config, no system config, no terminal prompts, no hooks, an allowlisted environment and `-c` overrides that disable risky features (`core/gitengine/engine.go:111`, `:174`, `:178`). `TestHardeningOverridesRepoConfig`, `TestEnvironmentIsAllowlisted` and, for updates, `TestHostileConfigDuringUpdate` check it (`core/gitengine/engine_test.go`, `update_test.go`).
*Exception:* `userTransportSettings` runs `git config --global --get` with your full environment, once per key, to read your proxy and certificate settings (`core/gitengine/engine.go:206`). That's the one place your git config is read.

**14. Release builds can't be redirected.** The GitHub and git overrides and the system-git fallback exist only in `!production` files ([gotchas.md](gotchas.md#the-production-build-tag)).

**15. Other apps come from a closed list.** `platform.Open` only runs an editor or terminal from its fixed tables, or the system opener, only on an absolute path, and without a shell (`core/platform/openers.go`). The window sends an id.
*Exception:* the user's own command from Settings → Opening. It's split into words when it's saved, its program must exist, and it runs as those words with `{path}` replaced, never through a shell (`core/platform/command.go`).

**15a. The GitHub token stays in the core.** Only `core/github` holds it, for `api.github.com` alone. git, the window, the logs, the diagnostics and every file StarVault writes do without it.
*Checked:* the token tests in `core/github/token_test.go` and `core/vault/token_test.go`, and `core/applog`'s for what reaches the log.

**15b. A README can't reach the app.** It's sanitised with an allowlist and shown in a frame with no scripts and no origin, under its own content policy ([key-flows.md § 22](key-flows.md#22-the-readme-and-its-words-in-find)).
*Checked:* the corpus in `core/readme/testdata/attacks.md`, and a check in the real webview (`tools/wailscheck/readme.go`).

## Errors

**16. Failures are Problems, not strings.** Anything the user may see is a `*domain.Problem` with a code, a scope, one plain sentence, a cleaned technical detail and a retry hint (`core/domain/problem.go:89`). The window shows `sentence`, and `detail` only inside a collapsed details element (`frontend/src/lib/VaultProblem.svelte:38`).
*Exceptions:* `gitengine` returns Go errors, which `classify` turns into problems (`core/gitengine/clone.go:269`). Internal errors become `domain.Internal`, and the shell logs them (`vaultservice.go:147`).

**17. Return problems through `fail`.** A nil `*domain.Problem` stored in an `error` isn't nil, so the shell converts with `fail` and never returns a typed nil (`vaultservice.go:147`).

## Conventions

- **Go:** one package per concern under `core/`. Tests sit beside the code and use the fakes in `core/testsupport`. Times are stored as fixed-width UTC text (`core/index/db.go:162`).
- **Frontend:** Svelte 5 runes, Tailwind 4. The status words, glyphs and sentences are defined once, in `frontend/src/lib/status.ts`, and sizes are formatted the same way as Go (`frontend/src/lib/format.ts:14`).
- **Words:** the user-facing words are fixed ([glossary.md](glossary.md)). Use "current version only", never "shallow clone", in anything the user reads.
- **Commits:** `[type]: summary`, for example `[feat]: …`, `[fix]: …`, `[docs]: …`, `[build]: …` (from `git log`).
