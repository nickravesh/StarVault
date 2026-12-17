# The path to reality

> Phase 5: migration, roadmap, risks and experiments. Written 2026-12-10, after the Phase 4 critique.

## 1. Migration strategy

### Options

| Strategy | What it means here | For | Against |
|---|---|---|---|
| Gradual replacement (strangler) | Evolve the prototype's code module by module | Always shippable | Nearly every core assumption changes: identity (name → id), status (stored → derived), engine (go-git pull → hardened git CLI with promotion), state location, and the UI model (patch → query). We'd rewrite each module anyway, and keep its bugs alive in between. |
| **Parallel rebuild in the same repository** | Build the new core test-first beside the prototype. Swap the UI shell over when the thin slice works. Delete the prototype code afterwards. | Clean model. History preserved in one repo. The prototype stays runnable as a reference. | Two apps live in one repo for a few weeks. |
| Full rewrite in a new repository | Start from scratch | No legacy | Throws away the repo history, the issue context and the reusable UI parts |

**Recommendation: a parallel rebuild in the same repository.** The prototype is about 2,500 lines ([development.md](../development.md)), so a rebuild costs less than carrying its model forward. And it has no tests to protect (ledger L55).

### What's reused

| Reused | Why |
|---|---|
| Svelte 5, Tailwind 4, the shadcn-svelte primitives and the build config (`frontend/`) | The right UI stack. ADR-002 keeps it. |
| The Wails project layout and build pipeline | Ported to Wails v3 (ADR-002) |
| The `<vault>/<owner>/<repo>` folder convention | Correct, and existing clones can be adopted in place |
| The ideas behind the events and progress (per-repo progress, two kinds of progress) | Re-expressed as the typed change stream and the progress stream |
| The onboarding probe technique (sandboxed `HOME`, local git fixtures) | Becomes the E2E harness |
| The prototype's lessons | Brief §Lessons, and the traceability table in system design §10 |

**Not reused:** `app.go` (an API that returns strings, with inline SQL), the go-git engine, the job queue, the schema (identity by name, stored status), and the config JSON with its plaintext token.

### Moving existing users and data

On the first launch of the new version, if a prototype `~/.starvault/config.json` exists:

1. **Offer.** One screen: *"You already have a vault at /Volumes/Archive/Stars with 812 repos. Keep using it?"* The default is **Keep using it**.
2. **Adopt the folders in place.** For each `<owner>/<repo>` git folder:
   - resolve its GitHub id from the origin URL, checking that the name still maps to that id;
   - write the sidecar;
   - record it as *current version only*, because the prototype's clones were shallow (`git.go`, `Depth: 1`).
   Nothing is re-downloaded.
3. **Upgrade in the background.** Under the history policy, repos estimated at ≤ 1 GB are then **upgraded to full history**, because the owner prefers full history. Activity records: *"Getting full history for 790 repos you already had."*
4. **Re-create the source** from `github_username`. Rows that were `skipped` become *Needs your OK* or *current version only* under the new thresholds. Rows that were `error` or `syncing` are simply checked again. Stored statuses aren't imported, because status is derived (ADR-010).
5. **Token.** If there is one, move it into the OS keychain, then **remove it from `config.json`**. Say so, and say that older backups may still contain it.
6. **Leave `~/.starvault` otherwise untouched.** After a successful import, Settings offers to delete it.

This importer gets its own migration test, built from a fixture copy of a prototype vault.

## 2. Roadmap

Each phase ends with something usable. The first is the thinnest end-to-end slice that proves the core experience.

