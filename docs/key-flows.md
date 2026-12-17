# Key flows

> Verified against commit `1e733d8` (branch `phase-2-living-vault`) on 2026-12-17. Each flow names the test that exercises it; those tests passed when I ran them (**Ran**). The product intent behind these flows is [spec §3](redesign/02-product-spec.md) and [system design §3.2–§3.8](redesign/03-system-design.md#32-data-and-control-flow).
>
> Flows 1–7 are the first minute and what keeps it safe; 8–11 are the living vault (phase 2).

## 1. First run (onboarding)

```mermaid
sequenceDiagram
  actor U as User
  participant W as Welcome.svelte
  participant S as vault.Service
  participant G as github.Client
  participant E as estimate goroutine
  U->>W: types "@maya-dev"
  W->>W: normalizeLogin, wait 600 ms
  W->>S: LookupProfile("maya-dev")
  S->>G: GET /users/maya-dev, then /users/maya-dev/starred?per_page=1
  G-->>S: Profile (star count from the Link header)
  S->>E: start estimate
  S-->>W: Profile
  loop each star page (100 per page)
    E->>G: GET /users/maya-dev/starred?page=n (star+json)
    E->>E: add each repo to the space breakdown
    E-->>W: vault:change {estimate: "maya-dev"}
    W->>S: Estimate("maya-dev")
  end
  U->>W: Start keeping my stars
  W->>S: CreateVault(folder, "maya-dev")
  S->>E: take the pages read so far, stop
  S-->>W: VaultInfo
  W->>W: show the library
```

**Typing a username** (`frontend/src/lib/Welcome.svelte:45`). The window accepts `maya-dev`, `@maya-dev` and profile URLs, and only looks up text that can be a login (`frontend/src/lib/login.ts:5`, mirroring `core/github/login.go:19`). It waits for typing to pause for 600 ms, and ignores answers to older lookups. `github.LookupProfile` reads `/users/<login>`, then counts stars by asking for one per page and reading the last page number from the `Link` header. Profiles are cached for 10 minutes, so retyping a name costs nothing (`core/github/client.go:90`).

**The estimate** (`core/vault/estimate.go:47`). Each successful lookup starts, or reuses, one background estimate per login. It reads star pages until a page has fewer than 100 repos or reaches the last page, adding each repo to a `SpaceBreakdown`: how many get full history, how many current version only, how many wait for an OK, and the bytes each would take (`core/domain/history.go:51`). Each page emits a change event naming the login, and the window fetches `Estimate(login)` (`frontend/src/lib/Welcome.svelte:38`). An estimate that fails is restarted by the next lookup of the same login (`core/vault/estimate.go:51`).

**The folder** (`frontend/src/lib/Welcome.svelte:33`). The window asks for `DefaultFolder()` (`~/StarVault`) and `CheckFolder(path)`. `CheckFolder` validates the path and reads the free space and margin of the volume, walking up to the nearest folder that exists (`core/vault/estimate.go:143`). **Change…** opens the native folder dialog (`vaultservice.go:126`). If the estimate is bigger than the free space minus the margin, the window says so but still lets the user start; repos that don't fit wait (`frontend/src/lib/Welcome.svelte:124`, `:211`).

**Start keeping my stars** calls `CreateVault(path, login)` (`core/vault/create.go:210`):

1. Refuse if a vault is already open (`vault.exists`).
2. Validate the folder (`core/vault/create.go:138`): not empty, `~` expanded, absolute, not the disk root or the home folder, not StarVault's data folder, not a system folder, and either missing, empty (ignoring `.DS_Store`, `Thumbs.db`, `desktop.ini`, `.localized`) or already a vault. Failures are `input.path` with a sentence. `TestCreateVaultValidation` checks that a refused folder is left untouched (`core/vault/vault_test.go:336`).
3. Look the user up again (from the cache).
4. If the folder already holds `.starvault/vault.json`, open that vault instead ([§ 4](#4-adopting-existing-copies)).
5. Create the folder and `.starvault/staging`, write `vault.json` with a new id, the source and the thresholds, and `README.txt` (`core/vault/create.go:235`).
6. Open the new index in the data folder, record the source and a `vaultCreated` activity (`core/vault/create.go:250`).
7. Take the pages the estimate already fetched, upsert them and store their ETags, so the library is full at once and nothing is fetched twice. If those pages include the last one, mark the listing complete (`core/vault/create.go:252`).
8. Write `settings.json` with `lastVault` (`core/vault/create.go:270`).
9. `start` (`core/vault/create.go:398`): create the git engine for this vault (find git, write its config with this vault as a safe directory, require git ≥ 2.40) and the disk guard, then start the reconciler. Its first pass starts a listing that continues from the page after the estimate's last. Then emit a change.

The window switches to the library with `firstRun` set (`frontend/src/lib/Welcome.svelte:116`). While a listing runs, the summary line says *Finding your stars… N so far* (`frontend/src/lib/summary.ts:40`). When the first repo turns Safe, the library selects it, scrolls it into view, and the detail pane says *Try it: press Return to open …*. The hint waits until the list's rows are at least as new as the summary that counted the Safe repo, since the list refetches its rows only after the summary moves the revision (`frontend/src/lib/Library.svelte:100`).

The listing goroutine reads the rest of the star list newest star first, one page at a time. It upserts each page and, when a page changed anything, emits a change and kicks the reconciler, so downloads start while later pages still load (`core/vault/listing.go:22`, `core/vault/listing.go:66`).

**Tests:** `TestFirstMinute` (`core/vault/vault_test.go:123`): a 30-star user with one 2 GB repo (current version only) and one 20 GB repo (held). It checks the estimate's breakdown, that creating the vault makes at most one more API request, that 29 repos turn Safe and the held one isn't downloaded, that every kept repo has a sidecar and its files checked out, that the 2 GB repo is shallow, that staging ends up empty, that change events arrive, and that Open and Reveal work while opening a held repo is refused.

## 2. Smallest-first downloads

```mermaid
flowchart TD
  T["reconciler pass<br/>launch, kick, wake, or every 30 s"] --> F{"paused, offline,<br/>or no free slot?"}
  F -- yes --> T
  F -- no --> Q["work, by priority class:<br/>1 requested (Update now)<br/>2 changed upstream<br/>3 first downloads, smallest first<br/>4 routine daily checks"]
  Q --> A{"download: a sidecar with<br/>this github id in the vault?"}
  A -- yes --> DONE["FinishDownload → Safe<br/>(no network, no reservation)"]
  A -- no --> R{"Reserve 1.5 × estimate"}
  R -- "no room" --> P["vault problem disk.margin<br/>stop filling"]
  R -- ok --> O["StartOperation → Updating"]
  O --> C["git clone --no-checkout<br/>into staging/GITHUB_ID"]
  C --> B["record refs/starvault/*"]
  B --> S{"working files fit?"}
  S -- no --> H["hold = disk → Needs your OK"]
  S -- yes --> K["reset --hard: check out"]
  K --> M["write sidecar, measure,<br/>rename into owner/repo"]
  M --> DONE
```

**The reconciler** (`core/vault/reconcile.go:45`) runs a pass when the vault opens, whenever it's kicked (a listing changed something, an operation ended, a command arrived), every `Recheck` (30 s), and after the computer wakes. A pass (`reconcile.go:87`) records a heartbeat, stops if updates are paused, retries disk holds and notes *Can't update* repos, starts listings and gone probes that are due, and then fills the free slots.

**`fill`** (`core/vault/reconcile.go:144`) starts work while there are free slots: 4 at first, growing by one every 5 minutes without a throttle signal up to 8, and halving on one (429, 5xx, a connection reset; `reconcile.go:319`, constants in `core/domain/tuning.go:40`). It takes work in priority order: repos the user asked to update, then repos that changed upstream (`ChangedRepos`), then first downloads (`NextDownloads`), then routine checks (`RoutineChecks`, `core/index/work.go:84`–`:102`). Downloads and routine checks may use every slot but one, so a change upstream is fetched within the hour even during a long first download.

`NextDownloads` returns repos with no copy, not removed, upstream present, not held, past their retry time and with no operation in flight, **ordered by GitHub's size, smallest first**. Smallest first is over the repos known so far: a small repo on a later star page can start after a bigger one from an earlier page.

**Adoption comes first.** Before reserving anything, `fill` checks whether the vault folder already holds this repo ([§ 4](#4-adopting-existing-copies)). If so, it's recorded as Safe without downloading.

**`start`** (`core/vault/reconcile.go:246`) reserves 1.5 × the estimated disk use ([§ 5](#5-disk-margin-pause)), records an `operations` row (the repo shows Updating), and starts the operation's goroutine.

**One download** (`core/vault/executor.go:23`):
1. Clear any stale staging folder, `<vault>/.starvault/staging/<github id>`.
2. `Clone` (`core/gitengine/clone.go:53`): `git clone --no-checkout --progress --no-recurse-submodules`, plus `--depth 1 --single-branch` for current version only, from `https://github.com/<full_name>.git`. git's `--progress` lines become `vault:progress` events, throttled to one per 100 ms per download, plus each phase reaching 100%.
3. Record the baseline refs (`refs/starvault/heads/*`, `refs/starvault/tags/*`). An empty repo stops here and is kept as it is.
4. Sum the size of the files `HEAD` would check out (`git ls-tree -r -l`), and ask the disk guard whether they fit. If not, stop before checkout.
5. `git reset --hard HEAD` checks the files out.
6. **Place** (`core/vault/executor.go:68`): choose the folder ([data-model.md](data-model.md#the-vault-folder)), write the sidecar into the staging folder, measure it, and `os.Rename` it to `<vault>/<owner>/<repo>`. From this moment the copy exists, so `FinishDownload` is recorded even if StarVault is quitting: folder, measured size, history, `last_updated_at`, the first routine check a day later, and cleared problems (`core/index/work.go:201`). The repo is Safe.

Whatever happens, the reservation is released and the reconciler is kicked when the goroutine ends.

**When an operation fails** (`core/vault/executor.go:254`), a download's staging folder is removed and:

| Cause | What happens | Status afterwards |
|---|---|---|
| Cancelled (quit, pause, or the vault closing) | `CancelOperation`; nothing is recorded | Updating, then whatever it was |
| The working files don't fit | `hold = disk`, and the size needed is remembered in memory | Needs your OK |
| Offline (`net.offline`), or git hit a full disk (`disk.margin`) | All work pauses for `Recheck` and the vault problem is set. The repo isn't charged an attempt. | Updating, then whatever it was |
| GitHub won't serve it (`git.notFound`) | As below, **and** a by-id check is scheduled, because the repo may be gone ([§ 10](#10-stars-that-change-new-unstarred-renamed-gone)) | As below |
| Anything else (`git.failed`, `internal`) | `FailOperation`: the problem and the `attempts` count are stored, and the next attempt waits 1 min, 5 min, 15 min, 1 h, 3 h, then 6 h, each ±10% (`core/vault/reconcile.go:346`, `core/domain/tuning.go:92`). `problem_since` keeps the start of the run. | Updating, then **Can't update** once the run lasts more than 24 h; from then on it's retried daily |

`classify` turns git's stderr into a code and a sentence: unreachable host means offline; "repository not found", "authentication failed" or a 401 or 404 means GitHub won't let StarVault download it (deleted or private, G8); a 403 is retried; a dropped connection is retried; an fsck error or invalid path means the repo contains something unsafe (`core/gitengine/clone.go:278`). The `attempts` count is stored in the index, so backoff survives a relaunch.

**Tests:** `TestSmallestFirst` runs one worker over 12 repos and checks the completion order (`core/vault/vault_test.go:221`). `TestDueWorkClasses` checks the queues and their order at the index level (`core/index/living_test.go:207`). `TestRetryAfter` and `TestAIMD` cover backoff and concurrency (`core/vault/living_test.go:444`, `:426`). The engine tests cover full and shallow clones, empty repos, the tree-size stop, fsck, missing repos and cancellation (`core/gitengine/engine_test.go`).

## 3. Quit and resume

**Closing the window isn't quitting** ([§ 11](#11-closing-the-window-the-tray-and-pausing)). StarVault quits from Quit StarVault in the tray or app menu, ⌘Q, or closing the window when the user chose **Quit when I close the window**.

**Quitting.** `ServiceShutdown` → `Service.Close` cancels the vault's context and waits for its goroutines (`core/vault/service.go:252`). Cancelling kills git's whole process group. A download records `CancelOperation` and its staging folder is removed. An update leaves the authoritative refs where they were: promotion either committed or didn't. A download that had already been renamed into place is recorded with a background context, so it isn't lost. **A half-copied repo never appears in the vault**: it's either in staging or complete.

**Crashing or being killed** skips all that. `operations` rows and staging folders are left behind, and the next open cleans both. A promotion cut short between its two transactions is completed by the next update (K4).

**Resuming** (`core/vault/create.go:279`, `openAt` at `create.go:316`):

```mermaid
sequenceDiagram
  participant A as App.svelte
  participant S as vault.Service
  participant I as index
  A->>S: OpenLastVault()
  S->>S: read settings.json → lastVault
  S->>S: read .starvault/vault.json in the vault (missing → vault.missing)
  S->>I: open vaults/ID/index.db in the data folder, migrate (newer → vault.newerFormat)
  S->>I: EnsureStarSource for each source in vault.json
  S->>I: ClearOperations (forget in-flight work)
  S->>I: ReleaseHolds(disk) (disk holds get one retry per launch)
  S->>S: empty .starvault/staging
  S->>I: missed an hourly check while quit? → pausedWhileQuit activity, "catching up"
  S->>S: restore a pause from settings.json, start the git engine and reconciler
  S-->>A: VaultInfo → library
```

Repos that were downloading have no copy and no operation, so they're simply next in line again. A star list is checked at once if its hour has passed, using the stored ETags. If StarVault missed at least one hourly check while it wasn't running, Activity records *Updates were paused while StarVault was quit* and the summary line says *Catching up on changes since …* until the first listing is done and nothing changed is waiting (`core/vault/create.go:387`).

If the vault can't be opened, the window shows the problem's sentence with **Try again** and **Choose another vault…** (`frontend/src/lib/VaultProblem.svelte`). A vault on a disconnected drive gives `vault.missing`: *StarVault can't find your vault at … If it's on a drive, connect it.*

**Tests:** `TestQuitMidDownloadAndResume` quits while a 48 MB fixture is downloading, checks that every git folder in the vault has a sidecar (no half copies), then reopens the vault in a new service and waits for the repo to turn Safe (`core/vault/vault_test.go:245`). `TestKillAtEveryStep` kills an update after each promotion step and checks the next update finishes the job (`core/gitengine/update_test.go:389`). `TestPausedWhileQuitIsNoted` (`core/vault/living_test.go:388`).

## 4. Adopting existing copies

A vault folder carries what's needed to rebuild its index: `vault.json` names its sources, and each repo's sidecar names its GitHub id. Adoption is how a vault opened on a new computer, or after its index was lost, avoids downloading everything again.

**Ways in:**
- **I already have a vault…** on the welcome screen opens the folder dialog, then `OpenVault(path)` (`core/vault/create.go:292`). The folder must contain `.starvault/vault.json`, otherwise: *That folder isn't a StarVault vault.* No login is needed, because the sources come from `vault.json`.
- **Start keeping my stars** on a folder that already holds a vault opens it, and adds the looked-up user to `vault.json` as a new source if they aren't one (`core/vault/create.go:210`, `hasSource` at `create.go:306`).

With a fresh data folder there's no index for that vault id, so `index.Open` creates an empty one. `openAt` records the sources from `vault.json`, and since none has a complete listing, each lists again from page 1. As repos appear with no copy, the reconciler picks them up, and before downloading each one it calls **`adopt`** (`core/vault/executor.go:107`):

1. Try `owner/repo`, then `owner/repo (2)` and so on up to `(9)`, with the same character rules as new folders. Stop at the first missing candidate after the first.
2. Read the sidecar. It counts only if the folder and its `.git` are plain directories and the sidecar names a GitHub id and a history.
3. Skip it if its `githubId` isn't this repo's, or if the index already records that folder for another repo.
4. Measure the folder, record `FinishDownload` with the sidecar's history, and add an `adopted` activity. The repo is Safe without any network traffic.

Adoption runs before the disk reservation, so a vault on a nearly full disk is still recognised (phase 1 reserved first). It also quietly records a copy that was renamed into place just before a crash, before `FinishDownload` could run (**Inferred**: such a folder has a sidecar and isn't in the index).

A folder without a sidecar, such as a clone made by the prototype or by hand, isn't adopted. A new download then goes to `owner/repo (2)` next to it, because `chooseFolder` skips folders that exist on disk (`core/vault/folders.go:54`). And a non-empty folder without `vault.json` can't be chosen as a vault at all (`validateVaultPath`, `core/vault/create.go:138`). Importing prototype vaults is planned for phase 3 ([roadmap](redesign/04-roadmap.md#moving-existing-users-and-data)).

**Tests:** `TestReopenExistingVaultFolder` (`core/vault/vault_test.go:354`) builds a 3-repo vault, then points a fresh data folder at it twice, once through `CreateVault` and once through `OpenVault` with no login. Both times it checks that the vault id is kept, all 3 repos turn Safe, and no `(2)` folder appears.

## 5. Disk margin pause

StarVault keeps **max(10 GB, 5% of the volume), capped at 50 GB** free (`core/diskguard/diskguard.go:20`, constants at `core/domain/tuning.go:29`). Development builds can fix the margin with `STARVAULT_DISK_MARGIN` ([configuration.md](configuration.md#development-only-overrides)). There are three checks:

1. **Before each operation**, `start` reserves room, counting what other running operations have reserved (`core/diskguard/diskguard.go:89`): 1.5 × the estimate for a download, a tenth of the repo's size for an update. If that would cut into the margin, the vault problem becomes `disk.margin`, *Paused: ‹free› free. StarVault keeps ‹margin› free for your computer.* (`core/vault/reconcile.go:370`), and filling stops: the queue is smallest first, so nothing after this repo fits either (`core/vault/reconcile.go:246`). The repo isn't held. Every pass tries again, and the first reservation that succeeds clears the problem. A disk pause sends at most one notification a day.
2. **Before checkout**, the clone measures the real size of the working files and asks `Fits`, excluding its own reservation (`core/diskguard/diskguard.go:107`). This catches repos bigger than GitHub said. If they don't fit, the repo gets `hold = disk` and shows **Needs your OK** with *There isn't room for it yet…* (`frontend/src/lib/status.ts:35`). The size it needs is kept in memory, and the 30 s recheck releases the hold once it fits (`core/vault/reconcile.go:380`). Every launch releases all disk holds, since the remembered sizes are gone.
3. **If git itself reports** "no space left" or "disk quota", the problem is `disk.margin` and all work pauses for 30 s, like being offline (`core/vault/executor.go:254`).

While the vault problem is set, the summary line shows its sentence instead of the counts, and the tray shows the paused icon (`frontend/src/lib/summary.ts:36`, `shell.go:262`). Nothing already kept is touched.

**Tests:** `TestDiskMarginPausesAndResumes` (`core/vault/vault_test.go:294`) starts with 10 GB free on a 1,000 GB disk (margin 50 GB), checks the pause and that nothing turns Safe, then frees 400 GB and checks that all 5 repos turn Safe and the problem clears. `TestNoRoomStopsBeforeCheckout` covers check 2 in the engine (`core/gitengine/engine_test.go:114`). `TestReserve` and `TestFixedMargin` cover the guard (`core/diskguard/diskguard_test.go`). `TestDiskPauseNotifiesOnce` (`core/vault/living_test.go:517`).

## 6. Offline and rate limits

**GitHub API.** The client records `X-RateLimit-*` from every reply, and its governor refuses to send a request it knows GitHub would refuse, returning `github.rateLimited` with the reset time instead (`core/github/client.go:357`). A 403 or 429 with `Retry-After` or `X-RateLimit-Remaining: 0` is recognised as a rate limit too (`core/github/client.go:379`). Anonymous use allows 60 requests an hour (GitHub's documented limit, not something the code sets), so a list of more than about 6,000 stars can't be read in one go without a token. There's no token before phase 4; hourly checks of big lists go round-robin instead ([§ 9](#9-hourly-star-checks)).

**Listing** (`listProblem`, `core/vault/listing.go:308`):
- `github.userNotFound`: a source problem, and the listing ends.
- `github.rateLimited`: the vault problem is set, and the listing is tried again a second after the reset time.
- Offline: all work pauses for 30 s.
- Anything else (`github.failed`): the vault problem is set, and it's tried again later.
- A listing that succeeds clears those problems. A listing that failed part-way never judges absences ([§ 10](#10-stars-that-change-new-unstarred-renamed-gone)).

Downloads carry on meanwhile, because git doesn't use the API budget. For rate limits the summary line keeps its counts and appends the sentence; being offline reads *Offline · last checked … Updates resume when you're back online.*; other problems replace the line (`frontend/src/lib/summary.ts:33`–`:36`).

**Downloads and updates.** git that can't reach GitHub is `net.offline`. All work pauses for 30 s and the repo isn't charged an attempt. The problem clears when an operation or a listing succeeds. Waking from sleep clears the pause at once, because DNS often fails for a moment after wake (`core/vault/reconcile.go:76`).

**Tests:** `TestRateLimitedListingKeepsDownloading` lists 250 stars with the fake GitHub's limit spent, and checks for the rate-limit problem and that repos still turn Safe (`core/vault/vault_test.go:318`). `TestRateLimit` checks that the governor stops before sending, and `TestOffline` covers an unreachable API (`core/github/github_test.go`). `TestSlept` covers wake detection (`core/vault/living_test.go:409`).

## 7. Browsing and opening

**The library** (`frontend/src/lib/Library.svelte`). The query sent to `ListRepos` is the sidebar filter plus the Find text. The sidebar shows **All repos**, a filter for each attention status that has repos (Gone from GitHub, Needs your OK, Can't update), **No longer starred** when there are such repos, and **Stars from @login**. Column headers sort by name, status, updated or size, and clicking the active one returns to newest stars first (`frontend/src/lib/RepoList.svelte:171`). A banner explains current version only when there are more such repos than the user last acknowledged; the count is remembered per vault in `localStorage`. The summary line is one sentence built from `Summary()` (`frontend/src/lib/summary.ts`); clicking it opens Activity.

**Keyboard** (`frontend/src/lib/Library.svelte`): ⌘F / Ctrl+F focuses Find; the arrow keys, Page Up and Page Down, Home and End move the selection; **Return opens**; ⌥⌘R / Ctrl+Alt+R reveals; Escape clears Find; ⌘R / Ctrl+R updates the selected repo, ⇧⌘R everything; ⌘Y opens Activity; ⌘, opens Settings; and typing a printable key while the list has focus starts a Find. Double-clicking a row opens it too (`frontend/src/lib/RepoList.svelte:207`).

**Opening** (`core/vault/queries.go:191`). The window opens with the first entry of `Openers()`: the first installed editor among VS Code, Cursor, Zed and Sublime Text, otherwise the file manager (`core/platform/openers.go:25`, `:47`). `Open` and `Reveal` refuse a repo that has no folder or copy yet (`open.failed`, *This repo isn't downloaded yet.*). The folder is resolved inside the vault and must not escape it. `platform.Open` accepts only an id from the closed list: on macOS it runs `open -a <App>.app <dir>`, elsewhere the editor's command found on `PATH` (`code`, `cursor`, `zed`, `subl`), and `system` uses `open`, `explorer.exe` or `xdg-open` (`core/platform/openers.go:86`). Reveal selects the folder in Finder or Explorer, and opens its parent folder on Linux (`core/platform/openers.go:121`). **View on GitHub** validates the name and opens `https://github.com/<full_name>` in the browser (`vaultservice.go:217`).

## 8. Updating a kept repo

A kept repo is due for an update when its star list shows a new `pushed_at` (`pushed_at` differs from `pushed_at_seen`, the value recorded when its last update began), when its daily check comes round (24 h ± 2 h, weekly for archived repos; `core/vault/reconcile.go:362`), or when the user asks (**Update now**). Changed repos are priority class 2, daily checks class 4 ([§ 2](#2-smallest-first-downloads)).

```mermaid
flowchart TD
  U["update (executor.go:161)"] --> F["git fetch --prune --no-tags URL<br/>+refs/heads/*:refs/starvault/incoming/heads/*<br/>+refs/tags/*:refs/starvault/incoming/tags/*"]
  F -- fails --> X["failed(): nothing promoted,<br/>authoritative refs unchanged"]
  F -- ok --> P["promote: compare incoming<br/>with refs/starvault/heads|tags"]
  P --> T1["transaction 1: create preserved refs,<br/>apply deletions and updates"]
  T1 --> T2["transaction 2: create refs new upstream"]
  T2 --> R["sync refs/remotes/origin/* and refs/tags/*"]
  R --> W{"working folder:<br/>may it move?"}
  W -- "on StarVault's branch, clean,<br/>no index.lock, fast-forward" --> M["move it → current"]
  W -- "history rewritten" --> RW["stay → rewritten"]
  W -- "local changes or commits" --> YC["stay → yourChanges"]
  W -- "another branch checked out" --> OB["stay → otherBranch"]
  M --> D["FinishUpdate: facts, preserved versions,<br/>next check; sidecar; Activity"]
  RW --> D
  YC --> D
  OB --> D
```

**Fetch** (`core/gitengine/update.go:193`) goes by URL with explicit, forced refspecs into the scratch namespace `refs/starvault/incoming/`, so the repo's own remotes and prune settings are never used, rewrites and moved tags are observed rather than refused, and `--prune` touches only the scratch namespace (K3). Current-version-only repos fetch just the default branch at depth 1.

**Promote** (`core/gitengine/update.go:278`) runs only after a fetch that succeeded ([system design §11](redesign/03-system-design.md#11-where-phase-2-differs-from-this-design)). For each ref:

| Upstream | What happens to `refs/starvault/…` | Preserved as |
|---|---|---|
| Fast-forward | Updated | — |
| Not a fast-forward (force-push) | Old tip preserved, then updated | `rewritten` |
| Branch or tag deleted | Old tip preserved, then deleted | `deletedRef` |
| Tag moved | Old target preserved, then updated | `movedTag` |
| New | Created (in the second transaction, so `foo` → `foo/bar` never conflicts, K4) | — |

Preserved refs are named `refs/starvault/preserved/<kind>/<UTC time>-<sha7>/<heads|tags>/<name>` (`update.go:266`). **Preservation fails closed**: if the preserved refs can't be written, nothing is advanced. Current-version-only repos never preserve; they just move to the new tip.

**The working folder** (`advanceFolder`, `core/gitengine/update.go:509`) moves only when it can't touch the user's work: HEAD is the branch StarVault put there, the folder shows what StarVault last put there or something upstream already contains, there are no changes (untracked files included) and no `index.lock`, and the move is a fast-forward. Otherwise it stays, and the detail pane says why with a clause (`frontend/src/lib/status.ts`) and, where it helps, a button:

| Folder state | Clause in the detail pane | Action |
|---|---|---|
| `rewritten` | *Your folder shows the version from ‹date›. History was rewritten on GitHub ‹when›, and that version is preserved.* | **Switch to GitHub's version** (`SwitchToGitHubsVersion`, `update.go:660`): allowed only when the folder has no changes, because the old version is already preserved |
| `yourChanges` | *Your folder shows the version from ‹date› and has changes of yours, so StarVault leaves it as it is. Updates are still kept.* | — |
| `otherBranch` | *Your folder is on another branch, so StarVault leaves it as it is. Updates are still kept.* | — |

If upstream renamed its default branch, a folder that's otherwise current follows it to the new name.

**Afterwards** (`core/vault/executor.go:161`): `FinishUpdate` records the facts (folder state, LFS and submodules, preserved versions and their bytes, the next daily check) and the sidecar is rewritten if anything changed. Activity gets *History rewritten* for a rewrite, and one line a day for routine updates and for preserved side branches, so a busy repo doesn't flood it (`core/index/activity.go:47`).

**The runaway guard.** If preserved versions grow a repo by more than max(1 GB, its size) within 24 h, it's held as a runaway: updates stop, everything already preserved stays, and Activity and the detail pane say so (`executor.go:161`, constants at `core/domain/tuning.go:78`).

**Tests:** `TestUpdateFastForward`, `TestUpdateRewritePreservesAndKeepsFolder`, `TestTwoRewritesInOneDay`, `TestDeletedBranchThenNestedBranch`, `TestMovedTag`, `TestDeletedTagAndUserTags`, `TestFolderContract`, `TestKillAtEveryStep`, `TestCurrentOnlyUpdate`, `TestDefaultBranchRenamed` and `TestHostileConfigDuringUpdate` (`core/gitengine/update_test.go`). In the vault: `TestRewriteIsPreservedAndTheFolderKept`, `TestSwitchToGitHubsVersion`, `TestRunawayRewritesAreHeld` and `TestDailyCheckFindsQuietChanges` (`core/vault/living_test.go`).

## 9. Hourly star checks

Each star list is read **every hour**, as a pass started by the reconciler (`startListings`, `core/vault/listing.go:25`; `list`, `:140`). Every page is a conditional request with its stored ETag, so a page that hasn't changed costs a 304.

1. **Page 1 first.** The list is newest star first, so new stars are always on page 1 (G3). If page 1 isn't full, that was the whole list.
2. **A full pass** if the API budget left this hour covers every page (`budget`, `listing.go:127`; it keeps `ListingReserve` requests back). It reads until a page isn't full.
3. **Otherwise round-robin**: as many other pages as the budget allows, carrying on next hour from where it stopped. The summary line then says *every star is checked within about N h*.

What a page changes is applied as it's read: new repos are added (Activity: *3 new repos from @maya-dev*, `frontend/src/lib/activity.ts`), names and sizes are updated, and a new `pushed_at` makes a repo due ([§ 8](#8-updating-a-kept-repo)). Only a **complete** pass (every page answered, ending on a page that isn't full) may judge which repos are no longer listed ([§ 10](#10-stars-that-change-new-unstarred-renamed-gone)). A new vault's first listing never judges absences: it may be spread over hours.

**Tests:** `TestNewStarsAndPushesArriveWithinTheHour`, `TestShortBudgetReadsRoundRobin` (`core/vault/living_test.go:119`, `:364`), `TestPagesAndListingState` (`core/index/living_test.go:318`).

## 10. Stars that change: new, unstarred, renamed, gone

A repo that leaves a star list was unstarred, missed by GitHub, renamed, or lost upstream. A false "Gone" would break the promise and a false "No longer starred" is noise, so the rules are strict (system design §3.2):

```mermaid
flowchart TD
  L["complete listing (§ 9)"] --> AB{"repos absent?"}
  AB -- none --> OK["nothing to do"]
  AB -- some --> BR{"circuit breaker:<br/>≥ 5 absent and > 5% or > 50?"}
  BR -- yes --> SUS["suspect listing: nothing changes,<br/>Activity notes it once a day"]
  BR -- no --> CNT["absent_listings + 1"]
  CNT --> TWO{"absent from two<br/>complete listings?"}
  TWO -- no --> OK
  TWO -- yes --> PR["probe GET /repositories/:id"]
  GNF["git: not found or<br/>authentication failed (G8)"] --> PR
  PR -- "200" --> PRE["unstarred: membership ends, repo kept<br/>new name: renamed, folder stays"]
  PR -- "404" --> N1{"a 404 at least an hour<br/>before this one?"}
  N1 -- no --> AGAIN["note it; probe again later"]
  N1 -- yes --> GONE["preserve every branch as repoGone,<br/>then Gone from GitHub + notification"]
  PR -- "451, or 403 with block" --> BLK["preserve, then Gone<br/>with GitHub's reason + notification"]
  PR -- "5xx, 429, network" --> UNK["unknown: retry, never gone"]
```

- **Absences** are counted in the same transaction that applies the listing (`ApplyCompleteListing`, `core/index/write.go:310`). The breaker is `domain.BreakerTrips` (`core/domain/tuning.go:96`); its floor of 5 keeps small lists from looking suspect when one repo is unstarred.
- **Probes** (`core/vault/probes.go:53`) run as their own goroutines, at most one per repo, never while the repo has an operation in flight.
- **Unstarred** repos stay in the vault and keep updating. The sidebar shows **No longer starred**, and the detail pane says *No longer starred. It's kept.* Starring it again reopens the membership with no new download (`core/index/write.go:275`).
- **Renamed** repos keep their identity (the GitHub id). The detail pane says *Now called x/y. Its folder still has the old name.* and offers **Move folder** (`MoveFolder`, `core/vault/commands.go:179`), which picks the new folder name the same way as a new download, moves the folder and rewrites its sidecar.
- **Gone** repos are preserved **before** they're marked gone, so a crash can't leave a gone repo without its preserved versions (`preserveGone`, `probes.go:123`). The copy is then frozen, Activity gets a line, and one notification is sent with the repo's name only in the body: *A repo is gone from GitHub* / *‹name› is gone from GitHub. Your copy is kept.* (`core/vault/notify.go:74`). The detail pane gives the reason: *GitHub took it down after a DMCA notice*, *GitHub disabled it*, or *Deleted on GitHub or made private*.
- **Back.** Gone repos are probed by id once a day. If the same id is served again, updating resumes quietly. A different repo at the same name is a different project and gets its own folder.

**Tests:** `TestUnstarredReposAreKept`, `TestGoneFromGitHubIsConfirmedPreservedAndAnnounced`, `TestBlockedIsGoneWithGitHubsReason`, `TestSuspectListingChangesNothing`, `TestGitNotFoundAsksGitHub`, `TestRenamedRepoIsFollowed`, `TestMoveFolderAfterRename` (`core/vault/living_test.go`); `TestDisappearanceRules`, `TestGoneAndBack` (`core/index/living_test.go`); `TestPreserveGone` (`core/gitengine/update_test.go`).

## 11. Closing the window, the tray and pausing

**Closing the window** ([architecture.md](architecture.md#the-shell-tray-close-and-quit)) asks once, the first time there's a vault: *Keep your vault up to date in the background?* **Keep updating** (the default, with *Also start StarVault when I log in* ticked) saves `keepRunning: true` and `startAtLogin` in `settings.json`, turns on start at login, and hides the window. **Quit when I close the window** saves `keepRunning: false` and quits. Both can be changed later in Settings (⌘,).

**The tray** shows the same summary line as the window, and its icon changes only when there's something to act on (*Needs your OK*, *Can't update*) or updates are paused. **Open StarVault** or double-clicking the icon shows the window again; so does launching StarVault a second time, or clicking its Dock icon on macOS.

**Update now** (⌘R for the selection, ⇧⌘R, the tray, or the Repo menu for everything; `core/vault/commands.go:24`) makes the repos due at once, as priority class 1. For everything it also reads every star list now and clears an offline pause. If updates are paused, it resumes them first.

**Pause updates ▸** (the tray, the Repo menu, or the pop-up beside the summary line) offers **For 1 hour**, **Until tomorrow** (local midnight) and **Until I resume** (`core/vault/commands.go:67`). The time is saved in `settings.json`, so a pause survives a relaunch. Work in flight stops cleanly and nothing counts as a failure; each pass returns early until the time passes (`core/vault/reconcile.go:115`). The summary line reads *Paused until 15:04 · Resume*, the tray shows the paused icon and offers **Resume updates**.

**Notifications** go out only for *Gone from GitHub*, *Can't update* (once per run of failures) and *Paused by disk* (at most once a day). Several within two seconds are combined into one (`core/vault/notify.go:58`). They can be turned off in Settings.

**Tests:** `TestPauseStopsUpdatesUntilResumed`, `TestTryAgainIgnoresTheRetryWait`, `TestComposeNotices`, `TestCantUpdateIsAnnouncedOnce`, `TestSettings` (`core/vault/living_test.go`); `TestTrayLine`, `TestTrayIcons` (`shell_test.go`). In the real window: the living-vault self-test ([development.md](development.md#verifying-a-change)).

