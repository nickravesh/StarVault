# Data model

> Last verified against commit `68c7150` plus the uncommitted working tree on 2026-12-10. Evidence IDs (L10–L19) refer to [`_onboarding/ledger.md`](_onboarding/ledger.md).

## Where state lives

| State | Location | Source of truth? | Written by | Read by |
|---|---|---|---|---|
| Starred-repo catalogue and sync status | `~/.starvault/starvault.db`, table `repositories` | **Yes** | `App.SyncMetadata` (upsert), `App.DownloadRepositories` (→pending), `App.AddTestRepos`, `Service.UpdateRepoStatus` (workers) | `GetRepos`, `GetVaultStats`, `StartSync` |
| Settings | `~/.starvault/config.json` | Yes on disk. At runtime the in-memory `config.Manager.Settings` is authoritative and is saved wholesale. | `config.NewManager` (creates it), `Manager.Save` via `UpdateSettings` / `CompleteOnboarding` | Everything in `app.go` and `main.go` |
| Archived repositories | `<RootPath>/<owner>/<repo>/` (git working tree, shallow) | Yes, for content | `engine.SyncRepo` | Nobody in the app reads it back. Status comes only from the DB. |
| Job queue | `engine.Pool.JobQueue` (in-memory channel, capacity 1000) | No. Lost on exit. | `StartSync` → `AddJob` | Workers |
| UI repo list | `repoStore.repos` (Svelte store) | No. A cache of `GetRepos()` plus optimistic event patches. | `loadData()`, `updateRepoStatus()` | Views |
| UI settings | `settingsStore.settings` | No. A cache of `GetSettings()`. | `init()`, `setKey()`, `updateLocal()` | Wizard, Settings |
| Theme | `App.svelte` local `isDark` and the `dark` class on `<html>` | Not persisted | `toggleTheme` | CSS |

`~/.starvault` is derived from `os.UserHomeDir()`, i.e. `$HOME` on macOS and Linux. It can't be configured. Setting `HOME` is how the docs' sandboxed runs isolate data (see [development.md](development.md)).

## Schema

Created by `internal/database/sqlite.go → migrate` on every launch:

```mermaid
erDiagram
  repositories {
    INTEGER id PK "AUTOINCREMENT; UI key; DownloadRepositories ids"
    INTEGER github_id "GitHub repo id; NULL for AddTestRepos rows; never updated"
    TEXT name UK "owner/repo (GitHub full_name); upsert key; event key"
    TEXT url "clone_url; set on first insert only"
    TEXT local_path "RootPath/owner/repo at first insert; never updated"
    TEXT status "default 'pending'"
    INTEGER size_kb "GitHub 'size' (KB); refreshed on each metadata sync"
    DATETIME last_sync "CURRENT_TIMESTAMP on every worker status change"
  }
  settings {
    TEXT key PK
    TEXT value
  }
```

- **`settings` table: unused.** Created, never read or written (L10). `models.Setting` is likewise unused. Configuration lives in JSON, not here.
- **`name` is the natural key.** The `ON CONFLICT(name)` upsert depends on `name TEXT UNIQUE`, which was added in commit `299cf4c`. There's no migration system, so a DB created before that commit keeps the non-unique column, and every metadata upsert then fails with `ON CONFLICT clause does not match any PRIMARY KEY or UNIQUE constraint` (L11). The errors are only printed to stdout. The `metadata:complete` event still fires (its message, "Found 0 repositories (N skipped)", is only `console.log`ged by the UI), and the list stays empty. The fix for an affected user today is to delete `~/.starvault/starvault.db`.
- **No foreign keys, indexes (other than the implicit UNIQUE one) or transactions.**

### `models.Repo`: what the UI receives

`GetRepos` selects `id, name, url, status, size_kb, last_sync` but fills only `ID, Name, URL, Status, SizeKB`. The JSON therefore always has `github_id: 0`, `local_path: ""`, and `last_sync: "0001-01-01T00:00:00Z"` (Go zero time) (L14, L15). The frontend `Repo` interface (`repoStore.ts`) declares `local_path` and `last_sync` as strings and renders them. See [gotchas.md](gotchas.md#known-bugs).

## Repository status lifecycle

```mermaid
stateDiagram-v2
  [*] --> pending: SyncMetadata insert (size within limit)
  [*] --> skipped: SyncMetadata insert (size_kb > limit)
  pending --> skipped: SyncMetadata re-run, limit lowered
  skipped --> pending: SyncMetadata re-run, limit raised
  skipped --> pending: DownloadRepositories(ids)
  pending --> syncing: worker picks job
  syncing --> synced: SyncRepo ok
  syncing --> error: SyncRepo failed
  synced --> pending: DownloadRepositories(ids)
  error --> pending: DownloadRepositories(ids)
  synced --> syncing: re-queued duplicate job
```

Who sets each status:

| Status | Set by | Meaning |
|---|---|---|
| `pending` | `SyncMetadata` (insert or re-evaluation), `DownloadRepositories`, schema default (`AddTestRepos`) | Eligible for the next `StartSync`. |
| `skipped` | `SyncMetadata` when `MaxAutoDownloadSize > 0` and `size_kb > MaxAutoDownloadSize*1024` | Too large. Shown in the Review modal. |
| `syncing` | Worker, before `SyncRepo` | In progress. **Not recovered** if the app exits: `StartSync` ignores it forever (L37). |
| `synced` | Worker on success | The clone or pull succeeded. |
| `error` | Worker on failure | Not retried automatically. Has no UI path back to `pending`, because the Review modal lists only `skipped`. |

Upsert rules on a metadata re-run (`app.go → SyncMetadata`, verified by probe B2):

- `size_kb` is always refreshed.
- `status` is recalculated only if the current status is `pending` or `skipped`. `synced`, `error` and `syncing` are left alone.
- `url`, `local_path` and `github_id` are **never** updated. If you change `RootPath`, existing rows still point at the old folder. If a repo is renamed or transferred on GitHub, its new `full_name` becomes a new row.
- Rows are never deleted. Un-starring a repo doesn't remove it from the DB or disk.

## Units and arithmetic

- `size_kb` is GitHub's `size` field, in kilobytes, for the whole repository. Clones are `Depth: 1`, so the bytes on disk usually differ (L16).
- `MaxAutoDownloadSize` is in **MB**. `SyncMetadata` multiplies by 1024 to compare against KB. `0` means unlimited.
- `GetVaultStats.Percentage` is `int(synced/total*100)`, i.e. truncated (L17).

## Lifecycle of the files

- `config.json` is created on first launch with defaults (mode `0644`). It's rewritten wholesale on every `UpdateSettings` call, which happens on every keystroke in Settings fields.
- `starvault.db` is created on first launch. The schema is re-asserted on every launch.
- Clone dirs are created by go-git. A clone that fails with an error is removed by go-git (L36). Nothing in the app ever deletes a clone.
