# System design

> Phase 3, revised after the Phase 4 critique ([design-log.md](design-log.md)). The architecture is derived from [01-experience.md](01-experience.md) and [02-product-spec.md](02-product-spec.md). Decision records are in [decisions/](decisions/). Lessons from the prototype cite the onboarding docs in `docs/`.
>
> Claims about third-party behaviour (GitHub, git, operating systems) that haven't been tested are marked **[verify]** or cite an assumption id (S1, G3, K5…). Each one is listed in [assumptions.md](assumptions.md) with the working answer this design uses until it's checked (owner decision: verify later).

## 1. Requirements, traced to decisions

| # | Requirement (source) | Decisions it drives |
|---|---|---|
| R1 | **Never lose what you had.** It survives upstream deletion, history rewrites, unstarring, user edits, quits and crashes. (Principle 1; brief lessons 10, 11, 15) | Fetch into a private namespace, then promote with preservation in one transaction (ADR-005). Staging-then-rename for new copies. A removal holding area instead of the system Trash (§3.9). The working folder is never moved backwards or over the user's work (§3.6). |
| R2 | **Current without being asked.** New stars within the hour, changed repos within the hour, every repo at least daily. (Story 1.2) | A reconciler, not a job queue (§3.2). The star list doubles as the change feed (ADR-006). The process keeps running with the window closed (ADR-001). |
| R3 | **Feels instant.** Library under 500 ms, Find under 30 ms per keystroke, for 10,000 repos. (Spec §8) | An index on the local disk, even when the vault is on a slow external drive (ADR-004). A virtualised list. Network and disk work never block reads. |
| R4 | **Works offline and with the vault drive unplugged.** (Story 1.4) | The index is local, so the library can always be shown. With the drive missing, it's shown read-only. |
| R5 | **Safe to experiment.** Undo for remove, cancel for large downloads, non-destructive move. (Spec §5) | Removed holding area. Cancellable operations. A move with a commit point (§3.9). |
| R6 | **No knobs that can break it.** (Principle 4; gotchas B4) | Adaptive concurrency. Typed, validated settings with closed choices. |
| R7 | **Respect GitHub's limits without the user knowing what they are.** (Brief lesson 3) | A rate governor. Per-page conditional requests. Anonymous first, with an optional read-only GitHub token offered in context (ADR-008). |
| R8 | **Honest numbers and honest promises.** (Principle 6; gotchas B5, B14) | Status derived from facts (ADR-010). Measured disk usage. Every estimate typed as an estimate. "Safe" is defined narrowly (§2), and anything it doesn't cover (Git LFS files, a folder showing an older version) is said in the repo's sentence. |
| R9 | **The folder is plain and self-sufficient.** (Principle 5) | Repos are ordinary git folders. Each repo carries its own metadata file, and the vault carries a periodic copy of the index, so the vault can be rebuilt or opened on another computer (ADR-004). |
| R10 | **Installable by others on macOS, Windows and Linux.** (Owner's answer) | StarVault's own bundled git on every platform (ADR-003). Wails v3 with a tray on macOS, Windows and Linux, all three at launch, with a defined fallback where Linux has no tray (ADR-001, ADR-002, §3.10). Signed builds and signed updates (§5.2). |
| R11 | **Private and safe with untrusted code.** (Brief §Essential) | No telemetry. An explicit threat model (§5.1). Git hardened against hostile repos. READMEs rendered in a sandbox. Credentials in the OS keychain only. |
| R12 | **Upgrades carry state forward.** (Brief lesson 18; gotchas B8) | Versioned, tested migrations, and a vault format version. |

## 2. Domain model

The user-facing concepts map one-to-one onto domain types. They use the same names in the API, the code and the data. The UI uses them too, except that "Source" is always phrased as "Stars from @x" or "Added by you" (design log D8).

| User concept | Domain type | Key facts |
|---|---|---|
| Vault | `Vault` | id, path, format version, state (`ready`, `moving`, `missing`), thresholds, disk margin, space limit |
| Source | `Source` | kind (`stars` or `added`), GitHub user id (identity) and current login, last complete listing, per-page change tags |
| Repo | `Repo` | **GitHub numeric id (identity)**, current full name, folder, history (`full` or `current`), upstream facts, local facts |
| Status | `Status` (derived, never stored) | `safe`, `updating`, `needsOK`, `cantUpdate`, `gone` |
| Preserved version | `PreservedVersion` | repo, kind (`rewritten`, `deletedRef`, `movedTag`, `repoGone`), original ref, commit, when |
| Activity | `ActivityEntry` | when, kind, repo or source, structured data |

The system also needs three concepts that users never see. Each is internal because exposing it would add a concept with no user benefit:

- **`Membership`**: a Source–Repo link with starred and left dates. The user sees it as "From @maya-dev" or "No longer starred · kept".
- **`Operation`**: one unit of work (download, update, upgrade, verify, vault move). It makes work idempotent, resumable and cancellable. The user only ever sees *Updating*.
- **`Problem`**: a typed reason that a repo or the vault can't progress, with a user sentence and actions (§4).

### What "Safe" promises

**Safe** means every commit and ref StarVault has seen for this repo is stored in the vault and can't be lost by anything upstream does. It's said about the *history* (or, for *current version only* repos, the latest version). It isn't said about the working folder.

Separate facts cover what Safe doesn't, and each one adds a clause to the repo's status sentence, never a different status word:

| Fact | Sentence clause |
|---|---|
| `folder: behind(yourChanges \| otherBranch \| rewritten \| updatesOff)` | "Your folder shows the version from 2 March…" |
| `folder: incomplete` | "Some files can't exist on this drive (for example `aux.c`). History is complete." |
| `lfs: true` | "Large files stored with Git LFS aren't kept, only their pointers." |

The guarantee is bounded by observation. StarVault preserves every state it has *seen*. A change made and undone upstream between two checks can't be seen. That window is under an hour for anything that changes `pushed_at`, and under a day otherwise (ADR-006). The Help text says so.

### Status words

These are the only words the UI may use.

| Status | Derived when (first match wins) |
|---|---|
| **Gone from GitHub** | `upstream ∈ {gone, blocked}` (confirmed, §3.2) |
| **Can't update** | `problem ≠ null` and it has lasted longer than 24 h. Daily retries continue, and success clears it. |
| **Needs your OK** | held by the history policy, the space limit, or the runaway guard (§3.7), and not yet allowed |
| **Updating** | an operation is running or queued, or there's no copy yet and nothing is holding it |
| **Safe** | a copy exists and none of the above apply. It's always shown with "updated …" or "last checked …". |

## 3. Architecture

### 3.1 Components and boundaries

```mermaid
flowchart TB
  subgraph App["StarVault app (one process)"]
    UI["UI window<br/>(library, detail, settings)"]
    README["README view<br/>(sandboxed, no API access)"]
    Tray["Menu bar / tray"]
    API["Vault API<br/>(typed commands, queries, change stream)"]
    subgraph Core["Core (UI-independent Go library)"]
      REC["Reconciler<br/>plans due work"]
      EXE["Executor<br/>priority classes, adaptive concurrency"]
      IDX["Index<br/>(local SQLite, migrations)"]
      GH["GitHub client<br/>(governor, conditional requests)"]
      GIT["Git engine<br/>(hardened, fetch-promote-preserve)"]
      DISK["Disk guard"]
      ACT["Activity + notifier"]
      SNAP["Vault writer<br/>(sidecars, index snapshot)"]
    end
    SEC["Credential store<br/>(OS keychain)"]
    OPEN["Openers<br/>(editor, file manager, terminal)"]
  end
  CLI["starvault CLI"]
  LOCAL[("App support (local disk)<br/>index.db, logs, preferences")]
  FS[("Vault folder<br/>owner/repo git folders<br/>.starvault/: vault.json, snapshot,<br/>staging, removed, opened")]
  GHAPI["api.github.com"]
  GITREM["github.com (git over HTTPS)"]
  OS["OS notifications"]

  UI --> API
  UI --- README
  Tray --> API
  CLI -. "user-only local socket" .-> API
  API --> IDX
  API --> REC
  REC --> EXE
  EXE --> GIT --> FS
  GIT --> GITREM
  REC --> GH --> GHAPI
  GH --> SEC
  EXE --> DISK
  EXE --> IDX
  IDX --> LOCAL
  SNAP --> FS
  IDX --> SNAP
  ACT --> OS
  EXE --> ACT
  API --> OPEN
```

- **Boundary 1: UI ↔ Vault API.** The UI holds no business logic and no secrets. It issues commands, runs queries and subscribes to a change stream. This replaces the prototype's "patch the list from events, then reload after 2 s" (key-flows §3) and its magic event names (gotchas #9). The README view sits *outside* this boundary. It's a sandboxed frame with no access to the API (§5.2).
- **Boundary 2: Core ↔ the outside world.** Every side effect goes through an interface: GitHub client, git engine, clock, filesystem and disk, keychain, notifier, opener. Tests fake each one. In the prototype, the parts that touched the Wails runtime couldn't be tested (principles P5).
- **Boundary 3: the vault folder.** It's the durable truth for content (§3.3). The app may be deleted, and the folder keeps working.

### 3.2 Data and control flow

**Reconciliation** replaces the job queue. The reconciler runs on launch, every minute, on network, drive and wake events, and on user commands. Each pass recomputes from facts which work is *due*, and asks the executor to *ensure* an operation per repo. Ensuring is idempotent: a second "Update now" finds the repo already in flight and does nothing, which fixes gotchas B3 by construction.

```mermaid
sequenceDiagram
  participant T as Trigger
  participant R as Reconciler
  participant G as GitHub client
  participant I as Index
  participant E as Executor
  participant X as Git engine
  T->>R: pass()
  R->>I: sources due? repos due? retries due?
  R->>G: star list pages, each with If-None-Match
  G-->>R: 304 or repos [id, name, size, pushed_at, …]
  R->>I: upsert by github_id, memberships, history policy
  R->>I: due = pushed_at differs from pushed_at_seen, or next_check_at passed
  R->>E: ensure(operation) per due repo, by priority class
  E->>X: download (staging, rename) or update (fetch, promote, preserve)
  X-->>E: outcome, preserved refs, bytes
  E->>I: facts, activity, next_check_at (with jitter)
  I-->>UI: change (revision n+1, changed ids)
```

**Disappearance detection.** A repo that leaves a source's list was either unstarred, missed, or lost upstream. The rules are strict, because a false "Gone" is a broken promise and a false "No longer starred" is noise:

1. Disappearance is evaluated only after a **complete** listing: every page returned 200 or 304, and the count matches the source's reported star count. A listing that errors (user not found, 5xx, 403 or 429) changes nothing.
2. A repo must be absent from **two consecutive complete listings** before anything happens.
3. **Circuit breaker.** If more than 5% of a source's memberships (or more than 50 repos) vanish at once, the listing is treated as suspect. Nothing changes, and Activity notes *"GitHub returned an unusual star list for @maya-dev; nothing was changed."*
4. Then it checks `GET /repositories/{id}`:

| Response | Meaning |
|---|---|
| 200 | Unstarred. The membership ends and the repo is kept ("No longer starred · kept"). |
| 404 | Deleted or made private → **Gone from GitHub**, if it's confirmed again at least an hour later |
| 451 with a `block` object (legal takedown), or 403 with a `block` object (disabled by GitHub) (assumption G6) | Blocked → **Gone from GitHub**, with the reason |
| 200 with a new `full_name` | Renamed or transferred. Identity holds by id, and the name is updated. |
| 5xx, 403, 429, or a network error | Unknown. It's retried later and never treated as gone. |

A git fetch that fails with "not found", or with an authentication error on a repo that was public, triggers the same check. GitHub answers 401 rather than 404 for repos it won't show (G8).

**Reappearance.** Repos that are Gone are probed by id once a day. If the **same id** is served again, updating resumes quietly. If a **different** repo appears at the same name, it's a different project, and it's never merged into the preserved copy. That protects against someone re-registering a deleted name ("repo-jacking"). If that new repo is starred, it gets its own folder, `owner/repo (2)`.

### 3.3 Source of truth for each piece of state

| State | Source of truth | Copies |
|---|---|---|
| Repo content, history, preserved versions | **The git folder** (`refs/starvault/*`, §3.6) | Listed in the index |
| Repo metadata (id, sources, starred and left dates, description, topics, allow decision, gone reason, preserved-version kinds) | **The index** | Mirrored to each repo's sidecar file `.git/starvault/meta.json` after every change, so the folder is self-describing |
| Vault identity, format, thresholds, sources (including empty ones) | **`.starvault/vault.json`** | Cached in the index |
| Activity, tombstones, schedules, operations | **The index** | The daily vault snapshot |
| Upstream facts | **GitHub** | Cached in the index with a fetched-at time |
| Status | **Derived** on read (§2) | — |
| Removed repos | **`.starvault/removed/<id>/`** plus a tombstone in the index | — |
| Vault location, window state, the login of the saved token | **App preferences** (per machine) | — |
| GitHub credential | **The OS keychain** | Never in files, logs, git or the UI |

**The index lives on the local disk, in app support, keyed by vault id** (ADR-004, revised). That keeps it fast when the vault is on a spun-down USB drive, safe from cloud-sync clients that tear SQLite files, and readable when the drive is unplugged. Portability comes from two copies in the vault:
- the **sidecars**, which carry per-repo metadata;
- the **vault snapshot** (`.starvault/index-snapshot.db`, written with `VACUUM INTO` daily and on quit), which carries Activity and tombstones.

**Opening a vault** that this computer's index doesn't know (another computer, a restore, or "I already have a vault") works like this:
1. Import the snapshot.
2. Reconcile it against the folders. The folders decide what exists. Sidecars decide per-repo metadata, with the newer `updated_at` winning. The snapshot supplies the rest.
3. Activity records *"Opened a vault last used on Maya's MacBook Air on 3 March."*

Only Activity newer than the last snapshot can be lost.

### 3.4 Interfaces

The Vault API is one typed surface for the UI, the tray and the CLI. Commands return `Result<T, Problem>`, never a bare status string. The prototype's errors were invisible to the UI (principles P10). Every input is validated in the core, not the UI (§5.2).

| Command or query | Purpose |
|---|---|
| `lookupProfile(login) → Profile` | First run and Add profile. Accepts `@x`, URLs and whitespace, and only sends well-formed logins. |
| `createVault(path, login)`, `openVault(path)` | First run: new vault, or "I already have a vault" |
| `summary() → Summary` | Summary line: counts, pause state, vault state |
| `listRepos(query, sort, cursor) → Page<RepoRow>` | Library, Find and the CLI. The query grammar is in spec §3.2. Keyset cursors are pinned to a revision. |
| `repo(id) → RepoDetail` | Detail pane, including preserved versions and their disk use |
| `activity(cursor) → Page<ActivityEntry>` | Activity view |
| `addSource(login)`, `removeSource(id, keepRepos)` | Sources. Adding shows the aggregate size estimate first. |
| `addRepos(urls[], history) → AddResult` | Manual add. Reports each URL it couldn't add, and why. |
| `allow(ids, history)`, `getFullHistory(ids)` | History policy. Works in bulk. |
| `switchToUpstream(id)` | Move a folder kept on an older version to GitHub's version |
| `updateNow(ids \| all)`, `pause(until)`, `resume()`, `verify(ids \| all)` | Expert controls |
| `removeRepos(ids) → Removal`, `restore(ids)`, `deletePermanently(ids)` | Removal. Undo is `restore` of the latest removal. |
| `open(id, opener)`, `openPreserved(versionId, opener)`, `closePreserved(versionId)` | Openers. `opener` is an id from a closed, detected list. |
| `setToken(token) → TokenInfo \| Problem`, `removeToken()` | Optional token (ADR-008). Validates it, checks permissions and expiry, and stores it in the keychain. |
| `moveVault(path) → Operation`, `cancel(opId)` | Moving (§3.9), cancelling |
| `settings()`, `updateSettings(patch) → Settings \| Problem` | Typed, validated, partial updates. Not "save the whole object on every keystroke" (gotchas B4). |
| `changes(sinceRevision) → stream<Change \| Resync>` | `{revision, repoIds[], summaryChanged, activityAdded}`, coalesced to at most 10 per second |
| `progress() → stream<Progress>` | Ephemeral download progress. It's not persisted and not part of revisions. |

**UI update model.** The UI re-queries the visible rows and the selected repo on each change. The revision is a persistent counter in the index. A consumer that falls behind, or reconnects, gets `Resync` and reloads the visible page.

**The CLI** uses the same API over a user-only local socket (a Unix socket with mode 0600, or a named pipe with a user-only ACL, never TCP). Its commands:
- read: `list`, `find`, `path`, `open`, `status`
- write: `add`, `update`

Read commands work without the app running by opening the index read-only. Write commands need the app. Output is `--json` or text. Exit codes: 0 ok, 1 error, 2 not found, 3 app not running.

### 3.5 Data model (index)

```mermaid
erDiagram
  SOURCE ||--o{ MEMBERSHIP : has
  REPO ||--o{ MEMBERSHIP : "belongs via"
  REPO ||--o{ PRESERVED_VERSION : keeps
  REPO ||--o| OPERATION : "in flight"
  REPO ||--o{ ACTIVITY : about
  SOURCE ||--o{ ACTIVITY : about
  SOURCE {
    int id PK
    text kind "stars | added"
    int github_user_id "identity; null for added"
    text login "current; updated on rename"
    text page_etags_json
    datetime last_complete_listing_at
    datetime removed_at
  }
  REPO {
    int id PK
    int github_id UK "identity"
    text full_name "current; updated on rename"
    text folder UK "relative; validated"
    text history "full | current"
    text hold "null | size | spaceLimit | disk | runaway"
    text allowed "null | full | current"
    text upstream "present | gone | blocked | unknown"
    int absent_listings "for disappearance rule"
    int upstream_size_kb "estimate"
    datetime upstream_pushed_at
    datetime pushed_at_seen "equality check"
    text default_branch
    text description
    text topics_json
    text language
    text folder_state "current | behind:reason | incomplete"
    bool lfs
    int submodules
    int disk_bytes "measured"
    int preserved_bytes "measured"
    datetime last_updated_at
    datetime last_checked_at
    datetime next_check_at
    datetime problem_since
    text problem_code
    datetime removed_at "tombstone"
  }
  MEMBERSHIP {
    int source_id PK
    int repo_id PK
    datetime starred_at
    datetime left_at
  }
  PRESERVED_VERSION {
    int id PK
    int repo_id
    text kind "rewritten | deletedRef | movedTag | repoGone"
    text original_ref
    text preserved_ref
    text commit
    datetime preserved_at
    text opened_path "null unless opened"
  }
  OPERATION {
    int id PK
    int repo_id "null for vault-wide"
    text kind "download | update | upgrade | verify | move"
    int priority
    datetime started_at
    int attempt
    text staging_path
  }
  ACTIVITY {
    int id PK
    datetime at
    text kind
    int repo_id
    int source_id
    text data_json
  }
```

**Migrations.** The index has a `schema_version` and ordered, transactional migrations, tested from every past version. A newer app migrates an older vault's `vault.json` and snapshot after backing them up. An older app opening a newer vault refuses with a clear sentence and touches nothing.

**Vault folder layout.**

```
~/StarVault/
  .starvault/                    # StarVault's own data (hidden)
    vault.json                   # id, format, sources, thresholds
    index-snapshot.db            # daily consistent copy of the index
    lock                         # holder: machine, pid, time (stale-safe)
    staging/<github_id>/         # downloads in progress (excluded from backups)
    removed/<github_id>/         # removed repos, restorable (see §3.9)
    opened/<repo>@<time>/        # preserved versions the user opened (git worktrees)
  charmbracelet/bubbletea/       # ordinary git folder
    .git/starvault/meta.json     # sidecar: this repo's metadata
  toolsmith/fastjson/
```

`staging/` and `opened/` are marked as excluded from backups (the Time Machine exclusion attribute; documented for other tools) and from Spotlight. Preserved versions open under `.starvault/opened/`, not beside the repo, so scripts that walk `*/*` see only real repos.

### 3.6 Git engine

This is the heart of R1. See ADR-005.

**Ref layout in each repo:**

| Namespace | Meaning | Who writes it |
|---|---|---|
| `refs/starvault/incoming/*` | Exact mirror of upstream after the last fetch (scratch) | `git fetch --prune`, scoped to this namespace only |
| `refs/starvault/heads/*`, `refs/starvault/tags/*` | **Authoritative** copy of upstream as StarVault has accepted it | Promotion transaction only |
| `refs/starvault/preserved/<kind>/<UTC time>-<short sha>/<ref>` | Preserved versions. Unique by construction (time plus commit), so two rewrites on one day can't collide. | Promotion transaction only |
| `refs/remotes/origin/*`, `refs/tags/*` | Convenience copies for people using plain git. Not authoritative. | Updated after promotion |

**First download.**
1. `git clone --no-checkout` into `.starvault/staging/<id>`, with full history for `full`, or `--depth 1 --single-branch` of the default branch for `current`.
2. Check the tree size and file count (`ls-tree -r -l`) against the disk guard before checkout (§3.7).
3. Check out, write the sidecar, then rename into the final folder.

A crash leaves only staging, which is swept on the next launch (brief lesson 10). Repos estimated above 1 GB are cloned in increments (shallow first, then deepened a year at a time), so an interruption loses at most one step (K5).

**Update (full-history repos).**
1. `git fetch --prune --no-tags origin '+refs/heads/*:refs/starvault/incoming/heads/*' '+refs/tags/*:refs/starvault/incoming/tags/*'`
   - Pruning touches only the scratch namespace.
   - The forced refspecs mean moved tags and rewrites are *observed* rather than rejected.
   - The repo's own refspec and prune configuration is never used.
2. **Promote.** After a fetch that succeeded, compare `incoming` with the authoritative refs and write the changes with `git update-ref --stdin`. (Phase 2 changed this from "whatever fetch's exit code was": a fetch that failed early leaves the scratch namespace stale or empty, which would look like deleted branches. Promoting only after success loses nothing, because the authoritative refs stay where they were and the next update tries again; §11.)
   - fast-forward: update the ref;
   - non-fast-forward: preserve the old tip, then update (`rewritten`);
   - missing upstream: preserve the old tip, then delete (`deletedRef`);
   - moved tag: preserve the old target, then update (`movedTag`).
   Promotion always uses **two ordered transactions**. The first creates the preserved refs and applies deletions and updates. The second creates refs that are new upstream. So `foo` replaced by `foo/bar` never conflicts, and a crash between them is safe: the next pass creates what's missing (K4).
3. **Crash safety.** Until promotion commits, the authoritative refs still point at the old tips, so nothing is unreferenced. A crash or a failed fetch just means the next pass promotes again. **Preservation fails closed**: if preserved refs can't be written, the authoritative refs aren't advanced.
4. **Working folder** (best-effort convenience, never at the cost of the user's work). StarVault advances the checked-out branch with `merge --ff-only` **only if all of these hold**:
   - HEAD is the branch StarVault checked out, tracking the default branch;
   - HEAD equals the last tip StarVault put there, so there are no local commits;
   - `git status --porcelain` is empty, including untracked files that aren't ignored;
   - there's no `index.lock`;
   - the update is a fast-forward.

   Otherwise the folder stays where it is, and `folder_state` records why:
   - **`rewritten`:** upstream rewrote history. The folder is never moved silently (principle 1, and a compromised upstream shouldn't be able to swap what you're reading); the user chooses **Switch to GitHub's version**.
   - **`yourChanges`** or **`otherBranch`:** the user is working in the folder.
   - **`updatesOff`:** the Advanced setting "Update working folders: never" is on.

   If upstream renames the default branch and the folder is otherwise current, StarVault follows it.

**Update ("current version only" repos).** StarVault fetches the default branch at `--depth 1` and moves the folder forward under the same conditions. **Earlier versions aren't kept.** That's what "current version only" means, and the repo's sentence says *"Earlier versions, and protection against rewritten history, need full history."* Without that rule, every shallow update would look like a rewrite and grow the vault without bound. Deletion protection still holds: if the repo vanishes, the last version is kept. **Get full history** runs `fetch --unshallow`, switches the refspec to all branches and tags, and the repo becomes `full`.

**Repo gone.** StarVault freezes it: no fetches, only the daily reappearance probe by id. It records a `repoGone` preserved version that points at every head.

**Maintenance.**
- Git's automatic gc is off (`gc.auto=0`, `maintenance.auto=false`), and expiry is never (`gc.reflogExpire=never`, `gc.pruneExpire=never`).
- StarVault repacks each repo weekly when idle.
- It **verifies** each repo monthly, spread across the month, with `git fsck --connectivity-only`, plus a full fsck quarterly. A damaged repo is repaired by re-fetching if upstream still has it. Otherwise it's reported (*"3 files in fastjson's history are damaged on disk"*).
- **Verify vault now** is in the Help menu.

**Which git.** Always StarVault's own bundled, pinned git, on every platform, never the system's (ADR-003, K1). Every feature used here exists in it (K2).

**Hardening** (threat model, §5.1). Every invocation:
- runs with an **allowlisted environment**: `PATH`, `HOME`, locale, and the proxy variables, with proxy credentials redacted from logs;
- sets `GIT_CONFIG_NOSYSTEM=1`, and points `GIT_CONFIG_GLOBAL` at **StarVault's own config file**, which holds the hardening defaults and `safe.directory` for the vault (external drives can make repos look as if another user owns them, K8). From the user's global config, StarVault reads only `http.proxy`, `http.sslCAInfo`, `http.sslCAPath` and `http.sslBackend`, and passes them with `-c`;
- overrides keys that can execute commands, which a hostile or restored `.git/config` could set: `core.fsmonitor=false`, `core.hooksPath=<empty dir>`, `core.sshCommand=`, `credential.helper=`, `diff.external=`, `core.pager=cat`, `filter.lfs.*=` and `GIT_LFS_SKIP_SMUDGE=1`;
- restricts transport: `protocol.allow=never`, `protocol.https.allow=always`, `http.followRedirects=initial`, `http.sslVerify=true`, and `http.lowSpeedLimit=1000` with `http.lowSpeedTime=60`;
- protects checkouts: `core.protectNTFS=true`, `core.protectHFS=true`, `core.longpaths=true` on Windows, `core.autocrlf=false`, `core.precomposeunicode=true` on macOS, and `submodule.recurse=false`;
- checks objects: `transfer.fsckObjects=true`, with non-security legacy messages (for example `badTimezone`, `missingSpaceBeforeDate`, `zeroPaddedFilemode`) set to ignore so that old repos still archive, while the security-relevant checks stay fatal (K7);
- always builds the clone URL as `https://github.com/<full_name>.git` from the API's answer, never from user input. It puts `--` before positional arguments, uses argv only, and never builds a shell string.

Public git transfers are **anonymous**. The GitHub credential is never given to git (§5.2).

**Not used: blobless or partial clones.** They download file contents on demand, so a repo that later disappears would be incomplete at the moment it matters (R1).

### 3.7 History policy, disk guard and the runaway guard

See ADR-009.

| Estimate (GitHub `size`) | Policy |
|---|---|
| ≤ 1 GB | Full history |
| 1–8 GB | **Current version only**, automatically, with a notice and **Get full history** |
| > 8 GB, or past the space limit, or past the disk margin | **Needs your OK** |

- **Disk margin.** Keep at least max(10 GB, 5% of the volume) free, **capped at 50 GB**.
- **Space limit.** Optional. It's offered on first run when the estimate is more than a quarter of free space, and always available in Settings. Once the vault reaches the limit, new downloads wait under Needs your OK.
- **Before an operation**, StarVault reserves 1.5× its estimate against the margin. For a clone, before checkout, it compares the real tree size and file count from `ls-tree` with the remaining room. A repo whose working tree would be more than 4× its estimate is held, because that's a decompression bomb or a bad estimate (*"Much larger than GitHub reported; waiting for your OK"*).
- **During an operation**, StarVault counts the bytes git reports and checks free space every 2 seconds. A breach cancels the operation cleanly and discards staging.
- **Measured size.** After each operation StarVault stores `disk_bytes` (using `git count-objects` for history, and a single walk after checkout) and `preserved_bytes`. The summary sums measured bytes only.
- **Runaway guard.** If preserving a repo's rewritten history would grow it by more than max(1 GB, its own size) within 24 h, StarVault stops updating that repo and holds it: *"This repo rewrites its history constantly. Keeping every version would use about 6 GB a day."* Everything already preserved stays. This bounds the abuse path where an upstream force-pushes huge random histories.

### 3.8 Scheduling and adaptive concurrency

- **Star lists.** Checked hourly per source, **page 1 first**, because the list is newest-first and that's where new stars appear (G3). The remaining pages follow, each with a conditional request (stored ETag per page).
  - The budget assumes **every page costs a request**, because star counts change most pages within an hour (G4). 304s are a bonus (G1).
  - Without a token, a source with more pages than the budget allows has its other pages checked round-robin, and the summary says so: *"Without a GitHub token, checking all 4,000 stars takes about 3 hours. New stars still arrive within the hour."*
  - The token offer appears at about 1,500 stars.
- **A repo is due** when the listing's `pushed_at` **differs from** `pushed_at_seen`, the value recorded when its last update began. That's an equality check, so clock skew and listing lag can't lose a push. A repo is also due when `next_check_at` passes, which is 24 h with ±2 h of jitter, so wake-ups don't cause a stampede. Tag pushes and branch deletions are assumed to change `pushed_at` (G9). If they don't, they ride the daily check, and the docs say so. **Archived repos** can't change until they're unarchived, so they're checked weekly (G12).
- **Manual repos.** Checked by id in batches under the governor. With a token, one GraphQL query covers up to 100 repos, using node ids stored when each repo is added (G11).
- **Priority classes**, highest first:
  1. user commands;
  2. updates for repos known to have changed, and Gone checks;
  3. first downloads, smallest first;
  4. daily checks and verification.

  During a long first download, one slot is always reserved for class 2, so "changed within the hour" survives a 9,000-repo first day.
- **Governor.** A per-host token bucket. When GitHub signals a limit, the governor reads the reset time and pauses API work until then (story 1.4). Git transfers have their own limiter, because anonymous clones are throttled at undocumented levels (G10).
- **Concurrency.** AIMD: start at 4, add 1 every 5 minutes without throttle signals (up to 8), and halve on a throttle signal (429, 5xx, connection reset) or when disk write latency rises sharply, as on a busy USB disk. A slow transfer of a big repo isn't a signal. A hidden config value can set a lower ceiling, but it's not in the UI (design log D13).
- **Retries.** A failure sets `next_check_at` with exponential backoff (1 min → 6 h, with jitter). After 24 h the repo shows *Can't update*, and it **keeps being retried daily**. Success clears it. Offline, asleep and DNS-after-wake failures are **vault-level** (`net.offline`), and they don't count against any repo.
- **Battery and metered networks.** When the OS reports Low Power Mode or a metered connection, StarVault defers downloads over 100 MB. Star checks continue. Settings: "On metered connections: wait / continue".

### 3.9 Removal, the vault lock and moving

- **Removal.** Removed repos are renamed into `.starvault/removed/<id>/`. It's instant, on the same volume, and doesn't depend on the OS Trash, which is missing or auto-emptied on some volumes.
  - Undo and **Restore** are a rename back, with no re-download.
  - Removed repos stay for 30 days, then go to the system Trash, except:
    - repos that are **Gone from GitHub**, or have **preserved versions** or **local changes**, which never leave `removed/` without an explicit **Delete permanently**;
    - removing those asks for confirmation first, because *"This may be the only copy that exists."*
  - The disk guard counts `removed/` as reclaimable and offers **Empty removed (12 GB)**.
  - A removal cancels any operation on the repo first.
- **Folders changed by hand.** A repo folder deleted outside StarVault is recorded as removed, with a note in Removed, and Restore re-downloads it. A folder that was moved or renamed inside the vault is found again by its sidecar.
- **Vault lock.** `.starvault/lock` holds the machine, pid and a heartbeat. It's an OS advisory lock where the filesystem supports one, with a stale-lock rule otherwise. Two computers sharing one external drive therefore can't both write.
- **Move vault** is a vault-level state machine:
  1. Enter `moving`: drain in-flight operations, and refuse mutating commands with a sentence.
  2. Copy repo by repo, using `lstat` and never following symlinks. Verify each one (file count, bytes, and `git fsck --connectivity-only`). Record progress, so a move that's interrupted or cancelled resumes from the last verified repo.
  3. **Commit point:** write `vault.json` in the new place, switch the preference, then write a `moved_to` marker in the old `vault.json`, so the two copies can never both act as the same vault.
  4. Run `git worktree repair` for opened preserved versions, then delete the old folder.

  **Use existing vault folder…** covers people who copied the vault themselves (rsync) or are opening one on a new computer (§3.3).

### 3.10 Platform services

macOS, Windows and Linux are all launch platforms (owner decision). Each OS service sits behind one interface in the core, with one implementation per platform:

| Service | macOS | Windows | Linux |
|---|---|---|---|
| Window and webview | WKWebView (Wails v3) | WebView2 | WebKitGTK |
| Tray | Menu bar extra | Notification area | StatusNotifierItem. Where there's no tray host (stock GNOME), closing the window minimises it instead (ADR-001, P2). |
| Start at login | Login item | Per-user startup entry | XDG autostart `.desktop` file |
| Notifications | User Notifications | Toast notifications | freedesktop notifications over D-Bus |
| Credential store | Keychain | Credential Manager | Secret Service. No plaintext fallback (P4). |
| Trash (end of the 30-day Removed period) | Finder Trash | Recycle Bin | freedesktop Trash |
| Opening | Finder, detected editors and terminals | Explorer, detected editors and terminals | `xdg-open`, detected editors, `$TERMINAL` or a detected terminal |
| Metered network and power saving | Expensive or constrained network, Low Power Mode | Network cost, Battery Saver | NetworkManager `Metered`, power-profiles-daemon (P9) |
| Backup and indexing exclusion | Time Machine exclusion attribute, `.metadata_never_index` | Documented in Help | Documented in Help |
| Packages | Signed, notarised `.dmg` | Signed installer | AppImage, `.deb` and `.rpm`, each carrying the bundled git |
| Bundled git | Pinned build | MinGit (pinned) | Pinned static build |

**Not at launch: Flatpak and Snap.** Their sandboxes block arbitrary vault folders and launching the user's editors and terminals, which are core features.

## 4. Errors

Errors are values. Every failure becomes a `Problem`:

```
Problem {
  code      // stable, e.g. github.rateLimited, disk.margin, repo.gone, git.failed
  scope     // vault | source | repo
  sentence  // user-facing, from the voice table (spec §9)
  detail    // technical; stderr is redacted and stripped of control characters
  retry     // never | auto(at) | user
  actions   // e.g. [addToken], [moveVault, showLargest], [tryAgain]
}
```

| Code | Scope | User sees | Recovery |
|---|---|---|---|
| `net.offline` | vault | "Offline · last checked 3 h ago" | Automatic when the network is back |
| `github.rateLimited` | vault | "Waiting on GitHub's hourly limit until 14:05" | Automatic at reset, or [Add a GitHub token] |
| `github.listingSuspect` | source | Activity line only (§3.2) | Next listing |
| `github.auth` | vault | "Your GitHub token expired on 3 June" (or "…was revoked") | [Add a new token]. Works anonymously meanwhile. |
| `github.userNotFound` | source | "No GitHub user called maya-dve" | Edit |
| `repo.gone` / `repo.blocked` | repo | Status *Gone from GitHub*, plus the reason | None needed. Resumes automatically if the same repo returns. |
| `repo.runaway` / `repo.oversized` | repo | Needs your OK, with the reason (§3.7) | Allow, or leave as is |
| `git.failed` | repo | "Couldn't update since Tuesday: GitHub closed the connection" | Automatic retries, then daily, plus [Try again] |
| `git.damaged` | repo | "3 files in this repo's history are damaged on disk" | Automatic re-fetch if upstream has them |
| `disk.margin` / `vault.spaceLimit` | vault | "Paused: 9 GB free…" / "Your vault reached its 200 GB limit" | Automatic when space frees, or [Move vault] [Empty removed] [Change limit] |
| `vault.missing` | vault | "Archive SSD isn't connected" | Automatic on mount |
| `vault.lockedElsewhere` | vault | "This vault is in use by StarVault on Maya's iMac" | Read-only until it's released |
| `vault.newerFormat` | vault | "This vault was used by a newer StarVault. Update the app to open it." | Update |
| `index.corrupt` | vault | Full-window explanation | [Rebuild index] from the snapshot and folders |

Rules:
- A `Problem` never deletes or overwrites a copy (R1).
- Vault-scope problems pause the relevant work and appear once, in the summary line.
- Repo-scope problems appear on that repo only.

## 5. Security and privacy by design

### 5.1 Threat model

| Adversary | Can do | In scope: StarVault must… | Out of scope |
|---|---|---|---|
| **Malicious repo author** | Craft any content: refs, paths, objects, `.gitattributes`, README HTML, description and topic strings, huge or decompression-bomb trees | Never execute repo content. Never let content escape its folder. Never let README or metadata reach the app's API. Bound disk use. | What the user does with the code afterwards, like building it. StarVault mustn't make that riskier (opening shows a one-time "this is other people's code" note). |
| **Compromised or re-registered upstream** | Push malicious commits, rewrite history, recreate a deleted name | Preserve what was there before. Never move a folder across a rewrite silently. Never merge a different repo id into a preserved copy (§3.2). | Detecting a malicious but ordinary fast-forward commit |
| **Network attacker** | Intercept or redirect traffic | Use HTTPS only with verification, the system CA store, and redirects only on the initial request | — |
| **Lure** (a URL or profile the user is persuaded to add) | Pass a crafted URL or login | Parse strictly (host `github.com` only, GitHub's login and name rules). Show the aggregate size before adding a source. Reject embedded credentials. | The user choosing to keep a hostile repo |
| **Other local users and processes** | Read files, connect to sockets | Make app-support and `.starvault` user-only (0700/0600). Use a user-only CLI socket, never TCP. Keep the token in the keychain only. | Malware running as the same user |
| **Hostile or restored vault** (a shared drive, a backup) | Plant `.git/config` keys, symlinks, odd folder names, a crafted snapshot | Override executable git config (§3.6). Re-validate every path from the index, snapshot or sidecars (realpath under the vault root, no symlink traversal) before open, remove or move. | — |
| **The app's own supply chain** | Tamper with releases, dependencies or bundled git | Sign everything, sign update manifests, pin dependencies, run vulnerability scans (§5.2) | A compromised developer machine with signing keys (mitigated by a separate update key held offline) |

### 5.2 Controls

- **Credentials.**
  - **There's no sign-in app in v1** (owner: "not right now, maybe later"). The only credential is an optional **read-only GitHub token** that the user creates on GitHub and pastes. It's offered only when it helps (§3.8). StarVault guides the creation: it opens GitHub's token page and says exactly which options to pick (a fine-grained token, public repositories read-only, no permissions).
  - The token lives in the OS keychain: macOS Keychain, Windows Credential Manager, or Secret Service on Linux. **On Linux without Secret Service**, it isn't stored: the token lasts for the session only, and Settings says so. There's no plaintext fallback.
  - It's used **only for `api.github.com`**. It's never given to git, never written to files, URLs, process arguments or logs, and never sent to the UI.
  - A pasted token is checked before it's saved. StarVault calls `/rate_limit` and `/user`, reads the expiry date, and for classic tokens reads `X-OAuth-Scopes`. If it can write, the user sees: *"This token can change your repos. StarVault only needs to read."* Seven days before it expires, the summary line mentions it once.
  - **Remove token** deletes the local copy and links to GitHub's token settings, to revoke it there.
  - A device sign-in (an OAuth or GitHub App) can be added later without changing anything else, because `setToken` is the only place a credential enters the core (ADR-008).
- **Untrusted content.**
  - Hooks, filters, fsmonitor, LFS smudge and submodule recursion are all disabled (§3.6). Nothing from a repo is ever executed.
  - **Folder names** must match GitHub's owner and name rules. StarVault rejects `.`, `..`, trailing dots or spaces, `.git`, and Windows reserved names (which get a `_` suffix). Case-insensitive collisions get ` (2)`. The resolved path must sit under the vault root.
- **README rendering.**
  - READMEs render in a **sandboxed frame** (`sandbox` with no scripts and no same-origin, content passed as `srcdoc`, its own CSP `default-src 'none'; style-src 'unsafe-inline'; img-src` empty by default). It has **no bridge to the Vault API**.
  - Markdown is rendered to HTML and then sanitised with a pinned allowlist. It forbids script, svg, iframe, object, form, base, meta, link and style elements, and `srcset`.
  - README size and nesting depth are capped.
  - **Show images** adds `img-src https:` for that README only, because loading images tells third-party servers what you're reading.
  - Relative images and links resolve through a handler that serves files only from inside that repo (realpath containment, no symlinks).
  - Links open externally only for `http`, `https` and `mailto`. The main window never navigates.
  - Names, descriptions, topics, notification text and git messages render **as text only**, with bidi and control characters stripped.
- **Opening code.**
  - Openers are a closed list of detected apps. An expert can add a custom command in Settings: a template run as argv with `{path}`, never through a shell.
  - Openers pass absolute paths after `--`.
  - StarVault never bypasses an editor's workspace-trust prompt.
- **Network.** StarVault talks only to:
  - `api.github.com`;
  - `github.com` for git;
  - `avatars.githubusercontent.com` for profile pictures;
  - this project's signed update manifest;
  - README image hosts, and only after **Show images**.

  The profile lookup is sent only for well-formed logins, after a 600 ms pause in typing. The User-Agent is honest (`StarVault/<version>`); the prototype's imitation of a browser is gone (brief lesson 3).
- **Notifications** put the repo name only in the body, so the OS "hide previews on lock screen" setting hides it.
- **Telemetry: none.** **Copy diagnostics** shows a preview first. It replaces home and vault paths with `~` and `<vault>`, and includes repo names only if the user ticks "Include repo names".
- **App integrity.**
  - Releases are signed: macOS Developer ID plus notarisation (including the bundled git), Windows Authenticode, and signed Linux packages.
  - Auto-update downloads only a manifest signed with a key separate from the GitHub account. It refuses rollbacks, and it installs when no operation is running.
  - The release pipeline uses 2FA, protected tags, CI actions pinned by hash, lockfiles, `npm ci --ignore-scripts`, `govulncheck`, and an SBOM.
  - StarVault ships its own git everywhere, so a critical git CVE means a StarVault release within 7 days.
- **Data at rest.** A star list can be personal. The index (app support) and `.starvault` are user-only. Help explains that a vault in a synced or backed-up folder copies that list too, and that preserved versions may contain things a maintainer deliberately removed (secrets, legally removed content).
- **Cloud-synced folders.** At vault creation, known sync-client folders (iCloud Drive, Dropbox, OneDrive, Google Drive) get a warning: *"Cloud-synced folders upload your whole vault and can damage git folders. Choose another folder?"* The user may continue.

## 6. Observability

- **Logs.** Structured JSON lines, rotating at 5 × 10 MB, in app support (not the vault). Each operation logs its repo id, kind, duration, bytes, outcome and problem code. Secrets and proxy credentials are never logged, and redaction is tested.
- **Internal metrics.** Durations, throttle signals and disk latency feed the concurrency control (§3.8). They're never sent anywhere.
- **Activity** is the user-facing record and logs are the developer-facing one; they never mix. Activity collapses noise: deleted non-default branches are one line per repo per day (*"12 deleted branches kept"*), and routine updates are one line per day.
- **Diagnostics bundle:** the app version, OS, git version and source, vault format and state, counts per status, problem codes, and the last two log files after scrubbing (§5.2).

## 7. Extension points

There are deliberately few:

| Extension point | Interface | First uses |
|---|---|---|
| **Source kinds** | `SourceKind { list(ctx) → stream<UpstreamRepo>, check(id) }` | `stars` and `added`. Later: GitHub star lists, private repos (the owner said "later"), other hosts. |
| **Openers** | `Opener { id, name, detect(), open(path) }` | Editors (VS Code, JetBrains, Zed, Sublime, the system default), file manager, terminal, custom argv template |
| **Keepers** (per-repo extras) | `Keeper { applies(repo), fetch(repo) }` | Later, opt-in: Git LFS content, wikis, release assets (spec, Not doing) |
| **CLI** | The Vault API over the local socket | Scripts and automation |

There are no plugins and no in-app scripting.

## 8. Testing strategy

- **Core, with fakes:**
  - A scripted fake GitHub: 10,000-star pagination, per-page 304s, unstar during pagination, truncated listings, 5xx storms, rate-limit resets, 404, 451, renames, and a re-registered name with a new id.
  - A fake clock (skew and jumps) and a fake disk (filling up, slow writes).
- **Git engine against real git and local fixtures.** Scenarios:
  - force-push; two rewrites in one day; branch deleted and then `foo` → `foo/bar`;
  - moved tag; shallow update; shallow rewrite; unshallow;
  - dirty, ahead, untracked-collision, detached and other-branch folders; `index.lock`;
  - a kill at every step of fetch and promotion;
  - case collisions and reserved names on case-insensitive and NTFS-like volumes;
  - an empty repo, legacy malformed objects, and a hostile local `.git/config` (fsmonitor, hooks, filters);
  - symlink escapes, and a tree bomb.
- **The git fixture suite doubles as the check of git assumptions K1–K10** ([assumptions.md](assumptions.md#3-gits-behaviour-experiment-e5)). There's no separate git experiment.
- **A scenario test for every edge case in the brief.** §10 is the traceability table.
- **Migrations:** fixtures for every past `schema_version`, and opening a vault from a snapshot. (No prototype import: the prototype was never published.)
- **UI:** component tests for every state in spec §4, sanitiser tests against an XSS corpus, automated accessibility checks, and keyboard-only flows.
- **End to end:** the real app with a sandboxed home folder and the GitHub and git hosts redirected to local fixtures, in test builds only. This generalises the sandboxed-`HOME` trick from onboarding ([development.md](../development.md#running-the-app)). It runs on macOS, Windows and Linux.
- **CI gates:** core tests, UI tests, type checks that exclude generated code (the prototype had 99 false `svelte-check` errors), `govulncheck`, the licence check, and E2E smoke on all three OSes.

## 9. Technology choices

Each has a decision record.

| Decision | Choice | Record |
|---|---|---|
| Product form | One desktop process: a window plus a tray. The core is a UI-independent library. The CLI talks over a local socket. | [ADR-001](decisions/ADR-001-product-form.md) |
| Desktop shell | Keep Go and Svelte, and move to Wails v3 (the owner confirms it's ready). Go only, with no second stack. macOS, Windows and Linux at launch. | [ADR-002](decisions/ADR-002-desktop-shell.md) |
| Git engine | StarVault's own bundled, pinned git CLI on every platform, hardened, replacing go-git | [ADR-003](decisions/ADR-003-git-engine.md) |
| Index | SQLite, kept, **on the local disk**, with sidecars and a snapshot in the vault | [ADR-004](decisions/ADR-004-index-storage.md) |
| Preservation | Fetch into a scratch namespace, then promote and preserve in one transaction | [ADR-005](decisions/ADR-005-preservation.md) |
| Change detection | The star list as the change feed, with per-page conditional requests, an equality check, and strict disappearance rules | [ADR-006](decisions/ADR-006-change-detection.md) |
| Identity | GitHub numeric id, with the folder as a separate mapping | [ADR-007](decisions/ADR-007-identity.md) |
| Auth | Anonymous first. An optional read-only token, offered in context, kept in the OS keychain and used for the API only. A sign-in app later. | [ADR-008](decisions/ADR-008-auth.md) |
| History policy and disk guard | 1 GB and 8 GB thresholds, a capped margin, an optional space limit, and a runaway guard | [ADR-009](decisions/ADR-009-history-policy.md) |
| Status | Derived, never stored | [ADR-010](decisions/ADR-010-derived-status.md) |

## 10. Edge cases: where each is handled

| Brief lesson or edge case | Handled by | Test |
|---|---|---|
| 1. Pasted whitespace and URLs | `lookupProfile` normalisation, strict parsing | unit |
| 2. 10,000+ stars | Per-page streaming, governor, round-robin when anonymous, virtual list, local index | fake-GitHub scenario |
| 3. Rate limits (the "Mimic Browser" misdiagnosis) | Governor, conditional requests, page 1 first, token offered in context | fake-GitHub scenario |
| 4. Renames and transfers | Identity by `github_id` (ADR-007). "Now called…" plus **Move folder**. | fake-GitHub scenario |
| 5. Revisit large-repo choices | `allow` and `getFullHistory` (bulk). Threshold changes re-evaluate held repos only. | unit |
| 6. Two kinds of progress | Summary line ("Finding your stars…" vs "downloading 4"). Ephemeral progress stream. | UI state test |
| 7. Huge repos | History policy, Needs your OK, tree-size check before checkout (§3.7) | scenario |
| 8. Fidelity vs space | Full by default, current version only for 1–8 GB, Get full history | git fixture |
| 9. "Already up to date" is normal | A fetch with no changes records `last_checked_at` and nothing else | git fixture |
| 10. No half copies | Staging plus rename. Staging is swept on launch. | killed-clone fixture |
| 11. Interrupted work | `operations` table. Promotion is re-run after a crash. | kill-at-every-step fixture |
| 12. Asking twice | Reconciler: one operation per repo | unit |
| 13. Invalid settings | Typed settings, closed choices | unit |
| 14. Moving the vault | Move state machine with a commit point (§3.9) | E2E, kill mid-move |
| 15. User edits in a copy | Working-folder contract (§3.6) | git fixture |
| 16. Estimates vs disk | `upstream_size_kb` estimate, `disk_bytes` measured | unit |
| 17. First-run failure recovery | Nothing is saved until `createVault` succeeds. Offline → "Start when online". | UI state test |
| 18. Upgrades | Migrations, `vault.json` format, refusal of a newer format | migration tests |
| 19. Private-repo expectations | No promise in the UI. A later source kind. | copy review |
| Deleted, private or blocked upstream | Disappearance rules (§3.2) | fake-GitHub scenario |
| Name re-registered after deletion | Reappearance by id only (§3.2) | fake-GitHub scenario |
| History rewritten, branch or tag deleted or moved | Promotion and preservation (§3.6) | git fixture |
| Upstream rewrites constantly | Runaway guard (§3.7) | git fixture |
| Unstar, then re-star | Membership ends and the repo is kept. Re-star reopens it with no re-download. | scenario |
| Disk full | Disk guard, reservation, tree-size check (§3.7) | fake disk |
| Vault drive unplugged | Local index, `vault.missing`, read-only | E2E |
| Vault in a cloud-synced folder | Index is local. Warning at creation (§5.2). | E6 |
| Same vault from two computers | Vault lock (§3.9) | E2E |
| Folder deleted or renamed by hand | §3.9 | scenario |
| Case collisions, reserved names, long paths | Folder suffix, `folder_state: incomplete`, `core.longpaths` | fixture on NTFS-like and case-insensitive volumes |
| Empty repo | The download succeeds with an empty folder and the note "This repo is empty on GitHub" (K6) | git fixture |
| Git LFS and submodules | Pointers and gitlinks kept as they are. LFS is stated in the sentence. "Add these 3 submodules to your vault" is offered. | fixture |
| Hostile repo config or README | Hardening (§3.6), sandboxed README (§5.2) | hostile fixtures, XSS corpus |

## 11. Where phase 2 differs from this design

Phase 2 (the living vault) built §3.2, §3.6 (updates), §3.7 (the runaway guard) and §3.8, plus the tray and notifications from §3.10. These are the places where the code chose differently from the text above, or settled something the text left open. The constants are in `core/domain/tuning.go`.

| Topic | This design | What phase 2 does, and why |
|---|---|---|
| Promotion after a failed fetch (§3.6) | Promote whatever fetch's exit code was | Promote only after a fetch that succeeded. A fetch that failed early leaves `incoming` stale or empty, which would read as deleted branches. Nothing is lost: the authoritative refs stay put, and the next update tries again. |
| How often the reconciler runs (§3.2) | Every minute | Every 30 s (`Recheck`), so a finished retry or a due check doesn't wait a minute. A pass that finds nothing due costs only index reads. |
| Wake events (§3.2) | Network, drive and wake events | Wake is detected without an OS hook: the wall clock jumps against the monotonic clock. Waking clears an offline pause and runs the hourly star check at once. There's no network-change hook yet: an offline pause is retried on its own schedule. A missing drive is noticed by looking, not by an OS event (§12). |
| The circuit breaker (§3.2, rule 3) | More than 5% of a source's memberships, or more than 50 repos | The same, but only when **at least 5** repos vanish at once (`BreakerMinAbsent`). Without that floor, unstarring one repo from a list of 15 would look suspect, and small lists could never shrink. |
| Git "not found" (§3.2, G8) | A "not found" or authentication failure on a repo that was public triggers the disappearance check | Every git "not found" or authentication failure schedules the check. Until private repos arrive (later), every repo StarVault keeps was public. |
| Update now while paused | Not specified | Update now resumes updates first, then updates. Asking for an update is a clear sign the user wants updates. |
| "Until tomorrow" (spec §1) | Not specified | Until local midnight. |
| Counting downloads | Not specified | The summary line and the tray say "downloading" only for repos with **no copy yet** (`Counts.ToDownload`). Routine updates make kept repos *Updating* for a moment, and the line shouldn't flicker into a download state every time. |
| App menu | Not specified | StarVault sets its own menu: the default Wails menu binds ⌘R to Reload, which would swallow Update now. The Repo menu has Update Now (⌘R), Update Everything Now (⇧⌘R), Pause Updates ▸ and Resume Updates. View has Activity (⌘Y). Settings is ⌘,. |
| Settings (spec §1) | A Settings window with every section | A dialog with only the Behaviour section: keep updating with the window closed, start at login, notifications. The rest arrives with the features it controls (phase 3 added Vault; phase 4 adds the others). |
| Context menu (spec §1) | Update now is also in the library's context menu | Built in phase 4, with bulk actions. |
| Battery and metered networks (§3.8) | Defer downloads over 100 MB | Not built yet: phase 5, with the real-machine checks it needs (owner decision, 2026-12-21). |
| Manual repos and GraphQL (§3.8) | Checked by id in batches | Built in phase 4, one conditional request per repo (§13). |

**Development-only overrides** used to test all of this are compiled out of release builds; [configuration.md](../configuration.md) lists them. The important one is `STARVAULT_TIMESCALE`, which makes hours pass in minutes for the self-test and the soak.

## 12. Where phase 3 differs from this design

Phase 3 (big and safe) built the rest of §3.3, §3.6 (maintenance), §3.7 and §3.9, the missing-drive state from §4 and the folder warning from §5.2. As in §11, these are the places where the code chose differently, or settled something the text left open.

| Topic | This design | What phase 3 does, and why |
|---|---|---|
| Moving within one volume (§3.9) | Copy and verify every time | One rename of the whole folder. It can't half-succeed, needs no space, and takes no time. Other volumes copy and verify as designed. |
| Changes made while the vault moves (§3.9) | Not specified | Repos stay usable during the copy, so what each original looked like is recorded. A repo that changed is copied again before the commit, and anything that changed after that stays in the old folder and is named in Activity. Without this, deleting the old folder would delete the user's work. |
| Cancelling a move (§3.9) | A cancelled move resumes from the last verified repo | An **interrupted** move resumes. **Cancel** ends the move and deletes what it copied, so no half vault is left on the other drive. |
| `git worktree repair` after a move (§3.9, K10) | Run for opened preserved versions | Built in phase 4, with opened versions. |
| Repair (§3.6) | Refetch into the copy | Fetch into a clean scratch repository, then move the pack in. git refuses to refetch over a damaged object it already holds. The old packs go only when a repack has read every object from the new ones. |
| Damage that can't be repaired (§3.6) | A `git.damaged` problem | A `damaged` count of its own, shown as Can't update. The problem columns are cleared by an update that succeeds, and an update doesn't repair older history. |
| Checks and repacks (§3.6) | Routine work, class 4 | Class 4, but in memory only and one at a time, when nothing else runs. They don't count as operations, so the repo doesn't flicker to Updating, and anything else that wants the repo stops them. |
| Verify Vault Now | Not specified | A full check of every copy, using all slots but one. It waits while updates are paused. |
| Get full history (§3.6) | Deepen in steps, a year at a time | One `fetch --unshallow`, run as an update. An interrupted upgrade starts over and changes nothing. |
| Empty removed (§3.9) | Doesn't say what happens to irreplaceable repos | It skips them, and the window says how many it kept. Each needs its own Delete permanently. |
| Drive events (§3.2) | An OS event when a drive comes or goes | The reconciler checks for this vault's `vault.json` on every pass, and every 5 s while it's missing. That works the same on every system, and also catches a folder that was renamed or replaced. |
| The vault lock (§3.9) | An OS lock, or a stale-lock rule | Both: the OS lock decides on one computer, and another computer's heartbeat is honoured for 5 minutes even if the OS lock is free, because network filesystems don't always pass locks on. |
| Space limit and allowed repos (§3.7) | Not specified | Allowing one repo takes it past the limit without changing the limit. |

## 13. Where phase 4 differs from this design

Phase 4 (breadth) built the rest of §3.4 and §3.5, §3.8's token and hand-added repos, §5.2's README, opening and diagnostics controls, §6, and the command line from §7. As above, these are the places where the code chose differently, or settled something the text left open.

| Topic | This design | What phase 4 does, and why |
|---|---|---|
| Checking hand-added repos (§3.8, ADR-006) | With a token, one GraphQL query for up to 100 repos | One conditional REST request per repo: daily, or hourly with a token. 5,000 requests an hour is plenty for repos added by hand, and it avoids a second API and storing node ids. Repos no longer starred, or from a profile no longer followed, are checked the same way, because no star list speaks for them either. |
| Sharing the hourly budget (§3.8) | Not specified for several profiles | Each list gets a share of what's left this hour, so a long one doesn't starve the others. Lookups by id wait while less than a third is left. |
| After you stop following a profile (spec §3.6) | Keep its repos, or remove them | Kept repos get a sidebar entry of their own, **No longer followed**, and go on updating (owner decision, 2026-12-22). Repos with no copy yet leave the library. The index keeps the profile and its memberships, so following it again brings everything back. |
| Checking a pasted token (§5.2) | `/rate_limit` and `/user` | `/user` alone: its reply also carries the hourly limit, the expiry date and, for classic tokens, the scopes. GitHub doesn't say what a fine-grained token may do, so the warning about tokens that can write covers classic ones; for fine-grained ones, StarVault lists what to choose. |
| A token GitHub refuses | Not specified | StarVault carries on without it, says so once, and tries it once more at the next launch, in case the refusal was a mistake. |
| Deep pages of the library (assumption P3) | Keyset paging, if offset paging got slow | The ordered ids of a query are worked out once per revision and kept, and a page is a slice of them. Keyset paging can't jump when the scrollbar is dragged, and Select All needs the ids anyway. |
| README text in Find (ADR-004) | In the index's FTS5 table | In a file of its own beside the index, `readme.db`, with only which words each README has. The index, and the snapshot of it in every vault, stay small, and the words can always be read again. Words of three letters or more are looked for. |
| The README's frame (§5.2) | Content passed as `srcdoc` | Loaded from an address nobody can guess on the app's own handler, with its policy also in the response's headers. The policy is as designed. So is the sandbox, except on Windows, where the frame has the app's origin (`allow-same-origin`, still no scripts), because Wails doesn't hear of a click on a link from a frame without one. What keeps a README harmless there is the allowlist, the policy and running no scripts. |
| README links (§5.2) | Open externally | Each link is a number under the README's address, and opens in a small hidden frame inside it. The handler looks the number up, opens the browser and answers "no content". A webview has no hook for a link that leaves a sandboxed frame without scripts, and WebKit empties a frame whose own link is answered that way. |
| README images and relative links (§5.2) | A handler that serves files from inside the repo | Images in the repo are embedded in the page, up to 2 MB each and 8 MB together, and relative links open the file on GitHub. So there's no file handler for hostile content to reach. Files are read through Go's `os.Root`, which no symlink can leave. |
| Opened versions (§3.5) | `opened/<repo>@<time>/`, left out of backups and Spotlight | `opened/<repo>@<date>/`, as locked git worktrees, so git doesn't forget them while a drive is away. Leaving `staging/` and `opened/` out of backups and Spotlight is phase 5, with packaging. |
| Closing an opened version | Not specified | Deletes its folder, and asks first if files in it were changed. Removing a repo closes its opened versions, and refuses if one holds the user's changes. |
| New size limits (ADR-009) | Decided when a repo is first seen | A change in Settings → Advanced also applies to repos that have no copy yet and that the user hasn't decided about. Copies stay as they are. |
| Openers (§7) | VS Code, JetBrains, Zed, Sublime Text | Those, plus Cursor, Windsurf, VSCodium and Android Studio, and one command of the user's own. Terminals are found the same way. Only macOS's Terminal has been tried by hand. |
| Diagnostics (§6) | The last two log files | The last 200 lines, at most 40,000 characters: enough to see what happened, and short enough to read before copying it. |
| Logs (§6) | One line per operation, with the repo's id | As designed, with times in UTC. The id is the index's, which means nothing outside this computer. |
| The command line's socket (§3.4) | A Unix socket, or a named pipe on Windows | A Unix socket everywhere: Windows 10 and later have them, with no new dependency. If the data folder's path is too long for one, it goes into a private temporary folder, and a note in the data folder says where. |
| The command line's program (ADR-001) | The same API over the socket | A separate small program, because a Windows app with a window can't print to the terminal that started it. Commands that only read go to the index directly, read-only, so they work while the app is closed. |
| Starting offline (story 1.4) | "Start when online" | As designed. While GitHub can't be reached, the lookup tries again every 5 s. Pressing the button starts the vault when an answer arrives, and **Don't start** calls it off. |
