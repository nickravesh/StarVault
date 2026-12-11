# Development guide

> Last verified on 2026-12-10 against commit `68c7150` plus the uncommitted working tree, on macOS (darwin/arm64). Every command below was run and produced the output shown, unless it's marked **not verified**. I ran them in a scratch copy of the repo to keep the working tree untouched, so the paths are the same relative to the repo root.

## Toolchain

| Tool | Version used | Required by |
|---|---|---|
| Go | 1.25.5 (`go.mod` declares `go 1.24.0`) | backend |
| cgo and a C compiler (Xcode CLT on macOS) | system | `github.com/mattn/go-sqlite3` |
| Node.js / npm | 24.21.0 / 11.19.0 | frontend |
| Wails CLI | v2.11.0 (`~/go/bin/wails`, matching `go.mod`) | dev server, bindings, packaging |
| `git`, `sqlite3` CLI | system | only for the onboarding probe and DB inspection |

Windows and Linux builds weren't attempted. `build/windows/*` exists, so Windows packaging is presumably intended (**not verified**).

## First build

```bash
cd frontend && npm ci
```
Result: `added 76 packages`. On one attempt it failed with a transient `ECONNRESET`, and a retry succeeded. npm 11 warns that the `esbuild` and `fsevents` install scripts weren't run (`allowScripts`). The build still works without them.

```bash
cd frontend && npm run build
```
Result: `vite v5.4.21 … ✓ 4008 modules transformed … built in ~2s`. This writes `frontend/dist/`, which the Go binary embeds.

```bash
go build ./...
```
Result: succeeds (first build ~16 s, mostly cgo SQLite). **It fails if `frontend/dist` doesn't exist:** `main.go:18:12: pattern all:frontend/dist: no matching files found`. Run the frontend build first, or use `wails build`.

```bash
wails build -clean
```
Result: generates bindings, runs `npm install` and `npm run build`, compiles, and packages `build/bin/StarVault.app` in ~25 s. It prints `Not found: time.Time` during binding generation. That's harmless: `last_sync` becomes `any` in `models.ts`. Side effects in the working tree:
- it rewrites `frontend/wailsjs/**` (no diff today, so the bindings are in sync)
- it may touch `frontend/package.json.md5` and `frontend/package-lock.json`
- it writes `build/bin/` and `frontend/dist/` (both gitignored)

## Verifying a change

| Command | Current result | Use as a gate? |
|---|---|---|
| `go vet ./...` | clean | Yes |
| `go build ./...` (after a frontend build) | ok | Yes |
| `go test ./...` | `[no test files]` in all 5 packages | Trivially passes. **There are no tests.** |
| `cd frontend && npm run build` | ok | Yes |
| `cd frontend && npm run check` | **99 errors, 0 warnings, all in `frontend/wailsjs/**` (generated JS under `checkJs`)**. 0 in `src/`. | Only if you filter: `npx svelte-check --output machine \| grep ' ERROR ' \| grep -vc wailsjs` prints `0` today. |
| `wails build -clean` | ok | Yes, the end-to-end packaging check |

If you change any exported method or struct on `App` (or a struct it returns), regenerate the bindings with `wails dev` or `wails build` and commit `frontend/wailsjs/` with the change.

## Running the app

```bash
wails dev
```
This starts Vite on `:5173`, builds a dev binary, opens a native window, and serves a browser-accessible version on `http://localhost:34115`, where bound Go methods work from JS. Expected log lines: `📂 Database path: …`, `🚀 Engine started with N workers`, `✅ App bridge connected!`. It also logs `ERR | Unknown message from front end: runtime:ready` once. That's harmless, though I didn't investigate the cause.

**`wails dev` uses your real data dir `~/.starvault`,** and finishing onboarding calls the real GitHub API. To run against throwaway data, override `HOME`. Then pin the Go paths, because they default to `$HOME/go`:

```bash
HOME=/tmp/sv-home GOPATH=$(go env GOPATH) GOMODCACHE=$(go env GOMODCACHE) GOCACHE=$(go env GOCACHE) wails dev
```

Verified with a scratch `HOME` holding a pre-seeded `config.json` (`has_onboarded: true`, `root_path` set) and a `starvault.db` whose rows' `url` values were **local git repository paths**. With that setup, "Sync All", the Review modal and Settings can be exercised without any network access. go-git clones a plain local path. The seeding SQL is in the schema in [data-model.md](data-model.md#schema).

The packaged app is at `build/bin/StarVault.app` (`open build/bin/StarVault.app`). **Not verified:** I didn't launch it, to avoid touching the real `~/.starvault`.

## Inspecting state

```bash
sqlite3 -readonly ~/.starvault/starvault.db "SELECT id,name,status,size_kb,last_sync FROM repositories ORDER BY id DESC LIMIT 20;"
```
(`.schema` was run read-only against a real DB. This exact `SELECT` was run against the scratch DB only.)

`~/.starvault/config.json` holds your GitHub token in plaintext. Don't paste it into issues.

## Resetting

- Re-run onboarding: set `"has_onboarded": false` in `config.json` and restart. This is also the only way to re-fetch stars or change the username (see [gotchas.md](gotchas.md)). **Not verified** end to end, because it calls GitHub.
- Full reset: quit the app and delete `~/.starvault/`. Clones under `root_path` are left alone. **Not verified** (destructive).

## Tests and the onboarding probe

There's no test suite. `docs/_onboarding/probe_test.go.txt` is a throwaway `package main` test file written during onboarding. It exercises config defaults, the upsert SQL, `GetRepos`, `StartSync` duplication, the zero-worker hang, local clone and pull through the real pool, and the pre-UNIQUE schema failure. Instructions for running it from a temp copy are at the bottom of [`_onboarding/ledger.md`](_onboarding/ledger.md#re-running-the-probe). It deliberately asserts nothing (it prints observations), so it's **not** a regression suite. Several of its outputs document bugs.

Note on testability: anything that calls the Wails runtime (`runtime.EventsEmit` in `SyncMetadata`, `runtime.OpenDirectoryDialog` in `SelectDirectory`) can't run outside a Wails context, because Wails `log.Fatal`s. The pool takes an injected emitter and is testable.
