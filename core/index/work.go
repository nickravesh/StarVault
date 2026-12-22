package index

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"starvault/core/domain"
)

// Work is one repo the reconciler wants an operation for: a first download
// or an update.
type Work struct {
	RepoID        int64          `json:"repoId"`
	GitHubID      int64          `json:"githubId"`
	FullName      string         `json:"fullName"`
	History       domain.History `json:"history"`
	SizeKB        int64          `json:"sizeKb"`
	DefaultBranch string         `json:"defaultBranch"`
	PushedAt      time.Time      `json:"pushedAt"`
	Archived      bool           `json:"archived"`
	// Folder is set once a copy exists; then the work is an update.
	Folder       string    `json:"folder"`
	FolderHead   string    `json:"folderHead"`
	FolderBranch string    `json:"folderBranch"`
	FolderState  string    `json:"folderState"`
	Attempts     int       `json:"attempts"`
	ProblemSince time.Time `json:"problemSince"`
	// RunawaySince and RunawayBytes are the runaway guard's window.
	RunawaySince time.Time `json:"runawaySince"`
	RunawayBytes int64     `json:"runawayBytes"`
	Allowed      bool      `json:"allowed"`
	// HeldBytes is what an oversized download measured, once allowed.
	HeldBytes int64 `json:"heldBytes"`
	// Upgrade is set when a current-only copy is getting full history;
	// History is then full.
	Upgrade bool `json:"upgrade"`
}

// Download is the phase 1 name for a first download.
type Download = Work

// IsUpdate reports whether a copy already exists.
func (w Work) IsUpdate() bool { return w.Folder != "" }

const workCols = `r.id, r.github_id, r.full_name, CASE WHEN r.upgrade_requested_at IS NOT NULL THEN 'full' ELSE r.history END,
	r.upstream_size_kb, r.default_branch, r.upstream_pushed_at, r.archived, COALESCE(r.folder, ''), r.folder_head,
	r.folder_branch, r.folder_state, r.attempts, r.problem_since, r.runaway_since, r.runaway_bytes, r.allowed <> '', r.held_bytes,
	r.upgrade_requested_at IS NOT NULL`

func scanWork(sc interface{ Scan(...any) error }) (Work, error) {
	var w Work
	var pushed, since, runaway sql.NullString
	err := sc.Scan(&w.RepoID, &w.GitHubID, &w.FullName, &w.History, &w.SizeKB, &w.DefaultBranch, &pushed, &w.Archived,
		&w.Folder, &w.FolderHead, &w.FolderBranch, &w.FolderState, &w.Attempts, &since, &runaway, &w.RunawayBytes, &w.Allowed, &w.HeldBytes,
		&w.Upgrade)
	w.PushedAt, w.ProblemSince, w.RunawaySince = parseTS(pushed), parseTS(since), parseTS(runaway)
	return w, err
}

