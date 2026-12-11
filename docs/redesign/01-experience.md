# The experience

> Phase 2, part 1: the stories, mental model and design principles. The stories are the spec, and everything in [02-product-spec.md](02-product-spec.md) and [03-system-design.md](03-system-design.md) exists to make them true.
>
> **[hypothesis]** marks a claim about users that still needs testing. Each one says how.

## 1. Stories

The main character is **Maya**. She's a developer with about 1,300 stars collected over eight years, and the owner's own situation is close to hers. Her friend **Tom** is a preservationist who appears in the rarer moments.

### 1.1 The first five minutes

Maya downloads StarVault and opens it. The window has one promise, one question in large type, and one reassurance:

> A copy of every repo you've starred, on your own disk, kept up to date, and kept even if GitHub loses it.
>
> **Whose stars should StarVault keep?**
> `[ github username            ]`
>
> No account needed. StarVault only reads public information from GitHub and sends nothing anywhere else.

She pastes `https://github.com/maya-dev/ ` straight from her browser, with a trailing space. The field quietly becomes `maya-dev`. As soon as she stops typing, her avatar and name appear under the field, with **"1,284 starred repos"**.

Below that is one line about the folder, and one about space:

> Kept in **~/StarVault** · 212 GB free · [Change…]
> About **41 GB**: 1,274 repos with full history, 9 large ones as current version only (kept if deleted from GitHub, but not if their history is rewritten; you can get their full history later), 1 very large one waits for your OK.

The breakdown answers "will this eat my disk?" before she has to ask. If the estimate were more than a quarter of her free space, the line would also offer **Set a space limit…** (design log D2).

She doesn't change anything. She presses **Start keeping my stars** (Return also works).

The window becomes her library at once. Rows arrive a page at a time in the order she starred them, newest first, and she recognises them. Each name she knows feels like proof the tool understands her. Within a couple of seconds the first small repos turn from *Updating* to *Safe*: a green tick and the word "Safe". StarVault downloads the smallest repos first, so the count of safe repos climbs fast. A thin line at the bottom reads:

> 37 of 1,284 safe · downloading 4 · about 25 minutes left

As soon as the first repo is safe, the detail pane doesn't wait for her to discover it. It selects that repo and shows one hint: *"Try it: press Return to open dotfiles in your editor."* She does, and a dotfiles repo she starred in 2019 opens in her editor. **This is the moment it clicks: one name typed, and her collection is real and on her disk.** **[hypothesis]** It takes under 90 seconds from launch. We'll test it by timing five first-run sessions (see the roadmap, experiment E1).

A quiet banner explains the one thing StarVault decided for her: *"9 large repos are being kept as current version only (the files as they are now, without past commits), to save about 60 GB. They're kept if deleted from GitHub, but not if their history is rewritten. You can get their full history any time."* with **See which**. She knows exactly what she's trading, and she ignores it for now. Each of those rows says "current version only", and so does each repo's sentence, so she'll never mistake one for a full copy. One more repo, a 31 GB dataset she starred once, shows *Needs your OK*. Nothing has been downloaded for it.

The summary line also says *"You can close this window. StarVault keeps working from the menu bar."* So she doesn't wonder whether 25 minutes of downloading means 25 minutes of keeping a window open.

When she closes the window for the first time, a one-time sheet asks, in plain words, how StarVault should behave when she isn't looking:

> **Keep your vault up to date in the background?**
> StarVault stays in the menu bar, checks your stars every hour and uses the network only when something changed.
> ☑ Also start StarVault when I log in
> [Quit when I close the window]   **[Keep updating]**

Both choices are visible before anything is set, and both can be changed in Settings. She keeps the defaults.

There were no settings to fill in, no credential, no concurrency question and no "Sync" button.

### 1.2 The everyday loop

Two weeks later Maya stars three repos on GitHub during the day. She doesn't open StarVault. By the evening they're in her vault, because StarVault checked her stars within the hour and downloaded them.

On a flight with no Wi-Fi she remembers "that Rust parser combinator library". She presses ⌘-Space, types StarVault, and then ⌘F. She types `parser` and the list filters as she types, matching names, descriptions, topics and languages. The detail pane shows the description, the README, **"Safe · updated yesterday at 18:02 · full history · 14 MB"**, and buttons for **Open in Editor** and **Show in Finder** (a terminal is one shortcut away, ⌥⌘T). She opens it in the editor and reads the code offline.

The library header shows only the things that matter: *1,287 repos · 43.1 GB · all safe · checked 12 minutes ago*. Nothing asks for her attention, and that's the point.

### 1.3 A rarer, important moment: the original disappears

Months later, a small library Maya depends on is taken down after a legal complaint. That evening she gets one system notification:

> **toolsmith/fastjson is gone from GitHub**
> GitHub is blocking access to it (legal request). Your copy is safe: full history, last updated 2 days ago.

