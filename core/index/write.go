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
	// LastCheckedAt is when page 1 of the star list was last read.
	LastCheckedAt time.Time `json:"lastCheckedAt"`
	// Pages is the star list's page count when its last page was last read.
	Pages int `json:"pages"`
	// Cursor is the next page to read round-robin; CycleStartedAt is when
	// the current full pass began (system design §3.8).
	Cursor           int       `json:"-"`
	CycleStartedAt   time.Time `json:"-"`
	CompleteListings int       `json:"-"`
}

const sourceCols = `id, kind, COALESCE(github_user_id, 0), login, last_complete_listing_at, last_checked_at, pages, cursor,
	cycle_started_at, complete_listings`

func scanSource(sc interface{ Scan(...any) error }) (Source, error) {
	var s Source
	var listed, checked, cycle sql.NullString
	err := sc.Scan(&s.ID, &s.Kind, &s.GitHubUserID, &s.Login, &listed, &checked, &s.Pages, &s.Cursor, &cycle, &s.CompleteListings)
	s.LastCompleteListingAt, s.LastCheckedAt, s.CycleStartedAt = parseTS(listed), parseTS(checked), parseTS(cycle)
	return s, err
}

// EnsureStarSource records a GitHub user's stars as a source, keyed by the
// user's numeric id, and keeps its login current. A source that was no
// longer followed is followed again, and its star list is read from the
// start, as a new one's is.
func (db *DB) EnsureStarSource(ctx context.Context, userID int64, login string, now time.Time) (Source, error) {
	var s Source
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var err error
		if _, err := tx.ExecContext(ctx, `DELETE FROM source_pages WHERE source_id IN
			(SELECT id FROM sources WHERE github_user_id = ? AND removed_at IS NOT NULL)`, userID); err != nil {
			return false, err
		}
		s, err = scanSource(tx.QueryRowContext(ctx, `
			INSERT INTO sources (kind, github_user_id, login, created_at) VALUES ('stars', ?, ?, ?)
			ON CONFLICT (github_user_id) DO UPDATE SET login = excluded.login, removed_at = NULL,
				complete_listings = CASE WHEN removed_at IS NULL THEN complete_listings ELSE 0 END,
				pages = CASE WHEN removed_at IS NULL THEN pages ELSE 0 END
			RETURNING `+sourceCols, userID, login, ts(now)))
		return true, err
	})
	return s, err
}