func queryWork(ctx context.Context, q *sql.DB, query string, args ...any) ([]Work, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Work
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// notHeldSQL excludes repos waiting for the user's OK (mirrors StatusFacts.Held).
const notHeldSQL = `NOT ` + heldSQL

// eligibleSQL is what every piece of due work shares: not removed, not
// frozen as gone, not held, not in flight and not waiting to retry.
const eligibleSQL = `r.removed_at IS NULL AND r.upstream IN ('present', 'unknown') AND ` + notHeldSQL + `
	AND (r.next_attempt_at IS NULL OR r.next_attempt_at <= :now)
	AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.repo_id = r.id)`

// NextDownloads returns up to limit repos that have no copy yet, aren't held,
// aren't already in flight or excluded, and aren't waiting to retry. The
// smallest come first, so the first repos turn Safe within seconds.
func (db *DB) NextDownloads(ctx context.Context, limit int, now time.Time) ([]Work, error) {
	return queryWork(ctx, db.r, `SELECT `+workCols+` FROM repos r
		WHERE r.last_updated_at IS NULL AND `+eligibleSQL+`
		ORDER BY r.upstream_size_kb, r.id LIMIT :limit`, sql.Named("now", ts(now)), sql.Named("limit", limit))
}

// ChangedRepos returns kept repos whose star list shows a push StarVault
// hasn't fetched yet (priority class 2, system design §3.8). The comparison
// is equality, so clock skew can't lose a push.
func (db *DB) ChangedRepos(ctx context.Context, limit int, now time.Time) ([]Work, error) {
	return queryWork(ctx, db.r, `SELECT `+workCols+` FROM repos r
		WHERE r.last_updated_at IS NOT NULL AND r.upstream_pushed_at IS NOT NULL
			AND r.upstream_pushed_at IS NOT r.pushed_at_seen AND `+eligibleSQL+`
		ORDER BY r.upstream_pushed_at DESC, r.id LIMIT :limit`, sql.Named("now", ts(now)), sql.Named("limit", limit))
}

// RoutineChecks returns kept repos whose daily (or, if archived, weekly)
// check is due (priority class 4).
func (db *DB) RoutineChecks(ctx context.Context, limit int, now time.Time) ([]Work, error) {
	return queryWork(ctx, db.r, `SELECT `+workCols+` FROM repos r
		WHERE r.last_updated_at IS NOT NULL AND (r.next_check_at IS NULL OR r.next_check_at <= :now) AND `+eligibleSQL+`
		ORDER BY r.next_check_at NULLS FIRST, r.id LIMIT :limit`, sql.Named("now", ts(now)), sql.Named("limit", limit))
}

// WorkFor returns the work for one repo, for a user command. It ignores
// retry backoff (the user asked), but not holds, gone repos or work in flight.
func (db *DB) WorkFor(ctx context.Context, repoID int64) (Work, bool, error) {
	ws, err := queryWork(ctx, db.r, `SELECT `+workCols+` FROM repos r
		WHERE r.id = :id AND r.removed_at IS NULL AND r.upstream IN ('present', 'unknown') AND `+notHeldSQL+`
			AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.repo_id = r.id)`, sql.Named("id", repoID))
	if err != nil || len(ws) == 0 {
		return Work{}, false, err
	}
	return ws[0], true, nil
}

// InFlight returns the repos with an operation running.
func (db *DB) InFlight(ctx context.Context) (map[int64]string, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT repo_id, kind FROM operations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, err
		}
		out[id] = kind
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

// CopyFacts are what a download or update learned about a repo's copy.
type CopyFacts struct {
	Folder    string
	DiskBytes int64
	History   domain.History
	// PushedAtSeen is the star list's pushed_at when the work began.
	PushedAtSeen time.Time
	// NextCheck is when the routine check is next due.
	NextCheck    time.Time
	FolderState  string
	FolderHead   string
	FolderBranch string
	FolderAt     time.Time
	// Checked is set for a download: git checked every object as it came.
	Checked bool
	// DefaultBranch, if set, is the branch the copy follows.
	DefaultBranch string
	LFS           bool
	Submodules    int
	// Changed reports whether any ref changed (it sets "updated").
	Changed bool
	// RewrittenAt is set when the folder's branch was rewritten upstream.
	RewrittenAt time.Time
	// Preserved are the versions this update preserved.
	Preserved []PreservedVersion
	// PreservedBytes is how much the preserved versions added on disk.
	PreservedBytes int64
	// RunawaySince and RunawayBytes carry the runaway guard's window.
	RunawaySince time.Time
	RunawayBytes int64
}

// FinishDownload records a completed first copy and ends its operation. A
// hold the user allowed ends with it: it was about the download.
func (db *DB) FinishDownload(ctx context.Context, repoID int64, f CopyFacts, now time.Time) (int64, error) {
	var checked time.Time
	if f.Checked {
		checked = now
	}
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		if _, err := tx.ExecContext(ctx, `
			UPDATE repos SET folder = ?, disk_bytes = ?, history = ?, last_updated_at = ?, last_checked_at = ?, hold = '',
				pushed_at_seen = COALESCE(?, upstream_pushed_at), next_check_at = ?, folder_state = '', folder_head = ?,
				folder_branch = ?, folder_commit_at = ?, lfs = ?, submodules = ?,
				problem_code = '', problem_since = NULL, problem_sentence = '', problem_detail = '', problem_noted_at = NULL,
				next_attempt_at = NULL, attempts = 0,
				damaged = 0, verified_at = ?, verified_full_at = ?,
				next_verify_at = NULL, next_repack_at = NULL
			WHERE id = ?`, f.Folder, f.DiskBytes, string(f.History), ts(now), ts(now), ts(f.PushedAtSeen), ts(f.NextCheck),
			f.FolderHead, f.FolderBranch, ts(f.FolderAt), f.LFS, f.Submodules, ts(checked), ts(checked), repoID); err != nil {
			return false, err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM operations WHERE repo_id = ?`, repoID)
		return true, err
	})
}

// FinishUpdate records a completed update: the facts, the versions it
// preserved, and when to check again. It ends the operation.
func (db *DB) FinishUpdate(ctx context.Context, repoID int64, f CopyFacts, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		for _, p := range f.Preserved {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO preserved_versions (repo_id, kind, original_ref, preserved_ref, commit_id, preserved_at)
				VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (repo_id, preserved_ref) DO NOTHING`,
				repoID, p.Kind, p.OriginalRef, p.PreservedRef, p.Commit, ts(now)); err != nil {
				return false, err
			}
		}
		branch := f.DefaultBranch
		if _, err := tx.ExecContext(ctx, `
			UPDATE repos SET last_checked_at = :now,
				last_updated_at = CASE WHEN :changed THEN :now ELSE last_updated_at END,
				disk_bytes = CASE WHEN :disk > 0 THEN :disk ELSE disk_bytes END,
				pushed_at_seen = COALESCE(:seen, pushed_at_seen), next_check_at = :next,
				folder_state = :fstate, folder_head = :fhead, folder_branch = :fbranch,
				folder_commit_at = COALESCE(:fat, folder_commit_at),
				rewritten_at = COALESCE(:rewritten, rewritten_at),
				default_branch = CASE WHEN :branch <> '' THEN :branch ELSE default_branch END,
				lfs = :lfs, submodules = :subs,
				history = CASE WHEN :history <> '' THEN :history ELSE history END,
				upgrade_requested_at = CASE WHEN :history = 'full' THEN NULL ELSE upgrade_requested_at END,
				preserved_bytes = preserved_bytes + :pbytes,
				preserved_count = (SELECT COUNT(*) FROM preserved_versions WHERE repo_id = :id),
				runaway_since = :rsince, runaway_bytes = :rbytes,
				problem_code = '', problem_since = NULL, problem_sentence = '', problem_detail = '', problem_noted_at = NULL,
				next_attempt_at = NULL, attempts = 0
			WHERE id = :id`,
			sql.Named("now", ts(now)), sql.Named("changed", f.Changed), sql.Named("disk", f.DiskBytes),
			sql.Named("seen", ts(f.PushedAtSeen)), sql.Named("next", ts(f.NextCheck)),
			sql.Named("fstate", f.FolderState), sql.Named("fhead", f.FolderHead), sql.Named("fbranch", f.FolderBranch),
			sql.Named("fat", ts(f.FolderAt)), sql.Named("rewritten", ts(f.RewrittenAt)), sql.Named("branch", branch),
			sql.Named("lfs", f.LFS), sql.Named("subs", f.Submodules), sql.Named("pbytes", f.PreservedBytes),
			sql.Named("history", string(f.History)),
			sql.Named("rsince", ts(f.RunawaySince)), sql.Named("rbytes", f.RunawayBytes), sql.Named("id", repoID)); err != nil {
			return false, err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM operations WHERE repo_id = ?`, repoID)
		return true, err
	})
}

// FailOperation records a problem with a repo, ends its operation and sets
// when to try again. problem_since keeps the start of a run of failures, and
// attempts counts them, so backoff survives a relaunch.
func (db *DB) FailOperation(ctx context.Context, repoID int64, p *domain.Problem, retryAt, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		if _, err := tx.ExecContext(ctx, `
			UPDATE repos SET problem_code = ?, problem_sentence = ?, problem_detail = ?,
				problem_since = COALESCE(problem_since, ?), next_attempt_at = ?, last_checked_at = ?, attempts = attempts + 1
			WHERE id = ?`, p.Code, p.Sentence, p.Detail, ts(now), ts(retryAt), ts(now), repoID); err != nil {
			return false, err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM operations WHERE repo_id = ?`, repoID)
		return true, err
	})
}

