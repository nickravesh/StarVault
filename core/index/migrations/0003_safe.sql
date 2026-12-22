-- Phase 3 schema: big and safe. See docs/redesign/03-system-design.md §3.3,
-- §3.6, §3.7 and §3.9.

-- Removal (§3.9). removed_at (phase 1) is the tombstone: a source never adds
-- a removed repo back. removed_reason is 'user' (Remove) or 'missing' (its
-- folder was deleted outside StarVault). A removed repo keeps its folder
-- name, so Restore puts it back where it was and no other repo takes it.
-- purged_at is set once its files have left .starvault/removed/ (Delete
-- permanently, Empty removed, or the Trash after 30 days); the folder name
-- is released then.
ALTER TABLE repos ADD COLUMN removed_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN purged_at TEXT;

-- The oversized hold (spec §3.3): a download found far more files than
-- GitHub's size suggested. held_bytes is what it measured, so allowing it
-- reserves that.
ALTER TABLE repos ADD COLUMN held_bytes INTEGER NOT NULL DEFAULT 0;

-- Get full history (spec §3.9): set while a current-only copy waits to be
-- upgraded. Its updates fetch full history until one succeeds; history
-- stays 'current' until then, so a cancelled or failed upgrade changes
-- nothing.
ALTER TABLE repos ADD COLUMN upgrade_requested_at TEXT;

-- Maintenance (§3.6): a connectivity check about monthly, a full check
-- quarterly, and a repack weekly, each spread so they don't bunch up.
-- damaged counts the objects the last check found damaged that couldn't be
-- repaired from GitHub. It isn't one of the problem columns: an update that
-- succeeds clears those, and doesn't repair older history.
ALTER TABLE repos ADD COLUMN next_verify_at TEXT;
ALTER TABLE repos ADD COLUMN verified_at TEXT;
ALTER TABLE repos ADD COLUMN verified_full_at TEXT;
ALTER TABLE repos ADD COLUMN next_repack_at TEXT;
ALTER TABLE repos ADD COLUMN damaged INTEGER NOT NULL DEFAULT 0;

UPDATE repos SET
  next_verify_at = strftime('%Y-%m-%dT%H:%M:%S.000000000Z', 'now', '+' || (abs(random()) % 2592000) || ' seconds'),
  next_repack_at = strftime('%Y-%m-%dT%H:%M:%S.000000000Z', 'now', '+' || (abs(random()) % 604800) || ' seconds')
WHERE last_updated_at IS NOT NULL;

CREATE INDEX repos_verify ON repos (next_verify_at) WHERE last_updated_at IS NOT NULL AND removed_at IS NULL;
CREATE INDEX repos_removed ON repos (removed_at) WHERE removed_at IS NOT NULL;

-- Move vault (§3.9): the move in progress, and the repos already copied and
-- verified, so an interrupted move resumes where it stopped. The index is on
-- this computer and keyed by the vault's id, which a move doesn't change.
CREATE TABLE vault_move (
  id          INTEGER PRIMARY KEY CHECK (id = 1),
  source      TEXT NOT NULL,
  destination TEXT NOT NULL,
  state       TEXT NOT NULL CHECK (state IN ('copying', 'committing', 'cleaning')),
  started_at  TEXT NOT NULL,
  -- What the vault's own files outside the repos looked like when copied.
  rest_signature TEXT NOT NULL DEFAULT ''
) STRICT;

-- signature is what the original looked like when it was copied: a repo
-- that differs now was changed since, so it's copied again before the move
-- commits, and never deleted after.

CREATE TABLE move_done (
  repo_id   INTEGER PRIMARY KEY REFERENCES repos (id),
  folder    TEXT NOT NULL,
  signature TEXT NOT NULL,
  files     INTEGER NOT NULL,
  bytes     INTEGER NOT NULL,
  done_at   TEXT NOT NULL
) STRICT;