// EnsureStoppedSource records a profile the vault followed until at. An
// index that already knows when it stopped keeps its own record.
func (db *DB) EnsureStoppedSource(ctx context.Context, userID int64, login string, at time.Time) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO sources (kind, github_user_id, login, created_at, removed_at) VALUES ('stars', ?, ?, ?, ?)
			ON CONFLICT (github_user_id) DO UPDATE SET removed_at = COALESCE(removed_at, excluded.removed_at)`,
			userID, login, ts(at), ts(at))
		return true, err
	})
	return err
}

// EnsureAddedSource returns the "Added by you" source, making it if needed.
func (db *DB) EnsureAddedSource(ctx context.Context, now time.Time) (Source, error) {
	var s Source
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		var err error
		s, err = scanSource(tx.QueryRowContext(ctx, `
			INSERT INTO sources (kind, login, created_at) VALUES ('added', '', ?)
			ON CONFLICT (kind) WHERE kind = 'added' DO UPDATE SET removed_at = NULL
			RETURNING `+sourceCols, ts(now)))
		return true, err
	})
	return s, err
}

// AddRepo records a repo the user added by hand. history is what they chose
// for it, or "" for what the history policy gives it; a choice is also the
// OK a large repo waits for. A repo whose files were deleted permanently
// starts again as if it were new. It returns the repo's id.
func (db *DB) AddRepo(ctx context.Context, sourceID int64, u domain.UpstreamRepo, history domain.History, now time.Time) (int64, int64, error) {
	var id int64
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		up, err := db.upsertRepo(ctx, tx, u, now)
		if err != nil {
			return false, err
		}
		id = up.id
		if _, _, err := join(ctx, tx, sourceID, id, now); err != nil {
			return false, err
		}
		res, err := tx.ExecContext(ctx, `UPDATE repos SET removed_at = NULL, removed_reason = '', purged_at = NULL
			WHERE id = ? AND purged_at IS NOT NULL`, id)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			if err := forgetCopy(ctx, tx, id); err != nil {
				return false, err
			}
		}
		if history != "" {
			_, err = tx.ExecContext(ctx, `UPDATE repos SET history = :h, allowed = CASE WHEN hold = '' THEN '' ELSE :h END, next_attempt_at = NULL
				WHERE id = :id AND last_updated_at IS NULL`, sql.Named("h", string(history)), sql.Named("id", id))
		}
		return true, err
	})
	return id, rev, err
}

// StopSource stops following a source. Its memberships stay as they were,
// so its repos can say where they came from ("No longer followed") and
// following it again picks them up.
func (db *DB) StopSource(ctx context.Context, id int64, at time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		res, err := tx.ExecContext(ctx, `UPDATE sources SET removed_at = ? WHERE id = ? AND removed_at IS NULL`, ts(at), id)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	})
}

// OnlyFrom lists the repos in the library that no other followed source
// has, split into those with a copy and those not downloaded yet.
func (db *DB) OnlyFrom(ctx context.Context, sourceID int64) (kept, pending []int64, err error) {
	rows, err := db.r.QueryContext(ctx, `
		SELECT r.id, r.last_updated_at IS NOT NULL FROM memberships m JOIN repos r ON r.id = m.repo_id
		WHERE m.source_id = ? AND m.left_at IS NULL AND r.removed_at IS NULL AND NOT EXISTS (
			SELECT 1 FROM memberships o JOIN sources s ON s.id = o.source_id
			WHERE o.repo_id = r.id AND o.source_id <> m.source_id AND o.left_at IS NULL AND s.removed_at IS NULL)
		ORDER BY r.id`, sourceID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var has bool
		if err := rows.Scan(&id, &has); err != nil {
			return nil, nil, err
		}
		if has {
			kept = append(kept, id)
		} else {
			pending = append(pending, id)
		}
	}
	return kept, pending, rows.Err()
}

// Forget drops repos that have no copy and no followed source left, as if
// StarVault had never seen them. Following a source that lists them brings
// them back, which a removal wouldn't.
func (db *DB) Forget(ctx context.Context, ids []int64) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		const which = `SELECT r.id FROM repos r WHERE r.id IN (SELECT value FROM json_each(?))
			AND r.last_updated_at IS NULL AND r.removed_at IS NULL AND NOT EXISTS (
				SELECT 1 FROM memberships o JOIN sources s ON s.id = o.source_id
				WHERE o.repo_id = r.id AND o.left_at IS NULL AND s.removed_at IS NULL)`
		rows, err := tx.QueryContext(ctx, which, jsonIDs(ids))
		if err != nil {
			return false, err
		}
		found, err := scanIDs(rows)
		if err != nil || len(found) == 0 {
			return false, err
		}
		list := jsonIDs(found)
		for _, q := range []string{`DELETE FROM memberships WHERE repo_id IN (SELECT value FROM json_each(?))`,
			`DELETE FROM operations WHERE repo_id IN (SELECT value FROM json_each(?))`,
			`DELETE FROM preserved_versions WHERE repo_id IN (SELECT value FROM json_each(?))`,
			`DELETE FROM repos WHERE id IN (SELECT value FROM json_each(?))`} {
			if _, err := tx.ExecContext(ctx, q, list); err != nil {
				return false, err
			}
		}
		return true, nil
	})
}

// Known says which of these repos the index knows; the value is true for
// those in the library, and false for those the user removed.
func (db *DB) Known(ctx context.Context, githubIDs []int64) (map[int64]bool, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT github_id, removed_at IS NULL FROM repos
		WHERE github_id IN (SELECT value FROM json_each(?))`, jsonIDs(githubIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		var inLibrary bool
		if err := rows.Scan(&id, &inLibrary); err != nil {
			return nil, err
		}
		out[id] = inLibrary
	}
	return out, rows.Err()
}

// Where a repo is.
const (
	PlaceNone    = "" // not known, or removed with its files deleted
	PlaceLibrary = "library"
	PlaceRemoved = "removed" // in the Removed area
)

// Place says where a GitHub repo is, and its id if it's in either place.
func (db *DB) Place(ctx context.Context, githubID int64) (id int64, place string, err error) {
	err = db.r.QueryRowContext(ctx, `SELECT id, CASE WHEN removed_at IS NULL THEN 'library' WHEN purged_at IS NULL THEN 'removed' ELSE '' END
		FROM repos WHERE github_id = ?`, githubID).Scan(&id, &place)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, PlaceNone, nil
	}
	return id, place, err
}

// DiskBytesOf is what these repos' copies use.
func (db *DB) DiskBytesOf(ctx context.Context, ids []int64) (int64, error) {
	var n int64
	err := db.r.QueryRowContext(ctx, `SELECT COALESCE(SUM(disk_bytes), 0) FROM repos WHERE id IN (SELECT value FROM json_each(?))`,
		jsonIDs(ids)).Scan(&n)
	return n, err
}

