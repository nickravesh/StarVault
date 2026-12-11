package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"starvault/core/domain"
)

// Source is a source of repos: a GitHub user's stars, or "added by you".
type Source struct {
	ID                    int64             `json:"id"`
	Kind                  domain.SourceKind `json:"kind"`
	GitHubUserID          int64             `json:"githubUserId"`
	Login                 string            `json:"login"`
	LastCompleteListingAt time.Time         `json:"lastCompleteListingAt"`
}

// EnsureStarSource records a GitHub user's stars as a source, keyed by the
// user's numeric id, and keeps its login current.
func (db *DB) EnsureStarSource(ctx context.Context, userID int64, login string, now time.Time) (Source, error) {
	var s Source
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var listed sql.NullString
		err := tx.QueryRowContext(ctx, `
			INSERT INTO sources (kind, github_user_id, login, created_at) VALUES ('stars', ?, ?, ?)
			ON CONFLICT (github_user_id) DO UPDATE SET login = excluded.login, removed_at = NULL
			RETURNING id, kind, github_user_id, login, last_complete_listing_at`,
			userID, login, ts(now)).Scan(&s.ID, &s.Kind, &s.GitHubUserID, &s.Login, &listed)
		s.LastCompleteListingAt = parseTS(listed)
		return true, err
	})
	return s, err
}

// Sources lists the vault's current sources.
func (db *DB) Sources(ctx context.Context) ([]Source, error) {
	rows, err := db.r.QueryContext(ctx, `
		SELECT id, kind, COALESCE(github_user_id, 0), login, last_complete_listing_at
		FROM sources WHERE removed_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var s Source
		var listed sql.NullString
		if err := rows.Scan(&s.ID, &s.Kind, &s.GitHubUserID, &s.Login, &listed); err != nil {
			return nil, err
		}
		s.LastCompleteListingAt = parseTS(listed)
		out = append(out, s)
	}
	return out, rows.Err()
}

// PageETags returns the stored ETag of each star-list page of a source.
func (db *DB) PageETags(ctx context.Context, sourceID int64) (map[int]string, error) {
	var raw string
	if err := db.r.QueryRowContext(ctx, `SELECT page_etags_json FROM sources WHERE id = ?`, sourceID).Scan(&raw); err != nil {
		return nil, err
	}
	out := map[int]string{}
	return out, json.Unmarshal([]byte(raw), &out)
}

// SetPageETag stores the ETag of one star-list page. It doesn't change the
// revision: nothing visible changes.
func (db *DB) SetPageETag(ctx context.Context, sourceID int64, page int, etag string) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var raw string
		if err := tx.QueryRowContext(ctx, `SELECT page_etags_json FROM sources WHERE id = ?`, sourceID).Scan(&raw); err != nil {
			return false, err
		}
		m := map[int]string{}
		_ = json.Unmarshal([]byte(raw), &m)
		m[page] = etag
		b, _ := json.Marshal(m)
		_, err := tx.ExecContext(ctx, `UPDATE sources SET page_etags_json = ? WHERE id = ?`, string(b), sourceID)
		return false, err
	})
	return err
}

// MarkListingComplete records that a source's whole star list was read.
func (db *DB) MarkListingComplete(ctx context.Context, sourceID int64, at time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE sources SET last_complete_listing_at = ? WHERE id = ?`, ts(at), sourceID)
		return true, err
	})
}

