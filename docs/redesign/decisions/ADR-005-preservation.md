# ADR-005: Preservation: fetch into a scratch namespace, then promote and preserve in one transaction

**Status:** accepted, **revised after critique** · **Requirements:** R1 · **Owner input:** "protected if the original is deleted or rewrites its history"

## Context

The prototype used `Pull` (`git.go → SyncRepo`). A pull merges into the working folder, fails on local changes and gives no protection against force-pushes. It also never ran in practice (gotchas B18).

The first draft of this ADR fetched straight into `origin/*` without `--prune` and preserved old tips afterwards, based on `fetch --porcelain` output. The staff engineer and security critics found that it wasn't crash-safe:
- refs were overwritten before preservation was written;
- a non-zero exit after a partial update lost information;
- deletions were never observed without pruning;
- existing tags were never moved without a forced refspec;
- date-only names collided on a second rewrite the same day;
- a repo's own `fetch.prune` config could undo "never prune";
- `--porcelain` needs a recent git.

## Options

| Option | Protects rewrites? | Cost |
|---|---|---|
| Pull (current) | No | — |
| Periodic full snapshots (tarballs) | Yes | Disk grows with every snapshot. Not a usable git folder. |
| A bare mirror plus a separate checkout | Yes, if refs are kept | Two copies of the files, and a confusing folder layout |
| Fetch into `origin/*`, preserve afterwards (first draft) | Mostly, but not crash-safe | — |
| **Fetch into a scratch namespace, then promote with preservation in one ref transaction** | Yes, and crash-safe | Near zero. Only objects that upstream dropped are kept. |

## Decision

- **Fetch:** `git fetch --prune --no-tags origin '+refs/heads/*:refs/starvault/incoming/heads/*' '+refs/tags/*:refs/starvault/incoming/tags/*'`.
  - Forced refspecs, so rewrites and moved tags are observed.
  - Pruning applies only to this scratch namespace, so deletions are observed.
  - The repo's own refspec and prune config are never used.
- **Promote:** compare `incoming` with the authoritative `refs/starvault/heads|tags/*`, regardless of fetch's exit code. Write one `update-ref --stdin` transaction that, for each change:
  - updates fast-forwards;
  - for a non-fast-forward, a deletion or a moved tag, **first** creates `refs/starvault/preserved/<kind>/<UTC time>-<short sha>/<ref>` and **then** moves or deletes the authoritative ref.
- **Fail closed.** If the preserved ref can't be written, the authoritative ref isn't advanced. A crash before the commit changes nothing, and the next pass promotes again.
- **Keep the objects.** Disable git's automatic gc and expiry (`gc.auto=0`, `maintenance.auto=false`, `gc.reflogExpire=never`, `gc.pruneExpire=never`). StarVault runs its own repack and verify (system design §3.6).
- **Working folder:** fast-forward only, under a strict contract. Never move it across a rewrite. The user chooses **Switch to GitHub's version**.
- **"Current version only" repos** keep only the latest version. Earlier versions aren't preserved, and the UI says so. Without that rule, every shallow update would look like a rewrite. Deletion protection still applies.
- **No blobless or partial clones.** They fetch file contents lazily, so a repo that disappears would be missing content at exactly the moment it matters.
- **The guarantee is stated honestly:** StarVault preserves every state it has *observed*. The observation window is ADR-006's.

## Consequences

- A preserved version is a normal git ref that any git tool can see. Help explains why `git log --all` shows `refs/starvault/*`.
- Preserved versions are never removed automatically. An expert can delete one after a confirmation. The runaway guard (ADR-009) bounds abuse.
