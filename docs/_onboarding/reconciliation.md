# Reconciliation of pre-existing documentation

Done on 2026-12-10 against commit `68c7150` plus the working tree. There was no `docs/` directory before this session. The "existing docs" are:

- three README files
- an empty `.github/copilot-instructions.md`
- the claims embedded in code comments and in user-facing UI copy

I treated all of these as claims and gave each one a verdict.

I've changed **none** of these sources, because they sit outside `docs/`. Proposed corrections are in the last column.

Verdict key:
- **ACCURATE**: matches the code.
- **WRONG**: the code contradicts it.
- **STALE**: was true once, or is only partly true.
- **ASPIRATIONAL**: describes something not implemented.
- **UNVERIFIABLE**: can't be checked from the repo.

## `README.md` (root)

| Claim | Verdict | Evidence | Proposed correction |
|---|---|---|---|
| "This is the official Wails Svelte-TS template." | STALE | The project is StarVault. The README hasn't changed since `ce9c4fd`. | Replace it with a StarVault description and point to `docs/README.md`. |
| `wails dev` runs a Vite dev server with hot reload | ACCURATE | Ran it: Vite on `:5173`. | Keep it, and add the warning that it uses the real `~/.starvault`. |
| A browser dev server on `http://localhost:34115` can call Go methods | ACCURATE | Drove the UI there, and bound calls worked. | Keep. |
| `wails build` produces a redistributable package | ACCURATE (macOS) | `wails build -clean` produced `build/bin/StarVault.app`. Windows wasn't tried. | Keep, and add the prerequisites (Go, cgo, Node, Wails CLI v2.11.0). |
| (Missing) what the app does, how to set it up, where data lives | – | – | Add a summary from `docs/README.md`. |

## `frontend/README.md`

| Claim | Verdict | Evidence | Proposed correction |
|---|---|---|---|
| A Svelte + TS + Vite starter template | STALE | It's now the StarVault UI with Tailwind 4, shadcn-svelte and bits-ui. | Replace it with a short note on structure, or delete it. |
| Uses `global.d.ts` rather than `compilerOptions.types` | WRONG | There's no `global.d.ts`. `tsconfig.json` sets `compilerOptions.types: ["vite/client","svelte"]`, and there's `src/vite-env.d.ts`. | Remove. |
| `allowJs` is enabled (with checkJs) | ACCURATE | `tsconfig.json`. Consequence: 99 `svelte-check` errors in generated `wailsjs` JS. | Mention excluding `wailsjs/**/*.js` from checks. |
| `.vscode/extensions.json` recommends the Svelte extension | ACCURATE | The file exists. | – |
| HMR doesn't preserve component state. Easy to migrate to SvelteKit. | UNVERIFIABLE | Generic template advice. Not tested. | Remove. |

## `build/README.md`

| Claim | Verdict | Evidence |
|---|---|---|
| `bin` is the output dir | ACCURATE | `wails build` wrote `build/bin/StarVault.app`. |
| `darwin/Info.plist` (build) and `Info.dev.plist` (dev) | ACCURATE (the files exist). Which one is used in which mode is Wails behaviour I didn't check. | |
| `windows/` holds `icon.ico`, `info.json`, `wails.exe.manifest` and `installer/*` | ACCURATE (the files exist) | |

## `.github/copilot-instructions.md`

Empty (0 bytes) and untracked, so it makes no claims. **Proposal:** fill it from `docs/AGENT_GUIDE.md`, or link to it.

## Code comments

| Location | Comment | Verdict | Reality |
|---|---|---|---|
| `config.go → NewManager` | `MaxAutoDownloadSize: 1, // Default 50MB limit` | **WRONG** | The default is 1 MB (probe A1). Either the value or the comment is wrong. Question Q1. |
| `config.go → Settings.MaxAutoDownloadSize` | "MB Limit (0 = Unlimited)" | ACCURATE | `SyncMetadata` checks `sizeLimitKB > 0`. |
| `config.go → Settings.Theme` | `"light" or "dark"` | ASPIRATIONAL | Nothing reads it. |
| `models.go → Repo.Status` | `"pending", "synced", "error"` | STALE | `skipped` and `syncing` are missing. |
| `models.go → Setting` | "key-value user configurations" | STALE | Unused. Config moved to JSON. |
| `app.go → UpdateSettings` | "Update pool size dynamically" | **WRONG** | Workers are fixed at startup (L40). |
| `app.go → GetVaultStats` | "Get Synced Size (Actual on Disk)" | **WRONG** | It sums GitHub metadata `size_kb` (L16). |
| `app.go → DownloadRepositories` | "manually triggers download for a list of IDs" | STALE | It also enqueues every other `pending` row (L38). |
| `app.go → StartSync` | "Skipped/Synced/Error are ignored unless manually reset" | ACCURATE | But no UI resets `error` or `syncing` (L37). |
| `app.go → SyncMetadata` upsert | pending↔skipped re-evaluated, synced left alone | ACCURATE | `error` and `syncing` are also left alone (probe B2). |
| `app.go → SyncMetadata` | "CRITICAL: Mimic Browser" (Chrome UA) | UNVERIFIABLE | **Inferred:** GitHub needs *a* User-Agent, and Go already sends `Go-http-client/1.1`. The rationale needs a human (Q6). |
| `sqlite.go → migrate` | "FIXED: Added UNIQUE so ON CONFLICT works" | STALE | True for new DBs only. There's no migration for existing ones (probe F2). |
| `git.go → SyncRepo` | "Print progress to terminal for now" | ACCURATE | – |
| `pool.go → NewPool` | Default no-op emitter "to prevent nil pointer panic" | ACCURATE | – |
| `repoStore.ts → Repo.last_sync` | "New field from DB" | **WRONG** (today) | The backend never populates it (L14). |
| `RepoCard.svelte` | "Sync Time (Only shows if synced or previously synced)" | WRONG | Always rendered. Shows "2027y ago" because of L14. |
| `settingsStore.ts → updateLocal` | "Helper to get current value synchronously" | WRONG | It *sets* the store. |

## User-facing copy (claims the product makes)

| Where | Copy | Verdict | Reality |
|---|---|---|---|
| Wizard step 3 | Token "Required for private repos and higher API limits" | Private: **ASPIRATIONAL/WRONG** (inferred). Limits: ACCURATE (GitHub's authenticated rate limit, inferred). | The endpoint is `/users/{u}/starred`, and clones carry no auth (L31). |
| Settings → Performance | "Max simultaneous clones (N)" | STALE | Takes effect after a restart. |
| Settings → Auto-Sync | "Automatically sync when app starts" | ACCURATE in the working tree (downloads pending only). ASPIRATIONAL in `HEAD`. | |
| App empty state | "Seed the database or configure GitHub in Settings." | **WRONG** | The seed button was removed (`68c7150`), and Settings has no username field. |
| Repo table | "Open in Finder" button | ASPIRATIONAL | No handler. |
| Repo card | Branch "master" | WRONG for most repos | Hard-coded. |