| Phase | Delivers | Proves | Exit criteria |
|---|---|---|---|
| **0. Assumptions** (done) | The assumption register, [assumptions.md](assumptions.md): every untested claim, with the working answer the design uses | Work can start without waiting on experiments (owner decision) | Every [verify] in the docs has an entry. Every constant that depends on an assumption (thresholds, budgets, concurrency) lives in one place, so later results retune it without redesign. |
| **1. First minute** (done) | Welcome (promise, username, folder, space breakdown). The star list streams into a library drawn from the local index. **Smallest-first full-history downloads** through staging and rename, with the hardened git engine. Derived status, Open in Editor and Show in Finder, the summary line and the first-run hints. One profile. No background work, no updates. The **Wails v3 integration checklist** (ADR-002) on macOS, Windows and Linux, run in CI on every push. | **Magic moment 1** | CI's timed first-minute run passes on macOS, Windows and Ubuntu: in the real window, against the fake GitHub, Start → first Safe repo within 15 s and Start → opened within 20 s. Kill tests leave no half copies. (E1's sessions with people moved to phase 5.) |
| **2. Living vault** (done) | The reconciler with priority classes, hourly star checks (page 1 first), **fetch, promote and preserve**, the working-folder contract and "Switch to GitHub's version", the disappearance rules with their circuit breaker, the runaway guard, Activity, notifications, the tray, the first-close sheet and start at login | **The job:** current and protected | The scenario suite passes against git fixtures and the fake GitHub, including a kill at every promotion step. The git fixture suite also confirms assumptions K1–K10. CI's living-vault run passes on macOS, Windows and Ubuntu: in the real window, against the fake GitHub, a push, a rewrite, a deleted branch, an unstar and a deleted repo are each noticed and kept, and Activity → Switch to GitHub's version works. A 10-minute soak against a churning fake GitHub (ten hours of schedules at 60×) ends with no stuck repos, no lost refs and no runaway growth. (The week of dogfooding moved to phase 5, with the live run.) |
| **3. Big and safe** | History policy (full, current version only, Needs your OK), disk guard with reservation and tree-size check, space limit, the Removed area with Restore, sidecars and the vault snapshot, Move vault (resumable) and Use existing vault, vault lock, drive-missing state, verification, **the prototype importer** | Safe on real disks, and safe from real mistakes | Importing the owner's real prototype vault succeeds. Disk-guard and move-kill tests pass. |
| **4. Breadth** | Multiple profiles, Add repos (paste or drag, with a history choice), the optional GitHub token (guided creation) and the keychain, the full Find grammar and bulk actions, README preview (sandboxed, images blocked), opening preserved versions, Settings and Advanced, **the CLI** (`list`, `find`, `path`, `open`, `status`, `add`, `update`, `--json`) | The full mental model, and scriptable for experts | Every story in `01-experience.md` can be walked end to end. The XSS corpus passes. |
| **5. For other people** | Before release: the deferred experiments **E1, E2 and E3**, a **live run against real GitHub** and **a week of dogfooding** on it, with constants retuned from their results. Then packaging for all three launch platforms, each carrying the bundled git: a signed, notarised `.dmg`; a signed Windows installer; AppImage, `.deb` and `.rpm` (no Flatpak or Snap at launch). Signed auto-update, an accessibility audit, release-pipeline hardening, E6 and E7, and Help pages (backups, `refs/starvault`, what Safe means, current version only). | Others can install and trust it | E1 passes: first repo opened in under 90 s for 4 of 5 testers. A fresh-machine install works on macOS, Windows, stock-GNOME Ubuntu and KDE. The accessibility checklist passes. The licence check is done. Every assumption in the register is confirmed or its constant retuned. |
| **Later** | A device sign-in, once a GitHub app is registered (owner: "maybe later", ADR-008). Opt-in keepers (Git LFS content, wikis, release assets), GitHub star lists as a source, private repos (owner: "later"), an optional headless daemon. | Breadth and growth | Each needs its own small design note. |

## 3. Risks and experiments

**Owner decision (2026-12-10):** the experiments run later. Until then, the design uses the most probable answers, recorded in [assumptions.md](assumptions.md). The table says when each check now happens.

