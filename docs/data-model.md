# Data model

> Verified against commit `5849a1e` (branch `phase-4-breadth`) on 2026-12-22. The design is [system design §3.3 and §3.5](redesign/03-system-design.md#35-data-model-index). Phases 1 to 4 build nearly all of it, described here.

StarVault keeps state in two places: **StarVault's data folder**, which holds the index and is private to one computer, and **the vault folder**, which holds the repos and describes itself well enough to be reopened on another computer without the index ([ADR-004](redesign/decisions/ADR-004-index-storage.md)).

## StarVault's data folder

Where it is: `platform.DataDir()` (`core/platform/dirs.go:18`). On macOS that's `~/Library/Application Support/StarVault`, on Windows `%AppData%\StarVault`, and on Linux `$XDG_DATA_HOME/StarVault` or `~/.local/share/StarVault`. `STARVAULT_DATA_DIR` replaces it in any build ([configuration.md](configuration.md#environment-variables)). The shell creates it with mode `0700` (`vaultservice.go:66`).

```
<data folder>/
  settings.json            the last vault and the user's choices (below)
  vaults/<vault id>/
    index.db               the vault's SQLite index (WAL mode, so -wal and -shm files sit beside it)
    readme.db              the words of the kept repos' READMEs, for Find
  logs/starvault.log       what StarVault did, as JSON lines: 5 files of 10 MB at most
  app.sock                 the command line's way in, while StarVault runs
  git/
    config                 StarVault's own global git config: one [safe] directory entry per vault
    no-hooks/              an empty folder that every git call uses as core.hooksPath
```

| File | Written by | Read by |
|---|---|---|
| `settings.json` | `updateSettings`, atomically, mode `0600`: on create and every open, when the vault moves, and when the user answers the first-close sheet, changes Settings, pauses or resumes (`core/vault/create.go:222`) | `OpenLastVault`, the shell's close handling, the reconciler's pause (`core/vault/create.go:211`) |
| `vaults/<id>/index.db` | `index.Open` (`core/index/db.go:61`), at the path from `indexFor` (`core/vault/service.go:391`) | The open vault |
| `vaults/<id>/readme.db` | `startWords`, after downloads and updates ([below](#readme-words-readmedb)) | Find |
| `logs/` | `core/applog` ([configuration.md](configuration.md#files-starvault-writes)) | People, and Copy Diagnostics |
| `git/config`, `git/no-hooks/` | `gitengine.New`, rewritten each time an engine is made for a vault (`core/gitengine/engine.go:62`) | git, through `GIT_CONFIG_GLOBAL` and `core.hooksPath` |

**`settings.json`** (`core/vault/create.go:96`):

| Field | Meaning |
|---|---|
| `lastVault`, `lastVaultId` | The vault to reopen at launch, and its id, so its library can be shown from the index while its drive isn't connected |
| `keepRunning` | Missing until the first-close sheet is answered. `true`: closing the window hides it and updates go on from the tray. `false`: closing the window quits. |
| `startAtLogin` | Whether StarVault registered itself to start at login |
| `notifications` | Missing means on. `false` turns notifications off. |
| `pausedUntil` | Set while updates are paused. Year 9999 means until resumed. |
| `opener`, `terminal`, `openCommand` | The editor and terminal chosen in Settings, by id, and the user's own command. Empty means the first one found. |
| `codeNoteSeen` | Set once the first Open has said that a repo is other people's code |
| `token` | What GitHub said about the token: whose it is, when it expires, whether it can write, whether GitHub has refused it, and which notice was dismissed. **Never the token**, which is in the system's secret store (`core/platform/secret_*.go`). |
| `tokenOfferSeen` | Set when the user dismisses the offer to add a token |

The prototype's `~/.starvault/config.json` is never read by this code. The prototype was never published, so nothing is imported from it ([roadmap](redesign/04-roadmap.md#moving-existing-users-and-data)).

## The vault folder

```
<vault>/                          default ~/StarVault
  .starvault/
    vault.json                    what the vault says about itself
    README.txt                    a note for people who look inside
    staging/<github id>/          downloads in progress; emptied whenever the vault opens
    removed/<github id>/<name>/   removed repos, until they're restored, deleted or trashed
    opened/<repo>@<date>/         preserved versions that are open: git worktrees, deleted by Close
    index-snapshot.db             a copy of the index, written daily and on quit
    lock                          which computer has the vault open, with a heartbeat
    moving.json                   only while Move vault copies here: marks the folder as StarVault's
  charmbracelet/bubbletea/        an ordinary git folder
    .git/starvault/meta.json      the sidecar
  toolsmith/fastjson/
  acme/Thing (2)/                 a second repo whose name differs only by case
```

**`vault.json`** (`core/vault/create.go:27`), written atomically on create, on every open (`lastUsed`), and when a source is added or the space limit changes (`core/vault/create.go:301`, `:414`):

| Field | Meaning |
|---|---|
| `format` | `1`. A vault with a higher format is refused with `vault.newerFormat` (`core/vault/create.go:399`). |
| `id` | 24 random hex characters. Names the index folder (`core/vault/create.go:656`). |
| `createdAt` | UTC time of creation |
| `sources` | `[{kind, login, githubUserId, stoppedAt}]`. `kind` is `stars` or `added`; `stoppedAt` is set for a profile the user no longer follows, so its repos stay under No longer followed. A fresh index learns its sources from here (`core/vault/create.go:419`). |
| `thresholds` | The size limits of the [history policy](#history-policy): `fullHistoryMaxKb`, `currentOnlyMaxKb` and `alwaysFull` (Settings → Advanced) |
| `diskMarginBytes` | The space to keep free, if the user chose it. Missing means the usual margin. |
| `keepFolders` | `true` when updates shouldn't move the files in repo folders. Preserving goes on as usual. |
| `spaceLimitBytes` | The vault's space limit. Missing means none. |
| `lastUsed` | `{machine, at}`: the last computer to open the vault for writing, for *Opened a vault last used on …* |
| `movedTo` | Set in the **old** folder once a move has committed, so two copies never both act as the vault. Such a folder is refused with `vault.moved` and offers to open the new place. |

Every field added since phase 1 is optional, so the format is still 1.

**The lock**, `.starvault/lock` (`core/vault/lock.go`), is an OS advisory lock on a file that says who holds it: `{machine, pid, instance, at}`. `at` is a heartbeat, written every 30 s and cleared on release. The heartbeat is what counts where the filesystem has no locks, or where another computer's lock doesn't reach this one: a heartbeat from another computer less than 5 minutes old means the vault is in use there. On one computer the OS lock is the truth, so a crash never leaves a vault locked.

**The snapshot**, `.starvault/index-snapshot.db`, is a consistent copy of the index (`VACUUM INTO` a temporary file, then a rename; `core/index/rebuild.go:58`). A computer that doesn't know the vault starts from it ([key-flows.md § 16](key-flows.md#16-opening-an-unknown-vault-and-rebuilding-the-index)).

**Repo folders** are `<owner>/<repo>` from GitHub's `full_name`, chosen when a download finishes (`core/vault/folders.go:32`):
- Names that Windows reserves (`CON`, `LPT1`, …) get a `_` suffix, and so do names ending in `.` or a space (`core/vault/folders.go:18`).
- Uniqueness ignores case, in the index (`folder … UNIQUE COLLATE NOCASE`) and on disk, so `Owner/Repo` and `owner/repo` never collide on a case-insensitive disk. The second one becomes `owner/repo (2)`, up to `(999)`.
- StarVault won't write through an owner folder that's a symlink (`core/vault/folders.go:39`).

**The sidecar**, `.git/starvault/meta.json` (`core/gitengine/clone.go:309`), lets a vault be understood without its index and is what adoption trusts ([key-flows.md § 4](key-flows.md#4-adopting-existing-copies)):

| Field | Meaning |
|---|---|
| `format` | `1` |
| `githubId` | GitHub's numeric repo id: the identity |
| `fullName` | `owner/repo` when kept |
| `history` | `full` or `current` |
| `keptAt` | UTC time the copy was placed |
| `head`, `defaultBranch` | The commit StarVault last put in the folder and its branch. Omitted for an empty repo. |
| `updatedAt` | When StarVault last changed the copy. If the sidecar and a snapshot disagree, the newer one wins. |
| `stars` | `[{login, starredAt, leftAt}]`: who starred the repo and when, so a rebuilt index knows it. An entry with `added` means the user added it by hand. Refreshed when a star changes. |

A sidecar is only trusted if the repo folder and its `.git` are plain directories (not symlinks), and `githubId` and `history` are set. It's rewritten after every update that changed something and after Move folder, so its name, history and head stay current (`core/vault/executor.go:284`).

**StarVault's refs** in each repo ([ADR-005](redesign/decisions/ADR-005-preservation.md)):

| Refs | What they are |
|---|---|
| `refs/starvault/heads/*`, `refs/starvault/tags/*` | **Authoritative**: what StarVault holds of each upstream branch and tag. Written after cloning (the baseline) and by each promotion. |
| `refs/starvault/incoming/*` | Scratch: where each fetch lands before promotion compares it with the authoritative refs |
| `refs/starvault/preserved/<kind>/<UTC>-<sha7>/<heads\|tags>/<name>` | **Preserved versions**: old tips upstream dropped. Kinds: `rewritten`, `deletedRef`, `movedTag`, `repoGone`. Never deleted by StarVault. |
| `refs/remotes/origin/*`, `refs/tags/*` | Plain-git copies kept in step after each promotion, so `git log origin/main` works in the folder. The user's own tags are left alone. |

git's own garbage collection is off for vault repos (`gc.auto=0`, `gc.pruneExpire=never`), so everything a ref points at stays (K9).

## The index (SQLite)

One file per vault, opened by `index.Open` (`core/index/db.go:61`) with `busy_timeout(10000)`, `journal_mode(WAL)`, `synchronous(NORMAL)` and `foreign_keys(1)`. There's one writer connection and a pool of up to four `query_only` readers (`core/index/db.go:64`). The driver is `modernc.org/sqlite`, pure Go, so no cgo is needed.

The schema is `core/index/migrations/0001_init.sql` (phase 1), `0002_living.sql` (phase 2: updates, preservation, disappearance and Activity), `0003_safe.sql` (phase 3: removal, oversized holds, full-history upgrades, upkeep and moving) and `0004_breadth.sql` (phase 4: repos added by hand, lookups by id, and opened versions). All tables are `STRICT`. Times are UTC text in the fixed-width layout `2006-01-02T15:04:05.000000000Z`, so they compare correctly as strings, and a zero time is stored as `NULL` (`core/index/db.go:162`).

```mermaid
erDiagram
  SOURCES ||--o{ MEMBERSHIPS : has
  REPOS ||--o{ MEMBERSHIPS : "belongs via"
  SOURCES ||--o{ SOURCE_PAGES : "read as"
  REPOS ||--o| OPERATIONS : "in flight"
  REPOS ||--o{ PRESERVED_VERSIONS : keeps
  REPOS ||--|| REPOS_FTS : "indexed by"
  META {
    text key PK "revision, last_running_at"
    text value
  }
  SOURCES {
    int id PK
    text kind "stars | added"
    int github_user_id UK "identity; null for added"
    text login "current"
    int pages
    int cursor "next round-robin page"
    text last_checked_at
    int complete_listings
    text last_complete_listing_at
  }
  SOURCE_PAGES {
    int source_id PK
    int page PK
    text etag
    text repo_ids_json
    text checked_at
  }
  PRESERVED_VERSIONS {
    int id PK
    int repo_id
    text kind "rewritten | deletedRef | movedTag | repoGone"
    text original_ref
    text preserved_ref UK
    text commit_id
    text preserved_at
  }
  REPOS {
    int id PK
    int github_id UK "identity"
    text full_name "current"
    text folder UK "nocase; null until kept"
    text history "full | current"
    text hold "'' | size | disk | spaceLimit | runaway"
    text allowed "'' | full | current"
    text upstream "present | gone | blocked | unknown"
    text last_updated_at "set once a copy exists"
    text problem_code
    text problem_since
    text next_attempt_at
    int attempts
    text next_check_at
    text gone_check_at
    text gone_reason
    text folder_state
    text folder_head
    text previous_name
  }
  MEMBERSHIPS {
    int source_id PK
    int repo_id PK
    text starred_at
    text left_at
    int absent_listings
  }
  OPERATIONS {
    int repo_id PK
    text kind "download | update"
    text started_at
    text staging_path
  }
  ACTIVITY {
    int id PK
    text at
    text kind
    int repo_id
    int source_id
    text data_json
  }
```

### `meta` (`0001_init.sql:4`)

Four keys. `uid` is a random name for this index, so `readme.db` can tell whether it belongs to it. `verify_all` exists while Verify Vault Now runs. `last_running_at` is the reconciler's heartbeat, so the next launch knows how long StarVault was quit. `revision`, seeded at `0`, is the index's change counter: it only grows, and it persists across launches. `DB.write` runs each write in one transaction and bumps it in the same transaction when the write reports a visible change (`core/index/db.go:185`). Every library page and summary carries the revision it was read at.

Most writes bump it. `AddActivity` does too, since phase 2, because the Activity view shows it. Writes that bump it only when a row actually changed include `UpsertStars`, `ClearOperations`, `SetHold` and `ReleaseHolds`. Writes that never do, because nothing visible changes: `RecordPage` and `TouchPage` (the star pages' bookkeeping, `core/index/write.go:305`, `:321`) and `SetMeta`.

### `sources` (`0001_init.sql:11`)

Where repos come from: one `stars` source per followed GitHub user, keyed by `github_user_id`, and at most one `added` source, for the repos the user added by hand (the unique index `sources_added`). `EnsureStarSource` upserts a profile and keeps `login` current (`core/index/write.go:46`).

| Column | Use |
|---|---|
| `kind` | `stars` or `added` ("Added by you") |
| `github_user_id` | Identity of the user whose stars these are |
| `login` | The current login, refreshed on each `EnsureStarSource` |
| `pages`, `cursor`, `cycle_started_at` | The page count at the last read of the last page; the next page for round-robin; when the current full pass began ([key-flows.md § 9](key-flows.md#9-hourly-star-checks)) |
| `last_checked_at` | The last time page 1 was read: the hourly check |
| `complete_listings`, `last_complete_listing_at` | How many complete listings there have been, and the last one. A source with none is still on its first listing, which resumes at the next open and never judges absences. |
| `created_at`, `removed_at` | Creation time, and when the user stopped following the profile. The row and its memberships stay, so its repos still know where they came from. Queries that ask what the vault follows now use `followedSQL` (`core/index/read.go`). Following the profile again clears it. |

### `repos` (`0001_init.sql:22`)

One row per GitHub repo, keyed by `github_id`. `UpsertStars` inserts it from a star page, and on later pages only updates the upstream facts (name, size, push time, branch, description, topics, language, stars, archived, fork) **and only when one differs**, so an unchanged page doesn't bump the revision (`core/index/write.go:391`). A changed name also sets `previous_name`.

| Column | Meaning | Written by |
|---|---|---|
| `github_id`, `full_name` | Identity, and the current `owner/repo` | `UpsertStars` |
| `folder` | Path relative to the vault, unique ignoring case; `NULL` until kept | `FinishDownload` (`core/index/work.go:211`), `SetFolder` (Move folder) |
| `history` | `full` or `current`, from the [history policy](#history-policy) at first insert, then what was actually kept | `UpsertStars` (insert only), `FinishDownload` |
| `hold` | Why the repo waits for the user: `size` at insert for repos over 8 GB, `oversized` when a download found far more files than GitHub's size suggested, `spaceLimit` when it would take the vault past its limit, `disk` when the checked-out files wouldn't fit, `runaway` when preserved versions grew too fast. All but `disk` can be allowed. | `UpsertStars` (insert only), `SetHold`, `HoldOversized`, `HoldRunaway`, `ReleaseHolds` |
| `held_bytes` | What an `oversized` download measured, so allowing it reserves that | `HoldOversized` |
| `allowed` | The history the user allowed for a held repo. `Cancel` clears it while there's no copy yet. | `Allow`, `Disallow` (`core/index/safe.go`) |
| `upgrade_requested_at` | Set while a current-version-only copy waits for its full history. `history` stays `current` until the upgrade succeeds. | `RequestUpgrade`, `CancelUpgrade`, cleared by `FinishUpdate` |
| `upstream` | What GitHub last said: `present`, `gone` (two 404s at least an hour apart), `blocked`, or `unknown` | `UpsertStars`, the probes (`core/index/probes.go`) |
| `upstream_size_kb`, `upstream_pushed_at`, `default_branch`, `description`, `topics_json`, `language`, `stars`, `archived`, `fork` | GitHub's facts from the star list | `UpsertStars` |
| `pushed_at_seen` | `upstream_pushed_at` when the last download or update began. A repo whose `upstream_pushed_at` differs is due (`ChangedRepos`). | `FinishDownload`, `FinishUpdate` |
| `disk_bytes` | Measured size of the repo folder | `FinishDownload`, and after a repack or a repair |
| `last_updated_at` | When a copy was placed. **`NULL` means no copy yet.** | `FinishDownload` |
| `last_checked_at` | Last attempt, successful or not | `FinishDownload`, `FinishUpdate`, `FailOperation` |
| `next_check_at` | When the routine check is due: 24 h ± 2 h after the last success, weekly for archived repos. The migration spreads existing copies over the first day. | `FinishDownload`, `FinishUpdate`, `DueNow` (Update now) |
| `next_attempt_at`, `attempts` | When a failed repo may be tried again, and how many failures in a row (so backoff survives a relaunch) | `FailOperation`, cleared on success |
| `problem_code`, `problem_sentence`, `problem_detail` | The repo's current problem | `FailOperation`, cleared on success |
| `problem_since`, `problem_noted_at` | Start of the current run of failures (kept by `COALESCE` across later failures); when *Can't update* was recorded, so it's announced once per run | `FailOperation`, `NoteCantUpdate`, cleared on success |
| `gone_check_at`, `gone_check_reason` | When the next by-id probe is due, and why: `absent` (two complete listings without it), `git` (git said not found) or `gone` (the daily reappearance probe) | `ApplyCompleteListing`, `ScheduleProbe`, the probes |
| `gone_suspect_since`, `gone_reason`, `gone_at` | The first 404; `deleted` or GitHub's block reason (`dmca`, `tos`, …); when it was confirmed | The probes |
| `previous_name` | The old name after a rename, until Move folder | `UpsertStars`, `ProbePresent`, `SetFolder` |
| `folder_state`, `folder_head`, `folder_branch`, `folder_commit_at`, `rewritten_at` | Why the folder doesn't show GitHub's version (`''` when it does; `rewritten`, `yourChanges`, `otherBranch`, `updatesOff`), the commit StarVault last put there, its branch and commit time, and the last upstream rewrite of that branch ([key-flows.md § 8](key-flows.md#8-updating-a-kept-repo)) | `FinishUpdate`, `SetFolderState` |
| `lfs`, `submodules` | Facts about the tree, for the detail pane's sentence | `FinishUpdate` |
| `preserved_bytes`, `preserved_count` | What preserving has cost | `FinishUpdate`, `AddPreserved` |
| `runaway_since`, `runaway_bytes` | The runaway guard's 24-hour window | `FinishUpdate` |
| `first_seen_at` | When the repo first appeared | `UpsertStars` |
| `looked_up_at`, `lookup_etag` | For a repo that no followed star list shows: when it was last looked up by its id, and the ETag of the answer, so the next lookup is conditional ([key-flows.md § 20](key-flows.md#20-adding-repos-by-hand)) | The probes (`DueLookups`, `core/index/probes.go`) |
| `removed_at`, `removed_reason` | Tombstone: a source never brings a removed repo back. `user` (Remove) or `missing` (its folder was deleted outside StarVault). `folder` is kept, so Restore puts it back where it was. | `MarkRemoved`, `Unremove` (`core/index/removed.go`) |
| `purged_at` | When a removed repo's files left the Removed area (deleted or trashed). Its folder name is free again. | `MarkPurged` |
| `next_verify_at`, `verified_at`, `verified_full_at`, `next_repack_at` | When the next check and repack are due, and the last connectivity and full checks. The migration spreads existing copies over a month and a week. | `RecordVerified`, `PostponeVerify`, `SetNextRepack`, `SpreadUpkeep` (`core/index/verify.go`) |
| `damaged` | Objects the last check found damaged that GitHub couldn't replace. Kept apart from the problem columns, because an update that succeeds clears those and doesn't repair older history. | `RecordVerified`, cleared by `FinishDownload` |

`repos_download_order` is a partial index on `(upstream_size_kb, id)` over repos with no copy, the order `NextDownloads` uses (`0001_init.sql:53`). `repos_due` and `repos_gone_check` index the routine checks and the probes (`0002_living.sql`).

### `memberships` (`0001_init.sql:55`)

Which source a repo belongs to, and when it was starred (`starred_at`, from `application/vnd.github.star+json`). Upserted with each star page; a repo that's listed again gets `left_at` cleared and `absent_listings` reset, so re-starring needs no new download (`core/index/write.go:513`). `absent_listings` counts complete listings in a row without the repo; at 2 a probe is scheduled. `left_at` is set when the probe finds the repo still on GitHub, which is what `is:unstarred` matches. For the `added` source, `starred_at` is when the repo was added. The default sort, newest first, uses the latest `starred_at` of the sources still followed (`core/index/read.go:91`).

### `operations` (`0001_init.sql:65`)

In-flight work: at most one row per repo, `download` or `update`. `StartOperation` adds it (`core/index/work.go:160`), and `FinishDownload`, `FinishUpdate`, `FailOperation` or `CancelOperation` deletes it. **Every row is deleted when a vault opens** (`core/index/work.go:148`), because work is recomputed from facts. A row makes the repo's status Updating.

### `activity` (`0001_init.sql:73`)

The log behind the Activity view, read newest first in pages (`core/index/activity.go:97`). Kinds: `vaultCreated`, `listingComplete`, `adopted`, `newStars`, `updated`, `preservedSide`, `rewritten`, `runaway`, `gone`, `back`, `unstarred`, `renamed`, `folderMoved`, `cantUpdate`, `listingSuspect` and `pausedWhileQuit`; from phase 3 also `allowed`, `oversized`, `fullHistory`, `spaceLimit`, `removed`, `restored`, `deleted`, `trashed`, `folderMissing`, `folderFound`, `vaultOpened`, `indexRebuilt`, `moveStarted`, `moveCancelled`, `moveFailed`, `moveLeftovers`, `vaultMoved`, `damaged`, `repaired` and `verified`; from phase 4 also `sourceAdded`, `sourceStopped` and `added`. `data_json` holds what the line needs (counts, reasons, names). The window words each kind (`frontend/src/lib/activity.ts`).

`updated` and `preservedSide` are **collapsed**: one row per day (or per repo per day) whose count grows, remembering up to a few repo ids, so a busy vault doesn't flood the log (`AddDailyActivity`, `core/index/activity.go:47`).

### `source_pages` (`0002_living.sql`)

One row per star-list page: its ETag, the GitHub ids it held in order, and when it was checked. Keeping the ids means a `304 Not Modified` still says what's on the page, so pages can be checked round-robin and a complete listing can be assembled from pages read at different times (`RecordPage`, `TouchPage`, `core/index/write.go:305`, `:321`). Phase 1's `sources.page_etags_json` is dropped by the migration, because it stored ETags without the pages' contents.

### `preserved_versions` (`0002_living.sql`)

One row per preserved ref ([the refs above](#the-vault-folder)): kind, the ref upstream had, the preserved ref's name, the commit and when. `opened_path` is where it's checked out, relative to the vault, while it's open, and `opened_bytes` what that takes on disk ([key-flows.md § 23](key-flows.md#23-opening-a-preserved-version)). The detail pane lists them with **Open** and **Copy commit ID** (`AddPreserved`, `PreservedVersions`, `core/index/probes.go:261`, `:277`).

### `vault_move` and `move_done` (`0003_safe.sql`)

`vault_move` holds at most one row: a move in progress, with its source, destination and state (`copying`, `committing` or `cleaning`). `move_done` lists the repos already copied and verified, so an interrupted move carries on from the next one ([key-flows.md § 15](key-flows.md#15-moving-the-vault)). The index stays on this computer and is keyed by the vault's id, which a move doesn't change.

### `repos_fts` (`0001_init.sql:82`)

An FTS5 external-content table over `full_name`, `description`, `topics_json` and `language`, kept in step by three triggers (`0001_init.sql:88`). Find words match it as quoted prefixes, OR a `LIKE` on `full_name` (`core/index/selection.go:155`).

### README words (`readme.db`)

Find also looks in READMEs, but their text isn't in the index. It would make the index, and the snapshot of it in every vault, many times larger, and it can always be read again from the folders. So it has its own file beside `index.db`, attached to the readers as `words` (`core/index/readmes.go`):

- `readmes` says which commit each repo's README was read at. A repo whose `folder_head` differs is due.
- `readme_fts` is a contentless FTS5 table: it knows which words each README has, not the text.
- `owner` holds the `uid` of the index it belongs to. If that differs (the index was rebuilt, and its repos have new ids) or the file can't be read, it starts again empty.

### Migrations

Migrations are the embedded `migrations/*.sql` files, applied in name order, each in its own transaction, which also sets `PRAGMA user_version` to the file's position (`core/index/db.go:125`). `SchemaVersion()` is the number of files (`core/index/db.go:109`). An index whose `user_version` is higher than this build knows fails with `ErrNewerFormat`, which the vault reports as `vault.newerFormat` without touching anything (`core/index/db.go:134`, `core/vault/create.go:403`). `TestMigrateReopenAndNewer` covers both (`core/index/index_test.go:35`). `TestMigrateFromPhase1` builds a phase 1 index, migrates it and checks its data is kept (`core/index/living_test.go:14`), and `TestMigrateFromPhase2` does the same for phase 2 (`core/index/safe_test.go:18`).

Opening an index also runs SQLite's `quick_check`. A damaged one fails with `ErrCorrupt`, which the vault reports as `index.corrupt` with **Rebuild index** (`core/index/db.go:78`).

## Derived status

Status is never stored ([ADR-010](redesign/decisions/ADR-010-derived-status.md)). `domain.DeriveStatus` computes it from facts in Go (`core/domain/status.go:57`), and `statusSQL` computes the same thing inside every query (`core/index/status.go:17`). **The first rule that matches wins:**

| # | Status (UI word) | Rule | Go | SQL |
|---|---|---|---|---|
| 1 | `gone` (Gone from GitHub) | `upstream` is `gone` or `blocked` | `core/domain/status.go:59` | `core/index/status.go:18` |
| 2 | `cantUpdate` (Can't update) | The copy is `damaged` and GitHub couldn't repair it | `core/domain/status.go` | `core/index/status.go:19` |
| 3 | `cantUpdate` (Can't update) | The repo has a problem, and it began more than 24 h ago (`CantUpdateAfter`) | `core/domain/status.go` | `core/index/status.go:20` |
| 4 | `needsOK` (Needs your OK) | It's held: `hold` is set, and either it's a `disk` hold (which can't be allowed) or nothing is `allowed` | `Held` in `core/domain/status.go`, `Hold.Allowable` in `core/domain/types.go` | `heldSQL`, `core/index/status.go:11` |
| 5 | `updating` (Updating) | An `operations` row exists (busy), or there's no copy (`last_updated_at IS NULL`) | `core/domain/status.go` | `core/index/status.go:22` |
| 6 | `safe` (Safe) | Otherwise | `core/domain/status.go` | `core/index/status.go:23` |

The facts map like this: `HasCopy` is `last_updated_at IS NOT NULL`, `Busy` is "an `operations` row exists", and `Allowed` is the `allowed` column. The SQL takes one parameter, the cutoff `now − 24h` (`core/index/status.go:26`).

`TestStatusSQLMatchesDerive` inserts all 576 combinations of the facts (4 upstreams × 3 problem ages × 6 holds × 2 allowed × 2 copy × 2 busy, with damage spread over a third of them), checks the SQL status against `DeriveStatus` for each, and checks that the `is:` filters agree (`core/index/index_test.go:104`; **Ran**). `TestDeriveStatus` covers the Go rules alone (`core/domain/status_test.go:8`).

Since phase 2 every status can happen: **Updating** for repos not yet kept or with an operation in flight (a routine update makes a kept repo Updating for a moment), **Safe** once kept, **Needs your OK** for repos over the size limit (8 GB unless changed), far bigger than GitHub said, past the space limit, held for disk space or held as a runaway, **Can't update** for a repo whose downloads or updates have failed for more than 24 h or whose copy is damaged beyond repair, and **Gone from GitHub** once a probe confirms it ([key-flows.md § 10](key-flows.md#10-stars-that-change-new-unstarred-renamed-gone)). Folder states, "no longer starred" and "now called" aren't statuses: they're clauses in the detail pane's sentence (`frontend/src/lib/status.ts`).

The window maps each status to a glyph, a word and a colour (`frontend/src/lib/status.ts:7`), and the **Status** sort orders needsOK, cantUpdate, gone, updating, safe (`core/index/status.go:31`).

## History policy

`HistoryLimits.Classify` applies [ADR-009](redesign/decisions/ADR-009-history-policy.md) to GitHub's `size` (in KB) when a repo is first inserted (`core/domain/history.go:43`, `core/index/write.go:451`). These are the default limits:

| GitHub `size` | History | Hold |
|---|---|---|
| ≤ 1 GB (`FullHistoryMaxKB`, 1,048,576 KB), including 0 | `full`: every branch and tag | none |
| ≤ 8 GB (`CurrentOnlyMaxKB`) | `current`: `--depth 1 --single-branch`, "current version only" | none |
| > 8 GB | `current` | `size`: waits for the user's OK |

A held repo waits until the user presses **Download full history** or **Download current version only** ([key-flows.md § 12](key-flows.md#12-allowing-a-held-repo-and-getting-full-history)), and a current-version-only repo can be upgraded with **Get full history**. Otherwise the policy is decided once. A known repo's `history` and `hold` aren't recalculated when its size changes on a later page.

**The limits can be changed** in Settings → Advanced: both sizes, and **Always keep full history**, which never settles for the current version only. They're kept in `vault.json`. A change also applies to repos that have no copy yet and that the user hasn't decided about; copies stay as they are (`Repolicy`, `core/index/safe.go`, whose SQL says the same as `Classify`; `TestRepolicyMatchesClassify` compares them).

**Size estimates** (`core/domain/history.go:57`): full history is estimated at 2.0 × GitHub's size, current version only at 0.6 ×. A download reserves 1.5 × its estimate, an update a tenth of the repo's size, both at least 1 MiB (`core/vault/reconcile.go:319`). The library shows the measured `disk_bytes` once a repo is kept, and the estimate before that, flagged by `sizeIsEstimate` (`core/index/read.go:81`). All these factors live in `core/domain/tuning.go:20`.

## Problems

A `domain.Problem` is a typed reason something can't progress: a stable `code`, a `scope` (`vault`, `source`, `repo` or `input`), a user `sentence`, a technical `detail` with control characters stripped and cut at 2,000 bytes, a `retry` hint (`never`, `auto` with an optional time, or `user`) and suggested `actions` (`core/domain/problem.go:89`, `core/domain/problem.go:115`).

Problems live at two levels:
- **Repo problems** are stored in `repos.problem_*` with `next_attempt_at` and `attempts`, by `FailOperation`. They drive the Can't update status.
- **The vault problem** is held in memory on the open vault, one at a time, and shown in the summary line (`setProblem`, `core/vault/reconcile.go:513`; `frontend/src/lib/summary.ts:72`). It's how a disk pause, being offline or GitHub's rate limit is shown. It isn't stored, so it disappears on relaunch until the condition recurs.

| Code | Produced when |
|---|---|
| `net.offline` | GitHub or git can't be reached (`core/github/client.go:466`, `core/gitengine/clone.go:280`) |
| `github.rateLimited` | GitHub's limit is spent, or would be (`core/github/client.go:457`) |
| `github.userNotFound` | No such user |
| `github.failed` | GitHub refused or failed a request, or sent an unreadable reply |
| `input.login`, `input.path` | The username or vault folder isn't acceptable (`core/github/login.go:42`, `core/vault/create.go:239`) |
| `source.alreadyFollowed` | Adding a profile the vault already follows |
| `input.repo`, `input.token`, `input.setting` | Pasted text that names no repo on GitHub, something that can't be a GitHub token or that GitHub doesn't accept, and a setting out of range or a command that can't run |
| `git.notFound` | GitHub refused a clone or fetch the way it does for repos it won't show: not found, 401, 404 (G8). Schedules a by-id probe. (`core/gitengine/clone.go:285`) |
| `git.throttled` | GitHub closed or refused the transfer the way it does under load (G10). Halves concurrency. |
| `git.failed` | A clone or fetch failed some other way: a 403, unsafe content, or anything else (`core/gitengine/clone.go:278`) |
| `git.missing` | No usable git, or one older than 2.40 (`core/gitengine/engine.go:88`) |
| `repo.folderMissing` | A kept repo's folder isn't there any more |
| `repo.folderBusy` | Switch to GitHub's version refused: another git program is working in the folder, or it has changes or commits of the user's (`core/gitengine/update.go:717`) |
| `repo.irreplaceable` | Remove was asked for a repo that may be the only copy: gone from GitHub, with preserved versions, or with the user's changes. The sentence is the question to confirm. |
| `repo.ambiguous` | On the command line: several repos have that name. The detail lists them. |
| `version.edited` | Closing an opened version the user has changed. The sentence is the question to confirm. |
| `disk.margin` | An operation would cut into the disk margin, or git hit a full disk (`core/vault/reconcile.go:469`) |
| `vault.exists` | A vault is already open |
| `vault.missing` | The last vault's folder or `vault.json` is gone or damaged, or its drive isn't connected (`core/vault/create.go:424`) |
| `vault.newerFormat` | The vault or index was written by a newer StarVault |
| `vault.spaceLimit` | A download would take the vault past its space limit (`core/vault/space.go`) |
| `vault.inUse` | StarVault on another computer has the vault open; it's read-only here |
| `vault.moving` | A changing command while Move vault runs |
| `vault.moved` | The folder is the old place of a vault that moved; the detail is the new place |
| `vault.moveFailed` | A move that couldn't finish copying. The vault stays where it was. |
| `index.corrupt` | The index file is damaged: the window offers **Rebuild index** |
| `index.older` | On the command line: the index is from before this version. Opening StarVault once updates it. |
| `vault.none` | No vault yet: the window shows the welcome screen |
| `repo.notFound` | No repo with that id, or a 404 from GitHub before it's reinterpreted |
| `open.failed` | A repo couldn't be opened or revealed, or isn't downloaded yet |
| `internal` | Anything unexpected. The shell logs these (`vaultservice.go:147`). |

## Summary counts

`Counts` returns the summary line's figures for non-removed repos (`core/index/read.go:385`): the count per status, with every status present even at zero; `keptBytes`, the measured size of kept repos; `remainingBytes`, the estimated size of repos still to download, not counting held ones; `currentOnly` with `currentOnlySavedBytes`, counting unheld current-version-only repos and the space that saves (the 2.0 − 0.6 difference in estimates); `unstarred` and `unfollowed`, for the sidebar; `toDownload`, repos with no copy that aren't held or gone, which is what makes the summary line and the tray say "downloading" (a routine update doesn't); and `lastCheckedAt`, when a star list was last read ("checked 12 min ago").

## Find

The library's search box takes the Find grammar ([spec §3.2](redesign/02-product-spec.md#32-find-and-open)). `query.Parse` splits on spaces, keeps `"quoted phrases"`, and treats a leading `-` as negation. Every term must match (`core/query/query.go:52`). `compileTerm` turns each term into SQL (`core/index/read.go:176`):

| Term | Matches |
|---|---|
| a word or `"phrase"` | FTS prefix match on name, description, topics and language, a substring of `full_name`, or, from 3 letters, the words of the README |
| `owner:x`, `topic:x`, `lang:x` | Owner, a topic, or the language, ignoring case |
| `from:@login`, `from:added` | Repos from that user's stars, or added by hand |
| `is:safe`, `is:updating`, `is:gone`, `is:held` / `is:needs-ok`, `is:cant-update` | That derived status |
| `is:current-only`, `is:full-history` | That history |
| `is:unstarred` | It was listed once, and no list has it any more |
| `is:unfollowed` | Only profiles the user stopped following still list it |
| `is:changed`, `is:preserved`, `is:lfs` | A folder with the user's own changes; a repo with preserved versions; a tree with Git LFS pointers (`core/index/read.go:220`) |
| `size:>1gb`, `size:<=500mb` | The shown size (measured or estimated). `size:1gb` means `>=`. Units `b`, `k`/`kb`, `m`/`mb`, `g`/`gb`, `t`/`tb`, binary. |
| `starred:<2020`, `pushed:>=2026-01`, `starred:2025-05-17` | A year, month or day as a half-open UTC period |

Anything it can't read as a token is searched as a plain word, so `c++:` still works. A known key with a bad value (`is:bogus`, `size:huge`) is dropped and explained in `notes`, which the window shows under the header (`core/query/query.go:78`, `frontend/src/lib/Library.svelte:758`).

Sorts are `starred` (newest star first, the default), `name`, `updated`, `size` and `status` (`core/index/read.go:17`). A page holds up to 1,000 rows, 200 by default (`core/index/read.go:112`).

**Pages are slices of one ordered list.** `orderedIDs` (`core/index/selection.go:86`) works out the ids of a query in order once and keeps them, for the 8 queries used last at one revision. The whole library's order is one of them, and every search starts from it, so sorting (about 7 ms for 10,000 repos) happens once per revision, not once per search. A page selects its columns for its own ids only, so a page deep in 10,000 repos costs no more than the first, and Select All (`ListIDs`) gets exactly what the window shows. Each plain word is looked up once per query, by `wordIDs`.
