package index

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"time"

	"starvault/core/domain"
)

// The vault snapshot and rebuilding (system design §3.3). The index lives
// on this computer; the vault carries a daily snapshot of it and a sidecar
// in every copy, so another computer, or this one after the index is lost
// or damaged, can rebuild it with nothing lost.

// ErrCorrupt means the index file is damaged. Rebuild index moves it aside
// and builds a new one from the vault.
var ErrCorrupt = errors.New("the index is damaged")

// corrupt reports whether err is SQLite saying the file is damaged.
func corrupt(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "malformed") || strings.Contains(s, "not a database") || strings.Contains(s, "corrupt")
}

// quickCheck runs SQLite's quick integrity check.
func quickCheck(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA quick_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return err
		}
		lines = append(lines, s)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(lines) != 1 || lines[0] != "ok" {
		return errors.Join(ErrCorrupt, errors.New(strings.Join(lines, "; ")))
	}
	return nil
}

// Snapshot writes a consistent copy of the index to dest, through a
// temporary file and a rename, so a snapshot is never half written.
func (db *DB) Snapshot(ctx context.Context, dest string) error {
	tmp := dest + ".tmp"
	_ = os.Remove(tmp) // a snapshot an earlier crash left half written
	if _, err := db.w.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

// AfterImport makes an index copied from a snapshot this computer's own:
// work in flight and a move in progress belong to the computer that wrote
// it.
func (db *DB) AfterImport(ctx context.Context) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		for _, q := range []string{`DELETE FROM operations`, `DELETE FROM move_done`, `DELETE FROM vault_move`} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return false, err
			}
		}
		return true, nil
	})
	return err
}

// Star is one source's star on a repo, as a sidecar records it.
type Star = domain.Star