**Owner decision (2026-12-11):** the live run against real GitHub and E1's sessions with people happen in phase 5. Until then, all testing uses the fake GitHub (`tools/fakegithub`), and checks that need Windows or Linux run in GitHub Actions. So phase 2's week of dogfooding became an automated soak (`tools/soak`), and the real dogfooding moved to phase 5.

| # | Risk | What fails if it's real | Check | When |
|---|---|---|---|---|
| E1 | The first minute isn't magic: the list is slow, downloads are slow, or the screen confuses people | Adoption | Timed first-run sessions with 5 developers on a release candidate, using think-aloud. Include one person who doesn't use git daily, to test the words "current version only". The machine's part runs in CI on every push: the first minute in the real window, timed against the fake GitHub. | Phase 5, on a release candidate with real GitHub (owner, 2026-12-11). The CI part: phase 1. |
| E2 | Size thresholds are wrong: too many repos held, or the disk fills (S1–S5) | The owner's "prefer full history" | Pull 3–5 real star lists. Plot the distribution of `size`. Clone 30 repos to compare estimated with measured size. | Before release (phase 5) |
| E3 | GitHub behaves differently from the working answers (G1–G12) | Freshness, loss detection, the token flow | A script against the live API using only public data, covering G1–G12 one by one | Before release (phase 5) |
| E4 | A Wails v3 feature is missing or weak on one platform (P1–P3) | ADR-002 | The phase 1 integration checklist. Gaps are filled in Go behind the same interface, never by switching stacks (owner: Go only). It runs in CI on every push (`tools/wailscheck`). What needs a person (a real drag from a browser, the folder dialog, seeing the tray and a notification) is checked by hand on each platform. | Phase 1 in CI; the manual part in phase 5 |
| E5 | Git behaves differently from the design (K1–K10) | R1 preservation | **No separate experiment** (owner: "do what is best"). The design avoids undocumented behaviour, and the phase 2 git fixture suite checks the rest: [assumptions.md §3](assumptions.md#3-gits-behaviour-experiment-e5) says which test confirms each. | **Done** (phase 2), with the bundled git version to recheck in phase 5 |
| E6 | Vaults on external, network or cloud-synced folders damage git folders, or the warning misses them (P5) | R1, R4 | Run a vault on exFAT USB, SMB, iCloud Drive and Dropbox under a kill loop. Test detecting sync-client folders on all three OSes. | Phase 3 or 5 |
| E7 | Distribution blockers: git licence notices and source offer, notarising the bundled git, Windows long paths and antivirus locks (P6–P8) | Phase 5 | Licence check. Notarise a test build. Clone a repo with 260+ character paths on Windows with Defender on. | Phase 5 |
| R8 | GitHub changes its terms or limits for automated cloning | Everything | Watch for it. An honest User-Agent, conditional requests, and staying well under documented limits. | Ongoing |
| R9 | Background work drains laptop batteries | Trust | Measure energy use during the dogfood week. The power-saving rule already defers big downloads (phase 3). | Phase 5 (the dogfood week moved there) |
| R10 | No sign-in app: people with large star lists must create a token by hand | Freshness for big lists, first impressions | Guided creation (spec §3.5). Page 1 first, so new stars are never late without a token. A device sign-in can be added later without changing anything else (ADR-008). | Watch in E1 |
| R11 | A working assumption is wrong in a way that matters | Depends on the assumption | Every entry in the register says what happens if it's wrong. None leads to data loss: a wrong answer makes things slower, later or more conservative. | Before release |

## 4. Recommended first step

**Start phase 1, the first-minute slice, on the working assumptions.** That's the welcome screen, the star list streaming into the library, smallest-first full-history downloads with the bundled git, and the first Safe repo opening in an editor.

Use its first days to run the Wails v3 integration checklist on all three platforms. Keep every assumption-dependent number in one constants file. That's the cheapest way to make "verify later" safe: when E2 and E3 run, their results change numbers, not the design.
