package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// ActivityEntry is one line of the Activity view. The window composes the
// sentence from Kind and Data, so wording lives in one place.
type ActivityEntry struct {
	ID          int64          `json:"id"`
	At          time.Time      `json:"at"`
	Kind        string         `json:"kind"`
	RepoID      int64          `json:"repoId"`
	RepoName    string         `json:"repoName"`
	SourceID    int64          `json:"sourceId"`
	SourceLogin string         `json:"sourceLogin"`
	Data        map[string]any `json:"data"`
}

// AddActivity appends an entry to the activity log.
func (db *DB) AddActivity(ctx context.Context, kind string, repoID, sourceID int64, data map[string]any, now time.Time) (int64, error) {
	if data == nil {
		data = map[string]any{}
	}
	b, _ := json.Marshal(data)
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `INSERT INTO activity (at, kind, repo_id, source_id, data_json) VALUES (?, ?, NULLIF(?, 0), NULLIF(?, 0), ?)`,
			ts(now), kind, repoID, sourceID, string(b))
		return true, err
	})
}

// maxCollapsedIDs is how many repos a collapsed line remembers.
const maxCollapsedIDs = 50

// AddDailyActivity collapses routine events into one line per kind per day
// (spec §2: "Routine updates and deleted side branches collapse into one
// line per day"), or with perRepo, one line per repo per day ("12 deleted
// branches kept", system design §6). The line counts events and remembers
// the repos involved. dayStart is the start of the user's day, so "today"
// matches their clock.
func (db *DB) AddDailyActivity(ctx context.Context, kind string, repoID int64, n int, perRepo bool, dayStart, now time.Time) (int64, error) {
	lineRepo := int64(0)
	if perRepo {
		lineRepo = repoID
	}
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var id int64
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT id, data_json FROM activity WHERE kind = ? AND at >= ? AND repo_id IS NULLIF(?, 0)
			ORDER BY id DESC LIMIT 1`, kind, ts(dayStart), lineRepo).Scan(&id, &raw)
		data := struct {
			Count   int     `json:"count"`
			RepoIDs []int64 `json:"repoIds"`
		}{}
		switch {
		case errors.Is(err, sql.ErrNoRows):
			id = 0
		case err != nil:
			return false, err
		default:
			_ = json.Unmarshal([]byte(raw), &data)
		}
		data.Count += n
		if repoID != 0 && !slices.Contains(data.RepoIDs, repoID) && len(data.RepoIDs) < maxCollapsedIDs {
			data.RepoIDs = append(data.RepoIDs, repoID)
		}
		if data.RepoIDs == nil {
			data.RepoIDs = []int64{}
		}
		b, _ := json.Marshal(data)
		if id == 0 {
			_, err = tx.ExecContext(ctx, `INSERT INTO activity (at, kind, repo_id, data_json) VALUES (?, ?, NULLIF(?, 0), ?)`, ts(now), kind, lineRepo, string(b))
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE activity SET at = ?, data_json = ? WHERE id = ?`, ts(now), string(b), id)
		}
		return true, err
	})
}

// ActivityPage is a page of Activity, newest first.
type ActivityPage struct {
	Revision int64           `json:"revision"`
	Entries  []ActivityEntry `json:"entries"`
	// Next is the cursor for the following (older) page; 0 when there's none.
	Next int64 `json:"next"`
}

// Activity returns entries older than the cursor (0 for the newest), newest
// first. Entries are ordered by time, then id, because collapsed lines move
// to the time of their latest event.
func (db *DB) Activity(ctx context.Context, before int64, limit int) (ActivityPage, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	page := ActivityPage{Entries: []ActivityEntry{}}
	tx, err := db.r.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'revision'`).Scan(&page.Revision); err != nil {
		return page, err
	}
	cond, args := "", []any{}
	if before > 0 {
		var at string
		if err := tx.QueryRowContext(ctx, `SELECT at FROM activity WHERE id = ?`, before).Scan(&at); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return page, nil
			}
			return page, err
		}
		cond, args = `WHERE (a.at < ? OR (a.at = ? AND a.id < ?))`, []any{at, at, before}
	}
	args = append(args, limit+1)
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, a.at, a.kind, COALESCE(a.repo_id, 0), COALESCE(r.full_name, ''), COALESCE(a.source_id, 0),
			COALESCE(s.login, ''), a.data_json
		FROM activity a LEFT JOIN repos r ON r.id = a.repo_id LEFT JOIN sources s ON s.id = a.source_id
		`+cond+` ORDER BY a.at DESC, a.id DESC LIMIT ?`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var e ActivityEntry
		var at sql.NullString
		var raw string
		if err := rows.Scan(&e.ID, &at, &e.Kind, &e.RepoID, &e.RepoName, &e.SourceID, &e.SourceLogin, &raw); err != nil {
			return page, err
		}
		e.At = parseTS(at)
		e.Data = map[string]any{}
		_ = json.Unmarshal([]byte(raw), &e.Data)
		page.Entries = append(page.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if len(page.Entries) > limit {
		page.Entries = page.Entries[:limit]
		page.Next = page.Entries[limit-1].ID
	}
	return page, nil
}