// UpsertStars records one page of a source's star list. New repos get their
// history and hold from the history policy; known repos get their upstream
// facts refreshed. It returns the ids of repos whose visible facts changed.
func (db *DB) UpsertStars(ctx context.Context, sourceID int64, repos []domain.UpstreamRepo, now time.Time) (changed []int64, rev int64, err error) {
	rev, err = db.write(ctx, func(tx *sql.Tx) (bool, error) {
		for _, u := range repos {
			pol := domain.ClassifyHistory(u.SizeKB)
			topics := u.Topics
			if topics == nil {
				topics = []string{}
			}
			tj, _ := json.Marshal(topics)
			var id int64
			err := tx.QueryRowContext(ctx, `
				INSERT INTO repos (github_id, full_name, history, hold, upstream, upstream_size_kb, upstream_pushed_at,
					default_branch, description, topics_json, language, stars, archived, fork, first_seen_at)
				VALUES (?, ?, ?, ?, 'present', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (github_id) DO UPDATE SET
					full_name = excluded.full_name, upstream = 'present', upstream_size_kb = excluded.upstream_size_kb,
					upstream_pushed_at = excluded.upstream_pushed_at, default_branch = excluded.default_branch,
					description = excluded.description, topics_json = excluded.topics_json, language = excluded.language,
					stars = excluded.stars, archived = excluded.archived, fork = excluded.fork
				WHERE repos.full_name IS NOT excluded.full_name OR repos.upstream IS NOT 'present'
					OR repos.upstream_size_kb IS NOT excluded.upstream_size_kb OR repos.upstream_pushed_at IS NOT excluded.upstream_pushed_at
					OR repos.default_branch IS NOT excluded.default_branch OR repos.description IS NOT excluded.description
					OR repos.topics_json IS NOT excluded.topics_json OR repos.language IS NOT excluded.language
					OR repos.stars IS NOT excluded.stars OR repos.archived IS NOT excluded.archived OR repos.fork IS NOT excluded.fork
				RETURNING id`,
				u.ID, u.FullName, string(pol.History), string(pol.Hold), u.SizeKB, ts(u.PushedAt),
				u.DefaultBranch, u.Description, string(tj), u.Language, u.Stars, u.Archived, u.Fork, ts(now)).Scan(&id)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				if err := tx.QueryRowContext(ctx, `SELECT id FROM repos WHERE github_id = ?`, u.ID).Scan(&id); err != nil {
					return false, err
				}
			case err != nil:
				return false, err
			default:
				changed = append(changed, id)
			}
			res, err := tx.ExecContext(ctx, `
				INSERT INTO memberships (source_id, repo_id, starred_at) VALUES (?, ?, ?)
				ON CONFLICT (source_id, repo_id) DO UPDATE SET starred_at = excluded.starred_at, left_at = NULL
				WHERE memberships.left_at IS NOT NULL OR memberships.starred_at IS NOT excluded.starred_at`,
				sourceID, id, ts(u.StarredAt))
			if err != nil {
				return false, err
			}
			if n, _ := res.RowsAffected(); n > 0 && (len(changed) == 0 || changed[len(changed)-1] != id) {
				changed = append(changed, id)
			}
		}
		return len(changed) > 0, nil
	})
	return changed, rev, err
}

// Download is one repo the planner wants to keep.
type Download struct {
	RepoID        int64          `json:"repoId"`
	GitHubID      int64          `json:"githubId"`
	FullName      string         `json:"fullName"`
	History       domain.History `json:"history"`
	SizeKB        int64          `json:"sizeKb"`
	DefaultBranch string         `json:"defaultBranch"`
	PushedAt      time.Time      `json:"pushedAt"`
}

// NextDownloads returns up to limit repos that have no copy yet, aren't held,
// aren't already in flight or excluded, and aren't waiting to retry. The
// smallest come first, so the first repos turn Safe within seconds.
func (db *DB) NextDownloads(ctx context.Context, limit int, now time.Time) ([]Download, error) {
	rows, err := db.r.QueryContext(ctx, `
		SELECT r.id, r.github_id, r.full_name, CASE WHEN r.allowed <> '' THEN r.allowed ELSE r.history END,
			r.upstream_size_kb, r.default_branch, r.upstream_pushed_at
		FROM repos r
		WHERE r.last_updated_at IS NULL AND r.removed_at IS NULL AND r.upstream = 'present'
			AND NOT (r.hold <> '' AND (r.hold NOT IN ('size', 'runaway') OR r.allowed = ''))
			AND (r.next_attempt_at IS NULL OR r.next_attempt_at <= ?)
			AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.repo_id = r.id)
		ORDER BY r.upstream_size_kb, r.id
		LIMIT ?`, ts(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Download
	for rows.Next() {
		var d Download
		var pushed sql.NullString
		if err := rows.Scan(&d.RepoID, &d.GitHubID, &d.FullName, &d.History, &d.SizeKB, &d.DefaultBranch, &pushed); err != nil {
			return nil, err
		}
		d.PushedAt = parseTS(pushed)
		out = append(out, d)
	}
	return out, rows.Err()
}

// ClearOperations forgets in-flight work. Called at launch: whatever was
// running when StarVault stopped is recomputed from facts.
func (db *DB) ClearOperations(ctx context.Context) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `DELETE FROM operations`)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	})
}