// Sources lists the vault's current sources.
func (db *DB) Sources(ctx context.Context) ([]Source, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT `+sourceCols+` FROM sources WHERE removed_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		s, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Source returns one source.
func (db *DB) Source(ctx context.Context, id int64) (Source, error) {
	s, err := scanSource(db.r.QueryRowContext(ctx, `SELECT `+sourceCols+` FROM sources WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

// PageRecord is what StarVault knows about one page of a star list: its
// ETag, so the next read can be conditional, and the repos it held, so a
// 304 still says what's on the page.
type PageRecord struct {
	Page      int       `json:"page"`
	ETag      string    `json:"etag"`
	GitHubIDs []int64   `json:"githubIds"`
	CheckedAt time.Time `json:"checkedAt"`
}

// Pages returns the stored pages of a source's star list, in order.
func (db *DB) Pages(ctx context.Context, sourceID int64) ([]PageRecord, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT page, etag, repo_ids_json, checked_at FROM source_pages WHERE source_id = ? ORDER BY page`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PageRecord
	for rows.Next() {
		var p PageRecord
		var ids string
		var checked sql.NullString
		if err := rows.Scan(&p.Page, &p.ETag, &ids, &checked); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(ids), &p.GitHubIDs)
		p.CheckedAt = parseTS(checked)
		out = append(out, p)
	}
	return out, rows.Err()
}

// RecordPage stores one page's ETag and contents. It doesn't change the
// revision: nothing visible changes.
func (db *DB) RecordPage(ctx context.Context, sourceID int64, page int, etag string, githubIDs []int64, now time.Time) error {
	if githubIDs == nil {
		githubIDs = []int64{}
	}
	b, _ := json.Marshal(githubIDs)
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO source_pages (source_id, page, etag, repo_ids_json, checked_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (source_id, page) DO UPDATE SET etag = excluded.etag, repo_ids_json = excluded.repo_ids_json,
				checked_at = excluded.checked_at`, sourceID, page, etag, string(b), ts(now))
		return false, err
	})
	return err
}

// TouchPage records that a page was read and hadn't changed (a 304).
func (db *DB) TouchPage(ctx context.Context, sourceID int64, page int, now time.Time) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE source_pages SET checked_at = ? WHERE source_id = ? AND page = ?`, ts(now), sourceID, page)
		return false, err
	})
	return err
}

// ListingState is where a source's star-list reading stands.
type ListingState struct {
	Pages          int
	Cursor         int
	CycleStartedAt time.Time
	LastCheckedAt  time.Time
}

// SetListingState stores where a source's reading stands, and drops pages
// past the end of a list that got shorter.
func (db *DB) SetListingState(ctx context.Context, sourceID int64, st ListingState) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		if _, err := tx.ExecContext(ctx, `UPDATE sources SET pages = ?, cursor = ?, cycle_started_at = ?, last_checked_at = ? WHERE id = ?`,
			st.Pages, st.Cursor, ts(st.CycleStartedAt), ts(st.LastCheckedAt), sourceID); err != nil {
			return false, err
		}
		if st.Pages > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM source_pages WHERE source_id = ? AND page > ?`, sourceID, st.Pages); err != nil {
				return false, err
			}
		}
		return true, nil
	})
}

// Rename is a repo GitHub now calls something else.
type Rename struct {
	RepoID int64  `json:"repoId"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// UpsertResult says what one page of a star list changed.
type UpsertResult struct {
	// Changed lists repos whose visible facts changed.
	Changed []int64
	// New lists repos the vault didn't know before.
	New []int64
	// Restarred lists repos that came back to this source after leaving it.
	Restarred []int64
	// Back lists repos that were gone from GitHub and are served again.
	Back    []int64
	Renamed []Rename
}

// ErrSourceStopped means a star list's source is no longer followed: a
// reading that was under way must add nothing.
var ErrSourceStopped = errors.New("source is no longer followed")

func sourceLive(ctx context.Context, tx *sql.Tx, sourceID int64) error {
	var live bool
	err := tx.QueryRowContext(ctx, `SELECT removed_at IS NULL FROM sources WHERE id = ?`, sourceID).Scan(&live)
	if err == nil && !live {
		return ErrSourceStopped
	}
	return err
}