In StarVault a **Gone from GitHub (1)** filter has appeared at the top of the sidebar. The status sentence in the detail pane explains what happened, when StarVault noticed, and that StarVault will never change or remove her copy. The copy is a normal git folder with every commit. If she ever removes it, StarVault asks first, because hers may now be the last copy anywhere.

**Rewritten history.** Tom's experience is quieter. A project he archives force-pushed its main branch to remove a file. StarVault fetched GitHub's new history, but it left Tom's folder on the version he had: a rewrite is exactly the kind of change the vault exists to survive (principle 1). Activity says:

> *orbit/engine: GitHub's history was rewritten on 3 March. The previous version is preserved.*

The detail pane says *"GitHub rewrote this repo's history on 3 March. Your folder still shows the version from 2 March."* with **Switch to GitHub's version**. Switching is safe because the old version stays preserved. Below it, **Preserved versions (1)** lists "main as of 2 March", with **Open** and **Copy commit ID**. Opening a preserved version gives him a separate, read-only-by-convention copy, so his main folder is never disturbed.

**A second profile.** Maya's partner also stars useful things. Maya uses **Add → GitHub profile**, types `sam-ops`, and sees "312 starred repos · 140 already in your vault · about 9 GB more". She confirms, and her library gains 172 repos. Repos from both profiles show both sources in the detail pane.

**Adding by hand.** A colleague mentions a repo Maya doesn't want to star. She drags its URL from the browser onto the StarVault window, or uses **Add → Repos…** and pastes three URLs. They appear under **Added by you**, and the dialog lets her choose *Full history* or *Current version only* for them.

### 1.4 When something goes wrong

- **Wrong username.** Maya types `maya-dve`. Under the field: *"No GitHub user called maya-dve."* The button stays disabled. Nothing is saved and nothing needs undoing.
- **Offline on first run.** *"Can't reach GitHub. StarVault will start as soon as you're back online."* The button says **Start when online**, and she can still change the folder. When the network returns, it starts on its own.
- **GitHub's anonymous limit.** Halfway through checking 2,900 stars from two profiles, GitHub's limit for anonymous use is reached. The header line says *"Paused by GitHub's hourly limit, resumes at 14:05"*. A contextual offer appears once: *"Checking 2,900 stars without a GitHub token takes about 3 hours. A read-only token lets StarVault check everything every hour. It takes about a minute."* **Add a token…** opens GitHub's token page and lists the exact choices to make (read-only, public repositories, nothing else). She pastes the token, and StarVault confirms *"Connected as @maya-dev · expires in a year"*. New stars kept arriving within the hour the whole time, because StarVault always checks the newest page first. Downloads of repo content keep going throughout, because GitHub limits git downloads separately from its API (assumption G10).
- **Disk nearly full.** StarVault stops downloading before the disk drops below its safety margin. The header says: *"Paused: your disk is almost full (9 GB left). StarVault always leaves at least 10 GB free."* Two actions sit next to it: **Move vault…** and **Show largest repos**.
- **Vault on an unplugged drive.** Maya keeps her vault on an external SSD. When it's unplugged, the window still shows her library (StarVault keeps its index on her laptop), greyed out and read-only, with *"Your vault's drive (Archive SSD) isn't connected. Updates resume when it is."* Nothing is downloaded to some other place by mistake.
- **Quit mid-download.** She quits while a 2 GB repo is half downloaded. Next launch, the repo picks up where it left off. If it can't resume, it starts again. A half-finished copy never appears as a folder in her vault.
- **She edited a copy.** Maya changed a config file inside a repo in her vault. StarVault still keeps the history up to date, but it **leaves her files alone**. The detail pane says *"You've changed files here. StarVault keeps the history current but won't touch your changes."* and offers **Show changes**.
- **One repo keeps failing.** After automatic retries over a day, the repo shows **Can't update** with a reason in plain words, for example *"GitHub returned an error for this repo since Tuesday"*. **Try again** is available, and her existing copy is untouched.
- **She removes something by mistake.** She removes a repo. It disappears from the library at once, and an **Undo** banner appears for 10 seconds. After that, the repo is under *Removed* (in the View menu), where **Restore** brings it back instantly, with no download, for 30 days. It also won't come back from her stars unless she asks. Had it been a repo that's gone from GitHub, StarVault would have asked first, and it would stay in Removed until she deleted it permanently.

## 2. Mental model

Six concepts. Four are met in the first minute: **Vault, Repo, Status** and, once there's a second profile, **Source**. Two are met only when they matter: **Preserved version**, inside a repo's details, and **Activity**, one click away on the summary line. Each has the same name in the code, the data and the docs; the interface uses the same words, with one deliberate exception noted for Source.

