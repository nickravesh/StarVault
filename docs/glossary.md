# Glossary

> Last verified against commit `68c7150` plus the uncommitted working tree on 2026-12-10.

| Term | Meaning | In code |
|---|---|---|
| **Vault** | The local folder where repos are cloned (`root_path`). In the sidebar's "Vault Size" widget it also means the archive as a whole. | `config.Settings.RootPath`. `App.GetVaultStats`. |
| **Star / starred repo** | A repository the configured GitHub user has starred. Each one becomes a row. | `GithubRepo` (`app.go`), table `repositories`. |
| **Metadata sync** | Fetching the star list from GitHub into the DB. No git operations. | `App.SyncMetadata`. Event `metadata:complete`. |
| **Sync / Sync All** | Downloading (clone or pull) every `pending` repo. | `App.StartSync`, `engine.Pool`, `engine.SyncRepo`. Events `sync:*`. |
| **Job** | One clone/pull task for one repo. | `engine.Job`. |
| **Worker** | A goroutine that consumes jobs. There are `max_workers` of them, fixed at startup. | `engine.Pool.worker`. |
| **Pool / Engine** | The job channel plus its workers. | `internal/engine`. |
| **Status** | Per-repo lifecycle: `pending`, `skipped`, `syncing`, `synced`, `error`. | `repositories.status`. See [data-model.md](data-model.md#repository-status-lifecycle). |
| **Skipped / large repo** | A repo whose GitHub `size` exceeds `max_auto_download_size` MB. It isn't downloaded until the user approves it. | `SyncMetadata` status logic. |
| **Gatekeeper / Review** | The modal that lists skipped repos and downloads the selected ones. | `LargeRepoModal.svelte`, `App.DownloadRepositories` (its comment says "Used by Gatekeeper"). |
| **Onboarding / Wizard** | The 5-step first-run setup. | `OnboardingWizard.svelte`, `App.CompleteOnboarding`, `has_onboarded`. |
| **Auto-Sync** | The setting that runs `StartSync` at launch (working tree only). It doesn't fetch new stars. | `config.Settings.AutoSync`, `App.startup`. |
| **Bindings** | Generated JS/TS wrappers that call Go methods on `App` over Wails IPC. | `frontend/wailsjs/go/main/App.{js,d.ts}`, `models.ts`. |
| **Bound method** | Any exported method on `*App`. Callable from JS. | `app.go`. |
| **App data dir** | `~/.starvault`, which holds `config.json` and `starvault.db`. | `main.go`. |
| **Size (KB)** | GitHub's `size` field for a repo, in KB. It's not the bytes on disk. | `repositories.size_kb`. |
| **Shallow clone** | A git clone with `Depth: 1`: only the latest commit. | `engine.SyncRepo`. |
