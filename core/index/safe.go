package index

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"starvault/core/domain"
)

// Phase 3 writes: allowing held repos, removal and maintenance.

// Allow lets held repos past an allowable hold (spec §3.3). A repo with no
// copy yet gets the history the user chose and keeps its hold until the
// download finishes, so Cancel can return it. A runaway repo keeps its
// history; its hold ends and the guard's window starts again. It returns
// the repos it allowed.
func (db *DB) Allow(ctx context.Context, ids []int64, h domain.History) ([]Allowed, int64, error) {
	var out []Allowed
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		// SET expressions all see the row as it was.
		rows, err := tx.QueryContext(ctx, `
			UPDATE repos SET
				history = CASE WHEN hold = 'runaway' THEN history ELSE :h END,
				allowed = CASE WHEN hold = 'runaway' THEN '' ELSE :h END,
				hold = CASE WHEN hold = 'runaway' THEN '' ELSE hold END,
				runaway_since = CASE WHEN hold = 'runaway' THEN NULL ELSE runaway_since END,
				runaway_bytes = CASE WHEN hold = 'runaway' THEN 0 ELSE runaway_bytes END,
				next_attempt_at = NULL
			WHERE id IN (SELECT value FROM json_each(:ids)) AND removed_at IS NULL
				AND (hold = 'runaway' OR (hold IN ('size', 'oversized', 'spaceLimit') AND allowed = '' AND last_updated_at IS NULL))
			RETURNING id, allowed = ''`, sql.Named("h", string(h)), sql.Named("ids", jsonIDs(ids)))
		if err != nil {
			return false, err
		}
		defer rows.Close()
		for rows.Next() {
			var a Allowed
			if err := rows.Scan(&a.ID, &a.Continued); err != nil {
				return false, err
			}
			out = append(out, a)
		}
		return len(out) > 0, rows.Err()
	})
	return out, rev, err
}

// Allowed is a repo Allow let through. Continued is set for a runaway repo
// that keeps updating, rather than a download.
type Allowed struct {
	ID        int64
	Continued bool
}

// Disallow returns an allowed repo that has no copy yet to Needs your OK,
// with the history the policy gave it: Cancel (spec §3.3).
func (db *DB) Disallow(ctx context.Context, id int64) (bool, int64, error) {
	var changed bool
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `
			UPDATE repos SET allowed = '',
				history = `+policyHistorySQL+`
			WHERE id = :id AND allowed <> '' AND hold <> '' AND last_updated_at IS NULL`,
			append(policyArgs(db.historyLimits()), sql.Named("id", id))...)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		return changed, nil
	})
	return changed, rev, err
}

// policyHistorySQL and policyHoldSQL are domain.HistoryLimits.Classify in
// SQL; policyArgs are their arguments. TestRepolicyMatchesClassify keeps
// them the same.
const (
	policyHistorySQL = `CASE WHEN :always OR upstream_size_kb <= :full THEN 'full' ELSE 'current' END`
	policyHoldSQL    = `CASE WHEN upstream_size_kb > :ask THEN 'size' WHEN hold = 'size' THEN '' ELSE hold END`
)

func policyArgs(l domain.HistoryLimits) []any {
	l = l.OrDefault()
	return []any{sql.Named("always", l.AlwaysFull), sql.Named("full", l.FullMaxKB), sql.Named("ask", l.AskAboveKB)}
}

