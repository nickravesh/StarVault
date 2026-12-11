-- Phase 1 schema. See docs/redesign/03-system-design.md §3.5.
-- Times are UTC text in a fixed-width format, so they compare as strings.

CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) STRICT;

INSERT INTO meta (key, value) VALUES ('revision', '0');

CREATE TABLE sources (
  id                       INTEGER PRIMARY KEY,
  kind                     TEXT NOT NULL CHECK (kind IN ('stars', 'added')),
  github_user_id           INTEGER UNIQUE,          -- identity; null for 'added'
  login                    TEXT NOT NULL,           -- current; updated on rename
  page_etags_json          TEXT NOT NULL DEFAULT '{}',
  last_complete_listing_at TEXT,
  created_at               TEXT NOT NULL,
  removed_at               TEXT
) STRICT;

CREATE TABLE repos (
  id                 INTEGER PRIMARY KEY,
  github_id          INTEGER NOT NULL UNIQUE,       -- identity
  full_name          TEXT NOT NULL,                 -- current; updated on rename
  folder             TEXT UNIQUE COLLATE NOCASE,    -- relative to the vault; null until kept
  history            TEXT NOT NULL CHECK (history IN ('full', 'current')),
  hold               TEXT NOT NULL DEFAULT '',
  allowed            TEXT NOT NULL DEFAULT '',
  upstream           TEXT NOT NULL DEFAULT 'present',
  upstream_size_kb   INTEGER NOT NULL DEFAULT 0,
  upstream_pushed_at TEXT,
  pushed_at_seen     TEXT,
  default_branch     TEXT NOT NULL DEFAULT '',
  description        TEXT NOT NULL DEFAULT '',
  topics_json        TEXT NOT NULL DEFAULT '[]',
  language           TEXT NOT NULL DEFAULT '',
  stars              INTEGER NOT NULL DEFAULT 0,
  archived           INTEGER NOT NULL DEFAULT 0,
  fork               INTEGER NOT NULL DEFAULT 0,
  disk_bytes         INTEGER NOT NULL DEFAULT 0,    -- measured
  last_updated_at    TEXT,                          -- set once a copy exists
  last_checked_at    TEXT,
  next_attempt_at    TEXT,                          -- retry backoff after a failure
  problem_code       TEXT NOT NULL DEFAULT '',
  problem_since      TEXT,
  problem_sentence   TEXT NOT NULL DEFAULT '',
  problem_detail     TEXT NOT NULL DEFAULT '',
  first_seen_at      TEXT NOT NULL,
  removed_at         TEXT
) STRICT;

CREATE INDEX repos_download_order ON repos (upstream_size_kb, id) WHERE last_updated_at IS NULL;

CREATE TABLE memberships (
  source_id  INTEGER NOT NULL REFERENCES sources (id),
  repo_id    INTEGER NOT NULL REFERENCES repos (id),
  starred_at TEXT,
  left_at    TEXT,
  PRIMARY KEY (source_id, repo_id)
) STRICT;

CREATE INDEX memberships_repo ON memberships (repo_id);

-- In-flight work. Rows are cleared at launch: work is recomputed from facts.
CREATE TABLE operations (
  repo_id      INTEGER PRIMARY KEY REFERENCES repos (id),
  kind         TEXT NOT NULL,
  started_at   TEXT NOT NULL,
  staging_path TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE activity (
  id        INTEGER PRIMARY KEY,
  at        TEXT NOT NULL,
  kind      TEXT NOT NULL,
  repo_id   INTEGER,
  source_id INTEGER,
  data_json TEXT NOT NULL DEFAULT '{}'
) STRICT;

CREATE VIRTUAL TABLE repos_fts USING fts5 (
  full_name, description, topics, language,
  content = 'repos', content_rowid = 'id',
  tokenize = 'unicode61 remove_diacritics 2'
);

CREATE TRIGGER repos_fts_insert AFTER INSERT ON repos BEGIN
  INSERT INTO repos_fts (rowid, full_name, description, topics, language)
  VALUES (new.id, new.full_name, new.description, new.topics_json, new.language);
END;

CREATE TRIGGER repos_fts_delete AFTER DELETE ON repos BEGIN
  INSERT INTO repos_fts (repos_fts, rowid, full_name, description, topics, language)
  VALUES ('delete', old.id, old.full_name, old.description, old.topics_json, old.language);
END;

CREATE TRIGGER repos_fts_update AFTER UPDATE OF full_name, description, topics_json, language ON repos BEGIN
  INSERT INTO repos_fts (repos_fts, rowid, full_name, description, topics, language)
  VALUES ('delete', old.id, old.full_name, old.description, old.topics_json, old.language);
  INSERT INTO repos_fts (rowid, full_name, description, topics, language)
  VALUES (new.id, new.full_name, new.description, new.topics_json, new.language);
END;
