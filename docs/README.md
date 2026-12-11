# StarVault documentation

> **On branch `phase-1-first-minute` and later, these onboarding docs describe the earlier Wails v2 prototype, which is still on `master`.** The new code follows [redesign/](redesign/README.md); start with the root [README](../README.md) for its layout and how to run it.

> Last verified against commit `68c7150` **plus the uncommitted working-tree changes present on 2026-12-10** (`app.go`, `frontend/src/App.svelte`, `frontend/src/lib/RepoCard.svelte`, `frontend/src/stores/repoStore.ts`). Where `HEAD` differs, the docs say so.

## What StarVault is

StarVault is a single-user **desktop app** (Wails v2: a Go backend and a Svelte 5 UI in a native webview) that **archives a GitHub user's starred repositories to a local folder**. The flow is:

1. On first run, a wizard asks for a storage folder, a GitHub username, an optional token, and the number of parallel downloads.
2. The app fetches the user's public starred repos from the GitHub REST API and stores one row per repo in a local SQLite database. Repos over a size limit are marked `skipped`, the rest `pending`.
3. "Sync All" shallow-clones (`depth 1`) every `pending` repo into `<root>/<owner>/<repo>` using a pool of goroutine workers. If the folder already exists, it pulls instead.
4. A "Review" modal lets the user opt in to downloading `skipped` (large) repos. Its download also starts every other `pending` repo.

Once a repo is `synced`, nothing in the UI pulls it again, so today the archive is a one-time snapshot per repo (see [gotchas.md](gotchas.md#known-bugs), B18).

It has no server component, no accounts and no telemetry. The only network traffic is the GitHub API and git clone/pull.

## Mental model in five sentences

- **The SQLite `repositories` table is the source of truth**. Each row is a starred repo with a `status` (`pending` → `syncing` → `synced`/`error`, or `skipped`). See [data-model.md](data-model.md).
- **`app.go` (`App`) is the whole backend API.** Every exported method is callable from JavaScript through generated bindings in `frontend/wailsjs/`. There's no service layer: SQL is written inline in `app.go`. See [architecture.md](architecture.md).
- **Work happens in two background mechanisms.** A one-shot goroutine fetches metadata (`SyncMetadata`), and a fixed-size worker pool (`internal/engine`) clones and pulls. Both report progress to the UI only through Wails events (`sync:*`, `metadata:complete`). See [key-flows.md](key-flows.md).
- **Settings live in `~/.starvault/config.json`**, loaded once at startup into `config.Manager.Settings`. Some settings only apply at the next launch. See [configuration.md](configuration.md).
- **The UI is a thin view.** It renders `GetRepos()` into stores, patches statuses optimistically from events, and reloads from the DB after key actions.

## Read next

| If you want to… | Read |
|---|---|
| Understand the components and how they connect | [architecture.md](architecture.md) |
| Understand the table, statuses and files on disk | [data-model.md](data-model.md) |
| Follow onboarding, metadata sync, download and settings end to end, including failures | [key-flows.md](key-flows.md) |
| Know the rules the code follows (and where it breaks them) | [principles.md](principles.md) |
| Look up a setting | [configuration.md](configuration.md) |
| Build, run and check a change | [development.md](development.md) |
| Avoid the traps, or see known bugs | [gotchas.md](gotchas.md) |
| Look up a term | [glossary.md](glossary.md) |
| Brief an AI coding agent | [AGENT_GUIDE.md](AGENT_GUIDE.md) |

`docs/_onboarding/` holds the working records from the session that produced these docs: coverage, claims ledger with evidence, surprises, a reconciliation of pre-existing docs, a comprehension exam, and a reproducible probe test. Read [`_onboarding/ledger.md`](_onboarding/ledger.md) when you need the evidence behind a statement. Evidence tags used across the docs (`L14`, "probe B1", "live run") are defined there. `B#` tags are bug IDs in [gotchas.md](gotchas.md#known-bugs), and `P#` tags are principles in [principles.md](principles.md).
