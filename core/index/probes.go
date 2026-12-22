package index

import (
	"cmp"
	"context"
	"database/sql"
	"time"

	"starvault/core/domain"
)

// Probe is a GET /repositories/{id} check that's due: a repo absent from
// two complete listings, one whose git transfer failed as if it were gone
// (G8), an unconfirmed 404, or the daily reappearance probe of a gone repo.
type Probe struct {
	RepoID        int64           `json:"repoId"`
	GitHubID      int64           `json:"githubId"`
	FullName      string          `json:"fullName"`
	Reason        string          `json:"reason"` // "absent", "git" or "gone"
	Upstream      domain.Upstream `json:"upstream"`
	SuspectSince  time.Time       `json:"suspectSince"`
	Folder        string          `json:"folder"`
	DefaultBranch string          `json:"defaultBranch"`
	// ETag is the last answer's, for a routine lookup (reason "routine").
	ETag string `json:"etag"`
}

// DueProbes returns up to limit probes that are due.
func (db *DB) DueProbes(ctx context.Context, limit int, now time.Time) ([]Probe, error) {
	rows, err := db.r.QueryContext(ctx, `
		SELECT id, github_id, full_name, gone_check_reason, upstream, gone_suspect_since, COALESCE(folder, ''), default_branch
		FROM repos WHERE gone_check_at IS NOT NULL AND gone_check_at <= ? AND removed_at IS NULL
		ORDER BY gone_check_at, id LIMIT ?`, ts(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Probe
	for rows.Next() {
		var p Probe
		var since sql.NullString
		if err := rows.Scan(&p.RepoID, &p.GitHubID, &p.FullName, &p.Reason, &p.Upstream, &since, &p.Folder, &p.DefaultBranch); err != nil {
			return nil, err
		}
		p.SuspectSince = parseTS(since)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProbeRoutine is the reason of a lookup that isn't about a suspicion.
const ProbeRoutine = "routine"

// DueLookups returns up to limit repos that no followed star list shows
// (added by hand, no longer starred, or from a profile no longer followed)
// and that weren't looked up since the given time. A star list says when
// its repos are pushed to, renamed or archived; for these, only a lookup
// does.
func (db *DB) DueLookups(ctx context.Context, limit int, since time.Time) ([]Probe, error) {
	rows, err := db.r.QueryContext(ctx, `
		SELECT r.id, r.github_id, r.full_name, r.upstream, COALESCE(r.folder, ''), r.default_branch, r.lookup_etag
		FROM repos r WHERE r.removed_at IS NULL AND r.upstream IN ('present', 'unknown') AND r.gone_check_at IS NULL
			AND (r.looked_up_at IS NULL OR r.looked_up_at <= ?)
			AND NOT EXISTS (SELECT 1 FROM memberships m JOIN sources s ON s.id = m.source_id
				WHERE m.repo_id = r.id AND m.left_at IS NULL AND s.removed_at IS NULL AND s.kind = 'stars')
		ORDER BY r.looked_up_at NULLS FIRST, r.id LIMIT ?`, ts(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Probe
	for rows.Next() {
		p := Probe{Reason: ProbeRoutine}
		if err := rows.Scan(&p.RepoID, &p.GitHubID, &p.FullName, &p.Upstream, &p.Folder, &p.DefaultBranch, &p.ETag); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LookedUp records a routine lookup's answer: the facts, if GitHub sent any
// (u is nil when nothing changed), and its ETag.
func (db *DB) LookedUp(ctx context.Context, repoID int64, u *domain.UpstreamRepo, etag string, now time.Time) (*Rename, int64, error) {
	var renamed *Rename
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		changed := false
		if u != nil {
			up, err := db.upsertRepo(ctx, tx, *u, now)
			if err != nil {
				return false, err
			}
			changed, renamed = up.changed, up.renamed
		}
		_, err := tx.ExecContext(ctx, `UPDATE repos SET looked_up_at = ?, lookup_etag = ? WHERE id = ?`, ts(now), etag, repoID)
		return changed, err
	})
	return renamed, rev, err
}

// ScheduleProbe asks for a probe of a repo at the given time, unless one is
// already due sooner. Gone repos keep their daily probe.
func (db *DB) ScheduleProbe(ctx context.Context, repoID int64, reason string, at time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `
			UPDATE repos SET gone_check_at = ?, gone_check_reason = CASE WHEN gone_check_reason = '' THEN ? ELSE gone_check_reason END
			WHERE id = ? AND (gone_check_at IS NULL OR gone_check_at > ?)`, ts(at), reason, repoID, ts(at))
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	})
}

// ProbeOutcome says what a probe changed.
type ProbeOutcome struct {
	// Unstarred lists the sources whose membership ended.
	Unstarred []int64
	// Back is set when a gone repo is served again.
	Back bool
	// Renamed is set when GitHub now calls the repo something else.
	Renamed *Rename
	// Gone is set when the repo was just confirmed gone or blocked.
	Gone bool
}

// ProbePresent records that GitHub serves the repo (200). Memberships absent
// from two complete listings end: the repo was unstarred, and it's kept. A
// gone repo is back; a new name is a rename.
func (db *DB) ProbePresent(ctx context.Context, repoID int64, u domain.UpstreamRepo, now time.Time) (ProbeOutcome, int64, error) {
	var out ProbeOutcome
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var name, upstream, prev string
		var folder sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT full_name, upstream, folder, previous_name FROM repos WHERE id = ?`, repoID).
			Scan(&name, &upstream, &folder, &prev); err != nil {
			return false, err
		}
		rows, err := tx.QueryContext(ctx, `
			UPDATE memberships SET left_at = ?, absent_listings = 0
			WHERE repo_id = ? AND left_at IS NULL AND absent_listings >= 2 RETURNING source_id`, ts(now), repoID)
		if err != nil {
			return false, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return false, err
			}
			out.Unstarred = append(out.Unstarred, id)
		}
		rows.Close()
		out.Back = upstream == string(domain.UpstreamGone) || upstream == string(domain.UpstreamBlocked)
		newName := name
		if u.FullName != "" && u.FullName != name {
			newName = u.FullName
			out.Renamed = &Rename{RepoID: repoID, From: name, To: u.FullName}
			if folder.Valid && prev == "" {
				prev = name
			}
			if prev == newName {
				prev = ""
			}
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE repos SET upstream = 'present', gone_reason = '', gone_at = NULL, gone_suspect_since = NULL,
				gone_check_at = NULL, gone_check_reason = '', full_name = ?, previous_name = ?,
				upstream_pushed_at = COALESCE(?, upstream_pushed_at), archived = CASE WHEN ? THEN 1 ELSE archived END
			WHERE id = ?`, newName, prev, ts(u.PushedAt), u.Archived, repoID)
		return true, err
	})
	return out, rev, err
}

