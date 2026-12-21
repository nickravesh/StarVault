package index

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Moving the vault to another volume (system design §3.9) is a state
// machine kept in the index, so a move resumes after a crash: copying,
// then committing (the destination's vault.json is written and read back),
// then cleaning (StarVault uses the destination; the old folder goes).

// Move states.
const (
	MoveCopying    = "copying"
	MoveCommitting = "committing"
	MoveCleaning   = "cleaning"
)

// Move is a move of the vault in progress.
type Move struct {
	Source      string
	Destination string
	State       string
	StartedAt   time.Time
}

// MoveInProgress returns the move in progress; ok is false if there's none.
func (db *DB) MoveInProgress(ctx context.Context) (m Move, ok bool, err error) {
	var started string
	err = db.r.QueryRowContext(ctx, `SELECT source, destination, state, started_at FROM vault_move WHERE id = 1`).
		Scan(&m.Source, &m.Destination, &m.State, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return Move{}, false, nil
	}
	if err != nil {
		return Move{}, false, err
	}
	m.StartedAt = parseTS(sql.NullString{String: started, Valid: true})
	return m, true, nil
}

// StartMove records a new move, copying from the start.
func (db *DB) StartMove(ctx context.Context, source, dest string, now time.Time) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM move_done`); err != nil {
			return false, err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO vault_move (id, source, destination, state, started_at) VALUES (1, ?, ?, ?, ?)`,
			source, dest, MoveCopying, ts(now))
		return true, err
	})
	return err
}

// SetMoveState moves the move to its next state.
func (db *DB) SetMoveState(ctx context.Context, state string) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE vault_move SET state = ? WHERE id = 1`, state)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return false, errors.New("no move in progress")
		}
		return true, nil
	})
	return err
}

// EndMove forgets the move: finished or cancelled.
func (db *DB) EndMove(ctx context.Context) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		for _, q := range []string{`DELETE FROM move_done`, `DELETE FROM vault_move`} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return false, err
			}
		}
		return true, nil
	})
	return err
}

// MovedRepos lists the repos already copied and verified.
func (db *DB) MovedRepos(ctx context.Context) (map[int64]bool, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT repo_id FROM move_done`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// MarkMoved records a repo as copied and verified.
func (db *DB) MarkMoved(ctx context.Context, repoID int64, files int, bytes int64, now time.Time) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `INSERT INTO move_done (repo_id, files, bytes, done_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (repo_id) DO UPDATE SET files = excluded.files, bytes = excluded.bytes, done_at = excluded.done_at`,
			repoID, files, bytes, ts(now))
		return false, err
	})
	return err
}