// StarsOf returns the stars of a repo, for its sidecar, including those of
// profiles no longer followed.
func (db *DB) StarsOf(ctx context.Context, repoID int64) ([]Star, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT s.login, s.kind = 'added', m.starred_at, m.left_at FROM memberships m
		JOIN sources s ON s.id = m.source_id WHERE m.repo_id = ? ORDER BY s.id`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Star
	for rows.Next() {
		var st Star
		var at, left sql.NullString
		if err := rows.Scan(&st.Login, &st.Added, &at, &left); err != nil {
			return nil, err
		}
		st.StarredAt, st.LeftAt = parseTS(at), parseTS(left)
		out = append(out, st)
	}
	return out, rows.Err()
}

// FoundCopy is a copy found in the vault folder by its sidecar.
type FoundCopy struct {
	GitHubID  int64
	FullName  string
	History   domain.History
	Folder    string // relative, forward slashes; "" if its name is taken
	Head      string
	Branch    string
	KeptAt    time.Time
	UpdatedAt time.Time
	DiskBytes int64
	Stars     []Star
	// Removed is set for a copy in the Removed area.
	Removed   bool
	RemovedAt time.Time
}

// Adopt records a copy found in the vault folder (system design §3.3): the
// folders decide what exists, and the sidecar decides a repo's facts when
// it's newer than what the index knows. A repo the index doesn't know is
// added, with its sources' stars. It reports whether the repo was added,
// and whether the index changed.
func (db *DB) Adopt(ctx context.Context, f FoundCopy, now time.Time) (added, changed bool, err error) {
	if f.UpdatedAt.IsZero() {
		f.UpdatedAt = f.KeptAt
	}
	if f.UpdatedAt.IsZero() {
		f.UpdatedAt = now
	}
	if f.KeptAt.IsZero() {
		f.KeptAt = f.UpdatedAt
	}
	if !f.History.Valid() {
		f.History = domain.HistoryFull
	}
	_, err = db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var id int64
		var updated sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT id, last_updated_at FROM repos WHERE github_id = ?`, f.GitHubID).Scan(&id, &updated)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			var folder any
			if f.Folder != "" {
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM repos WHERE folder = ? COLLATE NOCASE`, f.Folder).Scan(&n); err != nil {
					return false, err
				}
				if n == 0 {
					folder = f.Folder
				}
			}
			var removed any
			reason := ""
			if f.Removed {
				removed, reason = ts(f.RemovedAt), RemovedByUser
			}
			// GitHub's facts arrive with the next star listing or check.
			if err := tx.QueryRowContext(ctx, `
				INSERT INTO repos (github_id, full_name, folder, history, upstream, first_seen_at, last_updated_at,
					disk_bytes, folder_head, folder_branch, next_check_at, removed_at, removed_reason)
				VALUES (?, ?, ?, ?, 'unknown', ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
				f.GitHubID, f.FullName, folder, string(f.History), ts(f.KeptAt), ts(f.UpdatedAt),
				f.DiskBytes, f.Head, f.Branch, ts(now), removed, reason).Scan(&id); err != nil {
				return false, err
			}
			added, changed = true, true
		case err != nil:
			return false, err
		default:
			if f.Removed {
				return false, nil // the index's own record of a removal stands
			}
			if parseTS(updated).Before(f.UpdatedAt) {
				// A repo the index has no folder for takes the one found,
				// if no other repo has it; without a folder it stays as it
				// was, and its download finds the folder.
				free := `NOT EXISTS (SELECT 1 FROM repos o WHERE o.folder = :folder COLLATE NOCASE AND o.id <> :id)`
				res, err := tx.ExecContext(ctx, `UPDATE repos SET history = :history, last_updated_at = :updated,
					folder_head = CASE WHEN :head <> '' THEN :head ELSE folder_head END,
					folder_branch = CASE WHEN :branch <> '' THEN :branch ELSE folder_branch END,
					folder = CASE WHEN folder IS NULL THEN :folder ELSE folder END,
					disk_bytes = CASE WHEN folder IS NULL THEN :disk ELSE disk_bytes END
					WHERE id = :id AND removed_at IS NULL
						AND (folder IS NOT NULL OR (:folder <> '' AND `+free+`))`,
					sql.Named("history", string(f.History)), sql.Named("updated", ts(f.UpdatedAt)),
					sql.Named("head", f.Head), sql.Named("branch", f.Branch), sql.Named("folder", f.Folder),
					sql.Named("disk", f.DiskBytes), sql.Named("id", id))
				if err != nil {
					return false, err
				}
				n, _ := res.RowsAffected()
				changed = n > 0
			}
		}
		for _, st := range f.Stars {
			var left any
			if !st.LeftAt.IsZero() {
				left = ts(st.LeftAt)
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO memberships (source_id, repo_id, starred_at, left_at)
				SELECT id, ?, ?, ? FROM sources WHERE login = ? COLLATE NOCASE AND kind = CASE WHEN ? THEN 'added' ELSE 'stars' END
				ON CONFLICT (source_id, repo_id) DO NOTHING`, id, ts(st.StarredAt), left, st.Login, st.Added)
			if err != nil {
				return false, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				changed = true
			}
		}
		return changed, nil
	})
	return added, changed, err
}

// Unmeasured lists kept copies whose size on disk isn't known yet (copies
// found in the vault folder), with their folders.
func (db *DB) Unmeasured(ctx context.Context) (map[int64]string, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT id, folder FROM repos
		WHERE folder IS NOT NULL AND last_updated_at IS NOT NULL AND removed_at IS NULL AND disk_bytes = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var f string
		if err := rows.Scan(&id, &f); err != nil {
			return nil, err
		}
		out[id] = f
	}
	return out, rows.Err()
}

// SetDiskBytes records a copy's measured size.
func (db *DB) SetDiskBytes(ctx context.Context, id, n int64) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE repos SET disk_bytes = ? WHERE id = ? AND disk_bytes <> ?`, n, id, n)
		if err != nil {
			return false, err
		}
		c, _ := res.RowsAffected()
		return c > 0, nil
	})
}
