# Product spec

> Phase 2, part 2, revised after the Phase 4 critique ([design-log.md](design-log.md)). This spec uses only the vocabulary defined in [01-experience.md §2](01-experience.md#2-mental-model): Vault, Source, Repo, Status, Preserved version, Activity. On screen, "Source" is always phrased as "Stars from @x" or "Added by you", and a repo's history is **Full history** or **Current version only**. Screen sketches are below. A static mock-up is at [prototypes/screens.html](prototypes/screens.html).

## 1. Feature tiers

**Core** features are always present. **Contextual** features appear when the situation calls for them. **Expert** features are there for people who look for them. **Not doing** features are left out on purpose.

### Core

| Feature | Notes | Origin |
|---|---|---|
| **The library:** one list of every repo with its status, last update and size | Replaces the dashboard grid *and* the repositories table. | Current (merged) |
| **Find** (⌘F): instant, offline, as you type | Searches name, owner, description, topics, language and README text. The prototype matched names only. | Current, improved |
| **Detail pane** for the selected repo | Status sentence, description, README preview, history, size on disk, where it came from, **Open in Editor** and **Show in Finder** | New. Replaces cards, the owner chip, and the "Open in Finder" button that did nothing. |
| **Following stars automatically** | Checks stars every hour. New stars download on their own. | Missing (brief §Missing 1) |
| **Keeping repos up to date automatically** | Changed repos are updated within the hour, and every repo is checked at least daily. | Missing (gotchas B18). Replaces "Sync All" and Auto-Sync. |
| **Preservation** | Keeps rewritten history, deleted branches and tags, and vanished repos. | Missing (owner's answer) |
| **History policy**: full history by default, current version only for very large repos, *Needs your OK* above that | See §6, Defaults. | Replaces the size limit and Review modal. |
| **First run**: the promise, a username and a folder with a space breakdown, then start | See §3.1. | Replaces the 5-step wizard. |
| **Summary line**: counts, total size, last check, what's happening now. Clicking it opens Activity. | Honest numbers only. | Replaces the vault % meter. |
| **Add**: a GitHub profile, or repos by URL (paste or drag) | Multiple profiles and manual repos. Adding a profile shows its size before anything downloads. | New (owner's answer) |
| **Keeps working with the window closed** (menu bar on macOS, tray on Windows and Linux) | Asked once, with both choices visible, at the first window close (§3.1). | New. Needed to stay current. |

### Contextual

| Feature | Appears when | Origin |
|---|---|---|
| **Status filters** in the sidebar: Needs your OK, Can't update, Gone from GitHub, No longer starred, each with a count | When that status or fact has at least one repo | Replaces the "Needs you" group from the first draft (design log D5) |
| **Needs your OK** list and **Allow** (full history or current version only) | Any repo is held for size, the space limit, or the runaway guard | Replaces the Review modal and "Download Selected" |
| **Large-repo notice**: "N repos kept as current version only to save X GB. They're kept if deleted from GitHub, but not if their history is rewritten.", with **See which** and **Get full history** | After a fetch applied the policy | Owner: "OK for that size, but the user should be aware of it" (§3.9) |
| **Gone from GitHub** status, sentence and notification | Any repo's original disappears | Missing |
| **Can't update**, with a plain reason, ongoing daily retries, and **Try again** | A repo has failed for 24 h | Replaces the red badge and the `alert()` |
| **History rewritten**: "Your folder still shows the version from 2 March", with **Switch to GitHub's version** | Upstream rewrote the checked-out branch | New (principle 1) |
| **Preserved versions** in the detail pane: **Open**, **Close**, **Copy commit ID**, and their disk use | The repo has any | New |
| **Upstream renamed or moved**: "Now called x/y", with **Move folder** | GitHub reports a new name | Missing (brief, lesson 4) |
| **"You've changed files here"** (or "You're on another branch"), with **Show changes** | The working folder has the user's work in it | Missing (brief, lesson 15) |
| **Fidelity notes in the sentence**: Git LFS files not kept, some files can't exist on this drive | That fact is true (system design §2) | New (honest "Safe") |
| **"Uses 3 submodules · Add them to your vault"** | The repo has submodules | New (expert critic) |
| **"No longer starred · kept"** note | A repo has left every source | Missing (brief §Missing 4) |
| **Add a GitHub token** offer, with step-by-step help to create a read-only token | Anonymous limit reached, or more than about 1,500 stars across profiles | Replaces the token field in the wizard. A sign-in app may come later (owner: "not right now"). |
| **Disk guard** banner, with **Move vault…**, **Show largest repos** and **Empty removed** | Free space would drop below the margin | Missing |
| **Space limit** offer | First run, when the estimate is more than a quarter of free space | New (first-time-user critic) |
| **Vault drive missing**: read-only library | The vault folder isn't reachable | Missing |
| **Vault in use elsewhere**: read-only | Another computer holds the vault lock | New |
| **Offline** and **waiting on metered network** in the summary line | No network, or a metered network with big downloads waiting | Missing |
| **Undo** banner | After Remove | Missing |
| **Remove confirmation** | Only when removing a repo that's Gone from GitHub, has preserved versions, or has your changes | New (the critics' strongest point) |
| **Notifications** | Gone from GitHub, Can't update, Paused by disk | New |
| **First-run hints**: "Try it: press Return to open…", "You can close this window…" | During the first download only | New |
| **First-close sheet** (background updates, start at login) | The first time the window is closed | New |
| **Cloud-synced folder warning** | A vault is created in iCloud Drive, Dropbox, OneDrive or Google Drive | New |

### Expert

| Feature | Where | Origin |
|---|---|---|
| **Update now**, for the selection or the whole vault (⌘R / ⇧⌘R) | Repo menu, context menu, menu bar | Replaces "Sync All" (demoted, not removed) |
| **Open in Terminal** (⌥⌘T), **Show in Finder** (⌥⌘R) | Repo menu, context menu | New |
| **Find tokens**: `owner:`, `topic:`, `lang:`, `from:`, `is:`, `size:`, `starred:`, `pushed:`, and `-` to negate | Find field (§3.2) | New |
| **Bulk actions**: ⌘A selects everything the current filter shows. Then Update now, Allow, Get full history or Remove. | Detail pane with several repos selected | New |
| **Settings** (⌘,): vault (**Move vault…**, **Use existing vault folder…**, space limit), GitHub token (add, replace, remove), openers (editor, terminal, custom command), background and start at login, metered networks, notifications | Settings window | Replaces the current settings view |
| **Advanced**: large-repo thresholds (including "Always keep full history"), disk margin, "Update working folders: automatically / never" | Settings → Advanced | Replaces the MB field |
| **Pause updates** for 1 hour, until tomorrow, or until resumed | Menu bar menu, Repo menu | New |
| **Activity** (⌘Y) | View menu, or click the summary line | Was in the sidebar in the first draft (D6) |
| **Removed** list with **Restore**, **Delete permanently** and **Empty removed** | View menu | New. Backs up Undo. |
| **Context menu**: Copy path (⌥⌘C), Copy GitHub URL (⇧⌘C), Open on GitHub | Right-click a repo | Replaces the removed copy-URL button |
| **Verify vault now**, **Copy diagnostics** (with preview), **Export activity**, **Rebuild index** | Help menu | New (support and recovery) |
| **Command line**: `starvault list`, `find`, `path`, `open`, `status`, `add`, `update`, with `--json` | Roadmap phase 4 ([04-roadmap.md](04-roadmap.md)) | New |
| **Keyboard control of everything** | §7 | New |

### Not doing

| Not doing | Why |
|---|---|
| **Grid of cards** (the current dashboard) | Two views of one list double the design and decision cost. A dense list with a detail pane scales to 10,000 repos and shows more per screen. The card grid's only unique feature, the hover marquee for long names, is solved by the detail pane. |
| **Theme toggle** | Follow the system appearance. The current toggle wasn't even remembered (gotchas #16). |
| **Download-concurrency setting** in the UI | An engineering knob that broke the product when cleared (gotchas B4). StarVault adapts on its own (system design §3.8). A hidden config ceiling exists for slow disks. |
| **Megabyte size-limit field** | Replaced by the history policy with good defaults. The Advanced thresholds remain for the few who care. |
| **"Sync All" as the primary action** | Updating is automatic. "Update now" stays as an expert convenience. |
| **Auto-Sync setting** | Always on. It's the product. |
| **Vault percentage meter** | Calculated from estimates, and it answered no question the user asked (gotchas B14). Replaced by the summary line. |
| **Hard-coded "master" label** | False information. The real default branch is shown in the detail pane. |
| **Test-data seeding** | A developer tool. It lives in the test suite, not the product. |
| **Blocking alert dialogs** | They interrupt and teach nothing. Problems appear inline, with an action. The one confirmation is removing an irreplaceable repo. |
| **Downgrading full history to current version only** ("shrink") | It destroys history, and principle 1 forbids that. To reclaim space, remove the repo and add it again as current version only. Two steps on purpose. |
| **Deleting repos when they're unstarred** | Principle 1. An unstar isn't a request to destroy. The repo stays, labelled, and `is:unstarred` plus bulk Remove handles cleanup. |
| **A monthly "prune unstarred" nudge** | The archive's purpose is keeping. A filter is enough. |
| **Per-profile history policies** | It adds a concept (a policy per source). Filters plus bulk Allow or Get full history cover the case. |
| **Bandwidth cap, schedule setting** | Hourly and daily checks are right for nearly everyone. Pause and the metered-network rule cover the exceptions. |
| **Command palette, vim-style keys** | Menus and shortcuts already cover every action. Type-to-find conflicts with single-letter keys. |
| **Private repos** (for now) | Owner's answer. Designed as a later source kind ([03-system-design.md §7](03-system-design.md#7-extension-points)). |
| **Issues, pull requests, wikis, releases, Git LFS content, Actions artifacts** | The idea is "the code". Each adds storage costs and a concept. Wikis, releases and LFS content are planned as later, opt-in "keepers" (system design §7). Until then, missing LFS content is stated in the repo's sentence, never hidden. |
| **Other hosts** (GitLab, Codeberg) | GitHub stars are the input. Source kinds leave room for them. |
| **Reading code inside the app** | Every developer already has an editor, and Open in Editor is one keystroke. The README preview is the exception, because it answers "what was this?". |
| **Cloud backup or sync of the vault** | The vault is a folder, so existing backup tools (Time Machine, Backblaze) handle it. Help says what to exclude. |
| **Choosing branches or tags per repo** | Full-history repos keep all branches and tags. Current-version-only repos keep the default branch. Choosing adds a concept and gains little. |

Every feature of the current version is accounted for above:

| Current feature | Where it went |
|---|---|
| Wizard | First run |
| Settings view | Settings (Expert) |
| Grid and table | Library |
| Search | Find |
| Sync All | Automatic updating, plus Update now |
| Review modal | Needs your OK |
| Vault meter | Summary line |
| Theme toggle | Not doing |
| Totals | Summary line |
| Status badges | Status |
| Last sync | Status sentence |
| Copy URL | Context menu |
| Open in Finder | Detail pane |
| Seed | Not doing |
| Live progress | Summary line and list |
| Error alerts | Contextual inline |
| Owner chip | Library column |
| Branch label | Detail pane, real data |
| Marquee | Not doing |

## 2. Structure

```
┌───────────────────────────────────────────────────────────────────────────────┐
│ ● ● ●            [ ⌕ Find in vault                    ]        [ + Add ▾ ]    │
├──────────────────┬───────────────────────────────────────┬────────────────────┤
│ LIBRARY          │ Name                  Status   Updated │ charmbracelet/     │
│  All repos  1287 │ charmbracelet/bubbletea ✓ Safe    2h   │ bubbletea          │
│  Gone from GH  1 │ toolsmith/fastjson   ⌂ Gone    2d     │ A powerful TUI     │
│  Needs your OK 1 │ spf13/cobra           ✓ Safe    5h     │ framework…         │
│                  │ big/dataset           ◇ Needs OK —     │                    │
│ STARS FROM       │ rust-lang/rust        ↻ 41%     —      │ ✓ Safe             │
│  @maya-dev  1284 │ …                                     │ Updated today 09:12│
│  @sam-ops    312 │                                       │ Full history·38 MB │
│                  │                                       │ main · Go          │
│ ADDED BY YOU   3 │                                       │ From @maya-dev     │
│                  │                                       │ [Open in Editor]   │
│                  │                                       │ [Show in Finder]   │
│                  │                                       │ README ──────────  │
├──────────────────┴───────────────────────────────────────┴────────────────────┤
│ 1,287 repos · 43.1 GB · all safe except 2 · checked 12 min ago               │
└───────────────────────────────────────────────────────────────────────────────┘
```

- **Sidebar.**
  - **Library:** All repos, then a status filter for each status that has repos (Gone from GitHub, Needs your OK, Can't update, No longer starred).
  - **Stars from:** each profile.
  - **Added by you.**
  - Nothing in the sidebar is ever empty.
- **Toolbar.** Find, and **Add ▾** (GitHub profile… ⇧⌘N, Repos… ⌘N). There's no sync button. **Update now** is in the Repo menu (⌘R for the selection, ⇧⌘R for the whole vault), the context menu and the menu bar extra.
- **List.** Columns:
  - Name (`owner/repo`, with the owner in secondary weight, and "· current version only" in secondary text when it applies);
  - Status (glyph and word);
  - Updated (relative time, with the exact time as a tooltip);
  - Size (measured).

  Language, Starred date and Source can be added from the header's context menu. Rows are about 28 pt, so roughly 25 fit in an 800 pt window.
- **Detail pane.** For one repo:
  1. name and description;
  2. status sentence, including any fidelity or folder clause;
  3. metadata: history, size on disk, default branch, language, where it came from, starred date;
  4. actions;
  5. preserved versions, if there are any;
  6. the README.

  With several repos selected, it shows bulk actions instead.
- **Summary line.** One sentence that changes with the situation (§4). Clicking it opens Activity.
- **Activity view** (⌘Y). A reverse-chronological list grouped by day, for example:
  - *"3 new repos from @maya-dev"*
  - *"orbit/engine: history rewritten on GitHub, previous version preserved"*
  - *"toolsmith/fastjson is gone from GitHub"*

  Each line links to its repo. Routine updates and deleted side branches collapse into one line per day.
- **Settings window.** A single page with sections: Vault, GitHub, Behaviour, Advanced.
- **Menu bar extra.** It shows the summary line, then Open StarVault, Update now, Pause updates ▸, and Quit StarVault. The icon changes only for *Needs your OK* or *Can't update* (something you can act on) and for *Paused*. *Gone from GitHub* needs nothing from you, so it doesn't badge the icon. It sends one notification instead.

## 3. Key flows

### 3.1 First run

Two screens and one question.

1. **Welcome.** One line of promise, then the question:
   > A copy of every repo you've starred, on your own disk, kept up to date, and kept even if GitHub loses it.

   Then one line of reassurance:
   > No account needed. StarVault only reads public information from GitHub and sends nothing anywhere else.

   Type a username. StarVault accepts `@name`, `name`, profile URLs and pasted whitespace (brief, lesson 1). The profile is looked up once the text is a well-formed login and typing pauses for 600 ms. The result appears inline: avatar, display name and star count, or an error sentence.
2. **Folder and space.** The default folder is `~/StarVault`. The line shows free space and a breakdown of the estimate: *"About 41 GB: 1,274 repos with full history, 9 large ones as current version only (kept if deleted, not if rewritten), 1 very large one waits for your OK."*
   - If the estimate is more than a quarter of free space, it also offers **Set a space limit…**.
   - If it's more than the free space minus the margin, it explains what will wait and offers **Choose another folder…**.
   - **I already have a vault…** opens an existing one.
3. **Start keeping my stars** opens the library, and work starts immediately:
   - star pages stream in;
   - downloads go smallest-first;
   - large repos are marked *current version only* or *Needs your OK* as they arrive, and the notice says what current version only gives up (§3.9);
   - when the first repo is safe, it's selected, with the hint *"Try it: press Return to open it in your editor."*;
   - the summary line adds *"You can close this window. StarVault keeps working from the menu bar."*
4. **First close of the window.** A sheet asks *"Keep your vault up to date in the background?"*, with **☑ Also start StarVault when I log in** visible, and the buttons **Keep updating** (default) and **Quit when I close the window**.

There's no account step and no settings step. A GitHub connection is offered only when it's needed (§3.5).

### 3.2 Find and open

Press ⌘F, or just start typing while the list has focus. The results filter per keystroke. ↑ and ↓ move through them. **Return** opens the repo in the editor, **⌥⌘R** shows it in Finder, and **⌥⌘T** opens a terminal there. Space toggles a README preview. When Find is empty, the list shows everything.

Plain words match name, owner, description, topics and README text. Tokens narrow the results:

| Token | Example |
|---|---|
| `owner:` | `owner:charmbracelet` |
| `topic:` | `topic:parser` |
| `lang:` | `lang:rust` |
| `from:` | `from:@sam-ops`, `from:added` |
| `is:` | `is:gone`, `is:held`, `is:cant-update`, `is:current-only`, `is:unstarred`, `is:changed` (your edits), `is:preserved`, `is:lfs` |
| `size:` | `size:>1gb` |
| `starred:` / `pushed:` | `starred:<2020`, `pushed:>2026-01` |
| `-` (negation) | `-is:gone` |

The CLI uses the same grammar.

### 3.3 Approve a large repo (Needs your OK)

1. Click **Needs your OK** in the sidebar, or **See which** in the notice.
2. Each row says why it's held, for example *"About 31 GB with full history. You have 180 GB free."*
3. Select one or more. The detail pane offers **Download full history (≈31 GB)** and **Download current version only (≈2 GB)**.
4. Pick one. The status becomes *Updating*, and you can cancel any time. Cancelling discards the partial download and returns the repo to *Needs your OK*.

### 3.4 Something is gone from GitHub

This is automatic:
1. StarVault confirms the repo is really gone, using two complete star lists and two checks an hour apart.
2. Its status becomes **Gone from GitHub**, with a reason when GitHub gives one: deleted or made private, or blocked for legal reasons.
3. One notification is sent, and Activity records the event.
4. The copy is frozen: automation never updates or removes it. If GitHub serves the **same** repo again, StarVault quietly resumes. A different repo that reuses the name is treated as a different repo.

### 3.5 Add a GitHub token (contextual)

There's no sign-in app in v1 (owner decision). The optional credential is a read-only token the user makes on GitHub.

1. The offer appears once, inline, in plain words about the benefit: *"Checking 2,900 stars without a GitHub token takes about 3 hours. A read-only token lets StarVault check everything every hour. It takes about a minute."* (§1.4 of the stories).
2. **Add a token…** opens a sheet with two steps:
   1. **Create a token on GitHub** opens GitHub's token page in the browser. The sheet lists the exact choices: a fine-grained token named "StarVault", access to public repositories (read-only), no other permissions, and any expiry.
   2. Paste it.
3. StarVault checks the token before saving it and shows *"Connected as @maya-dev · checks every hour · expires 10 March 2027"*. If the token could change repos, it says so and suggests a read-only one.
4. Settings → GitHub token shows the same line, with **Replace** and **Remove**. Removing deletes the stored token and links to GitHub's token settings to revoke it there. Seven days before expiry, the summary line mentions it once. After expiry, StarVault carries on anonymously and offers **Add a new token**.

### 3.6 Remove

1. Select repos and press ⌘⌫, or use Remove in the context menu or the detail pane.
2. **Usually no confirmation:** removal is undoable. The folders move to the vault's Removed area instantly, and a banner says *"Removed 2 repos. [Undo]"*.
3. **One exception:** if any selected repo is Gone from GitHub, has preserved versions, or has your changes, a sheet asks first: *"fastjson is gone from GitHub. This may be the only copy that exists. Remove it anyway?"*
4. **View → Removed** lists removed repos, with **Restore** (instant, no download) and **Delete permanently**.
   - After 30 days, ordinary removed repos go to the system Trash.
   - Irreplaceable ones stay until you delete them permanently.
   - Removed repos aren't re-added by their source.

**Removing a source** asks one question: *"Stop following @sam-ops? Keep its 172 repos in your vault, or remove them?"* The default is **Keep**.

### 3.7 Move the vault

1. Settings → Vault → **Move vault…**, then choose a destination.
2. StarVault checks the space, then copies and verifies repo by repo. Progress shows in the summary line. Updates pause during the move.
3. If it's interrupted (quit, sleep, unplug), it **resumes** where it stopped. Cancelling leaves the old vault untouched and in use.
4. Only after everything is verified does StarVault switch to the new place, then remove the old folder.

**Use existing vault folder…** is for people who copied it themselves or are on a new computer. StarVault opens it, reads its saved state, and carries on.

### 3.8 History was rewritten

1. Nothing interrupts the user. Activity notes the rewrite, and the old version is preserved.
2. If the rewritten branch is the one in the folder, the folder stays as it was. The detail pane says *"GitHub rewrote this repo's history on 3 March. Your folder still shows the version from 2 March."*
3. **Switch to GitHub's version** moves the folder to the new version. It's safe because the old one stays under Preserved versions.

### 3.9 Current version only: how you always know

The owner accepted *current version only* for 1–8 GB repos, on the condition that the user is aware of it. So StarVault says it at every level, without nagging:

1. **Before anything downloads:** the first-run breakdown counts these repos and says "kept if deleted, not if rewritten".
2. **When it happens:** the large-repo notice names the number, the space saved and the trade-off, with **See which** and **Get full history**. It's shown once per batch, and repeated in Activity.
3. **In the list:** the row reads `owner/repo · current version only`.
4. **In the repo's sentence:** *"Safe · current version only: you have today's files. Earlier versions, and protection if GitHub's history is rewritten, need full history."*, with **Get full history** next to it.
5. **On demand:** `is:current-only` in Find, and the same filter in the CLI.

It isn't a status, a colour or a notification, because nothing is wrong. It's a choice the user can see and reverse with one click.

## 4. States

| State | Library | Summary line |
|---|---|---|
| **First run, not started** | The welcome screen (§3.1). | — |
| **First fetch in progress** | Rows stream in. Unknown sizes show "—". | "Finding your stars… 600 of 1,284" |
| **Empty** (a source with no stars, or everything removed) | *"@maya-dev hasn't starred anything yet. Star a repo on GitHub and it will appear here within the hour."* Below it: **Add repos…** | "No repos yet" |
| **Downloading (partial)** | Safe rows mixed with Updating rows that show progress. | "37 of 1,284 safe · downloading 4 · about 25 min left · You can close this window" (that last clause on first run only) |
| **Steady state** | Everything Safe. | "1,287 repos · 43.1 GB · all safe · checked 12 min ago" |
| **Something to act on** | A status filter appears in the sidebar. The menu-bar icon gets a dot for Needs your OK or Can't update. | "All safe except 2 · [Review]" |
| **Offline** | Fully usable: Find and Open both work. | "Offline · last checked 3 h ago. Updates resume when you're back online." |
| **Rate-limited** | Usable. Downloads continue. | "Waiting on GitHub's hourly limit until 14:05 · [Add a GitHub token]" |
| **Metered network or Low Power Mode** | Usable. Big downloads wait. | "2 large downloads wait for an unmetered network" |
| **Disk guard** | Usable. Updates paused. | "Paused: 9 GB free. StarVault keeps at least 10 GB free. [Move vault…] [Show largest] [Empty removed]" |
| **Space limit reached** | Usable. New downloads wait. | "Your vault reached its 200 GB limit · [Change limit]" |
| **Vault drive missing** | Read-only, greyed out, from the local index. Open is disabled. | "Archive SSD isn't connected. Updates resume when it is." |
| **Vault in use elsewhere** | Read-only. | "This vault is in use by StarVault on Maya's iMac" |
| **Moving** | Usable for reading. Changes wait. | "Moving vault… 412 of 1,287 · [Cancel]" |
| **Paused by user** | Usable. | "Paused until 18:00 · [Resume]" |
| **Error** (per repo) | Status *Can't update*, with a sentence in the detail pane. | Counted under "except N". |
| **Error** (app-level: index corrupted, vault unreadable) | A full-window explanation with **Rebuild index** (non-destructive) and **Copy diagnostics**. | — |

**Loading** is never a spinner over the whole window. The library is drawn from the local index in under 300 ms, even when the vault is on a slow external drive. Network results stream into place.

## 5. Undo and recovery

| Mistake | Recovery |
|---|---|
| Removed a repo | Undo banner (10 s), then View → Removed → Restore (instant). Irreplaceable repos are never purged automatically. |
| Removed a source | The default keeps its repos. Re-adding the profile restores the link. |
| Allowed a huge download | Cancel any time. The partial download is discarded. |
| Moved the vault to the wrong place | Move it again. The old location was removed only after a verified copy. |
| Edited files in a copy | StarVault never overwrites them. **Show changes** helps. |
| Upstream rewrote or deleted history | Preserved versions keep it automatically. Your folder isn't moved without your OK. |
| Removed the GitHub token | Add it again. Nothing in the vault depends on a token. |
| Index lost or corrupted | Rebuild from the vault's snapshot and folders. Repos, history, preserved versions and per-repo details all live in the vault (system design §3.3). |
| New computer | Use existing vault folder… |

## 6. Defaults

| Decision | Default | Why |
|---|---|---|
| Vault folder | `~/StarVault` | Visible and easy to find. A warning appears if you pick a cloud-synced folder. |
| History | **Full history** when the estimate is ≤ **1 GB** | Owner: "prefer full history". **[assumption S1]** At 1 GB, nearly all of a typical star list gets full history ([assumptions.md](assumptions.md)). To be checked later with real star lists. |
| Large repos | **Current version only** automatically when the estimate is 1–8 GB, with a notice and **Get full history** | Owner: OK for this size, "but the user should be aware of it" (§3.9). Prevents one repo from consuming the disk. |
| Very large repos | **Needs your OK** above 8 GB, or past the space limit or the disk margin | Spending a lot of disk is the user's call (principle 2). |
| Disk margin | Keep at least **10 GB or 5% of the disk** free, whichever is larger, **but never more than 50 GB** | Protects the user's computer without reserving 100 GB of a 2 TB drive. |
| Space limit | None. Offered on first run when the estimate is over a quarter of free space. | Most people don't need one, and those who do are asked at the right moment. |
| Star check | **Hourly** | New stars arrive within the hour. Cheap (about 1 request per 100 stars). |
| Repo check | Changed repos: **within the hour**. Others: **every 24 h**. | Fresh without hammering GitHub. |
| Retries | Automatic, with backoff (1 min → 6 h). *Can't update* after 24 h, then daily retries. | Most failures are transient, and nothing is stranded. |
| Concurrency | Adaptive: start at 4, up to 8, down on throttling or a slow disk | No knob (principle 4). |
| Order of work | Your commands, then changed repos, then first downloads (smallest first), then daily checks | Principle 7, without starving freshness. |
| Working folders | Moved forward only when you haven't changed anything and it's a plain fast-forward | Principle 1 |
| Background | Asked at first close: keep updating (default), with **start at login** ticked and visible | It's a living archive, and you see both choices before they apply. |
| Metered network, Low Power Mode | Wait with downloads over 100 MB | Respect for the user's data plan and battery |
| Open in Editor | The first editor found, then the system default app. Changeable. | |
| Notifications | On, for *Gone from GitHub*, *Can't update* and *Paused by disk* only. Repo names appear only in the body, which the OS hides on the lock screen. | Principle 3. Privacy. |
| GitHub token | None. Offered at about 1,500 stars, or when the hourly limit is hit. | Most people never need one (§3.5). |
| Removing a source | Keep its repos | Principle 1. |
| Appearance | Follow the system | |

## 7. Accessibility

- **Keyboard first:**
  - Every action has a menu item, and most have a shortcut.
  - The list supports type-to-find, ↑/↓, ⌘A, Return to open, Space for README preview, ⌘⌫ to remove, and ⌘R to update.
  - Focus order goes sidebar → list → detail pane, and is always visible.
  - On Windows and Linux, ⌘ becomes Ctrl and ⌥ becomes Alt, following platform conventions.
- **Status is never colour alone.** Every status is a glyph *and* a word, and the screen reader reads "Safe, updated 2 hours ago".
- **Screen readers:** list rows expose the name, status and updated time. Progress changes are announced politely at most every 10 s, and only for the selected repo or the summary.
- **Contrast:** WCAG AA at minimum for all text. Secondary text is no lighter than 4.5:1.
- **Text size:** follows the OS text-size setting. The layout reflows down to a 900 × 600 window.
- **Motion:** only for progress and state changes. It respects "reduce motion". There's no marquee or animated decoration.

## 8. Speed

These are budgets, measured on a 2020-era laptop with 10,000 repos in the vault, including when the vault is on an external drive.

| Action | Must feel | Budget |
|---|---|---|
| Launch to an interactive library | Instant | < 500 ms (cold < 1.5 s) |
| Find, per keystroke | Instant | < 30 ms |
| Select a repo and see the detail pane | Instant | < 50 ms. The README renders in < 150 ms (it may wait for a sleeping drive, and says so). |
| Username lookup on first run | Quick | Result < 1 s after typing pauses |
| First star page visible | Quick | < 2 s after "Start keeping my stars" |
| First repo Safe | Fast | < 15 s on a typical connection |
| Update now acknowledged | Instant | The row shows *Updating* < 100 ms |
| Remove plus Undo | Instant | < 100 ms (a rename within the vault) |

## 9. Voice

Calm, plain and specific. Talk about the user's repos, not about our machinery. Use numbers and times, not adjectives.

| Do | Don't |
|---|---|
| "toolsmith/fastjson is gone from GitHub. Your copy is safe." | "ERROR: 404 Not Found" |
| "Paused by GitHub's hourly limit, resumes at 14:05." | "Rate limit exceeded (403)" |
| "About 31 GB with full history. You have 180 GB free." | "Repository exceeds max_auto_download_size" |
| "Current version only: you have today's files. Earlier versions, and protection if history is rewritten, need full history." | "Shallow clone (depth=1)" |
| "You've changed files here. StarVault won't touch your changes." | "Working tree dirty, pull aborted" |
| "GitHub rewrote this repo's history. Your folder still shows the version from 2 March." | "Non-fast-forward update rejected" |
| "Safe · updated yesterday at 18:02" | "Synced 2027y ago" |
| "No GitHub user called maya-dve." | "Status 404: Check username/token" |

Status words are fixed and identical everywhere (glossary in [03-system-design.md §2](03-system-design.md#2-domain-model)). Never use "sync", "job", "worker", "pending", "skipped", "shallow" or "source" on screen.

## 10. Visual and interaction language

- **Hierarchy:** the list is the hero. The sidebar and detail pane are quieter: secondary backgrounds, and no borders except a single hairline. Repo names use the primary weight, and owners use the secondary colour.
- **Restraint:** one accent colour, used for selection and primary buttons. Statuses use a small fixed palette:

  | Status | Glyph | Colour |
  |---|---|---|
  | Safe | ✓ | green |
  | Updating | ↻ | accent |
  | Needs your OK | ◇ | amber |
  | Can't update | ! | red |
  | Gone from GitHub | ⌂ | purple ("kept in the vault") |

  No gradients, shadows or cards. Each status palette colour appears only with its glyph and word.
- **Typography:** the system UI font. 13 pt for the list, 11 pt for secondary text, 20 pt for the detail title, and 28 pt only for the welcome question. Numbers use tabular figures so sizes and counts don't jitter.
- **Motion with a purpose:** rows animate only when their status changes (a 150 ms cross-fade of the glyph). Progress is a thin inline bar under the row name. There's no animation when nothing is happening.
- **Native behaviour:**
  - Standard window controls, context menus, the menu bar, ⌘, for Settings, and drag and drop (URLs onto the window).
  - Platform conventions on Windows and Linux (tray, Explorer, Ctrl shortcuts).
  - Platform-specific wording, such as Finder versus File Explorer, comes from one table.
