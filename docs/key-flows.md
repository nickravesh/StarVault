# Key flows

> Last verified against commit `68c7150` plus the uncommitted working tree on 2026-12-10. "Probe" and "Live" evidence are described in [`_onboarding/ledger.md`](_onboarding/ledger.md).

Five flows cover everything the app does:

1. [First-run onboarding](#1-first-run-onboarding)
2. [Metadata sync (fetch stars)](#2-metadata-sync-fetch-stars)
3. [Download (Sync All)](#3-download-sync-all)
4. [Large-repo review](#4-large-repo-review-gatekeeper)
5. [Settings change](#5-settings-change)

There's also app startup (see [architecture.md](architecture.md#startup-sequence)) and AutoSync, which is flow 3 triggered from `App.startup` (working tree only).

## Event contract (backend → UI)

All UI updates driven by background work arrive through these events. Handlers live in `App.svelte → onMount`.

| Event | Emitted by | Payload | UI handler |
|---|---|---|---|
| `sync:start` | `SyncMetadata` (once) | `{name: "Fetching GitHub Stars..."}` | Ignored. The handler filters this exact name. |
| `sync:start` | Pool worker | `{name: "<owner/repo>"}` | `updateRepoStatus(name, 'syncing')` |
| `sync:success` | Pool worker | `{name}` | `updateRepoStatus(name, 'synced')`, then refresh `GetVaultStats` (working tree) |
| `sync:error` | `SyncMetadata` | `{name: "System" \| "GitHub API", msg}` | `alert("Error: " + msg)`. The handler branches on `data.name === "System" \|\| data.name === "GitHub API"`, and every other name is treated as a repo. |
| `sync:error` | Pool worker | `{name: "<owner/repo>", msg}` | `updateRepoStatus(name, 'error')`. `msg` is only `console.error`ged. |
| `metadata:complete` | `SyncMetadata` (end) | `{msg: "Found N repositories (M skipped)"}` | `loadData()`. `msg` is only logged. |

Events identify repos by **name**, not id. The meaning of `sync:start` and `sync:error` depends on magic `name` values.

---

## 1. First-run onboarding

**Trigger:** the app starts with `has_onboarded: false` (a fresh `config.json`).

```mermaid
sequenceDiagram
  participant U as User
  participant A as App.svelte
  participant W as OnboardingWizard
  participant G as Go App
  participant C as config.json
  A->>G: GetSettings()
  G-->>A: Settings (has_onboarded=false, max_auto_download_size=1)
  A->>W: show wizard (localSettings = copy of store)
  U->>W: step 2 Browse
  W->>G: SelectDirectory()
  G-->>W: path or ""
  U->>W: step 3 username + token, step 4 workers 1-20
  U->>W: step 5 Launch
  W->>G: CompleteOnboarding(localSettings)
  G->>C: Save (has_onboarded=true)
  G-)G: go SyncMetadata()  (flow 2)
  G-->>W: "Onboarding Complete"
  W->>A: onComplete() → hide wizard, setTimeout(loadData, 500)
```

Hops:
1. `App.svelte → onMount` awaits `settings.init()`. If `has_onboarded` is false, it sets `showWizard = true` and doesn't call `loadData`.
2. `OnboardingWizard.svelte` copies `$settings` into `localSettings`. Step 2 requires a non-empty `root_path`. Step 3 requires a non-empty `github_username`, and the token is optional.
3. `finishSetup → CompleteOnboarding(localSettings)`, in `app.go`. It forces `HasOnboarded = true`, replaces `a.config.Settings`, saves, and starts `go a.SyncMetadata()`.
4. `settings.updateLocal(localSettings)`. Note that this local copy still has `has_onboarded: false`, because the Go side set it, not the JS side.
5. The wizard closes. Repos appear when `metadata:complete` triggers `loadData()`, or at the 500 ms fallback, whichever finds data.

What's **not** in the wizard: the size limit. The user inherits the Go default of **1 MB**, so most repos become `skipped` (see [gotchas](gotchas.md#known-bugs)). Onboarding doesn't start any downloads either. The user has to click "Sync All".

**Failure paths**

| Failure | What happens |
|---|---|
| The user cancels the folder dialog | `SelectDirectory` returns `""`, and "Next" stays disabled. |
| `config.Save` fails (disk or permissions) | The method returns `"Error saving config: …"`. The wizard **ignores the return value** and closes anyway, and `SyncMetadata` isn't started. On the next launch, `has_onboarded` is still false on disk, so the wizard shows again. (Inferred from code.) |
| Bad username, or GitHub unreachable | Handled in flow 2: an alert, and the list stays empty. `has_onboarded` is already true, and **no UI re-runs the fetch** (no username field in Settings, no "refresh stars" button). The only recovery is to edit `config.json` by hand (set `has_onboarded: false`) and restart. |

---

## 2. Metadata sync (fetch stars)

**Trigger:** only `CompleteOnboarding`, through `go a.SyncMetadata()`. `SyncMetadata` is also bound to JS, but no frontend code calls it.

Hops, in `app.go → SyncMetadata`:

1. Read `GithubUsername` and `GithubToken` (both trimmed), and `sizeLimitKB = MaxAutoDownloadSize*1024`, from in-memory settings.
2. If the username is empty, emit `sync:error {name:"System"}` and return.
3. Emit `sync:start {name:"Fetching GitHub Stars..."}`.
4. Loop `page = 1…`: `GET https://api.github.com/users/{username}/starred?per_page=100&page={page}`. The request sends a spoofed Chrome `User-Agent`, `Accept: application/vnd.github.v3+json`, and `Authorization: Bearer <token>` when a token is set. The HTTP client has **no timeout** (`&http.Client{}`).
5. Decode into `[]GithubRepo{id, full_name, clone_url, size}`. Stop on an empty page.
6. For each repo:
   - `local_path = filepath.Join(RootPath, full_name)`
   - status is `skipped` if `sizeLimitKB > 0 && size > sizeLimitKB`, otherwise `pending`
   - upsert with `ON CONFLICT(name)`. The conflict rules are in [data-model.md](data-model.md#repository-status-lifecycle).
7. Stop after page 101 (`if page > 100 { break }`), i.e. at most 10,100 stars.
8. Emit `metadata:complete {msg}`. The UI calls `loadData()`.

Data transformation: GitHub `full_name` becomes `name`, `clone_url` becomes `url`, and `size` (KB) becomes `size_kb`. `local_path` is derived from the **current** `RootPath`.

**Failure paths**

| Failure | Behaviour | Evidence |
|---|---|---|
| Network error | `sync:error {name:"GitHub API", msg}` (UI alert), then return. Rows from earlier pages stay. No `metadata:complete`, so the UI doesn't reload until the next `loadData`. | code |
| HTTP status ≠ 200 (404 unknown user, 403 rate limit, 401 bad token) | Same as a network error, with the message "Status N: Check username/token". | code |
| Body isn't a JSON array | Logged, then `break`. **`metadata:complete` is still emitted**, as if the fetch had succeeded. | code |
| A row's upsert fails (e.g. the pre-UNIQUE schema) | Printed to stdout and not counted. Processing continues. | probe F2 |
| Hang (no timeout) | The goroutine blocks indefinitely. No UI indicator either way. | inferred from code |
| Private stars | **Inferred:** `/users/{u}/starred` lists public stars only, even with a token, and clones carry no credentials anyway. The wizard's "Required for private repos" doesn't hold. | L31 |

Concurrency: `SyncMetadata` reads `a.config.Settings` without a lock while the UI may be calling `UpdateSettings`. This is a data race in Go terms; I haven't seen it cause a problem.

---

## 3. Download (Sync All)

**Triggers:** the header "Sync All" button. `DownloadRepositories` (flow 4). `App.startup` when `AutoSync && RootPath != ""` (working tree only).

```mermaid
sequenceDiagram
  participant A as App.svelte
  participant G as App.StartSync
  participant D as SQLite
  participant Q as JobQueue (cap 1000)
  participant W as worker ×MaxWorkers
  participant R as Remote / disk
  A->>G: StartSync()
  G->>D: SELECT … WHERE status='pending'
  loop each row
    G->>Q: AddJob (blocks if full)
  end
  G-->>A: "Started syncing N repositories..."
  Note over A: isSyncing=false after 1s, loadData() after 2s
  W->>Q: receive job
  W-)A: sync:start {name}
  W->>D: status=syncing, last_sync=now
  W->>R: SyncRepo: clone depth 1, or pull depth 1
  alt ok
    W->>D: status=synced, last_sync=now
    W-)A: sync:success {name}
  else error
    W->>D: status=error, last_sync=now
    W-)A: sync:error {name, msg}
  end
```

Hops:
1. `App.svelte → handleSync` sets `isSyncing = true`, which disables the button (`disabled={isSyncing}`). It then `await`s `StartSync()`, and only **after the await resolves** schedules `isSyncing = false` (1 s later) and `loadData()` (2 s later). So a double click is blocked only for about 1 s after `StartSync` returns. Normally that's quick. If `StartSync` blocks (queue full, 0 workers), the button stays disabled and the spinner never stops.
2. `app.go → StartSync`: if `RootPath` is empty it returns an error string, which the UI **ignores**. Otherwise it iterates `pending` rows and calls `pool.AddJob(Job{id, name, url, local_path})` for each.
3. `engine/pool.go → worker` (a `for range JobQueue` loop): emit, update status, `SyncRepo`, update status, emit.
4. `engine/git.go → SyncRepo(url, destination)`:
   - If `destination` doesn't exist: `git.PlainClone(dest, {URL, Depth: 1, Progress: os.Stdout})`. Intermediate `owner/` dirs are created by go-git.
   - Otherwise: `PlainOpen(dest)`, `Worktree()`, `Pull({RemoteName: "origin", Depth: 1})`. `NoErrAlreadyUpToDate` counts as success.
5. UI: events patch the store. The 2 s `loadData()` then replaces the store from the DB.

Persisted: the `status` and `last_sync` columns, and the working tree on disk.

**Already-synced repos are never refreshed.** `StartSync` selects only `pending`, and nothing in the UI moves a `synced` row back to `pending`: the Review modal lists only `skipped`, and a metadata re-run leaves `synced` alone. So the `Pull` branch of `SyncRepo` runs only when a job's directory already exists, for example a duplicate job (B3), or a `pending` row whose folder was cloned earlier by some other route. Once a repo is archived, its copy stays at that snapshot. (Verified from code: the `StartSync` query, the `skippedRepos` filter and the upsert `CASE`.)

If the app quits, jobs still in the in-memory queue are lost, but their rows are still `pending` (a row becomes `syncing` only when a worker takes it), so the next Sync All or AutoSync picks them up again. Rows already taken by a worker stay `syncing`.

**Failure paths**

| Failure | Behaviour | Evidence |
|---|---|---|
| Clone fails (bad URL, network, auth) | Status `error`, event with the go-git message (e.g. "repository not found"). go-git removes the partly created dir. | probe E2/E3, live |
| Pull fails (local changes, non-fast-forward, corrupted repo, a non-git dir already at the path) | Status `error`. The repo stays in `error` until `DownloadRepositories` includes it, which no UI does for `error` rows. | code. Non-fast-forward **not tested**. |
| `UpdateRepoStatus` fails (DB locked beyond the 5 s busy timeout) | The error is ignored. The DB status may lag what the events say. | code |
| App quits mid-clone | Row stays `syncing` forever (`StartSync` only reads `pending`). **Inferred:** the partial clone dir remains, and a later sync that reaches it would try `Pull` on a broken repo. | code |
| `StartSync` called again before workers drain | **Duplicate jobs:** every still-`pending` row is enqueued again (3 calls × 3 rows = 9 jobs). **Inferred:** two workers can run `SyncRepo` on the same dir concurrently. | probe C4 |
| More than 1000 pending | `AddJob` blocks inside `StartSync` while it holds an open `SELECT` cursor. It unblocks as workers drain, and the UI's `await` waits that long. | probe D1 (0-worker variant) |
| `MaxWorkers == 0` at launch | No workers. Nothing ever downloads, and once 1000 jobs are queued `StartSync` blocks forever, so the "Sync All" spinner never resets. | probe D1, L42 |
| `local_path` is stale after `RootPath` changed | Clones go to the **old** root. | probe B2 |

---

## 4. Large-repo review (gatekeeper)

**Trigger:** the "Review (N)" header button, shown when any row in the store is `skipped`.

1. `App.svelte`: `skippedRepos = $repos.filter(status === 'skipped')` is passed to `LargeRepoModal`.
2. The user ticks checkboxes. "Download Selected" calls `DownloadRepositories(selectedIds)`, then `onClose()`.
3. `app.go → DownloadRepositories`: `UPDATE … SET status='pending' WHERE id=?` for each id (errors ignored), then `return a.StartSync()`. That runs flow 3 for **all** pending rows, not just the selected ones.
4. UI: worker events update the cards. **Inferred:** the modal doesn't call `loadData`, so the selected rows still show `skipped` in the store until the first `sync:start` for them arrives. Live: after a few seconds `huge-repo` showed `synced`, and the Review button disappeared.

"Ignore All" just closes the modal. Nothing is persisted, so the button stays until the rows change.

**Failure paths:** the same as flow 3. Also, if `RootPath` is empty, the rows become `pending` but nothing is queued, and the error string is ignored by the modal.

---

## 5. Settings change

**Trigger:** any input in `SettingsView.svelte`.

1. Each `oninput` / `onCheckedChange` calls `settings.setKey(key, value)`.
2. `settingsStore.setKey` builds `{...current, [key]: value}`, then calls `UpdateSettings(newState)` **fire-and-forget**, without awaiting or checking the result. It runs on every keystroke.
3. `app.go → UpdateSettings` replaces `a.config.Settings` wholesale, calls `Save()` (rewriting `config.json`), and sets `a.pool.MaxWorkers`.

Effect timing per setting:

| Setting | Takes effect |
|---|---|
| `root_path` | For **newly inserted** rows only (at the next metadata sync, which has no UI trigger). Existing rows keep their `local_path`. |
| `github_token` | At the next `SyncMetadata`. Never used for git. |
| `max_workers` | **Next launch only.** Workers are started once. |
| `max_auto_download_size` | At the next `SyncMetadata`, which has no UI trigger. |
| `auto_sync` | Next launch (working tree). |

**Failure paths**

| Failure | Behaviour | Evidence |
|---|---|---|
| A number field is cleared or invalid | `parseInt` gives `NaN`, which becomes JSON `null`, which Go decodes as **`0`**, and that's persisted. `max_workers: 0` disables downloads after a restart. `max_auto_download_size: 0` means unlimited. | live, probe A2 |
| A value is out of range (e.g. workers 500) | No validation on either side. The HTML `min`/`max` attributes aren't enforced on typed input. | code |
| Save fails | Returns an error string that nobody reads. The in-memory settings are already replaced. | code |
| Fast typing | Several concurrent `UpdateSettings` calls. `Save` is mutex-guarded, so each write is whole. **Inferred:** last write wins, and the calls are ordered by IPC arrival. | code |
