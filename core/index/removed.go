package index

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"starvault/core/domain"
)

// Removal reasons (system design §3.9).
const (
	// RemovedByUser is a repo the user removed; its folder waits in
	// .starvault/removed/.
	RemovedByUser = "user"
	// RemovedMissing is a repo whose folder was deleted outside StarVault.
	// Nothing of it is left; Restore downloads it again.
	RemovedMissing = "missing"
)

// Why a repo is irreplaceable: removing it asks first, and it never leaves
// the Removed area without an explicit Delete permanently (spec §3.6).
const (
	IrreplaceableGone      = "gone"      // GitHub no longer has it
	IrreplaceablePreserved = "preserved" // it holds preserved versions
	IrreplaceableChanges   = "changes"   // its folder has the user's changes
)

// irreplaceableSQL names why a kept copy may be the only one that exists.
const irreplaceableSQL = `CASE
	WHEN r.last_updated_at IS NULL OR r.removed_reason = 'missing' THEN ''
	WHEN r.upstream IN ('gone', 'blocked') THEN 'gone'
	WHEN r.preserved_count > 0 THEN 'preserved'
	WHEN r.folder_state = 'yourChanges' THEN 'changes'
	ELSE '' END`

// Removal is a repo as Remove, Restore and the Removed list see it.
type Removal struct {
	ID       int64  `json:"id"`
	GitHubID int64  `json:"githubId"`
	FullName string `json:"fullName"`
	// Folder is the repo's folder in the vault, relative and with forward
	// slashes. A removed repo keeps it, so Restore puts it back there.
	Folder string `json:"folder"`
	// Kept is set when a copy was downloaded.
	Kept     bool            `json:"kept"`
	Upstream domain.Upstream `json:"upstream"`
	// Irreplaceable says why the copy may be the only one: gone, preserved
	// or changes; empty when GitHub still has everything in it.
	Irreplaceable string    `json:"irreplaceable"`
	RemovedAt     time.Time `json:"removedAt,omitzero"`
	Reason        string    `json:"reason"`
	DiskBytes     int64     `json:"diskBytes"`
	Description   string    `json:"description"`
	// TrashAt is when an ordinary removed repo goes to the Trash; the
	// vault sets it.
	TrashAt time.Time `json:"trashAt,omitzero"`
}

const removalCols = `r.id, r.github_id, r.full_name, COALESCE(r.folder, ''), r.last_updated_at IS NOT NULL, r.upstream,
	` + irreplaceableSQL + `, r.removed_at, r.removed_reason, r.disk_bytes, r.description`

func scanRemovals(rows *sql.Rows) ([]Removal, error) {
	defer rows.Close()
	var out []Removal
	for rows.Next() {
		var r Removal
		var removed sql.NullString
		if err := rows.Scan(&r.ID, &r.GitHubID, &r.FullName, &r.Folder, &r.Kept, &r.Upstream, &r.Irreplaceable,
			&removed, &r.Reason, &r.DiskBytes, &r.Description); err != nil {
			return nil, err
		}
		r.RemovedAt = parseTS(removed)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ToRemove returns the repos among ids that aren't removed yet.
func (db *DB) ToRemove(ctx context.Context, ids []int64) ([]Removal, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT `+removalCols+` FROM repos r
		WHERE r.id IN (SELECT value FROM json_each(?)) AND r.removed_at IS NULL ORDER BY r.full_name COLLATE NOCASE`, jsonIDs(ids))
	if err != nil {
		return nil, err
	}
	return scanRemovals(rows)
}

// RemovedRepos returns the Removed area, newest first: every removed repo
// whose files haven't left it yet. With ids, only those.
func (db *DB) RemovedRepos(ctx context.Context, ids []int64) ([]Removal, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT `+removalCols+` FROM repos r
		WHERE r.removed_at IS NOT NULL AND r.purged_at IS NULL AND (? OR r.id IN (SELECT value FROM json_each(?)))
		ORDER BY r.removed_at DESC, r.full_name COLLATE NOCASE`, len(ids) == 0, jsonIDs(ids))
	if err != nil {
		return nil, err
	}
	return scanRemovals(rows)
}

// MarkRemoved records that a repo was removed: a tombstone, so its sources
// never add it back (spec §3.6). A repo whose folder went missing loses
// what the index knew of its copy, so Restore downloads it again.
func (db *DB) MarkRemoved(ctx context.Context, id int64, reason string, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE repos SET removed_at = ?, removed_reason = ?, upgrade_requested_at = NULL
			WHERE id = ? AND removed_at IS NULL`, ts(now), reason, id)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return false, nil
		}
		if reason == RemovedMissing {
			if err := forgetCopy(ctx, tx, id); err != nil {
				return false, err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM operations WHERE repo_id = ?`, id)
		return true, err
	})
}

// forgetCopy makes a repo one that was never downloaded.
func forgetCopy(ctx context.Context, tx *sql.Tx, id int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE repos SET folder = NULL, disk_bytes = 0, last_updated_at = NULL,
		folder_state = '', folder_head = '', folder_branch = '', folder_commit_at = NULL,
		preserved_bytes = 0, preserved_count = 0, runaway_since = NULL, runaway_bytes = 0,
		problem_code = '', problem_since = NULL, problem_sentence = '', problem_detail = '', problem_noted_at = NULL,
		next_attempt_at = NULL, attempts = 0
		WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM preserved_versions WHERE repo_id = ?`, id)
	return err
}

// Unremove brings a removed repo back. folder is where its files are now;
// without files (restore downloads it again) the copy is forgotten.
func (db *DB) Unremove(ctx context.Context, id int64, folder string) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE repos SET removed_at = NULL, removed_reason = ''
			WHERE id = ? AND removed_at IS NOT NULL AND purged_at IS NULL`, id)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return false, nil
		}
		if folder == "" {
			return true, forgetCopy(ctx, tx, id)
		}
		_, err = tx.ExecContext(ctx, `UPDATE repos SET folder = ? WHERE id = ?`, folder, id)
		return true, err
	})
}

// MarkPurged records that a removed repo's files left the Removed area
// (Delete permanently, Empty removed, or the Trash). The tombstone stays;
// the folder name is free again.
func (db *DB) MarkPurged(ctx context.Context, id int64, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE repos SET purged_at = ?, folder = NULL, disk_bytes = 0
			WHERE id = ? AND removed_at IS NOT NULL AND purged_at IS NULL`, ts(now), id)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	})
}

// KeptFolder is a kept repo's folder, for noticing folders changed by hand.
type KeptFolder struct {
	ID       int64
	GitHubID int64
	FullName string
	Folder   string
}

// KeptFolders lists the folders of every kept repo that isn't removed.
func (db *DB) KeptFolders(ctx context.Context) ([]KeptFolder, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT id, github_id, full_name, folder FROM repos
		WHERE folder IS NOT NULL AND last_updated_at IS NOT NULL AND removed_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KeptFolder
	for rows.Next() {
		var k KeptFolder
		if err := rows.Scan(&k.ID, &k.GitHubID, &k.FullName, &k.Folder); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// KeptFolderOf returns a kept repo's folder now, if it's kept and not
// removed.
func (db *DB) KeptFolderOf(ctx context.Context, id int64) (string, bool, error) {
	var f string
	err := db.r.QueryRowContext(ctx, `SELECT folder FROM repos
		WHERE id = ? AND folder IS NOT NULL AND last_updated_at IS NOT NULL AND removed_at IS NULL`, id).Scan(&f)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return f, err == nil, err
}
