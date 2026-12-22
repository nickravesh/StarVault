package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Upkeep is a kept repo whose maintenance is due (system design §3.6).
type Upkeep struct {
	Work
	DiskBytes int64
	// Verify is set when its check is due, and Full when that check reads
	// every object: quarterly, and always for a copy known to be damaged,
	// since the quick check can't see damaged file contents.
	Verify bool
	Full   bool
	// Repack is set when its weekly repack is due.
	Repack bool
	// Damaged is how many damaged objects the last check found.
	Damaged int
	// Repairable is set while GitHub still has the repo and updates aren't
	// held, so damage can be repaired from there.
	Repairable bool
}

// SpreadUpkeep gives copies with no maintenance times yet (just
// downloaded, or found in the vault) ones spread over the first period, so
// they never bunch up.
func (db *DB) SpreadUpkeep(ctx context.Context, verifyEvery, repackEvery time.Duration, now time.Time) error {
	const missing = `last_updated_at IS NOT NULL AND (next_verify_at IS NULL OR next_repack_at IS NULL)`
	var n int
	if err := db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM repos WHERE `+missing).Scan(&n); err != nil || n == 0 {
		return err
	}
	secs := func(d time.Duration) int64 { return max(int64(d/time.Second), 1) }
	at := func(name string) string {
		return `strftime('%Y-%m-%dT%H:%M:%S.000000000Z', :now, '+' || (abs(random()) % ` + name + `) || ' seconds')`
	}
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET
				next_verify_at = COALESCE(next_verify_at, `+at(":verify")+`),
				next_repack_at = COALESCE(next_repack_at, `+at(":repack")+`)
			WHERE `+missing,
			sql.Named("now", ts(now)), sql.Named("verify", secs(verifyEvery)), sql.Named("repack", secs(repackEvery)))
		return false, err
	})
	return err
}

// DueUpkeep returns kept repos whose check or repack is due, checks first,
// the longest overdue first. fullEvery is how old a full check may get. A
// repo that's gone or held is checked too: its copy matters most.
func (db *DB) DueUpkeep(ctx context.Context, limit int, fullEvery time.Duration, now time.Time) ([]Upkeep, error) {
	const verifyDue = `(r.next_verify_at IS NOT NULL AND r.next_verify_at <= :now)`
	const repackDue = `(r.next_repack_at IS NOT NULL AND r.next_repack_at <= :now)`
	rows, err := db.r.QueryContext(ctx, `SELECT r.id, r.disk_bytes, `+verifyDue+`,
			r.damaged > 0 OR r.verified_full_at IS NULL OR r.verified_full_at <= :full,
			`+repackDue+`, r.damaged, r.upstream IN ('present', 'unknown') AND `+notHeldSQL+`, `+workCols+`
		FROM repos r
		WHERE r.last_updated_at IS NOT NULL AND r.folder IS NOT NULL AND r.removed_at IS NULL
			AND (`+verifyDue+` OR `+repackDue+`)
			AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.repo_id = r.id)
		ORDER BY `+verifyDue+` DESC, CASE WHEN `+verifyDue+` THEN r.next_verify_at ELSE r.next_repack_at END, r.id LIMIT :limit`,
		sql.Named("now", ts(now)), sql.Named("full", ts(now.Add(-fullEvery))), sql.Named("limit", limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Upkeep
	for rows.Next() {
		var u Upkeep
		var id int64
		w, err := scanWork(prefixed{rows, []any{&id, &u.DiskBytes, &u.Verify, &u.Full, &u.Repack, &u.Damaged, &u.Repairable}})
		if err != nil {
			return nil, err
		}
		u.Work = w
		out = append(out, u)
	}
	return out, rows.Err()
}

// prefixed scans extra columns selected before workCols.
type prefixed struct {
	rows *sql.Rows
	pre  []any
}

func (p prefixed) Scan(dest ...any) error { return p.rows.Scan(append(p.pre, dest...)...) }

// RecordVerified stores what a check found and when the next is due.
func (db *DB) RecordVerified(ctx context.Context, repoID int64, full bool, damaged int, next, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET damaged = :damaged, verified_at = :now, next_verify_at = :next,
				verified_full_at = CASE WHEN :full THEN :now ELSE verified_full_at END
			WHERE id = :id`, sql.Named("damaged", damaged), sql.Named("now", ts(now)), sql.Named("next", ts(next)),
			sql.Named("full", full), sql.Named("id", repoID))
		return true, err
	})
}

// PostponeVerify sets when to try a check that couldn't run.
func (db *DB) PostponeVerify(ctx context.Context, repoID int64, next time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET next_verify_at = ? WHERE id = ?`, ts(next), repoID)
		return true, err
	})
}