// SetFolderState records why a copy's folder doesn't show GitHub's version
// ("" when it does), with the commit StarVault last put there.
func (db *DB) SetFolderState(ctx context.Context, repoID int64, state, head, branch string, at time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `
			UPDATE repos SET folder_state = ?, folder_head = CASE WHEN ? <> '' THEN ? ELSE folder_head END,
				folder_branch = CASE WHEN ? <> '' THEN ? ELSE folder_branch END, folder_commit_at = COALESCE(?, folder_commit_at)
			WHERE id = ?`, state, head, head, branch, branch, ts(at), repoID)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	})
}

// SetFolder records that a copy moved to another folder in the vault, and
// forgets the previous name it was kept under.
func (db *DB) SetFolder(ctx context.Context, repoID int64, folder string) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET folder = ?, previous_name = '' WHERE id = ?`, folder, repoID)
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

// HoldRunaway holds a repo that rewrites its history too much, too often
// (system design §3.7). Allowing it again clears the guard's window.
func (db *DB) HoldRunaway(ctx context.Context, repoID int64) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET hold = 'runaway', allowed = '' WHERE id = ?`, repoID)
		return true, err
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

// RepoBrief names a repo, for Activity and notifications.
type RepoBrief struct {
	ID       int64  `json:"id"`
	FullName string `json:"fullName"`
	Sentence string `json:"sentence"`
}

