-- Phase 4 schema: more than one source, repos added by hand, and opened
-- preserved versions. See docs/redesign/03-system-design.md §3.5 and §13.

-- "Added by you" is one source; its memberships' starred_at is when the
-- repo was added.
CREATE UNIQUE INDEX sources_added ON sources (kind) WHERE kind = 'added';
CREATE INDEX memberships_source ON memberships (source_id, repo_id) WHERE left_at IS NULL;

-- The library's default order asks when each repo arrived. This index answers
-- by itself, and still finds a repo's memberships as the one before it did.
DROP INDEX memberships_repo;
CREATE INDEX memberships_repo ON memberships (repo_id, left_at, source_id, starred_at);

-- A repo no star list shows (added by hand, unstarred, or from a profile no
-- longer followed) is looked up by its id instead: the ETag of the last
-- answer, and when it was asked for.
ALTER TABLE repos ADD COLUMN lookup_etag TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN looked_up_at TEXT;

-- opened_path (phase 2) is where a preserved version is checked out,
-- relative to the vault; opened_bytes is what that checkout uses.
ALTER TABLE preserved_versions ADD COLUMN opened_bytes INTEGER NOT NULL DEFAULT 0;