// ProbeMissing records a 404: deleted, made private or never existed. The
// first 404 is only a suspicion; one at least confirmAfter later confirms
// the repo is gone (system design §3.2). It reports whether it's confirmed.
func (db *DB) ProbeMissing(ctx context.Context, repoID int64, now time.Time, confirmAfter, daily time.Duration) (bool, int64, error) {
	confirmed := false
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var upstream string
		var since sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT upstream, gone_suspect_since FROM repos WHERE id = ?`, repoID).Scan(&upstream, &since); err != nil {
			return false, err
		}
		if upstream == string(domain.UpstreamGone) || upstream == string(domain.UpstreamBlocked) {
			_, err := tx.ExecContext(ctx, `UPDATE repos SET gone_check_at = ?, gone_check_reason = 'gone' WHERE id = ?`, ts(now.Add(daily)), repoID)
			return false, err
		}
		first := parseTS(since)
		if first.IsZero() || now.Sub(first) < confirmAfter {
			if first.IsZero() {
				first = now
			}
			_, err := tx.ExecContext(ctx, `UPDATE repos SET gone_suspect_since = ?, gone_check_at = ? WHERE id = ?`,
				ts(first), ts(first.Add(confirmAfter)), repoID)
			return false, err
		}
		confirmed = true
		_, err := tx.ExecContext(ctx, `
			UPDATE repos SET upstream = 'gone', gone_reason = 'deleted', gone_at = ?, gone_suspect_since = NULL,
				gone_check_at = ?, gone_check_reason = 'gone'
			WHERE id = ?`, ts(now), ts(now.Add(daily)), repoID)
		return true, err
	})
	return confirmed, rev, err
}

// ProbeBlocked records that GitHub blocks the repo (451 or 403 with a block
// object): it's gone from GitHub, with GitHub's reason.
func (db *DB) ProbeBlocked(ctx context.Context, repoID int64, reason string, now time.Time, daily time.Duration) (bool, int64, error) {
	first := false
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var upstream string
		if err := tx.QueryRowContext(ctx, `SELECT upstream FROM repos WHERE id = ?`, repoID).Scan(&upstream); err != nil {
			return false, err
		}
		first = upstream != string(domain.UpstreamBlocked)
		if reason == "" {
			reason = "blocked"
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE repos SET upstream = 'blocked', gone_reason = ?, gone_at = COALESCE(gone_at, ?), gone_suspect_since = NULL,
				gone_check_at = ?, gone_check_reason = 'gone'
			WHERE id = ?`, reason, ts(now), ts(now.Add(daily)), repoID)
		return first, err
	})
	return first, rev, err
}