// UpsertStars records one page of a source's star list. New repos get their
// history and hold from the history policy; known repos get their upstream
// facts refreshed. A repo that's listed is served by GitHub, so it's present
// and no longer absent from this source.
func (db *DB) UpsertStars(ctx context.Context, sourceID int64, repos []domain.UpstreamRepo, now time.Time) (UpsertResult, int64, error) {
	var res UpsertResult
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		if err := sourceLive(ctx, tx, sourceID); err != nil {
			return false, err
		}
		for _, u := range repos {
			up, err := db.upsertRepo(ctx, tx, u, now)
			if err != nil {
				return false, err
			}
			joined, again, err := join(ctx, tx, sourceID, up.id, u.StarredAt)
			if err != nil {
				return false, err
			}
			if up.changed || joined {
				res.Changed = append(res.Changed, up.id)
			}
			if !up.known {
				res.New = append(res.New, up.id)
			}
			if up.renamed != nil {
				res.Renamed = append(res.Renamed, *up.renamed)
			}
			if up.back {
				res.Back = append(res.Back, up.id)
			}
			if again {
				res.Restarred = append(res.Restarred, up.id)
			}
		}
		return len(res.Changed) > 0, nil
	})
	return res, rev, err
}

// upserted says what recording GitHub's facts about a repo changed.
type upserted struct {
	id             int64
	known, changed bool
	back           bool // it was gone, and GitHub serves it again
	renamed        *Rename
}

// upsertRepo records what GitHub says about one repo it serves: a new repo
// gets its history and hold from the history policy, a known one keeps them
// and gets fresh facts.
func (db *DB) upsertRepo(ctx context.Context, tx *sql.Tx, u domain.UpstreamRepo, now time.Time) (upserted, error) {
	var (
		up                         = upserted{known: true}
		oldName, upstream, prevNam string
		folder                     sql.NullString
	)
	err := tx.QueryRowContext(ctx, `SELECT id, full_name, upstream, folder, previous_name FROM repos WHERE github_id = ?`, u.ID).
		Scan(&up.id, &oldName, &upstream, &folder, &prevNam)
	if errors.Is(err, sql.ErrNoRows) {
		up.known = false
	} else if err != nil {
		return up, err
	}
	pol := db.historyLimits().Classify(u.SizeKB)
	topics := u.Topics
	if topics == nil {
		topics = []string{}
	}
	tj, _ := json.Marshal(topics)
	renamed := up.known && oldName != u.FullName
	prev := prevNam
	if renamed && folder.Valid && prev == "" {
		prev = oldName // the folder still has the old name until the user moves it
	}
	if renamed && prev == u.FullName {
		prev = "" // renamed back to the folder's name
	}
	up.back = up.known && (upstream == string(domain.UpstreamGone) || upstream == string(domain.UpstreamBlocked))
	var newID int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO repos (github_id, full_name, history, hold, upstream, upstream_size_kb, upstream_pushed_at,
			default_branch, description, topics_json, language, stars, archived, fork, first_seen_at)
		VALUES (?, ?, ?, ?, 'present', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (github_id) DO UPDATE SET
			full_name = excluded.full_name, upstream = 'present', upstream_size_kb = excluded.upstream_size_kb,
			upstream_pushed_at = excluded.upstream_pushed_at, default_branch = excluded.default_branch,
			description = excluded.description, topics_json = excluded.topics_json, language = excluded.language,
			stars = excluded.stars, archived = excluded.archived, fork = excluded.fork, previous_name = ?,
			gone_reason = '', gone_at = NULL, gone_suspect_since = NULL,
			gone_check_at = CASE WHEN repos.gone_check_reason = 'git' THEN repos.gone_check_at ELSE NULL END,
			gone_check_reason = CASE WHEN repos.gone_check_reason = 'git' THEN 'git' ELSE '' END
		WHERE repos.full_name IS NOT excluded.full_name OR repos.upstream IS NOT 'present'
			OR repos.upstream_size_kb IS NOT excluded.upstream_size_kb OR repos.upstream_pushed_at IS NOT excluded.upstream_pushed_at
			OR repos.default_branch IS NOT excluded.default_branch OR repos.description IS NOT excluded.description
			OR repos.topics_json IS NOT excluded.topics_json OR repos.language IS NOT excluded.language
			OR repos.stars IS NOT excluded.stars OR repos.archived IS NOT excluded.archived OR repos.fork IS NOT excluded.fork
			OR (repos.gone_check_reason IN ('absent', 'gone'))
		RETURNING id`,
		u.ID, u.FullName, string(pol.History), string(pol.Hold), u.SizeKB, ts(u.PushedAt),
		u.DefaultBranch, u.Description, string(tj), u.Language, u.Stars, u.Archived, u.Fork, ts(now), prev).Scan(&newID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// Nothing visible changed.
	case err != nil:
		return up, err
	default:
		up.id, up.changed = newID, true
	}
	if renamed {
		up.renamed = &Rename{RepoID: up.id, From: oldName, To: u.FullName}
	}
	return up, nil
}

// join makes a repo a member of a source, since at. It reports whether that
// changed anything, and whether the repo came back after leaving it.
func join(ctx context.Context, tx *sql.Tx, sourceID, repoID int64, at time.Time) (changed, again bool, err error) {
	var left sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT left_at FROM memberships WHERE source_id = ? AND repo_id = ?`, sourceID, repoID).Scan(&left)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, false, err
	}
	again = err == nil && left.Valid
	r, err := tx.ExecContext(ctx, `
		INSERT INTO memberships (source_id, repo_id, starred_at) VALUES (?, ?, ?)
		ON CONFLICT (source_id, repo_id) DO UPDATE SET starred_at = excluded.starred_at, left_at = NULL, absent_listings = 0
		WHERE memberships.left_at IS NOT NULL OR memberships.starred_at IS NOT excluded.starred_at
			OR memberships.absent_listings <> 0`,
		sourceID, repoID, ts(at))
	if err != nil {
		return false, false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, again, nil
}