// NoteCantUpdate finds repos whose problem has just lasted longer than
// domain.CantUpdateAfter, and marks them noted, so each run of failures is
// announced once.
func (db *DB) NoteCantUpdate(ctx context.Context, now time.Time) ([]RepoBrief, int64, error) {
	var out []RepoBrief
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		rows, err := tx.QueryContext(ctx, `
			UPDATE repos SET problem_noted_at = ?
			WHERE problem_code <> '' AND problem_since IS NOT NULL AND problem_since < ? AND problem_noted_at IS NULL
				AND removed_at IS NULL AND upstream NOT IN ('gone', 'blocked')
			RETURNING id, full_name, problem_sentence`, ts(now), cantUpdateCutoff(now))
		if err != nil {
			return false, err
		}
		defer rows.Close()
		for rows.Next() {
			var b RepoBrief
			if err := rows.Scan(&b.ID, &b.FullName, &b.Sentence); err != nil {
				return false, err
			}
			out = append(out, b)
		}
		return len(out) > 0, rows.Err()
	})
	return out, rev, err
}

// Brief returns a repo's name.
func (db *DB) Brief(ctx context.Context, repoID int64) (RepoBrief, error) {
	var b RepoBrief
	err := db.r.QueryRowContext(ctx, `SELECT id, full_name, problem_sentence FROM repos WHERE id = ?`, repoID).Scan(&b.ID, &b.FullName, &b.Sentence)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// DueNow makes repos due for a check now and forgets their retry wait: the
// user asked. With no ids, every kept repo.
func (db *DB) DueNow(ctx context.Context, ids []int64, now time.Time) (int64, error) {
	all := len(ids) == 0
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `
			UPDATE repos SET next_check_at = CASE WHEN last_updated_at IS NOT NULL THEN ? ELSE next_check_at END, next_attempt_at = NULL
			WHERE removed_at IS NULL AND (? OR id IN (SELECT value FROM json_each(?)))`, ts(now), all, jsonIDs(ids))
		return false, err
	})
}