// ProbeUnknown records that GitHub's answer said nothing (5xx, 403 or 429
// without a block, a network error): try again later, change nothing.
func (db *DB) ProbeUnknown(ctx context.Context, repoID int64, retryAt time.Time) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE repos SET gone_check_at = ? WHERE id = ?`, ts(retryAt), repoID)
		return false, err
	})
	return err
}

// PreservedVersion is a version of a repo that upstream no longer has, kept
// under refs/starvault/preserved/ (ADR-005).
type PreservedVersion struct {
	ID           int64     `json:"id"`
	Kind         string    `json:"kind"` // rewritten, deletedRef, movedTag, repoGone
	OriginalRef  string    `json:"originalRef"`
	PreservedRef string    `json:"preservedRef"`
	Commit       string    `json:"commit"`
	PreservedAt  time.Time `json:"preservedAt"`
	// OpenedPath is where it's checked out, relative to the vault, and
	// OpenedBytes what that takes; "" while it isn't opened.
	OpenedPath  string `json:"openedPath"`
	OpenedBytes int64  `json:"openedBytes"`
}

// AddPreserved records preserved versions outside an update, for example the
// repoGone version made when a repo is confirmed gone, or those a rebuild
// finds in a copy. A version's own PreservedAt wins over now.
func (db *DB) AddPreserved(ctx context.Context, repoID int64, pv []PreservedVersion, now time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		for _, p := range pv {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO preserved_versions (repo_id, kind, original_ref, preserved_ref, commit_id, preserved_at)
				VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (repo_id, preserved_ref) DO NOTHING`,
				repoID, p.Kind, p.OriginalRef, p.PreservedRef, p.Commit, ts(cmp.Or(p.PreservedAt, now))); err != nil {
				return false, err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE repos SET preserved_count = (SELECT COUNT(*) FROM preserved_versions WHERE repo_id = ?) WHERE id = ?`, repoID, repoID)
		return true, err
	})
}

// PreservedVersions lists a repo's preserved versions, newest first.
func (db *DB) PreservedVersions(ctx context.Context, repoID int64) ([]PreservedVersion, error) {
	rows, err := db.r.QueryContext(ctx, `
		SELECT id, kind, original_ref, preserved_ref, commit_id, preserved_at, COALESCE(opened_path, ''), opened_bytes FROM preserved_versions
		WHERE repo_id = ? ORDER BY preserved_at DESC, id DESC`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PreservedVersion{}
	for rows.Next() {
		var p PreservedVersion
		var at sql.NullString
		if err := rows.Scan(&p.ID, &p.Kind, &p.OriginalRef, &p.PreservedRef, &p.Commit, &at, &p.OpenedPath, &p.OpenedBytes); err != nil {
			return nil, err
		}
		p.PreservedAt = parseTS(at)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Opened is a preserved version that's checked out.
type Opened struct {
	VersionID int64
	RepoID    int64
	Folder    string // the repo's folder; "" if it isn't kept
	Commit    string
	Path      string // relative to the vault
}

// OpenedVersions lists the preserved versions that are checked out, of one
// repo or, with repoID 0, of all.
func (db *DB) OpenedVersions(ctx context.Context, repoID int64) ([]Opened, error) {
	rows, err := db.r.QueryContext(ctx, `
		SELECT p.id, p.repo_id, COALESCE(r.folder, ''), p.commit_id, p.opened_path
		FROM preserved_versions p JOIN repos r ON r.id = p.repo_id
		WHERE p.opened_path IS NOT NULL AND (? = 0 OR p.repo_id = ?) ORDER BY p.id`, repoID, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Opened
	for rows.Next() {
		var o Opened
		if err := rows.Scan(&o.VersionID, &o.RepoID, &o.Folder, &o.Commit, &o.Path); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// SetOpened records where a preserved version is checked out and what that
// takes; an empty path means it's closed.
func (db *DB) SetOpened(ctx context.Context, versionID int64, path string, bytes int64) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE preserved_versions SET opened_path = NULLIF(?, ''), opened_bytes = ? WHERE id = ?`, path, bytes, versionID)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	})
}
