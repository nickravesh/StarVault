# StarVault documentation

> Verified against commit `d915266` on branch `phase-1-first-minute`, on 2026-12-11. File citations are `path:line` from the repository root. How each claim was checked is explained under [Evidence](#evidence) below.

## What StarVault is

StarVault is a single-user **desktop app** (Wails v3: a Go core and a Svelte 5 window) that keeps a local git copy of every public repo a GitHub user has starred. This branch implements **phase 1 of the redesign, "the first minute"** ([roadmap](redesign/04-roadmap.md#2-roadmap)):

1. The welcome screen asks one question, *whose stars?*, looks the user up as they type, and estimates the disk space their stars need (`frontend/src/lib/Welcome.svelte:45`, `core/vault/estimate.go:38`).
2. **Start keeping my stars** creates a vault folder (default `~/StarVault`) and a local SQLite index, and the star list streams into the library page by page (`core/vault/create.go:175`, `core/vault/listing.go:22`).
3. Repos download **smallest first**, four at a time, into a staging folder and are then moved into `<vault>/<owner>/<repo>`. Each one turns **Safe** as it lands (`core/index/write.go:168`, `core/vault/scheduler.go:134`).
4. In the library, **Return** opens the selected repo in the first editor found (VS Code, Cursor, Zed or Sublime Text, else the file manager), and **⌥⌘R** (Ctrl+Alt+R elsewhere) shows it in the file manager (`frontend/src/lib/Library.svelte:44`, `frontend/src/lib/Library.svelte:133`, `frontend/src/lib/Library.svelte:173`, `core/platform/openers.go:47`).

There's no server, no account and no token. The only network traffic is GitHub's REST API (anonymous) and `git clone` over HTTPS.

Phase 1 is a first download only. Nothing is updated after it lands, and several parts of the design aren't built yet. [gotchas.md § What phase 1 leaves out](gotchas.md#what-phase-1-leaves-out) lists them.

## Mental model in five sentences

- **The core is the app; the window is a thin shell.** Everything lives in `core/` and never imports Wails. `main.go` and `vaultservice.go` only wire it to one window and forward calls ([architecture.md](architecture.md)).
- **A vault is an ordinary folder of git repos plus a local index.** The folder (`.starvault/vault.json` and a sidecar in each repo's `.git/starvault/`) can be understood without the index. The SQLite index lives in StarVault's own data folder, keyed by the vault's id ([data-model.md](data-model.md)).
- **The index stores facts, never status.** The five status words (Safe, Updating, Needs your OK, Can't update, Gone from GitHub) are derived from facts by `domain.DeriveStatus` and by its SQL mirror, and a test checks that the two agree ([data-model.md § Derived status](data-model.md#derived-status)).
- **Work is recomputed from facts.** A scheduler asks the index for the smallest repos with no copy yet, whenever something changes and at least every 30 s. Anything in flight at quit is simply forgotten and redone ([key-flows.md](key-flows.md)).
- **The window re-queries; it doesn't patch.** The core pushes a `vault:change` event carrying the new index revision, and the window fetches the rows it's showing again ([architecture.md § UI ↔ core boundary](architecture.md#ui--core-boundary)).

## Read next

| If you want to… | Read |
|---|---|
| Understand the layers and how they connect | [architecture.md](architecture.md) |
| Understand the index schema, the files on disk and how status is derived | [data-model.md](data-model.md) |
| Follow first run, downloads, quit and resume, adoption and the disk pause end to end | [key-flows.md](key-flows.md) |
| Know the rules the code follows, and where it bends them | [principles.md](principles.md) |
| Look up an environment variable, file or constant | [configuration.md](configuration.md) |
| Build, test and run the app, including against a fake GitHub | [development.md](development.md) |
| Avoid the traps, and see what phase 1 deliberately leaves out | [gotchas.md](gotchas.md) |
| Look up a term | [glossary.md](glossary.md) |
| Brief an AI coding agent | [AGENT_GUIDE.md](AGENT_GUIDE.md) |
| Know why the code is shaped this way | [redesign/](redesign/README.md), especially [system design](redesign/03-system-design.md) and the [decisions](redesign/decisions/) |

## Evidence

Every statement about the code was checked against the cited lines. Where more than reading was involved, the docs say so:

- **Ran:** I ran it on macOS (Go 1.26.0, git 2.54.0) on 2026-12-11. That covers `go test ./core/... ./tools/...`, `go test -tags production ./core/gitengine/`, `go vet ./core/... ./tools/...`, `wails3 generate bindings -ts`, `go test .` without `frontend/dist`, and a short run of `tools/fakegithub` queried with `curl`.
- **Inferred:** it follows from the cited code, but I didn't run it.
- **Not verified:** I couldn't check it. The main gap: I didn't launch the desktop app (`wails3 dev` or a release build) or run `npm run check` and `npm run build`, because that needs `npm ci` to download packages. CI runs both on macOS, Windows and Ubuntu (`.github/workflows/ci.yml:71`, `.github/workflows/ci.yml:75`).

## The earlier prototype and its docs

The Wails v2 prototype is still on `master`. These files described it until this rewrite. To read that version, check out commit `8b76d75`, for example `git show 8b76d75:docs/key-flows.md`. The links from [redesign/](redesign/README.md) to "the prototype" in `key-flows.md`, `development.md` and `architecture.md` cite that version.

`docs/_onboarding/` holds the working records behind those prototype docs (claims ledger, probes, exam). They describe the prototype, not this code, and nothing here depends on them.
