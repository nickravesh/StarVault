# Configuration reference

> Last verified against commit `68c7150` plus the uncommitted working tree on 2026-12-10.

StarVault has **one config source**: `~/.starvault/config.json`, mapped onto `internal/config/config.go → Settings`. It reads **no environment variables** of its own (grep for `os.Getenv` / `LookupEnv`: none). The one indirect input is `HOME`, through `os.UserHomeDir()` in `main.go`, which decides where `~/.starvault` is.

## Loading rules (`config.NewManager`)

- If `config.json` exists, it's unmarshalled **over** the defaults. Missing keys keep their defaults. If the JSON is invalid, it's silently ignored and every default applies (probe A3/A4).
- If the file doesn't exist, the defaults are written to it (mode `0644`). A write error is ignored.
- It's loaded once at startup. After that the in-memory struct is authoritative. `UpdateSettings` and `CompleteOnboarding` replace it wholesale and rewrite the file.
- The file isn't reloaded if you edit it while the app is running, and the app overwrites it on the next settings change.

## Keys

| JSON key | Go field | Default (Go) | Read by | Effect | When it applies | Set from UI |
|---|---|---|---|---|---|---|
| `root_path` | `RootPath` | `""` | `SyncMetadata` (computes `local_path`), `StartSync` (non-empty guard), `startup` (AutoSync guard), `AddTestRepos` | Base folder for clones, as `<root>/<owner>/<repo>`. | At row insert only. Existing rows keep their old path. | Wizard step 2, Settings → Storage |
| `github_token` | `GithubToken` | `""` | `SyncMetadata` | Sent as `Authorization: Bearer` to the GitHub API. **Not** used for git clone/pull. | Next `SyncMetadata` | Wizard step 3, Settings → GitHub Access |
| `github_username` | `GithubUsername` | `""` | `SyncMetadata` | Whose stars to fetch (`/users/{u}/starred`). Not URL-escaped. | Next `SyncMetadata` | **Wizard only** |
| `max_workers` | `MaxWorkers` | `5` | `main.go` → `engine.NewPool` → `Start` | Number of clone/pull goroutines. `0` means none (downloads never happen). | **Next launch** (`UpdateSettings` changes the field, but `Start` has already run) | Wizard step 4 (slider 1–20), Settings (number input, not validated) |
| `auto_sync` | `AutoSync` | `false` | `App.startup` (working tree only; ignored in `HEAD`) | If true and `root_path` is set, runs `StartSync` (download `pending`) at launch. It does **not** fetch new stars. | Next launch | Settings switch |
| `max_auto_download_size` | `MaxAutoDownloadSize` | **`1`** (MB). The code comment says "Default 50MB". | `SyncMetadata` | Repos with GitHub `size` > value×1024 KB become `skipped`. `0` means unlimited. | Next `SyncMetadata` (only for `pending`/`skipped` rows) | Settings number input. Not in the wizard. |
| `theme` | `Theme` | `"dark"` | Nobody | None. The sidebar toggle is local, unsaved state. | – | – |
| `has_onboarded` | `HasOnboarded` | `false` | `App.svelte → onMount` (through `GetSettings`) | `false` shows the wizard on launch. | Next launch | Set to `true` by `CompleteOnboarding` |

### Frontend defaults (`settingsStore.ts`)

The store starts with `max_workers: 5`, `max_auto_download_size: 50`, `theme: "dark"`, and the rest empty or false. These apply only until `settings.init()` resolves, and `GetSettings()` replaces them. They aren't a second source of defaults. In particular, the `50` never reaches Go unless `init()` fails.

## Secrets

- `github_token` is stored **in plaintext** in `config.json`, which is world-readable (`0644`).
- `GetSettings()` returns it to the webview. The Settings page shows it in a password input.
- It's sent only to `api.github.com`.
- It's never logged. `SyncMetadata` logs only `len(token)`.

## Hard-coded values that look like config

| Value | Where | Notes |
|---|---|---|
| `~/.starvault` | `main.go → main` | App data dir. Can be relocated only by changing `HOME`. |
| `starvault.db`, `config.json` | `sqlite.go → NewService`, `config.go → NewManager` | File names. |
| Job queue capacity `1000` | `pool.go → NewPool` | `StartSync` blocks once it's full. |
| `per_page=100`, max page 101 | `app.go → SyncMetadata` | Up to 10,100 stars. |
| Clone and pull `Depth: 1` | `git.go → SyncRepo` | Shallow archive. History isn't preserved. |
| Window 1200×800, min 1024×768, background RGBA(27,38,54) | `main.go` | |
| Chrome `User-Agent` string | `app.go → SyncMetadata` | Comment: "Mimic Browser". |
| Branch label `master` | `RepoCard.svelte` | Display only. Not the actual branch. |
| SQLite busy timeout 5000 ms | go-sqlite3 default | Not set by StarVault. |

## Build-time configuration

| File | Keys that matter |
|---|---|
| `wails.json` | `frontend:install` = `npm install`, `frontend:build` = `npm run build`, `frontend:dev:watcher` = `npm run dev`, `frontend:dev:serverUrl` = `auto`, `outputfilename` = `StarVault` |
| `frontend/vite.config.ts` | Plugins: `@tailwindcss/vite` and `svelte()`. Alias `$lib` → `./src/lib`. |
| `frontend/tsconfig.json` | `strict`, `checkJs: true`, and it includes `wailsjs/**`. That's why `npm run check` reports 99 errors from generated JS. |
| `frontend/components.json` | shadcn-svelte generator config (`$lib/components/ui`, slate base colour). |
| `build/darwin/Info*.plist`, `build/windows/*` | Wails packaging templates (bundle metadata and installer). |
