# Glossary

> Verified against commit `d915266` (branch `phase-1-first-minute`) on 2026-12-11. The words the user sees are fixed and the same everywhere ([system design §2](redesign/03-system-design.md)); this list adds the terms the code uses.

## Words the user sees

| Term | Meaning | In code |
|---|---|---|
| **Vault** | The folder that holds the repos, `~/StarVault` by default. One vault is open at a time. | `vault.Service`, `openVault` (`core/vault/service.go`), `<vault>/.starvault/vault.json` |
| **Safe** | A copy exists and nothing is wrong. Gone from GitHub repos also count as safe in the summary line. | `domain.StatusSafe` (`core/domain/status.go:14`) |
| **Updating** | Being downloaded, or with no copy yet: waiting its turn, or retrying after a failure less than 24 hours old | `domain.StatusUpdating` |
| **Needs your OK** | Held: too big to download without asking, or no room on the disk yet | `domain.StatusNeedsOK` |
| **Can't update** | Its current problem started more than 24 hours ago | `domain.StatusCantUpdate`, `CantUpdateAfter` (`core/domain/tuning.go`) |
| **Gone from GitHub** | GitHub no longer has it, or blocks it. Never set in phase 1. | `domain.StatusGone` |
| **Full history** | Every commit, as an ordinary clone. Repos up to 1 GiB on GitHub. | `domain.HistoryFull` |
| **Current version only** | Today's files without earlier commits (`--depth 1 --single-branch`). Repos from 1 to 8 GiB. | `domain.HistoryCurrent` |
| **Summary line** | The one sentence above the library that changes with the situation, such as "Finding your stars…" | `summaryLine` (`frontend/src/lib/summary.ts:11`) |
| **Find** | The search box. Plain words search names, descriptions, topics and language; keys such as `is:`, `lang:`, `owner:` and `size:` filter (`core/query/query.go:40`). | `core/query`, [data-model.md](data-model.md#find) |
| **Estimate** | The welcome screen's guess of how much space the stars will take, and how it splits by history | `vault.Estimate` (`core/vault/estimate.go:103`), `domain.SpaceBreakdown` |
| **Opener** | An app that can open a repo folder: VS Code, Cursor, Zed or Sublime Text, else the file manager | `core/platform/openers.go:25` |

The status words are derived, never stored: see [data-model.md § Derived status](data-model.md#derived-status).

## Terms in the code

| Term | Meaning | In code |
|---|---|---|
| **Data folder** | StarVault's own folder: `settings.json`, one index per vault, and its git config. Not the vault. | `platform.DataDir` (`core/platform/dirs.go:18`), `STARVAULT_DATA_DIR` |
| **Index** | A vault's SQLite database, kept in the data folder, not in the vault. It can be rebuilt from the vault folder and GitHub. | `core/index`, `<data>/vaults/<id>/index.db` |
| **Source** | Where repos come from. Phase 1 has one kind: a GitHub user's stars. | table `sources`, `domain.SourceKind` |
| **Membership** | That a source includes a repo, with when it was starred | table `memberships` |
| **Listing** | Reading a source's star list page by page from GitHub | `listSource` (`core/vault/listing.go:22`), `ListingState` |
| **Repo** | One GitHub repository, identified by its GitHub id, not its name, so renames don't duplicate it | table `repos`, `github_id` |
| **History** | Which history a repo is kept with: `full` or `current`. Decided once, when the repo is first seen. | `domain.History`, `ClassifyHistory` (`core/domain/history.go:14`) |
| **Hold** | Why a repo is waiting: `size` (too big) or `disk` (no room). `spaceLimit` and `runaway` exist for later phases. | `domain.Hold` (`core/domain/types.go:20`) |
| **Allowed** | The user's OK for a held repo, with the history they chose. Never set in phase 1. | `repos.allowed` |
| **Upstream** | What StarVault last confirmed about the repo on GitHub: `present`, `gone`, `blocked` or `unknown` | `domain.Upstream` |
| **Problem** | A typed error with a code, a scope, one plain sentence, a technical detail, a retry hint and actions. Every failure the window sees is one. | `domain.Problem` (`core/domain/problem.go:50`) |
| **Operation** | A download in progress. Rows are cleared at every launch and work is recomputed from facts. | table `operations` |
| **Activity** | A log of events such as `vaultCreated` and `adopted`. Written, but not shown in phase 1. | table `activity`, `AddActivity` |
| **Revision** | A counter in the index that grows whenever something the user can see changes. The window refetches when it moves. | table `meta`, `DB.Revision` (`core/index/db.go:172`) |
| **Change event** | `vault:change`: the new revision, the repos that changed and, during first run, the estimate | `vault.Change` (`core/vault/service.go:109`) |
| **Progress event** | `vault:progress`: one download's phase and percent. Never stored. | `vault.Progress` (`core/vault/service.go:117`) |
| **Staging** | `<vault>/.starvault/staging/<github id>`: where a download happens before it's renamed into place. Emptied at every open. | `place` (`core/vault/scheduler.go:217`), `sweepStaging` |
| **Sidecar** | `.git/starvault/meta.json` inside each kept repo: its GitHub id, name, history and when it was kept. It lets a vault folder be recognised without the index. | `gitengine.Sidecar` (`core/gitengine/clone.go:301`) |
| **Baseline refs** | `refs/starvault/heads/*` and `refs/starvault/tags/*`, written after a clone. Phase 2's updates will compare against them. | `recordBaseline` (`core/gitengine/clone.go:97`) |
| **Adopt** | Recognise a copy already in the vault folder, by its sidecar's GitHub id, instead of downloading it again | `adopt` (`core/vault/scheduler.go:254`) |
| **Disk margin** | Space StarVault always leaves free: the larger of 10 GiB and 5% of the disk, at most 50 GiB | `diskguard.Margin` (`core/diskguard/diskguard.go:20`) |
| **Reservation** | Space set aside for one download (1.5 × its estimate) until it finishes | `diskguard.Reservation` (`core/diskguard/diskguard.go:72`) |
| **Bundled git** | The git a release build will ship with. Not bundled until phase 5. | `bundledCandidates` (`core/gitengine/engine.go:293`) |
| **Development build, release build** | Built without or with `-tags production`. Only development builds have the overrides and use the system git. | [gotchas.md](gotchas.md#the-production-build-tag) |
| **Fake GitHub** | A local stand-in for the GitHub API and git hosting, used by the tests and by `tools/fakegithub` | `core/testsupport/fakegithub.go`, [development.md](development.md#running-against-the-fake-github) |
| **Fixtures** | Local bare git repos that stand in for GitHub's | `core/testsupport/gitfixtures.go` |
| **Bound service** | `VaultService`, the one Go type whose methods the window can call | `vaultservice.go`, [architecture.md](architecture.md#ui--core-boundary) |
| **Bindings** | The TypeScript classes Wails generates for the bound service, its models and events. Gitignored. | `frontend/bindings/`, [gotchas.md](gotchas.md#bindings-are-classes-not-interfaces) |