| Concept | Plain definition | What it isn't |
|---|---|---|
| **Vault** | The folder on your computer where StarVault keeps your repos, plus what StarVault knows about them. You have one. | Not a cloud service. Not a database you need to manage. |
| **Source** | Something that brings repos into your vault: **a GitHub profile's stars**, or **Added by you**. On screen it's always phrased as where a repo came from ("Stars from @maya-dev", "Added by you"), never as the bare word "source", which reads as "source code" (design log D8). | Not a filter you have to set up. Sources fill the vault, they don't hide anything. |
| **Repo** | One project in your vault. It's a normal git folder you can use with any tool, kept with **full history** or as **current version only** (the files as they are now, without past commits). | Not a link to GitHub. |
| **Status** | What StarVault can promise about a repo right now. One of: **Safe**, **Updating**, **Needs your OK**, **Can't update**, **Gone from GitHub**. | Not a log. It's always one short word or phrase, and a sentence explains it. |
| **Preserved version** | Something GitHub no longer has but StarVault kept for you: a branch before its history was rewritten, a deleted branch or tag, or the whole repo after it vanished. | Not a backup you have to schedule. It happens on its own, only when something would otherwise be lost. |
| **Activity** | The running record of what changed in your vault: repos that arrived, were updated or were preserved, and problems. | Not a debug log. Every line is something a person would care about. |

**History** (full history or current version only) is a property of a repo, not a separate concept.

### Verbs

| Verb | Applies to | Meaning |
|---|---|---|
| **Add** | Source, Repo | Bring a GitHub profile's stars, or specific repos, into the vault. |
| **Open** | Repo, Preserved version | In your editor, file browser or terminal. |
| **Update now** | Repo, or the whole vault | Check GitHub immediately instead of waiting. Never required. |
| **Allow** | A repo that *Needs your OK* | Choose **Download full history** or **Download current version only**. |
| **Get full history** | A repo kept as current version only | Upgrade it. Downgrading isn't offered, because it would throw away history. |
| **Remove** | Repo, Source | Repo: move it to Removed and stop keeping it (undoable, and restorable for 30 days; a repo that's gone from GitHub asks first, because yours may be the last copy). Source: stop following that profile, and choose whether its repos stay. |
| **Find** | The vault | Search names, descriptions, topics, languages and READMEs, instantly and offline. |

If a feature can't be described with these words, it has to justify a new one. Every feature in [02-product-spec.md](02-product-spec.md#1-feature-tiers) has been checked against this list.

### How statuses relate

```mermaid
stateDiagram-v2
  direction LR
  [*] --> Updating: arrives from a source
  [*] --> NeedsOK: arrives, too large to fetch without asking
  NeedsOK --> Updating: you Allow
  Updating --> Safe: download or update finished
  Safe --> Updating: GitHub changed
  Updating --> CantUpdate: failed after retries
  CantUpdate --> Updating: retry (automatic or Try again)
  Safe --> Gone: GitHub no longer has it
  CantUpdate --> Gone: GitHub no longer has it
  Gone --> Safe: it comes back
  NeedsOK: Needs your OK
  CantUpdate: Can't update
  Gone: Gone from GitHub
```

"Safe" always comes with a time: *"Safe · updated 2 h ago"*. If StarVault hasn't been able to check for a while (offline, laptop closed), it says so: *"Safe · last checked 4 days ago"*. It never invents a time. That's lesson 7 from the brief, the "2027y ago" bug.

## 3. Design principles for this product

Each principle is a tie-breaker for a hard call.

1. **When keeping the user's copy conflicts with matching GitHub exactly, we keep the copy.** The vault exists for the day GitHub loses something. So updates never destroy anything: rewritten history is preserved, vanished repos are kept, unstarred repos stay, and the user's own edits are left alone.
2. **When doing it automatically conflicts with asking first, we do it automatically, unless it would spend a lot of the user's disk or destroy something.** The job is "safe without me having to manage it". Asking is reserved for large downloads (Needs your OK), switching a folder to a rewritten history, and removing something that may be the last copy anywhere.
3. **When reporting conflicts with quiet, we stay quiet about what went right and speak once about what needs the user.** A vault you have to watch isn't a vault. Successes go in Activity. Notifications are only for *Gone from GitHub* and for problems the user can fix.
4. **When a setting conflicts with a good default, we choose the default.** A setting has to reflect a real difference between people, like where the vault lives or which account is connected. It must never be an engineering knob like download concurrency (brief, lesson 13).
5. **When StarVault's convenience conflicts with the folder being plain, the folder wins.** Repos are ordinary git folders that work with every tool and survive StarVault being deleted. Nothing about a repo exists only inside StarVault.
6. **When an estimate conflicts with a fact, we show the fact, or label the estimate as one.** "About 41 GB" before download, measured bytes after. A real time for "updated". Brief lessons 7 and 16.
7. **When the first minute conflicts with completeness, the first minute wins.** Show the collection immediately and download the smallest repos first, so the user sees safe repos in seconds. The big ones can take all night.
