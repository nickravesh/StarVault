# ADR-003: Git engine: StarVault's own bundled git, hardened, replacing go-git

**Status:** accepted (owner approved bundling, 2026-12-10) · **Requirements:** R1, R3, R10, R11

## Context

The prototype uses go-git, a pure-Go library (`internal/engine/git.go → SyncRepo`). It worked for small local fixtures (ledger L35). The redesign needs:
- full-history clones of repos up to about 8 GB;
- forced fetches into a private namespace with scoped pruning;
- `update-ref --stdin` transactions;
- unshallow and stepwise deepening;
- worktrees;
- `fsck` with per-message severity;
- `safe.directory`;
- hardened configuration.

**Owner decision:** StarVault may ship its own git ("yes definitely").

## Options

| Option | For | Against |
|---|---|---|
| go-git (current) | Pure Go, no external binary | Slow and memory-hungry on large packs. Missing several of the features listed above. Diverges from real git on edge cases. |
| libgit2 (via bindings) | A library | cgo on three platforms. Weak shallow and worktree support. |
| The system's git CLI | No extra download | Versions range from too old (Ubuntu 22.04 ships 2.34) to unknown. macOS may pop up a developer-tools install dialog. Every behaviour becomes a version matrix. |
| **StarVault's own pinned git CLI, always** | One tested version on every platform. Every needed feature. Predictable hardening. | About 30–50 MB per installer. StarVault owns git security updates. |

## Decision

- **Always use StarVault's bundled, pinned git** (the current stable release when implementation starts) on macOS, Windows and Linux. Never use the system git. Assumptions K1 and K2 cover this.
  - Windows: MinGit.
  - macOS: a signed and notarised build.
  - Linux: a static build inside the AppImage, `.deb` and `.rpm`.
  - A hidden `git_path` override exists for distribution packagers. It's unsupported in the UI.
- **Licensing:** git ships as a **separate executable**, which is aggregation, not a combined work. Each package includes git's licence and a written source offer (P7). A licence check before release confirms it.
- **One `GitEngine`** owns:
  - argument building;
  - the allowlisted environment;
  - `GIT_CONFIG_GLOBAL` pointing at StarVault's own config file (hardening defaults plus `safe.directory`, K8);
  - per-call overrides and output parsing.

  It's tested against the bundled git with local fixtures, including hostile `.git/config` fixtures. That suite is also the check of K1–K10.

## Consequences

- **Security:** a critical git CVE means a StarVault release within 7 days. The signed auto-update (system design §5.2) makes that practical.
- **Windows:** `core.longpaths=true`, and retries with backoff on the staging rename, because antivirus scanners lock new files.
- No macOS Command Line Tools dependency, and no version detection code.
