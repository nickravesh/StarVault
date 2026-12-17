-- Phase 2 schema: updates, preservation, disappearance and Activity.
-- See docs/redesign/03-system-design.md §3.2, §3.5–§3.8.

-- Scheduling. next_check_at is the routine check (24 h ± 2 h, weekly when
-- archived); next_attempt_at (phase 1) stays the retry backoff after a
-- failure. attempts counts failures in a row, so backoff survives a relaunch.
ALTER TABLE repos ADD COLUMN next_check_at TEXT;
ALTER TABLE repos ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
-- When "Can't update" was recorded in Activity, so it's said once per run of failures.
ALTER TABLE repos ADD COLUMN problem_noted_at TEXT;

-- Disappearance (system design §3.2). gone_check_at is when the next
-- GET /repositories/{id} probe is due; gone_check_reason says why
-- ('absent', 'git' or 'gone' for the daily reappearance probe).
-- gone_suspect_since is the first 404, confirmed at least an hour later.
ALTER TABLE repos ADD COLUMN gone_check_at TEXT;
ALTER TABLE repos ADD COLUMN gone_check_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN gone_suspect_since TEXT;
ALTER TABLE repos ADD COLUMN gone_reason TEXT NOT NULL DEFAULT '';   -- '', 'deleted', or GitHub's block reason
ALTER TABLE repos ADD COLUMN gone_at TEXT;
ALTER TABLE repos ADD COLUMN previous_name TEXT NOT NULL DEFAULT ''; -- set on rename, until the folder moves

-- The working folder (system design §3.6). folder_state is '' when the
-- folder shows GitHub's version, otherwise why it doesn't: 'rewritten',
-- 'yourChanges', 'otherBranch', 'updatesOff' or 'missing'. folder_head is the
-- last commit StarVault put in the folder; folder_branch the branch it uses.
ALTER TABLE repos ADD COLUMN folder_state TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN folder_head TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN folder_branch TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN folder_commit_at TEXT;  -- commit time of folder_head
ALTER TABLE repos ADD COLUMN rewritten_at TEXT;      -- when the folder's branch was last rewritten upstream

-- Facts and measurements.
ALTER TABLE repos ADD COLUMN lfs INTEGER NOT NULL DEFAULT 0;
ALTER TABLE repos ADD COLUMN submodules INTEGER NOT NULL DEFAULT 0;
ALTER TABLE repos ADD COLUMN preserved_bytes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE repos ADD COLUMN preserved_count INTEGER NOT NULL DEFAULT 0;
-- The runaway guard's 24-hour window (system design §3.7).
ALTER TABLE repos ADD COLUMN runaway_since TEXT;
ALTER TABLE repos ADD COLUMN runaway_bytes INTEGER NOT NULL DEFAULT 0;

-- Existing copies get their first routine check spread over the next day.
UPDATE repos SET next_check_at = strftime('%Y-%m-%dT%H:%M:%S.000000000Z', 'now', '+' || (abs(random()) % 86400) || ' seconds')
WHERE last_updated_at IS NOT NULL;

CREATE INDEX repos_due ON repos (next_check_at) WHERE last_updated_at IS NOT NULL;
CREATE INDEX repos_gone_check ON repos (gone_check_at) WHERE gone_check_at IS NOT NULL;

-- Absence from consecutive complete listings is per source, so it lives on
-- the membership.
ALTER TABLE memberships ADD COLUMN absent_listings INTEGER NOT NULL DEFAULT 0;

-- Each star-list page: its ETag and the repos it held, so a 304 still says
-- what's on the page, and pages can be checked round-robin.
CREATE TABLE source_pages (
  source_id     INTEGER NOT NULL REFERENCES sources (id),
  page          INTEGER NOT NULL,
  etag          TEXT NOT NULL DEFAULT '',
  repo_ids_json TEXT NOT NULL DEFAULT '[]',  -- GitHub ids, in list order
  checked_at    TEXT,
  PRIMARY KEY (source_id, page)
) STRICT;

-- Phase 1 stored ETags without the page contents, so they can't answer a 304.
ALTER TABLE sources DROP COLUMN page_etags_json;
ALTER TABLE sources ADD COLUMN pages INTEGER NOT NULL DEFAULT 0;         -- page count at the last read of the last page
ALTER TABLE sources ADD COLUMN cycle_started_at TEXT;                    -- start of the current full pass
ALTER TABLE sources ADD COLUMN cursor INTEGER NOT NULL DEFAULT 2;        -- next page for round-robin
ALTER TABLE sources ADD COLUMN last_checked_at TEXT;                     -- last time page 1 was read
ALTER TABLE sources ADD COLUMN complete_listings INTEGER NOT NULL DEFAULT 0;

CREATE TABLE preserved_versions (
  id            INTEGER PRIMARY KEY,
  repo_id       INTEGER NOT NULL REFERENCES repos (id),
  kind          TEXT NOT NULL CHECK (kind IN ('rewritten', 'deletedRef', 'movedTag', 'repoGone')),
  original_ref  TEXT NOT NULL,
  preserved_ref TEXT NOT NULL,
  commit_id     TEXT NOT NULL,
  preserved_at  TEXT NOT NULL,
  opened_path   TEXT,
  UNIQUE (repo_id, preserved_ref)
) STRICT;

CREATE INDEX preserved_versions_repo ON preserved_versions (repo_id, preserved_at);

CREATE INDEX activity_at ON activity (at, id);
CREATE INDEX activity_repo ON activity (repo_id) WHERE repo_id IS NOT NULL;
