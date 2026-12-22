# StarVault documentation

> Verified against commit `5849a1e` on branch `phase-4-breadth`, on 2026-12-22. File citations are `path:line` from the repository root. How each claim was checked is explained under [Evidence](#evidence) below.

## What StarVault is

StarVault is a single-user **desktop app** (Wails v3: a Go core and a Svelte 5 window) that keeps a local git copy of every public repo a GitHub user has starred. This branch implements **phases 1 to 4 of the redesign: "the first minute", "the living vault", "big and safe" and "breadth"** ([roadmap](redesign/04-roadmap.md#2-roadmap)):

1. The welcome screen asks one question, *whose stars?*, looks the user up as they type, and estimates the disk space their stars need (`frontend/src/lib/Welcome.svelte`, `core/vault/estimate.go:44`).
2. **Start keeping my stars** creates a vault folder (default `~/StarVault`) and a local SQLite index, and the star list streams into the library page by page (`core/vault/create.go:311`).
3. Repos download **smallest first**, four at a time (up to eight as GitHub allows), into a staging folder and are then moved into `<vault>/<owner>/<repo>`. Each one turns **Safe** as it lands (`core/vault/reconcile.go:187`, `core/vault/executor.go:23`).
4. In the library, **Return** opens the selected repo in your editor (the first one found, or the one chosen in Settings, else the file manager), and **⌥⌘R** (Ctrl+Alt+R elsewhere) shows it in the file manager (`core/platform/openers.go:72`).
5. **Then the vault stays current and protected** (phase 2). Every star list is checked hourly, so new stars and pushes arrive within the hour, and every repo is checked daily. An update fetches into a scratch namespace and **preserves** whatever upstream rewrote or deleted before moving on; the folder moves only when that can't touch the user's own work. Unstarred, renamed and vanished repos are kept, and a repo that's gone from GitHub is announced once. Activity (⌘Y) says what happened. Closing the window keeps StarVault updating from the tray ([key-flows.md § 8–11](key-flows.md#8-updating-a-kept-repo)).

6. **And it's safe on real disks and against real mistakes** (phase 3). Big repos wait for an OK that the user can give, an optional space limit caps the vault, and an operation stops before the disk runs low. Remove can be undone, and asks first when a copy may be the only one. The vault can be moved to another drive, opened on another computer, or unplugged without losing anything, and copies are checked and repaired in the background ([key-flows.md § 12–18](key-flows.md#12-allowing-a-held-repo-and-getting-full-history)).

7. **And it does the rest of the job** (phase 4). A vault can follow several profiles and take repos by address. Find looks in READMEs, which are shown safely. Several repos can be handled at once, preserved versions opened, and an optional GitHub token added. A small command line reads the vault and asks the running app for changes ([key-flows.md § 19–25](key-flows.md#19-following-more-profiles-and-stopping)).

There's no server and no account. The only network traffic is GitHub's REST API (anonymous, or with your own token) and git over HTTPS (clone and fetch), plus images in a README if you ask to see them.

What makes it ready for other people (packaging, signing, updates) isn't built yet. [gotchas.md § What isn't built yet](gotchas.md#what-isnt-built-yet) lists them.

## Mental model in five sentences

- **The core is the app; the window is a thin shell.** Everything lives in `core/` and never imports Wails. `main.go` and `vaultservice.go` only wire it to one window and forward calls ([architecture.md](architecture.md)).
- **A vault is an ordinary folder of git repos plus a local index.** The folder (`.starvault/vault.json` and a sidecar in each repo's `.git/starvault/`) can be understood without the index. The SQLite index lives in StarVault's own data folder, keyed by the vault's id ([data-model.md](data-model.md)).
- **The index stores facts, never status.** The five status words (Safe, Updating, Needs your OK, Can't update, Gone from GitHub) are derived from facts by `domain.DeriveStatus` and by its SQL mirror, and a test checks that the two agree ([data-model.md § Derived status](data-model.md#derived-status)).
- **Work is recomputed from facts.** A reconciler asks the index what's due (repos the user asked for, repos that changed upstream, the smallest repos with no copy yet, routine checks), whenever something changes and at least every 30 s. Anything in flight at quit is simply forgotten and redone ([key-flows.md](key-flows.md)).
- **The window re-queries; it doesn't patch.** The core pushes a `vault:change` event carrying the new index revision, and the window fetches the rows it's showing again ([architecture.md § UI ↔ core boundary](architecture.md#ui--core-boundary)).

## Read next

| If you want to… | Read |
|---|---|
| Understand the layers and how they connect | [architecture.md](architecture.md) |
| Understand the index schema, the files on disk and how status is derived | [data-model.md](data-model.md) |
| Follow first run, downloads, quit and resume, adoption, the disk pause, updates, star checks, gone repos, the tray, removal, moving, locks, checks, more profiles, added repos, the token, READMEs, opened versions and the command line end to end | [key-flows.md](key-flows.md) |
| Know the rules the code follows, and where it bends them | [principles.md](principles.md) |
| Look up an environment variable, file or constant | [configuration.md](configuration.md) |
| Build, test and run the app, including against a fake GitHub | [development.md](development.md) |
| Avoid the traps, and see what isn't built yet | [gotchas.md](gotchas.md) |
| Look up a term | [glossary.md](glossary.md) |
| Brief an AI coding agent | [AGENT_GUIDE.md](AGENT_GUIDE.md) |
| Know why the code is shaped this way | [redesign/](redesign/README.md), especially [system design](redesign/03-system-design.md) and the [decisions](redesign/decisions/) |

## Evidence

Every statement about the code was checked against the cited lines. Where more than reading was involved, the docs say so:

- **Ran:** I ran it on macOS (Go 1.26, git 2.54.0) on 2026-12-22. That covers `go test ./...`, `go vet ./...`, `go test -tags production ./core/gitengine/`, the race detector on `core/vault`, `core/index` and `core/github`, `npm run check` and `npm run build`, the bindings, the app itself against `tools/fakegithub` (through the self-test in the real window, with all four scenarios, and the command line beside it), and a short `tools/soak`.
- **Inferred:** it follows from the cited code, but I didn't run it.
- **Not verified:** I couldn't check it. The main gaps: a release build opening a vault (no git is bundled yet), and what the tray and notifications look like on Windows and Linux. CI runs the tests, the Wails checklist and the self-test on macOS, Windows and Ubuntu.

## The earlier prototype and its docs

The Wails v2 prototype was replaced on `master` when phase 1 merged. These files described it until this rewrite. To read that version, check out commit `8b76d75`, for example `git show 8b76d75:docs/key-flows.md`. The links from [redesign/](redesign/README.md) to "the prototype" in `key-flows.md`, `development.md` and `architecture.md` cite that version.

`docs/_onboarding/` holds the working records behind those prototype docs (claims ledger, probes, exam). They describe the prototype, not this code, and nothing here depends on them.