// StartOperation records that work on a repo has begun.
func (db *DB) StartOperation(ctx context.Context, repoID int64, kind, staging string, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `INSERT INTO operations (repo_id, kind, started_at, staging_path) VALUES (?, ?, ?, ?)`,
			repoID, kind, ts(now), staging)
		return true, err
	})
}

// CancelOperation forgets a repo's in-flight work without recording a
// result, for example when StarVault is quitting.
func (db *DB) CancelOperation(ctx context.Context, repoID int64) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `DELETE FROM operations WHERE repo_id = ?`, repoID)
		return true, err
	})
}

// FinishDownload records a completed first copy and ends its operation.
func (db *DB) FinishDownload(ctx context.Context, repoID int64, folder string, diskBytes int64, history domain.History, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		if _, err := tx.ExecContext(ctx, `
			UPDATE repos SET folder = ?, disk_bytes = ?, history = ?, last_updated_at = ?, last_checked_at = ?,
				pushed_at_seen = upstream_pushed_at, problem_code = '', problem_since = NULL,
				problem_sentence = '', problem_detail = '', next_attempt_at = NULL
			WHERE id = ?`, folder, diskBytes, string(history), ts(now), ts(now), repoID); err != nil {
			return false, err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM operations WHERE repo_id = ?`, repoID)
		return true, err
	})
}

// FailOperation records a problem with a repo, ends its operation and sets
// when to try again. problem_since keeps the start of a run of failures.
func (db *DB) FailOperation(ctx context.Context, repoID int64, p *domain.Problem, retryAt, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		if _, err := tx.ExecContext(ctx, `
			UPDATE repos SET problem_code = ?, problem_sentence = ?, problem_detail = ?,
				problem_since = COALESCE(problem_since, ?), next_attempt_at = ?, last_checked_at = ?
			WHERE id = ?`, p.Code, p.Sentence, p.Detail, ts(now), ts(retryAt), ts(now), repoID); err != nil {
			return false, err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM operations WHERE repo_id = ?`, repoID)
		return true, err
	})
}

// SetHold holds or releases a repo. Releasing uses domain.HoldNone.
func (db *DB) SetHold(ctx context.Context, repoID int64, hold domain.Hold) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE repos SET hold = ? WHERE id = ? AND hold IS NOT ?`, string(hold), repoID, string(hold))
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	})
}

// ReleaseHolds releases every repo held for the given reason, for example
// disk holds once there's space again. It returns the released ids.
func (db *DB) ReleaseHolds(ctx context.Context, hold domain.Hold) ([]int64, int64, error) {
	var ids []int64
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		rows, err := tx.QueryContext(ctx, `UPDATE repos SET hold = '' WHERE hold = ? RETURNING id`, string(hold))
		if err != nil {
			return false, err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return false, err
			}
			ids = append(ids, id)
		}
		return len(ids) > 0, rows.Err()
	})
	return ids, rev, err
}

// FolderTaken reports whether a folder is already used by another repo,
// ignoring case (folders must not collide on case-insensitive disks).
func (db *DB) FolderTaken(ctx context.Context, folder string) (bool, error) {
	var n int
	err := db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM repos WHERE folder = ? COLLATE NOCASE`, folder).Scan(&n)
	return n > 0, err
}

// AddActivity appends an entry to the activity log.
func (db *DB) AddActivity(ctx context.Context, kind string, repoID, sourceID int64, data map[string]any, now time.Time) error {
	b, _ := json.Marshal(data)
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `INSERT INTO activity (at, kind, repo_id, source_id, data_json) VALUES (?, ?, NULLIF(?, 0), NULLIF(?, 0), ?)`,
			ts(now), kind, repoID, sourceID, string(b))
		return false, err
	})
	return err
}
