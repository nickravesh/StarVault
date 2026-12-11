# Data model

> Verified against commit `d915266` (branch `phase-1-first-minute`) on 2026-12-11. The design is [system design §3.3 and §3.5](redesign/03-system-design.md#35-data-model-index). Phase 1 builds a subset of it, described here.

StarVault keeps state in two places: **StarVault's data folder**, which holds the index and is private to one computer, and **the vault folder**, which holds the repos and describes itself well enough to be reopened on another computer without the index ([ADR-004](redesign/decisions/ADR-004-index-storage.md)).

## StarVault's data folder

Where it is: `platform.DataDir()` (`core/platform/dirs.go:18`). On macOS that's `~/Library/Application Support/StarVault`, on Windows `%AppData%\StarVault`, and on Linux `$XDG_DATA_HOME/StarVault` or `~/.local/share/StarVault`. `STARVAULT_DATA_DIR` replaces it in any build ([configuration.md](configuration.md#environment-variables)). The shell creates it with mode `0700` (`vaultservice.go:47`).

```
<data folder>/
  settings.json            {"lastVault": "/Users/you/StarVault"}
  vaults/<vault id>/
    index.db               the vault's SQLite index (WAL mode, so -wal and -shm files sit beside it)
  git/
    config                 StarVault's own global git config: one [safe] directory entry per vault
    no-hooks/              an empty folder that every git call uses as core.hooksPath
```

| File | Written by | Read by |
|---|---|---|
| `settings.json` | `writeSettings`, atomically, mode `0600`, on create and every open (`core/vault/create.go:90`, `:232`, `:328`) | `OpenLastVault` (`core/vault/create.go:245`) |
| `vaults/<id>/index.db` | `index.Open` (`core/index/db.go:36`), at the path from `indexFor` (`core/vault/service.go:244`) | The open vault |
| `git/config`, `git/no-hooks/` | `gitengine.New`, rewritten each time an engine is made for a vault (`core/gitengine/engine.go:61`) | git, through `GIT_CONFIG_GLOBAL` and `core.hooksPath` |

The prototype's `~/.starvault/config.json` is not read by this code. The redesign plans an importer for it in phase 3 ([roadmap](redesign/04-roadmap.md#moving-existing-users-and-data)).

## The vault folder

```
<vault>/                          default ~/StarVault
  .starvault/
    vault.json                    what the vault says about itself
    README.txt                    a note for people who look inside
    staging/<github id>/          downloads in progress; emptied whenever the vault opens
  charmbracelet/bubbletea/        an ordinary git folder
    .git/starvault/meta.json      the sidecar
  toolsmith/fastjson/
  acme/Thing (2)/                 a second repo whose name differs only by case
```

**`vault.json`** (`core/vault/create.go:26`), written atomically on create and when a source is added (`core/vault/create.go:200`, `:306`):

| Field | Meaning |
|---|---|
| `format` | `1`. A vault with a higher format is refused with `vault.newerFormat` (`core/vault/create.go:291`). |
| `id` | 24 random hex characters. Names the index folder (`core/vault/create.go:435`). |
| `createdAt` | UTC time of creation |
| `sources` | `[{kind: "stars", login, githubUserId}]`. A fresh index learns its sources from here (`core/vault/create.go:311`). |
| `thresholds` | `fullHistoryMaxKb` and `currentOnlyMaxKb` at creation. Written, but nothing reads them back yet. |

**Repo folders** are `<owner>/<repo>` from GitHub's `full_name`, chosen when a download finishes (`core/vault/folders.go:32`):
- Names that Windows reserves (`CON`, `LPT1`, …) get a `_` suffix, and so do names ending in `.` or a space (`core/vault/folders.go:18`).
- Uniqueness ignores case, in the index (`folder … UNIQUE COLLATE NOCASE`) and on disk, so `Owner/Repo` and `owner/repo` never collide on a case-insensitive disk. The second one becomes `owner/repo (2)`, up to `(999)`.
- StarVault won't write through an owner folder that's a symlink (`core/vault/folders.go:39`).

**The sidecar**, `.git/starvault/meta.json` (`core/gitengine/clone.go:301`), lets a vault be understood without its index and is what adoption trusts ([key-flows.md § 4](key-flows.md#4-adopting-existing-copies)):

| Field | Meaning |
|---|---|
| `format` | `1` |
| `githubId` | GitHub's numeric repo id: the identity |
| `fullName` | `owner/repo` when kept |
| `history` | `full` or `current` |
| `keptAt` | UTC time the copy was placed |
| `head`, `defaultBranch` | The commit checked out and its branch. Omitted for an empty repo. |
| `starredBy` | Defined but not written in phase 1 |

A sidecar is only trusted if the repo folder and its `.git` are plain directories (not symlinks), and `githubId` and `history` are set (`core/gitengine/clone.go:332`).

**Baseline refs.** After cloning, the engine copies every `refs/remotes/origin/*` to `refs/starvault/heads/*` and every tag to `refs/starvault/tags/*` (`core/gitengine/clone.go:97`). Nothing reads them in phase 1. Phase 2's promotion will compare later fetches against them.

## The index (SQLite)

One file per vault, opened by `index.Open` (`core/index/db.go:36`) with `busy_timeout(10000)`, `journal_mode(WAL)`, `synchronous(NORMAL)` and `foreign_keys(1)`. There's one writer connection and a pool of up to four `query_only` readers (`core/index/db.go:40`). The driver is `modernc.org/sqlite`, pure Go, so no cgo is needed.

The schema is `core/index/migrations/0001_init.sql`. All tables are `STRICT`. Times are UTC text in the fixed-width layout `2006-01-02T15:04:05.000000000Z`, so they compare correctly as strings, and a zero time is stored as `NULL` (`core/index/db.go:126`).

```mermaid
erDiagram
  SOURCES ||--o{ MEMBERSHIPS : has
  REPOS ||--o{ MEMBERSHIPS : "belongs via"
  REPOS ||--o| OPERATIONS : "in flight"
  REPOS ||--|| REPOS_FTS : "indexed by"
  META {
    text key PK "only 'revision'"
    text value
  }
  SOURCES {
    int id PK
    text kind "stars | added"
    int github_user_id UK "identity; null for added"
    text login "current"
    text page_etags_json
    text last_complete_listing_at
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
  }
  MEMBERSHIPS {
    int source_id PK
    int repo_id PK
    text starred_at
    text left_at
  }
  OPERATIONS {
    int repo_id PK
    text kind "download"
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

One row, `revision`, seeded at `0`. It's the index's change counter: it only grows, and it persists across launches. `DB.write` runs each write in one transaction and bumps it in the same transaction when the write reports a visible change (`core/index/db.go:148`). Every library page and summary carries the revision it was read at (`core/index/read.go:114`, `core/index/read.go:330`).

Writes that always bump it: `EnsureStarSource`, `MarkListingComplete`, `StartOperation`, `CancelOperation`, `FinishDownload` and `FailOperation`. Writes that bump it only when a row actually changed: `UpsertStars`, `ClearOperations`, `SetHold` and `ReleaseHolds`. Writes that never do, because nothing visible changes: `SetPageETag` and `AddActivity` (`core/index/write.go:84`, `core/index/write.go:305`).

### `sources` (`0001_init.sql:11`)

Where repos come from. Phase 1 only creates `stars` sources, one per GitHub user, keyed by `github_user_id`. `EnsureStarSource` upserts it and keeps `login` current (`core/index/write.go:24`).

| Column | Use in phase 1 |
|---|---|
| `kind` | Always `stars`. `added` ("Added by you") is in the schema and in `from:added`, but nothing creates one. |
| `github_user_id` | Identity of the user whose stars these are |
| `login` | The current login, refreshed on each `EnsureStarSource` |
| `page_etags_json` | `{page: etag}` from each star page read (`core/index/write.go:73`). Stored for phase 2's hourly checks; phase 1 always reads pages in full (`core/vault/listing.go:29`). |
| `last_complete_listing_at` | Set when the last page has been read. A source without it resumes listing at the next open (`core/vault/create.go:335`). |
| `created_at`, `removed_at` | Creation time. `removed_at` is only ever cleared, never set. |

### `repos` (`0001_init.sql:22`)

One row per GitHub repo, keyed by `github_id`. `UpsertStars` inserts it from a star page, and on later pages only updates the upstream facts (name, size, push time, branch, description, topics, language, stars, archived, fork) **and only when one differs**, so an unchanged page doesn't bump the revision (`core/index/write.go:110`).

| Column | Meaning | Written by |
|---|---|---|
| `github_id`, `full_name` | Identity, and the current `owner/repo` | `UpsertStars` |
| `folder` | Path relative to the vault, unique ignoring case; `NULL` until kept | `FinishDownload` (`core/index/write.go:228`) |
| `history` | `full` or `current`, from the [history policy](#history-policy) at first insert, then what was actually kept | `UpsertStars` (insert only), `FinishDownload` |
| `hold` | Why the repo waits for the user: `size` at insert for repos over 8 GB, `disk` when the checked-out files wouldn't fit. `spaceLimit` and `runaway` are defined but never set. | `UpsertStars` (insert only), `SetHold`, `ReleaseHolds` |
| `allowed` | The history the user allowed for a held repo. **Nothing writes it in phase 1**, so a size hold never ends. | — |
| `upstream` | What GitHub last said. Always `present` in phase 1. | `UpsertStars` |
| `upstream_size_kb`, `upstream_pushed_at`, `default_branch`, `description`, `topics_json`, `language`, `stars`, `archived`, `fork` | GitHub's facts from the star list | `UpsertStars` |
| `pushed_at_seen` | `upstream_pushed_at` at the time of the last copy, for phase 2's change check | `FinishDownload` |
| `disk_bytes` | Measured size of the repo folder | `FinishDownload` |
| `last_updated_at` | When a copy was placed. **`NULL` means no copy yet.** | `FinishDownload` |
| `last_checked_at` | Last attempt, successful or not | `FinishDownload`, `FailOperation` |
| `next_attempt_at` | When a failed repo may be tried again | `FailOperation`, cleared by `FinishDownload` |
| `problem_code`, `problem_sentence`, `problem_detail` | The repo's current problem | `FailOperation`, cleared by `FinishDownload` |
| `problem_since` | Start of the current run of failures; kept by `COALESCE` across later failures (`core/index/write.go:248`) | `FailOperation`, cleared by `FinishDownload` |
| `first_seen_at` | When the repo first appeared | `UpsertStars` |
| `removed_at` | Tombstone. Never set in phase 1. | — |

`repos_download_order` is a partial index on `(upstream_size_kb, id)` over repos with no copy, the order `NextDownloads` uses (`0001_init.sql:53`, `core/index/write.go:177`).

### `memberships` (`0001_init.sql:55`)

Which source a repo belongs to, and when it was starred (`starred_at`, from `application/vnd.github.star+json`). Upserted with each star page (`core/index/write.go:137`). `left_at` would record an unstar, but phase 1 never sets it, so `is:unstarred` matches nothing yet. The default sort, newest star first, uses the latest `starred_at` (`core/index/read.go:73`).

### `operations` (`0001_init.sql:65`)

In-flight work: at most one row per repo. `StartOperation` adds it when a download begins (`core/index/write.go:210`), and `FinishDownload`, `FailOperation` or `CancelOperation` deletes it. **Every row is deleted when a vault opens** (`core/index/write.go:198`, called at `core/vault/create.go:321`), because work is recomputed from facts. A row makes the repo's status Updating.

### `activity` (`0001_init.sql:73`)

An append-only log. Phase 1 writes three kinds (`vaultCreated`, `listingComplete`, `adopted`) and nothing reads them yet (`core/vault/create.go:215`, `core/vault/listing.go:81`, `core/vault/scheduler.go:284`).

### `repos_fts` (`0001_init.sql:82`)

An FTS5 external-content table over `full_name`, `description`, `topics_json` and `language`, kept in step by three triggers (`0001_init.sql:88`). Find words match it as quoted prefixes, OR a `LIKE` on `full_name` (`core/index/read.go:162`).

### Migrations

Migrations are the embedded `migrations/*.sql` files, applied in name order, each in its own transaction, which also sets `PRAGMA user_version` to the file's position (`core/index/db.go:89`). `SchemaVersion()` is the number of files (`core/index/db.go:73`). An index whose `user_version` is higher than this build knows fails with `ErrNewerFormat`, which the vault reports as `vault.newerFormat` without touching anything (`core/index/db.go:98`, `core/vault/create.go:295`). `TestMigrateReopenAndNewer` covers both (`core/index/index_test.go:35`).

## Derived status

Status is never stored ([ADR-010](redesign/decisions/ADR-010-derived-status.md)). `domain.DeriveStatus` computes it from facts in Go (`core/domain/status.go:54`), and `statusSQL` computes the same thing inside every query (`core/index/status.go:13`). **The first rule that matches wins:**

| # | Status (UI word) | Rule | Go | SQL |
|---|---|---|---|---|
| 1 | `gone` (Gone from GitHub) | `upstream` is `gone` or `blocked` | `core/domain/status.go:56` | `core/index/status.go:14` |
| 2 | `cantUpdate` (Can't update) | The repo has a problem, and it began more than 24 h ago (`CantUpdateAfter`) | `core/domain/status.go:58` | `core/index/status.go:15` |
| 3 | `needsOK` (Needs your OK) | It's held: `hold` is set, and either it's not a `size` or `runaway` hold, or nothing is `allowed` | `core/domain/status.go:60`, `Held` at `core/domain/status.go:40` | `core/index/status.go:16` |
| 4 | `updating` (Updating) | An `operations` row exists (busy), or there's no copy (`last_updated_at IS NULL`) | `core/domain/status.go:62` | `core/index/status.go:17` |
| 5 | `safe` (Safe) | Otherwise | `core/domain/status.go:64` | `core/index/status.go:18` |

The facts map like this: `HasCopy` is `last_updated_at IS NOT NULL`, `Busy` is "an `operations` row exists", and `Allowed` is the `allowed` column. The SQL takes one parameter, the cutoff `now − 24h` (`core/index/status.go:21`).

`TestStatusSQLMatchesDerive` inserts all 480 combinations of the facts (4 upstreams × 3 problem ages × 5 holds × 2 allowed × 2 copy × 2 busy), checks the SQL status against `DeriveStatus` for each, and checks that the `is:` filters agree (`core/index/index_test.go:104`; **Ran**). `TestDeriveStatus` covers the Go rules alone (`core/domain/status_test.go:8`).

Which statuses phase 1 can actually produce (**Inferred** from what writes the facts): **Updating** for repos not yet kept or downloading, **Safe** once kept, **Needs your OK** for repos over 8 GB or held for disk space, and **Can't update** for a repo whose downloads have failed for more than 24 h. **Gone from GitHub** can't happen yet, because nothing sets `upstream` to anything but `present`.

The window maps each status to a glyph, a word and a colour (`frontend/src/lib/status.ts:7`), and the **Status** sort orders needsOK, cantUpdate, gone, updating, safe (`core/index/status.go:26`).

## History policy

`ClassifyHistory` applies [ADR-009](redesign/decisions/ADR-009-history-policy.md) to GitHub's `size` (in KB) when a repo is first inserted (`core/domain/history.go:14`, `core/index/write.go:103`):

| GitHub `size` | History | Hold |
|---|---|---|
| ≤ 1 GB (`FullHistoryMaxKB`, 1,048,576 KB), including 0 | `full`: every branch and tag | none |
| ≤ 8 GB (`CurrentOnlyMaxKB`) | `current`: `--depth 1 --single-branch`, "current version only" | none |
| > 8 GB | `current` | `size`: waits for the user's OK |

The policy is decided once. A known repo's `history` and `hold` aren't recalculated when its size changes on a later page (`core/index/write.go:114`).

**Size estimates** (`core/domain/history.go:27`): full history is estimated at 2.0 × GitHub's size, current version only at 0.6 ×. A download reserves 1.5 × its estimate, at least 1 MiB (`core/vault/scheduler.go:68`). The library shows the measured `disk_bytes` once a repo is kept, and the estimate before that, flagged by `sizeIsEstimate` (`core/index/read.go:67`). All these factors live in `core/domain/tuning.go:20`.

## Problems

A `domain.Problem` is a typed reason something can't progress: a stable `code`, a `scope` (`vault`, `source`, `repo` or `input`), a user `sentence`, a technical `detail` with control characters stripped and cut at 2,000 bytes, a `retry` hint (`never`, `auto` with an optional time, or `user`) and suggested `actions` (`core/domain/problem.go:50`, `core/domain/problem.go:84`).

Problems live at two levels:
- **Repo problems** are stored in `repos.problem_*` with `next_attempt_at`, by `FailOperation`. They drive the Can't update status.
- **The vault problem** is held in memory on the open vault, one at a time, and shown in the summary line (`core/vault/listing.go:122`, `frontend/src/lib/summary.ts:19`). It's how a disk pause, being offline or GitHub's rate limit is shown. It isn't stored, so it disappears on relaunch until the condition recurs.

| Code | Produced when |
|---|---|
| `net.offline` | GitHub or git can't be reached (`core/github/client.go:324`, `core/gitengine/clone.go:277`) |
| `github.rateLimited` | GitHub's limit is spent, or would be (`core/github/client.go:315`) |
| `github.userNotFound` | No such user (`core/github/client.go:113`) |
| `github.failed` | GitHub refused or failed a request, or sent an unreadable reply |
| `input.login`, `input.path` | The username or vault folder isn't acceptable (`core/github/login.go:42`, `core/vault/create.go:103`) |
| `git.failed` | A clone failed: repo not found or private, connection dropped, unsafe content, or anything else (`core/gitengine/clone.go:266`) |
| `git.missing` | No usable git, or one older than 2.40 (`core/gitengine/engine.go:87`, `core/vault/create.go:353`) |
| `disk.margin` | A download would cut into the disk margin, or git hit a full disk (`core/vault/scheduler.go:100`, `core/gitengine/clone.go:290`) |
| `vault.exists` | A vault is already open (`core/vault/create.go:177`) |
| `vault.missing` | The last vault's folder or `vault.json` is gone or damaged (`core/vault/create.go:281`) |
| `vault.newerFormat` | The vault or index was written by a newer StarVault |
| `vault.none` | No vault yet: the window shows the welcome screen |
| `repo.notFound` | No repo with that id, or a 404 from GitHub before it's reinterpreted |
| `open.failed` | A repo couldn't be opened or revealed, or isn't downloaded yet (`core/vault/queries.go:130`) |
| `internal` | Anything unexpected. The shell logs these (`vaultservice.go:84`). |

## Summary counts

`Counts` returns the summary line's figures for non-removed repos (`core/index/read.go:318`): the count per status, with every status present even at zero; `keptBytes`, the measured size of kept repos; `remainingBytes`, the estimated size of repos still to download, not counting held ones; and `currentOnly` with `currentOnlySavedBytes`, counting unheld current-version-only repos and the space that saves (the 2.0 − 0.6 difference in estimates).

## Find

The library's search box takes the Find grammar ([spec §3.2](redesign/02-product-spec.md#32-find-and-open)). `query.Parse` splits on spaces, keeps `"quoted phrases"`, and treats a leading `-` as negation. Every term must match (`core/query/query.go:52`). `compileTerm` turns each term into SQL (`core/index/read.go:159`):

| Term | Matches |
|---|---|
| a word or `"phrase"` | FTS prefix match on name, description, topics and language, or a substring of `full_name` |
| `owner:x`, `topic:x`, `lang:x` | Owner, a topic, or the language, ignoring case |
| `from:@login`, `from:added` | Repos from that user's stars, or added by hand |
| `is:safe`, `is:updating`, `is:gone`, `is:held` / `is:needs-ok`, `is:cant-update` | That derived status |
| `is:current-only`, `is:full-history` | That history |
| `is:unstarred` | No current membership |
| `is:changed`, `is:preserved`, `is:lfs` | Recognised, but always empty until later phases (`core/query/query.go:47`) |
| `size:>1gb`, `size:<=500mb` | The shown size (measured or estimated). `size:1gb` means `>=`. Units `b`, `k`/`kb`, `m`/`mb`, `g`/`gb`, `t`/`tb`, binary. |
| `starred:<2020`, `pushed:>=2026-01`, `starred:2025-05-17` | A year, month or day as a half-open UTC period |

Anything it can't read as a token is searched as a plain word, so `c++:` still works. A known key with a bad value (`is:bogus`, `size:huge`) is dropped and explained in `notes`, which the window shows under the header (`core/query/query.go:78`, `frontend/src/lib/Library.svelte:266`).

Sorts are `starred` (newest star first, the default), `name`, `updated`, `size` and `status` (`core/index/read.go:91`). A page holds up to 1,000 rows, 200 by default (`core/index/read.go:77`).