// ListingOutcome says what a complete star listing changed.
type ListingOutcome struct {
	Members int
	// Absent lists repos missing from this listing.
	Absent []int64
	// Suspect is set when the circuit breaker tripped: too many repos
	// vanished at once, so nothing changed (system design §3.2, rule 3).
	Suspect bool
	// ToCheck lists repos absent from two complete listings in a row, which
	// now get a GET /repositories/{id} check.
	ToCheck []int64
}

// ApplyCompleteListing records a complete listing of a source: every repo
// in seen (GitHub ids) is present; every other member is absent once more.
// breaker decides whether the number absent is suspect.
func (db *DB) ApplyCompleteListing(ctx context.Context, sourceID int64, seen []int64, now time.Time,
	breaker func(absent, members int) bool) (ListingOutcome, int64, error) {
	var out ListingOutcome
	if seen == nil {
		seen = []int64{}
	}
	seenJSON, _ := json.Marshal(seen)
	rev, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		if err := sourceLive(ctx, tx, sourceID); err != nil {
			return false, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM memberships WHERE source_id = ? AND left_at IS NULL`, sourceID).Scan(&out.Members); err != nil {
			return false, err
		}
		rows, err := tx.QueryContext(ctx, `
			SELECT m.repo_id FROM memberships m JOIN repos r ON r.id = m.repo_id
			WHERE m.source_id = ? AND m.left_at IS NULL AND r.github_id NOT IN (SELECT value FROM json_each(?))
			ORDER BY m.repo_id`, sourceID, string(seenJSON))
		if err != nil {
			return false, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return false, err
			}
			out.Absent = append(out.Absent, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return false, err
		}
		if len(out.Absent) > 0 && breaker != nil && breaker(len(out.Absent), out.Members) {
			out.Suspect = true
			return false, nil
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE memberships SET absent_listings = absent_listings + 1
			WHERE source_id = ? AND left_at IS NULL AND repo_id IN (SELECT value FROM json_each(?))`, sourceID, jsonIDs(out.Absent)); err != nil {
			return false, err
		}
		rows, err = tx.QueryContext(ctx, `
			UPDATE repos SET gone_check_at = ?, gone_check_reason = 'absent'
			WHERE upstream IN ('present', 'unknown') AND gone_check_reason = '' AND id IN (
				SELECT repo_id FROM memberships WHERE source_id = ? AND left_at IS NULL AND absent_listings >= 2)
			RETURNING id`, ts(now), sourceID)
		if err != nil {
			return false, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return false, err
			}
			out.ToCheck = append(out.ToCheck, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE sources SET last_complete_listing_at = ?, complete_listings = complete_listings + 1 WHERE id = ?`,
			ts(now), sourceID)
		return true, err
	})
	return out, rev, err
}

// MarkListingComplete records that a source's whole star list was read,
// without evaluating absences: the first listing of a new vault.
func (db *DB) MarkListingComplete(ctx context.Context, sourceID int64, at time.Time) (int64, error) {
	return db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `UPDATE sources SET last_complete_listing_at = ?, complete_listings = complete_listings + 1 WHERE id = ?`, ts(at), sourceID)
		return true, err
	})
}

func jsonIDs(ids []int64) string {
	if ids == nil {
		ids = []int64{}
	}
	b, _ := json.Marshal(ids)
	return string(b)
}
