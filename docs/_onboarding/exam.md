# Comprehension exam

On 2026-12-10, a fresh sub-agent (Sonnet) took the exam. It could read only `docs/*.md`: no `_onboarding/` files and no source code. I then graded each answer against the code.

The answers are condensed below. Each grade is one of:
- **Correct**: matches the code.
- **Partial**: right, but missing or wrong in part.
- **Gap**: the docs couldn't support an answer.

"Doc fix" lists the doc changes made in response.

| # | Question | Agent's answer (condensed) | Grade vs code | Doc fix |
|---|---|---|---|---|
| 1 | "Sync All" clicked twice quickly with 50 pending | Duplicates are enqueued, so two workers can hit one dir. It said the docs don't say whether the button is disabled. | **Partial.** Duplicates are correct (probe C4). The button **is** disabled while `isSyncing` (`App.svelte`, `disabled={isSyncing}`), but only until 1 s after `StartSync` returns. | Added the button and `isSyncing` timing to key-flows §3. |
| 2 | Getting 20 new stars in after onboarding | No UI path. Re-onboard with `has_onboarded:false`. | **Correct** (no `SyncMetadata` caller besides `CompleteOnboarding`). | Added that the wizard is pre-filled from saved settings (gotchas #2). |
| 3 | Where to add "Retry failed" | Use `DownloadRepositories` with the `error` ids, or a new method, then regenerate bindings. | **Correct** but assembled by the agent. The docs had no recipe. | Added a Recipes section to the agent guide. |
| 4 | 403 on page 3 | Pages 1–2 persist, alert "GitHub API", no `metadata:complete`, no retry. | **Correct** (`SyncMetadata` non-200 branch). | – |
| 5 | Concurrency set to 10 | Saved now, effective at the next launch. | **Correct** (`Pool.Start` runs once in `main.go`). | – |
| 6 | Card "last sync" | Zero time, so "2027y ago". Flagged that "2027" was unexplained. | **Correct.** "2027" comes from 365-day years over ~2026 calendar years. | Explained the arithmetic in gotchas #5. |
| 7 | `settings` table vs config.json | config.json is used, the table is dead. The why isn't in the docs. | **Correct.** The why can't be recovered, and it's now asked as a question. | Added history (the table has existed since `f3c047e`, JSON config since `299cf4c`) to gotchas #2a. |
| 8 | Quit with 5 clones running | Rows stay `syncing`, partial dirs (inferred). Queued-but-unstarted rows stay `pending` (its own inference). | **Correct** (`worker` sets `syncing` after receiving the job). | Stated the queued-job behaviour explicitly in key-flows §3 and ledger L46. |
| 9 | Surface a new field end to end | 7-step list: struct, migrate, upsert, GetRepos, models, bindings, store, UI. | **Correct.** | Turned it into a recipe in the agent guide. |
| 10 | Token storage and use | Plaintext 0644, returned to the webview, only sent to the API, not used for git. | **Correct.** | – |
| 11 | 600 KB vs 3 MB on a fresh install | pending vs skipped (1 MB default). | **Correct** (probe A1). | – |
| 12 | Root dir changed | Old rows keep the old path. New rows only at the next metadata sync. | **Correct** (probe B2). | – |
| 13 | Unit-test `SyncMetadata`? | No, because of the Wails `log.Fatal`. Pool, config and DB methods are testable. | **Correct.** | – |
| 14 | Verify commands and noise | The full list, plus the noise to ignore. | **Correct.** | – |
| 15 | Repo unstarred | Nothing happens. The row and the clone stay. | **Correct.** | – |
| 16 | Pre-UNIQUE DB | Every upsert fails, the list stays empty, delete the DB. | **Correct** (probe F2). | – |
| 17 | Statuses stuck from the UI's point of view | `syncing` and `error`. `pending` with 0 workers or no root. Plus **`synced` is never re-pulled** (its own inference). | **Correct, and it surfaced a finding I had missed:** no UI path ever re-queues `synced` rows, so archives are never updated. | Added bug **B18** (High), ledger L45, the README note and key-flows §3. |
| 18 | Metadata vs repo error | Magic names on `sync:error`. The exact branch wasn't stated. | **Partial → fixed.** | Added the exact condition (`data.name === "System" \|\| "GitHub API"`) to the event table. |
| 19 | What "Download Selected" enqueues | Every pending row, with duplicates possible. | **Correct.** | Added it to the README summary as well. |
| 20 | Cleared concurrency field, then restart | 0 is persisted, so no workers, and a hang after 1000 jobs. | **Correct** (live run, probe D1). | – |

**Score:** 18 correct, 2 partial, 0 wrong. Both partials were doc gaps, and both are now fixed.

## Other doc problems the agent raised, and what I did

| Raised | Action |
|---|---|
| Evidence IDs (L#, probe X#) can't be resolved without `_onboarding/` | Added a legend to `docs/README.md` pointing to the ledger. |
| The `isSyncing` description is inconsistent (resets after 1 s vs never resets) | Clarified in key-flows §3: the reset is scheduled only after `await StartSync()` resolves. |
| The README understates the Review modal | Fixed. |
| No recipes | Added a Recipes section to `AGENT_GUIDE.md`. |
| Re-onboarding: is the wizard pre-filled? | Yes (`localSettings = {...$settings}`). Documented in gotchas #2. |
| The docs mix HEAD and working-tree behaviour | Kept as is. Every doc carries the baseline stamp, and working-tree-only items are tagged. |
