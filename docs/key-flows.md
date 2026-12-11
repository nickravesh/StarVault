# Key flows

> Verified against commit `d915266` (branch `phase-1-first-minute`) on 2026-12-11. Each flow names the test that exercises it; those tests passed when I ran them (**Ran**). The product intent behind these flows is [spec §3.1](redesign/02-product-spec.md#31-first-run) and [system design §3.2](redesign/03-system-design.md#32-data-and-control-flow).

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

**Start keeping my stars** calls `CreateVault(path, login)` (`core/vault/create.go:175`):

1. Refuse if a vault is already open (`vault.exists`).
2. Validate the folder (`core/vault/create.go:103`): not empty, `~` expanded, absolute, not the disk root or the home folder, not StarVault's data folder, not a system folder, and either missing, empty (ignoring `.DS_Store`, `Thumbs.db`, `desktop.ini`, `.localized`) or already a vault. Failures are `input.path` with a sentence. `TestCreateVaultValidation` checks that a refused folder is left untouched (`core/vault/vault_test.go:336`).
3. Look the user up again (from the cache).
4. If the folder already holds `.starvault/vault.json`, open that vault instead ([§ 4](#4-adopting-existing-copies)).
5. Create the folder and `.starvault/staging`, write `vault.json` with a new id, the source and the thresholds, and `README.txt` (`core/vault/create.go:191`).
6. Open the new index in the data folder, record the source and a `vaultCreated` activity (`core/vault/create.go:205`).
7. Take the pages the estimate already fetched, upsert them and store their ETags, so the library is full at once and nothing is fetched twice. If those pages include the last one, mark the listing complete (`core/vault/create.go:217`).
8. Write `settings.json` with `lastVault` (`core/vault/create.go:232`).
9. `start` (`core/vault/create.go:345`): create the git engine for this vault (find git, write its config with this vault as a safe directory, require git ≥ 2.40), the disk guard, a listing goroutine that continues from the page after the estimate's last, and the scheduler. Then emit a change.

The window switches to the library with `firstRun` set (`frontend/src/lib/Welcome.svelte:116`). While a listing runs, the summary line says *Finding your stars… N so far* (`frontend/src/lib/summary.ts:22`). When the first repo turns Safe, the library selects it and the detail pane says *Try it: press Return to open …* (`frontend/src/lib/Library.svelte:73`, `:80`; `frontend/src/lib/RepoDetail.svelte:49`).

The listing goroutine reads the rest of the star list newest star first, one page at a time. It upserts each page and, when a page changed anything, emits a change and wakes the scheduler, so downloads start while later pages still load (`core/vault/listing.go:22`, `core/vault/listing.go:66`).

**Tests:** `TestFirstMinute` (`core/vault/vault_test.go:123`): a 30-star user with one 2 GB repo (current version only) and one 20 GB repo (held). It checks the estimate's breakdown, that creating the vault makes at most one more API request, that 29 repos turn Safe and the held one isn't downloaded, that every kept repo has a sidecar and its files checked out, that the 2 GB repo is shallow, that staging ends up empty, that change events arrive, and that Open and Reveal work while opening a held repo is refused.

## 2. Smallest-first downloads

```mermaid
flowchart TD
  T["scheduler wakes<br/>kick, or every 30 s"] --> F{"free worker,<br/>not paused offline?"}
  F -- no --> T
  F -- yes --> N["NextDownloads(free)<br/>no copy, not held, retry time passed,<br/>not in flight; smallest first"]
  N --> R{"Reserve 1.5 × estimate"}
  R -- "no room" --> P["vault problem disk.margin<br/>stop filling"]
  R -- ok --> O["StartOperation → Updating"]
  O --> A{"adopt: sidecar with<br/>this github id?"}
  A -- yes --> DONE["FinishDownload → Safe"]
  A -- no --> C["git clone --no-checkout<br/>into staging/GITHUB_ID"]
  C --> B["record refs/starvault/*"]
  B --> S{"working files fit?"}
  S -- no --> H["hold = disk → Needs your OK"]
  S -- yes --> K["reset --hard: check out"]
  K --> M["write sidecar, measure,<br/>rename into owner/repo"]
  M --> DONE
```

**The scheduler** (`core/vault/scheduler.go:34`) runs `fill` when the vault starts, whenever it's kicked (a listing page changed something, or a download ended), and every `Recheck` (30 s), which also tries to release disk holds.

**`fill`** (`core/vault/scheduler.go:51`) asks for as many repos as there are free workers (4 by default, `core/domain/tuning.go:39`). `NextDownloads` returns repos with no copy, not removed, upstream `present`, not held, past their `next_attempt_at`, and with no operation in flight, **ordered by GitHub's size, smallest first** (`core/index/write.go:168`). For each one, `fill` reserves 1.5 × the estimated disk use ([§ 5](#5-disk-margin-pause)), records an `operations` row (the repo shows Updating and downloading), and starts a download goroutine. Smallest first is over the repos known so far: a small repo on a later star page can start after a bigger one from an earlier page.

**One download** (`core/vault/scheduler.go:134`):
1. **Adopt** if a sidecar for this exact repo is already in the vault ([§ 4](#4-adopting-existing-copies)).
2. Clear any stale staging folder, `<vault>/.starvault/staging/<github id>`.
3. `Clone` (`core/gitengine/clone.go:53`): `git clone --no-checkout --progress --no-recurse-submodules`, plus `--depth 1 --single-branch` for current version only, from `https://github.com/<full_name>.git`. git's `--progress` lines become `vault:progress` events, throttled to one per 100 ms per download, plus each phase reaching 100% (`core/gitengine/clone.go:202`).
4. Record the baseline refs (`refs/starvault/heads/*`, `refs/starvault/tags/*`). An empty repo stops here and is kept as it is.
5. Sum the size of the files `HEAD` would check out (`git ls-tree -r -l`), and ask the disk guard whether they fit. If not, stop before checkout.
6. `git reset --hard HEAD` checks the files out.
7. **Place** (`core/vault/scheduler.go:217`): choose the folder ([data-model.md](data-model.md#the-vault-folder)), write the sidecar into the staging folder, measure it, and `os.Rename` it to `<vault>/<owner>/<repo>`. From this moment the copy exists, so `FinishDownload` is recorded even if StarVault is quitting: folder, measured size, history, `last_updated_at`, and cleared problems (`core/index/write.go:228`). The repo is Safe.

Whatever happens, the reservation is released and the scheduler is kicked when the goroutine ends.

**When a download fails** (`core/vault/scheduler.go:171`), the staging folder is removed and:

| Cause | What happens | Status afterwards |
|---|---|---|
| Cancelled (quit) | `CancelOperation`; nothing is recorded | Updating |
| The working files don't fit | `hold = disk`, and the size needed is remembered in memory | Needs your OK |
| Offline (`net.offline`), or git hit a full disk (`disk.margin`) | The whole queue pauses for `Recheck` and the vault problem is set. The repo isn't charged an attempt. | Updating |
| Anything else (`git.failed`, `internal`) | `FailOperation`: the problem is stored and the next attempt waits 1 min, then 5 min, 30 min, 2 h, 6 h, and 24 h from the sixth failure on (`core/vault/scheduler.go:21`). `problem_since` keeps the start of the run. | Updating, then Can't update once the run lasts more than 24 h |

`classify` turns git's stderr into a code and a sentence: unreachable host means offline; "repository not found" or a 401, 403 or 404 means GitHub won't let StarVault download it (deleted or private); a dropped connection is retried; an fsck error or invalid path means the repo contains something unsafe (`core/gitengine/clone.go:266`). The attempt counter lives in memory, so after a relaunch the backoff starts from 1 minute again, though the stored `next_attempt_at` still applies (**Inferred**).

**Tests:** `TestSmallestFirst` runs one worker over 12 repos and checks the completion order (`core/vault/vault_test.go:221`). `TestDownloadLifecycle` checks the order, holds, in-flight exclusion and finishing at the index level (`core/index/index_test.go:266`). The engine tests cover full and shallow clones, empty repos, the tree-size stop, fsck rejecting a `.git` entry, missing repos and cancellation (`core/gitengine/engine_test.go:40`–`:251`).

## 3. Quit and resume

**Quitting.** Closing the window quits the app (`main.go:25`; the macOS option is set explicitly, and on Windows and Linux this relies on Wails' default: **Not verified**). `ServiceShutdown` → `Service.Close` cancels the vault's context and waits for its goroutines (`core/vault/service.go:204`). Cancelling kills git's whole process group, the download records `CancelOperation`, and its staging folder is removed (`core/vault/scheduler.go:171`). A download that had already been renamed into place is recorded with a background context, so it isn't lost (`core/vault/scheduler.go:238`). **A half-copied repo never appears in the vault**: it's either in staging or complete.

**Crashing or being killed** skips all that. `operations` rows and staging folders are left behind, and the next open cleans both.

**Resuming** (`core/vault/create.go:241`, `core/vault/create.go:278`):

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
  S->>S: resume each incomplete star listing from page 1
  S->>S: start git engine and scheduler
  S-->>A: VaultInfo → library
```

Repos that were downloading have no copy and no operation, so they're simply next in line again. A listing that never finished is read again from page 1, in full: the stored ETags aren't used until phase 2 (`core/vault/listing.go:29`). If the vault can't be opened, the window shows the problem's sentence with **Try again** and **Choose another vault…** (`frontend/src/lib/VaultProblem.svelte:9`). A vault on a disconnected drive gives `vault.missing`: *StarVault can't find your vault at … If it's on a drive, connect it.* (`core/vault/create.go:281`).

**Tests:** `TestQuitMidDownloadAndResume` quits while a 48 MB fixture is downloading, checks that every git folder in the vault has a sidecar (no half copies), then reopens the vault in a new service and waits for the repo to turn Safe (`core/vault/vault_test.go:245`).

## 4. Adopting existing copies

A vault folder carries what's needed to rebuild its index: `vault.json` names its sources, and each repo's sidecar names its GitHub id. Adoption is how a vault opened on a new computer, or after its index was lost, avoids downloading everything again.

**Ways in:**
- **I already have a vault…** on the welcome screen opens the folder dialog, then `OpenVault(path)` (`frontend/src/lib/Welcome.svelte:97`, `core/vault/create.go:254`). The folder must contain `.starvault/vault.json`, otherwise: *That folder isn't a StarVault vault.* No login is needed, because the sources come from `vault.json`.
- **Start keeping my stars** on a folder that already holds a vault opens it, and adds the looked-up user to `vault.json` as a new source if they aren't one (`core/vault/create.go:187`, `core/vault/create.go:304`).

With a fresh data folder there's no index for that vault id, so `index.Open` creates an empty one. `openAt` records the sources from `vault.json`, and since none has a complete listing, each lists again from page 1. As repos appear with no copy, the scheduler picks them up, and each download first calls **`adopt`** (`core/vault/scheduler.go:254`):

1. Try `owner/repo`, then `owner/repo (2)` and so on up to `(9)`, with the same character rules as new folders. Stop at the first missing candidate after the first.
2. Read the sidecar. It counts only if the folder and its `.git` are plain directories and the sidecar names a GitHub id and a history.
3. Skip it if its `githubId` isn't this repo's, or if the index already records that folder for another repo.
4. Measure the folder, record `FinishDownload` with the sidecar's history, and add an `adopted` activity. The repo is Safe without any network traffic.

Because adoption runs inside a download slot, it happens after the disk reservation for that repo has succeeded. On a nearly full disk, adoption pauses with everything else (**Inferred** from `core/vault/scheduler.go:72` running before `core/vault/scheduler.go:146`). It also quietly records a copy that was renamed into place just before a crash, before `FinishDownload` could run (**Inferred**: such a folder has a sidecar and isn't in the index).

A folder without a sidecar, such as a clone made by the prototype or by hand, isn't adopted. A new download then goes to `owner/repo (2)` next to it, because `chooseFolder` skips folders that exist on disk (`core/vault/folders.go:54`). And a non-empty folder without `vault.json` can't be chosen as a vault at all (`core/vault/create.go:150`). Importing prototype vaults is planned for phase 3 ([roadmap](redesign/04-roadmap.md#moving-existing-users-and-data)).

**Tests:** `TestReopenExistingVaultFolder` (`core/vault/vault_test.go:354`) builds a 3-repo vault, then points a fresh data folder at it twice, once through `CreateVault` and once through `OpenVault` with no login. Both times it checks that the vault id is kept, all 3 repos turn Safe, and no `(2)` folder appears.

## 5. Disk margin pause

StarVault keeps **max(10 GB, 5% of the volume), capped at 50 GB** free (`core/diskguard/diskguard.go:20`, constants at `core/domain/tuning.go:29`). Development builds can fix the margin with `STARVAULT_DISK_MARGIN` ([configuration.md](configuration.md#development-only-overrides)). There are three checks:

1. **Before each download**, `fill` reserves 1.5 × the repo's estimated disk use, counting what other running downloads have reserved (`core/diskguard/diskguard.go:89`). If that would cut into the margin, the vault problem becomes `disk.margin`, *Paused: ‹free› free. StarVault keeps ‹margin› free for your computer.* (`core/vault/scheduler.go:100`), and filling stops: the queue is smallest first, so nothing after this repo fits either (`core/vault/scheduler.go:73`). The repo isn't held. Every kick and every 30 s recheck tries again, and the first reservation that succeeds clears the problem (`core/vault/scheduler.go:83`).
2. **Before checkout**, the clone measures the real size of the working files and asks `Fits`, excluding its own reservation (`core/diskguard/diskguard.go:107`). This catches repos bigger than GitHub said. If they don't fit, the repo gets `hold = disk` and shows **Needs your OK** with *There isn't room for it yet…* (`frontend/src/lib/status.ts:35`). The size it needs is kept in memory, and the 30 s recheck releases the hold once it fits (`core/vault/scheduler.go:110`). Every launch releases all disk holds, since the remembered sizes are gone (`core/vault/create.go:326`).
3. **If git itself reports** "no space left" or "disk quota", the problem is `disk.margin` and the queue pauses for 30 s, like being offline (`core/gitengine/clone.go:290`, `core/vault/scheduler.go:191`).

While the vault problem is set, the summary line shows its sentence instead of the counts (`frontend/src/lib/summary.ts:19`). Nothing already kept is touched.

**Tests:** `TestDiskMarginPausesAndResumes` (`core/vault/vault_test.go:294`) starts with 10 GB free on a 1,000 GB disk (margin 50 GB), checks the pause and that nothing turns Safe, then frees 400 GB and checks that all 5 repos turn Safe and the problem clears. `TestNoRoomStopsBeforeCheckout` covers check 2 in the engine (`core/gitengine/engine_test.go:114`). `TestReserve` and `TestFixedMargin` cover the guard (`core/diskguard/diskguard_test.go:24`, `:55`).

## 6. Offline and rate limits

**GitHub API.** The client records `X-RateLimit-*` from every reply, and its governor refuses to send a request it knows GitHub would refuse, returning `github.rateLimited` with the reset time instead (`core/github/client.go:277`). A 403 or 429 with `Retry-After` or `X-RateLimit-Remaining: 0` is recognised as a rate limit too (`core/github/client.go:299`). Anonymous use allows 60 requests an hour (GitHub's documented limit, not something the code sets), so a list of more than about 6,000 stars can't be read in one go without a token, and phase 1 has no token.

**Listing** (`core/vault/listing.go:31`):
- `github.userNotFound`: a source problem, and the listing ends.
- `github.rateLimited`: the vault problem is set, and the listing sleeps until the reset time plus a second, then retries the same page.
- Anything else (offline, `github.failed`): the vault problem is set, and it retries after 30 s.
- A page that succeeds clears those problems.

Downloads carry on meanwhile, because git doesn't use the API budget. For rate limits the summary line keeps its counts and appends the sentence; other problems replace the line (`frontend/src/lib/summary.ts:19`, `:42`).

**Downloads.** A clone that can't reach GitHub is `net.offline`. The queue pauses for 30 s and the repo isn't charged an attempt. The vault problem stays until a download succeeds (`core/vault/scheduler.go:191`, `core/vault/scheduler.go:246`).

**Tests:** `TestRateLimitedListingKeepsDownloading` lists 250 stars with the fake GitHub's limit spent, and checks for the rate-limit problem and that repos still turn Safe (`core/vault/vault_test.go:318`). `TestRateLimit` checks that the governor stops before sending (`core/github/github_test.go:125`). `TestOffline` covers an unreachable API (`core/github/github_test.go:165`).

## 7. Browsing and opening

**The library** (`frontend/src/lib/Library.svelte`). The query sent to `ListRepos` is the sidebar filter plus the Find text. The sidebar shows **All repos**, a filter for each attention status that has repos (Gone from GitHub, Needs your OK, Can't update), and **Stars from @login** (`frontend/src/lib/Library.svelte:278`). Column headers sort by name, status, updated or size, and clicking the active one returns to newest stars first (`frontend/src/lib/RepoList.svelte:171`). A banner explains current version only when there are more such repos than the user last acknowledged; the count is remembered per vault in `localStorage` (`frontend/src/lib/Library.svelte:221`). The summary line is one sentence built from `Summary()` (`frontend/src/lib/summary.ts:11`).

**Keyboard** (`frontend/src/lib/Library.svelte:161`): ⌘F / Ctrl+F focuses Find; the arrow keys, Page Up and Page Down, Home and End move the selection; **Return opens**; ⌥⌘R / Ctrl+Alt+R reveals; Escape clears Find; and typing a printable key while the list has focus starts a Find. Double-clicking a row opens it too (`frontend/src/lib/RepoList.svelte:207`).

**Opening** (`core/vault/queries.go:141`). The window opens with the first entry of `Openers()`: the first installed editor among VS Code, Cursor, Zed and Sublime Text, otherwise the file manager (`core/platform/openers.go:25`, `:47`). `Open` and `Reveal` refuse a repo that has no folder or copy yet (`open.failed`, *This repo isn't downloaded yet.*). The folder is resolved inside the vault and must not escape it (`core/vault/queries.go:114`). `platform.Open` accepts only an id from the closed list: on macOS it runs `open -a <App>.app <dir>`, elsewhere the editor's command found on `PATH` (`code`, `cursor`, `zed`, `subl`), and `system` uses `open`, `explorer.exe` or `xdg-open` (`core/platform/openers.go:86`). Reveal selects the folder in Finder or Explorer, and opens its parent folder on Linux (`core/platform/openers.go:121`). **View on GitHub** validates the name and opens `https://github.com/<full_name>` in the browser (`vaultservice.go:206`).
