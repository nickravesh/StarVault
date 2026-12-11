# ADR-004: Index: SQLite (kept), on the local disk, with sidecars and a snapshot in the vault

**Status:** accepted, **revised after critique** · **Requirements:** R3, R4, R9, R10, R12

## Context

The prototype's SQLite table was the right kind of store: thousands of rows, ad-hoc queries, local. But it had:
- no migrations (gotchas B8);
- a cgo driver;
- state split between a hidden home folder and the vault folder.

The first draft of this ADR put the index **inside the vault** so the vault would be self-describing. The staff-engineer and expert critics showed that this breaks in common setups:
- **Cloud-sync clients** (iCloud, Dropbox, OneDrive) sync `index.db`, `-wal` and `-shm` separately, producing torn copies and "conflicted copy" files.
- A **spun-down USB disk** blows the 500 ms launch and 30 ms Find budgets.
- **Unplugging** mid-transaction risks the database on drives that lie about fsync.
- Network and cloud mounts make **locks** unreliable.

## Options

| Option | For | Against |
|---|---|---|
| Index inside the vault (first draft) | One self-describing folder | The failures above |
| **Index on the local disk, with portability copies in the vault** | Fast, safe from sync clients and unplugging, readable with the drive missing | Two places to keep in step. Solved by a defined reconcile rule. |
| JSON files only, no database | Very plain | No transactions. Slow search at 10,000 repos. |

## Decision

1. **The authoritative index** is SQLite in the per-user app-support folder, keyed by vault id: WAL mode, a single writer, ordered and tested migrations, and FTS5 over name, owner, description, topics and README text (FTS5 in the chosen driver is assumption P3, checked in the phase 1 integration checklist).
2. **Driver:** pure-Go (`modernc.org/sqlite`), which removes one cgo dependency. Wails itself still needs cgo, so builds still use a CI matrix.
3. **Portability copies in the vault:**
   - `.starvault/vault.json` holds the id, format, sources (including empty ones) and thresholds.
   - Each repo's sidecar, `.git/starvault/meta.json`, holds its identity, memberships with dates, description, topics, allow decision, gone reason and preserved-version kinds. It's written after every change.
   - `.starvault/index-snapshot.db` is written with `VACUUM INTO` daily and on quit, and holds Activity and tombstones.
4. **Opening an unknown vault** (another computer, a restore, or "I already have a vault"):
   - import the snapshot, then reconcile;
   - the folders decide what exists, and that includes `.starvault/removed/` for tombstones;
   - sidecars decide per-repo metadata, with the newer `updated_at` winning;
   - the snapshot supplies the rest.
5. **Honest limit:** only Activity written since the last snapshot can be lost.

## Consequences

- The vault-drive-missing state comes free: the library is read from the local index.
- A vault on a network or cloud-synced folder no longer risks the index. Git folders on such volumes still risk damage, so StarVault warns at creation (system design §5.2). Detecting those folders is assumption P5.
- The vault lock (`.starvault/lock`) prevents two computers from writing to one vault at once (system design §3.9).
