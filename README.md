# StarVault

A desktop app that keeps a copy of every GitHub repo you've starred on your own disk, kept up to date, and kept even if GitHub loses it.

No account is needed. StarVault reads public information from GitHub and sends nothing anywhere else.

> **Status: phases 1 to 4 of the redesign.** Type a username, your stars stream into a library, and the smallest repos download first and turn **Safe**. From then on StarVault keeps them current from the tray and preserves what upstream rewrites or deletes. Big repos wait for your OK, removed ones can be restored, and the vault can move to another drive. It follows several profiles, takes repos by address, finds words in READMEs and has a command line. Packaging and signing come in phase 5 ([roadmap](docs/redesign/04-roadmap.md)).

## How it behaves

- **Every repo is an ordinary git folder** at `<vault>/<owner>/<repo>`, which works with any git tool. StarVault's own data for a repo lives in `.git/starvault/`.
- **Full history** for repos up to 1 GB. Repos of 1–8 GB are kept as **current version only** (today's files, without past commits), and StarVault says so wherever it matters. Bigger repos wait for your OK.
- **Your disk comes first.** StarVault keeps at least 10 GB or 5% of the disk free (whichever is larger, never more than 50 GB), and pauses rather than cut into that.
- **Nothing is lost by accident.** A rewritten or deleted branch is preserved, a removed repo waits 30 days in Removed, and removing what may be the only copy asks first.
- **The vault is yours to move.** Move it to another drive, unplug the drive, or open it on another computer. Only one computer writes to it at a time.
- **No account needed.** An optional read-only GitHub token helps with very long star lists. It stays in your system's keychain and goes to `api.github.com` only.
- **Quitting is always safe.** A download in progress is discarded and starts again next time; a half-copied repo never appears in the vault.

## Layout

```
main.go, vaultservice.go   the Wails v3 shell: one window, one bound service, no logic
core/                      everything else, independent of the UI
  domain/                  statuses, the history policy, problems, tuning constants
  query/                   the Find grammar (owner:, is:, size:, …)
  index/                   SQLite index (WAL, FTS5), migrations
  github/                  GitHub API client
  gitengine/               hardened git: clone into staging, then move into place
  diskguard/               free space and reservations
  platform/                app folders, editors, terminals, Finder/Explorer/Files, the keychain
  readme/                  renders READMEs safely, for a sandboxed frame
  applog/                  the log, without secrets
  localapi/, cli/          the command line, and the socket it asks the app through
  vault/                   the Vault API the window calls
  testsupport/             a fake GitHub and local git fixtures for tests
cmd/starvault/             the command line's program
frontend/                  Svelte 5 + Tailwind 4
tools/fakegithub/          a fake GitHub for running the app without the network
docs/redesign/             product spec, system design, decisions, roadmap
```

## Develop

You need Go 1.26, Node 24, git, and the Wails 3 CLI. On Linux you also need GTK 4 and WebKitGTK 6.0 (on Ubuntu: `libgtk-4-dev libwebkitgtk-6.0-dev`).

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

Run the app with hot reload:

```bash
wails3 dev
```

Run the tests. They build small local git repos, so git must be installed. The app embeds `frontend/dist`, so build the frontend once first, or `go test ./...` fails on a fresh checkout:

```bash
(cd frontend && npm ci && npm run build)
```

```bash
go test ./...
```

Type-check the frontend (generate the bindings first):

```bash
wails3 task common:generate:bindings && (cd frontend && npm run check)
```

Build the release app (into `bin/`):

```bash
wails3 build
```

Build the command line (into `bin/starvault-cli`), then see what it can do with `--help`:

```bash
wails3 task cli
```

Until StarVault bundles its own git (with packaging, in phase 5), a release build can't create or open a vault on its own: it never falls back to the system git. To try one now, point it at a git with `STARVAULT_GIT=/path/to/git`.

### Run against a fake GitHub

Development builds read these overrides (and a few more, in [configuration.md](docs/configuration.md#development-only-overrides)), which release builds (`-tags production`) compile out:

| Variable | Effect |
|---|---|
| `STARVAULT_GITHUB_API` | Use this GitHub API base URL |
| `STARVAULT_GIT_BASE` | Clone from this base instead of `https://github.com/` |
| `STARVAULT_DISK_MARGIN` | Keep this much free instead of the normal margin, e.g. `1GB` |

`STARVAULT_DATA_DIR` moves StarVault's own data folder (in any build). To try the whole first run offline, without touching your real data:

```bash
go run ./tools/fakegithub -root /tmp/sv-fixtures
```

It prints the two URLs to use. Then start a development build with them, plus a throwaway data folder:

```bash
STARVAULT_DATA_DIR=/tmp/sv-data STARVAULT_GITHUB_API=<printed> STARVAULT_GIT_BASE=<printed> wails3 dev
```

Then type `maya-dev`, and use **Change…** to pick a throwaway vault folder (the default is `~/StarVault`). If your disk is nearly full, add `STARVAULT_DISK_MARGIN=1GB`.

Development builds use the git on your `PATH` and print a warning. Release builds only use StarVault's own bundled git, or the one `STARVAULT_GIT` names.

### What CI checks

On macOS, Windows and Ubuntu, CI runs the tests and builds the app. It then opens real windows for two more runs: the Wails integration checklist (`tools/wailscheck`), and the app itself end to end, against the fake GitHub: the first minute (timed), a vault whose repos change upstream, allowing, removing, restoring, moving and checking repos, and everything phase 4 added, with the command line beside it. Failures and both summaries appear as annotations on the run, which anyone can read without signing in ([development.md](docs/development.md#verifying-a-change)).

## Documents

- [docs/redesign](docs/redesign/README.md): the idea brief, experience, product spec, system design, decisions and roadmap behind this code.
- [docs/redesign/assumptions.md](docs/redesign/assumptions.md): what the design assumes and what has been checked.
- [docs](docs/README.md): onboarding docs for this code (architecture, data model, key flows, configuration, development, gotchas).