// SetNextRepack sets when a copy's next repack is due.
func (db *DB) SetNextRepack(ctx context.Context, repoID int64, next time.Time) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET next_repack_at = ? WHERE id = ?`, ts(next), repoID)
		return false, err
	})
	return err
}

// verifyAllKey is the meta key of a running Verify Vault Now, so it carries
// on, and still says how far it got, after a relaunch.
const verifyAllKey = "verify_all"

type verifyAll struct {
	At    string `json:"at"`
	Total int    `json:"total"`
}

// verifyRemainingSQL counts the copies a Verify Vault Now hasn't reached: a check
// always moves next_verify_at past the moment it was asked for.
const verifyRemainingSQL = `SELECT COUNT(*) FROM repos WHERE last_updated_at IS NOT NULL AND folder IS NOT NULL
	AND removed_at IS NULL AND next_verify_at <= ?`

// VerifyAll makes a full check of every copy due now.
func (db *DB) VerifyAll(ctx context.Context, now time.Time) (total int, rev int64, err error) {
	rev, err = db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE repos SET next_verify_at = ?, verified_full_at = NULL
			WHERE last_updated_at IS NOT NULL AND folder IS NOT NULL AND removed_at IS NULL`, ts(now))
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		total = int(n)
		if total == 0 {
			return false, nil
		}
		b, _ := json.Marshal(verifyAll{At: ts(now).(string), Total: total})
		_, err = tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, verifyAllKey, string(b))
		return true, err
	})
	return total, rev, err
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func verifyProgress(ctx context.Context, q queryer) (done, total int, err error) {
	var raw string
	err = q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, verifyAllKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	var va verifyAll
	if err := json.Unmarshal([]byte(raw), &va); err != nil {
		return 0, 0, nil
	}
	var left int
	if err := q.QueryRowContext(ctx, verifyRemainingSQL, va.At).Scan(&left); err != nil {
		return 0, 0, err
	}
	return max(va.Total-left, 0), va.Total, nil
}

// VerifyProgress says how far Verify Vault Now got; total is 0 when none
// is running.
func (db *DB) VerifyProgress(ctx context.Context) (done, total int, err error) {
	return verifyProgress(ctx, db.r)
}

// FinishVerifyAll ends a Verify Vault Now that has reached every copy. It
// reports ok once, with how many were checked and how many are damaged.
func (db *DB) FinishVerifyAll(ctx context.Context) (total, damaged int, ok bool, err error) {
	// The common case, none running, needs no write.
	if done, all, err := db.VerifyProgress(ctx); err != nil || all == 0 || done < all {
		return 0, 0, false, err
	}
	_, err = db.write(ctx, func(tx *sql.Tx) (bool, error) {
		done, all, err := verifyProgress(ctx, tx)
		if err != nil || all == 0 || done < all {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key = ?`, verifyAllKey); err != nil {
			return false, err
		}
		total, ok = all, true
		return true, tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM repos WHERE removed_at IS NULL AND damaged > 0`).Scan(&damaged)
	})
	if err != nil {
		return 0, 0, false, err
	}
	return total, damaged, ok, nil
}