// Repolicy applies the current limits to repos without a copy that the user
// hasn't decided about: not allowed, not being downloaded, and not added by
// hand, where the user chose the history. One that waits because of its
// size is the exception: the question itself may have gone away. Copies
// keep the history they have. It returns the repos it changed.
func (db *DB) Repolicy(ctx context.Context) ([]int64, int64, error) {
	var ids []int64
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		rows, err := tx.QueryContext(ctx, `
			UPDATE repos SET history = `+policyHistorySQL+`, hold = `+policyHoldSQL+`
			WHERE last_updated_at IS NULL AND allowed = '' AND removed_at IS NULL AND hold IN ('', 'size', 'spaceLimit', 'disk')
				AND id NOT IN (SELECT repo_id FROM operations)
				AND (hold = 'size' OR id NOT IN (SELECT m.repo_id FROM memberships m JOIN sources s ON s.id = m.source_id WHERE s.kind = 'added'))
				AND (history <> `+policyHistorySQL+` OR hold <> `+policyHoldSQL+`)
			RETURNING id`, policyArgs(db.historyLimits())...)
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

// MoveFoldersNow makes the copies whose folders were left behind by "Update
// working folders: never" due for an update, which moves them.
func (db *DB) MoveFoldersNow(ctx context.Context, now time.Time) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET next_check_at = ? WHERE folder_state = 'updatesOff' AND removed_at IS NULL`, ts(now))
		return false, err
	})
	return err
}

// RequestUpgrade marks current-only copies to get full history (spec
// §3.9), due now. With no ids, every one. Repos gone from GitHub can't be
// upgraded. It returns the repos it marked.
func (db *DB) RequestUpgrade(ctx context.Context, ids []int64, now time.Time) ([]int64, int64, error) {
	var out []int64
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		rows, err := tx.QueryContext(ctx, `
			UPDATE repos SET upgrade_requested_at = :now, next_attempt_at = NULL, next_check_at = :now
			WHERE (:all OR id IN (SELECT value FROM json_each(:ids))) AND removed_at IS NULL
				AND last_updated_at IS NOT NULL AND history = 'current' AND upstream IN ('present', 'unknown')
				AND upgrade_requested_at IS NULL
			RETURNING id`, sql.Named("now", ts(now)), sql.Named("all", len(ids) == 0), sql.Named("ids", jsonIDs(ids)))
		if err != nil {
			return false, err
		}
		out, err = scanIDs(rows)
		return len(out) > 0, err
	})
	return out, rev, err
}

// CancelUpgrade forgets a requested upgrade; the copy stays current version
// only.
func (db *DB) CancelUpgrade(ctx context.Context, id int64) (bool, int64, error) {
	var changed bool
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE repos SET upgrade_requested_at = NULL WHERE id = ? AND upgrade_requested_at IS NOT NULL`, id)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		return changed, nil
	})
	return changed, rev, err
}

// HoldOversized holds a repo whose download found far more files than its
// estimate, recording what it measured (system design §3.7).
func (db *DB) HoldOversized(ctx context.Context, id, treeBytes int64) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET hold = 'oversized', held_bytes = ?, allowed = '' WHERE id = ?`, treeBytes, id)
		return true, err
	})
}

func scanIDs(rows *sql.Rows) ([]int64, error) {
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// VaultBytes is the space the vault's copies use, measured: kept repos with
// their preserved versions and what's checked out of those, and removed
// repos whose files are still in the Removed area (system design §3.7).
func (db *DB) VaultBytes(ctx context.Context) (int64, error) {
	var n int64
	err := db.r.QueryRowContext(ctx, `
		SELECT (SELECT COALESCE(SUM(disk_bytes), 0) FROM repos WHERE last_updated_at IS NOT NULL AND purged_at IS NULL)
			+ (SELECT COALESCE(SUM(opened_bytes), 0) FROM preserved_versions WHERE opened_path IS NOT NULL)`).Scan(&n)
	return n, err
}

// SmallestHeld returns the smallest repo held for the given reason and not
// yet allowed, by GitHub's size, and the history it would get; ok is false
// if none is.
func (db *DB) SmallestHeld(ctx context.Context, hold domain.Hold) (sizeKB int64, h domain.History, ok bool, err error) {
	err = db.r.QueryRowContext(ctx, `
		SELECT upstream_size_kb, history FROM repos WHERE hold = ? AND allowed = '' AND removed_at IS NULL
		ORDER BY upstream_size_kb, id LIMIT 1`, string(hold)).Scan(&sizeKB, &h)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	return sizeKB, h, err == nil, err
}
