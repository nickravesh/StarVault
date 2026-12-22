package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/query"
)

// Sort is a library sort order.
type Sort string

const (
	SortStarred Sort = "starred" // newest star first (default)
	SortName    Sort = "name"
	SortUpdated Sort = "updated"
	SortSize    Sort = "size"
	SortStatus  Sort = "status" // things needing attention first
)

// ListRequest asks for one page of the library.
type ListRequest struct {
	Query  string `json:"query"`
	Sort   Sort   `json:"sort"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// RepoRow is one row of the library.
type RepoRow struct {
	ID          int64          `json:"id"`
	FullName    string         `json:"fullName"`
	Description string         `json:"description"`
	Language    string         `json:"language"`
	Status      domain.Status  `json:"status"`
	History     domain.History `json:"history"`
	Hold        domain.Hold    `json:"hold"`
	// SizeBytes is measured once a copy exists, and an estimate before.
	SizeBytes      int64     `json:"sizeBytes"`
	SizeIsEstimate bool      `json:"sizeIsEstimate"`
	UpdatedAt      time.Time `json:"updatedAt,omitzero"`
	StarredAt      time.Time `json:"starredAt,omitzero"`
	PushedAt       time.Time `json:"pushedAt,omitzero"`
	Stars          int       `json:"stars"`
	Archived       bool      `json:"archived"`
	ProblemCode    string    `json:"problemCode"`
	// FolderState is "" when the folder shows GitHub's version, otherwise
	// why it doesn't (system design §3.6).
	FolderState string `json:"folderState"`
	// PreviousName is the name the folder still has after a rename.
	PreviousName string `json:"previousName"`
	// Unstarred is set when the repo has left every source ("No longer
	// starred · kept").
	Unstarred bool `json:"unstarred"`
	// Unfollowed is set when only profiles the user stopped following still
	// list it ("No longer followed").
	Unfollowed bool `json:"unfollowed"`
	// Sources says where the repo comes from: "stars:maya-dev", "added", or
	// "stopped:sam-ops" for a profile no longer followed.
	Sources []string `json:"sources"`
}

// Page is a page of the library. Offsets let a virtual list fetch any
// window directly; Revision tells the UI which index state it reflects.
type Page struct {
	Revision int64     `json:"revision"`
	Total    int       `json:"total"`
	Offset   int       `json:"offset"`
	Rows     []RepoRow `json:"rows"`
	Notes    []string  `json:"notes"`
}

// sizeSQL is the size shown in the library: measured once kept, otherwise
// the estimate for the repo's history.
const sizeSQL = `(CASE WHEN r.disk_bytes > 0 THEN r.disk_bytes
	WHEN r.history = 'current' THEN CAST(r.upstream_size_kb * 1024 * %g AS INTEGER)
	ELSE CAST(r.upstream_size_kb * 1024 * %g AS INTEGER) END)`

var sizeExpr = fmt.Sprintf(sizeSQL, domain.CurrentDiskFactor, domain.FullDiskFactor)

// followedSQL is true for a membership m of a source the vault still
// follows. A star list the user stopped following says nothing about now.
const followedSQL = `m.left_at IS NULL AND m.source_id IN (SELECT id FROM sources WHERE removed_at IS NULL)`

// starredSQL is when a followed profile last starred the repo; arrivedSQL
// also counts the time a repo was added by hand, for the default order.
const (
	starredSQL = `(SELECT MAX(m.starred_at) FROM memberships m WHERE m.repo_id = r.id AND m.left_at IS NULL
		AND m.source_id IN (SELECT id FROM sources WHERE removed_at IS NULL AND kind = 'stars'))`
	arrivedSQL = `(SELECT MAX(m.starred_at) FROM memberships m WHERE m.repo_id = r.id AND ` + followedSQL + `)`
)

// unstarredSQL is true when a repo belonged to a source and has left all of them.
const unstarredSQL = `(EXISTS (SELECT 1 FROM memberships m WHERE m.repo_id = r.id)
	AND NOT EXISTS (SELECT 1 FROM memberships m WHERE m.repo_id = r.id AND m.left_at IS NULL))`

// unfollowedSQL is true when only profiles the user stopped following still
// list the repo ("No longer followed").
const unfollowedSQL = `(NOT EXISTS (SELECT 1 FROM memberships m WHERE m.repo_id = r.id AND ` + followedSQL + `)
	AND EXISTS (SELECT 1 FROM memberships m WHERE m.repo_id = r.id AND m.left_at IS NULL))`

// ListRepos returns one page of the library, filtered by a Find query.
func (db *DB) ListRepos(ctx context.Context, req ListRequest, now time.Time) (Page, error) {
	if req.Limit <= 0 || req.Limit > 1000 {
		req.Limit = 200
	}
	if req.Offset < 0 {
		req.Offset = 0
	}
	q, notes := query.Parse(req.Query)
	a := &args{}
	cutoff := a.add(cantUpdateCutoff(now))
	status := strings.Replace(statusSQL, "?", cutoff, 1)
	where, err := compileFilter(q, a, status)
	if err != nil {
		return Page{}, err
	}
	var order string
	switch req.Sort {
	case SortName:
		order = `lower(r.full_name), r.id`
	case SortUpdated:
		order = `r.last_updated_at DESC NULLS LAST, lower(r.full_name), r.id`
	case SortSize:
		order = sizeExpr + ` DESC, r.id`
	case SortStatus:
		order = fmt.Sprintf(statusRankSQL, status) + `, lower(r.full_name), r.id`
	default:
		order = arrivedSQL + ` DESC NULLS LAST, r.id DESC`
	}

	tx, err := db.r.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	if notes == nil {
		notes = []string{} // the window reads a list, never null
	}
	page := Page{Offset: req.Offset, Notes: notes, Rows: []RepoRow{}}
	if err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'revision'`).Scan(&page.Revision); err != nil {
		return Page{}, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM repos r WHERE `+where, a.list...).Scan(&page.Total); err != nil {
		return Page{}, err
	}
	// Page on ids first, then select the columns for the page's rows only.
	// SQLite computes every selected column for each row an OFFSET skips,
	// and several are subqueries, so a deep page would pay for all of them.
	limit, offset := a.add(req.Limit), a.add(req.Offset)
	ids, err := pageIDs(ctx, tx, `SELECT r.id FROM repos r WHERE `+where+` ORDER BY `+order+` LIMIT `+limit+` OFFSET `+offset, a.list)
	if err != nil {
		return Page{}, err
	}
	if len(ids) == 0 {
		return page, nil
	}
	b := &args{}
	status = strings.Replace(statusSQL, "?", b.add(cantUpdateCutoff(now)), 1)
	rows, err := tx.QueryContext(ctx, `
		SELECT r.id, r.full_name, r.description, r.language, `+status+`, r.history, r.hold,
			`+sizeExpr+`, r.disk_bytes = 0, r.last_updated_at, `+starredSQL+`, r.upstream_pushed_at,
			r.stars, r.archived, r.problem_code, r.folder_state, r.previous_name, `+unstarredSQL+`, `+unfollowedSQL+`, `+sourcesSQL+`
		FROM repos r WHERE r.id IN (SELECT value FROM json_each(`+b.add(jsonIDs(ids))+`))`, b.list...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	byID := make(map[int64]RepoRow, len(ids))
	for rows.Next() {
		var row RepoRow
		var updated, starred, pushed sql.NullString
		var sources string
		if err := rows.Scan(&row.ID, &row.FullName, &row.Description, &row.Language, &row.Status, &row.History, &row.Hold,
			&row.SizeBytes, &row.SizeIsEstimate, &updated, &starred, &pushed, &row.Stars, &row.Archived, &row.ProblemCode,
			&row.FolderState, &row.PreviousName, &row.Unstarred, &row.Unfollowed, &sources); err != nil {
			return Page{}, err
		}
		_ = json.Unmarshal([]byte(sources), &row.Sources)
		row.UpdatedAt, row.StarredAt, row.PushedAt = parseTS(updated), parseTS(starred), parseTS(pushed)
		byID[row.ID] = row
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	for _, id := range ids {
		page.Rows = append(page.Rows, byID[id])
	}
	return page, nil
}

// sourcesSQL lists where a repo comes from as JSON: every followed source,
// then the profiles no longer followed that still list it.
const sourcesSQL = `(SELECT json_group_array(CASE WHEN s.removed_at IS NOT NULL THEN 'stopped:' || s.login
		WHEN s.kind = 'added' THEN 'added' ELSE 'stars:' || s.login END ORDER BY s.removed_at IS NOT NULL, s.id)
	FROM memberships m JOIN sources s ON s.id = m.source_id
	WHERE m.repo_id = r.id AND m.left_at IS NULL AND (s.removed_at IS NULL OR s.kind = 'stars'))`

// pageIDs runs a query that selects repo ids, in order.
func pageIDs(ctx context.Context, tx *sql.Tx, q string, list []any) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, q, list...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// compileFilter turns a parsed query into a WHERE clause over repos r.
func compileFilter(q query.Query, a *args, status string) (string, error) {
	conds := []string{"r.removed_at IS NULL"}
	for _, t := range q.Terms {
		c, err := compileTerm(t, a, status)
		if err != nil {
			return "", err
		}
		if t.Neg {
			c = "NOT " + c
		}
		conds = append(conds, c)
	}
	return strings.Join(conds, " AND "), nil
}

func compileTerm(t query.Term, a *args, status string) (string, error) {
	switch t.Key {
	case "":
		fts := `"` + strings.ReplaceAll(t.Value, `"`, `""`) + `"*`
		return fmt.Sprintf(`(r.id IN (SELECT rowid FROM repos_fts WHERE repos_fts MATCH %s) OR r.full_name LIKE %s ESCAPE '\')`,
			a.add(fts), a.add("%"+likeEscape(t.Value)+"%")), nil
	case "owner":
		return fmt.Sprintf(`lower(substr(r.full_name, 1, instr(r.full_name, '/') - 1)) = %s`, a.add(t.Value)), nil
	case "topic":
		return fmt.Sprintf(`EXISTS (SELECT 1 FROM json_each(r.topics_json) WHERE lower(value) = %s)`, a.add(t.Value)), nil
	case "lang":
		return fmt.Sprintf(`lower(r.language) = %s`, a.add(t.Value)), nil
	case "from":
		if t.Value == "added" {
			return `EXISTS (SELECT 1 FROM memberships m JOIN sources s ON s.id = m.source_id
				WHERE m.repo_id = r.id AND m.left_at IS NULL AND s.removed_at IS NULL AND s.kind = 'added')`, nil
		}
		return fmt.Sprintf(`EXISTS (SELECT 1 FROM memberships m JOIN sources s ON s.id = m.source_id
			WHERE m.repo_id = r.id AND m.left_at IS NULL AND s.removed_at IS NULL AND s.kind = 'stars' AND lower(s.login) = %s)`, a.add(t.Value)), nil
	case "is":
		switch t.Value {
		case "safe", "updating", "gone":
			return fmt.Sprintf(`%s = %s`, status, a.add(t.Value)), nil
		case "held", "needs-ok":
			return status + ` = 'needsOK'`, nil
		case "cant-update":
			return status + ` = 'cantUpdate'`, nil
		case "current-only":
			return `r.history = 'current'`, nil
		case "full-history":
			return `r.history = 'full'`, nil
		case "unstarred":
			return unstarredSQL, nil
		case "unfollowed":
			return unfollowedSQL, nil
		case "changed":
			return `r.folder_state = 'yourChanges'`, nil
		case "preserved":
			return `r.preserved_count > 0`, nil
		case "lfs":
			return `r.lfs <> 0`, nil
		default: // recognised, but no repo has these facts yet
			return `0`, nil
		}
	case "size":
		op := t.Op
		if op == "=" {
			op = ">="
		}
		return fmt.Sprintf(`%s %s %s`, sizeExpr, op, a.add(t.Bytes)), nil
	case "starred":
		return fmt.Sprintf(`EXISTS (SELECT 1 FROM memberships m JOIN sources s ON s.id = m.source_id
			WHERE m.repo_id = r.id AND m.left_at IS NULL AND s.removed_at IS NULL AND s.kind = 'stars' AND %s)`,
			periodCond("m.starred_at", t, a)), nil
	case "pushed":
		return periodCond("r.upstream_pushed_at", t, a), nil
	}
	return "", fmt.Errorf("unknown query key %q", t.Key)
}

// periodCond compares a time column with a term's period [From, To).
func periodCond(col string, t query.Term, a *args) string {
	switch t.Op {
	case "<":
		return fmt.Sprintf(`%s < %s`, col, a.add(ts(t.From)))
	case "<=":
		return fmt.Sprintf(`%s < %s`, col, a.add(ts(t.To)))
	case ">":
		return fmt.Sprintf(`%s >= %s`, col, a.add(ts(t.To)))
	case ">=":
		return fmt.Sprintf(`%s >= %s`, col, a.add(ts(t.From)))
	default:
		return fmt.Sprintf(`(%s >= %s AND %s < %s)`, col, a.add(ts(t.From)), col, a.add(ts(t.To)))
	}
}

// RepoDetail is everything the detail pane shows about one repo.
type RepoDetail struct {
	RepoRow
	GitHubID        int64     `json:"githubId"`
	Topics          []string  `json:"topics"`
	DefaultBranch   string    `json:"defaultBranch"`
	Folder          string    `json:"folder"`
	Fork            bool      `json:"fork"`
	UpstreamSizeKB  int64     `json:"upstreamSizeKb"`
	Upstream        string    `json:"upstream"`
	LastCheckedAt   time.Time `json:"lastCheckedAt,omitzero"`
	ProblemSince    time.Time `json:"problemSince,omitzero"`
	ProblemSentence string    `json:"problemSentence"`
	ProblemDetail   string    `json:"problemDetail"`
	// Damaged counts the copy's damaged objects that GitHub couldn't
	// replace (system design §3.6).
	Damaged        int       `json:"damaged"`
	NextAttemptAt  time.Time `json:"nextAttemptAt,omitzero"`
	FirstSeenAt    time.Time `json:"firstSeenAt"`
	GoneReason     string    `json:"goneReason"`
	GoneAt         time.Time `json:"goneAt,omitzero"`
	FolderBranch   string    `json:"folderBranch"`
	FolderAt       time.Time `json:"folderAt,omitzero"`
	RewrittenAt    time.Time `json:"rewrittenAt,omitzero"`
	LFS            bool      `json:"lfs"`
	Submodules     int       `json:"submodules"`
	PreservedBytes int64     `json:"preservedBytes"`
	PreservedCount int       `json:"preservedCount"`
	NextCheckAt    time.Time `json:"nextCheckAt,omitzero"`
	// Allowed is the history the user allowed a held repo with, or "".
	Allowed domain.History `json:"allowed"`
	// HeldBytes is what an oversized download measured.
	HeldBytes int64 `json:"heldBytes"`
	// UpgradeRequested is set while a current-only copy waits for, or is
	// getting, its full history.
	UpgradeRequested bool `json:"upgradeRequested"`
	// RemovedAt is set while the repo is in the Removed area (or was
	// removed and deleted): it isn't in the library.
	RemovedAt time.Time `json:"removedAt,omitzero"`
	// Preserved lists the preserved versions, newest first.
	Preserved []PreservedVersion `json:"preserved"`
}

// ErrNotFound means no repo has the given id.
var ErrNotFound = errors.New("not found")

// Repo returns one repo's details.
func (db *DB) Repo(ctx context.Context, id int64, now time.Time) (RepoDetail, error) {
	a := &args{}
	status := strings.Replace(statusSQL, "?", a.add(cantUpdateCutoff(now)), 1)
	idArg := a.add(id)
	var d RepoDetail
	var updated, starred, pushed, checked, since, first, next, goneAt, folderAt, rewritten, nextCheck sql.NullString
	var folder, removed sql.NullString
	var topics, sources string
	err := db.r.QueryRowContext(ctx, `
		SELECT r.id, r.full_name, r.description, r.language, `+status+`, r.history, r.hold,
			`+sizeExpr+`, r.disk_bytes = 0, r.last_updated_at, `+starredSQL+`, r.upstream_pushed_at, r.stars, r.archived, r.problem_code,
			r.github_id, r.topics_json, r.default_branch, r.folder, r.fork, r.upstream_size_kb, r.upstream,
			r.last_checked_at, r.problem_since, r.problem_sentence, r.problem_detail, r.first_seen_at, r.next_attempt_at,
			r.folder_state, r.previous_name, `+unstarredSQL+`, r.gone_reason, r.gone_at, r.folder_branch, r.folder_commit_at,
			r.rewritten_at, r.lfs, r.submodules, r.preserved_bytes, r.preserved_count, r.next_check_at, r.allowed, r.held_bytes,
			r.upgrade_requested_at IS NOT NULL, r.removed_at, r.damaged, `+unfollowedSQL+`, `+sourcesSQL+`
		FROM repos r WHERE r.id = `+idArg, a.list...).Scan(
		&d.ID, &d.FullName, &d.Description, &d.Language, &d.Status, &d.History, &d.Hold,
		&d.SizeBytes, &d.SizeIsEstimate, &updated, &starred, &pushed, &d.Stars, &d.Archived, &d.ProblemCode,
		&d.GitHubID, &topics, &d.DefaultBranch, &folder, &d.Fork, &d.UpstreamSizeKB, &d.Upstream,
		&checked, &since, &d.ProblemSentence, &d.ProblemDetail, &first, &next,
		&d.FolderState, &d.PreviousName, &d.Unstarred, &d.GoneReason, &goneAt, &d.FolderBranch, &folderAt,
		&rewritten, &d.LFS, &d.Submodules, &d.PreservedBytes, &d.PreservedCount, &nextCheck, &d.Allowed, &d.HeldBytes,
		&d.UpgradeRequested, &removed, &d.Damaged, &d.Unfollowed, &sources)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	d.UpdatedAt, d.StarredAt, d.PushedAt = parseTS(updated), parseTS(starred), parseTS(pushed)
	d.LastCheckedAt, d.ProblemSince, d.FirstSeenAt = parseTS(checked), parseTS(since), parseTS(first)
	d.NextAttemptAt = parseTS(next)
	d.GoneAt, d.FolderAt, d.RewrittenAt, d.NextCheckAt = parseTS(goneAt), parseTS(folderAt), parseTS(rewritten), parseTS(nextCheck)
	d.Folder = folder.String
	d.RemovedAt = parseTS(removed)
	d.Topics = []string{}
	_ = json.Unmarshal([]byte(topics), &d.Topics)
	d.Sources = []string{}
	_ = json.Unmarshal([]byte(sources), &d.Sources)
	d.Preserved, err = db.PreservedVersions(ctx, id)
	return d, err
}

// Counts are the figures behind the summary line.
type Counts struct {
	Revision int64                 `json:"revision"`
	Total    int                   `json:"total"`
	ByStatus map[domain.Status]int `json:"byStatus"`
	// KeptBytes is measured disk use of the copies kept so far.
	KeptBytes int64 `json:"keptBytes"`
	// RemainingBytes estimates what's still to download (not counting held repos).
	RemainingBytes int64 `json:"remainingBytes"`
	// CurrentOnly counts repos kept or to be kept as current version only.
	CurrentOnly int `json:"currentOnly"`
	// CurrentOnlySavedBytes estimates the space current version only saves.
	CurrentOnlySavedBytes int64 `json:"currentOnlySavedBytes"`
	// Unstarred counts repos that left every source ("No longer starred").
	Unstarred int `json:"unstarred"`
	// Unfollowed counts repos only profiles no longer followed still list
	// ("No longer followed"), and BySource the library's repos per followed
	// source.
	Unfollowed int           `json:"unfollowed"`
	BySource   map[int64]int `json:"bySource"`
	// ToDownload counts repos with no copy yet that will download (not held).
	ToDownload int `json:"toDownload"`
	// LastCheckedAt is when a star list was last read ("checked 12 min ago").
	LastCheckedAt time.Time `json:"lastCheckedAt,omitzero"`
	// Updating counts repos with an operation running.
	Running int `json:"running"`
	// Removed counts the repos in the Removed area; RemovedBytes is what
	// Empty removed frees (irreplaceable repos stay).
	Removed      int   `json:"removed"`
	RemovedBytes int64 `json:"removedBytes"`
}

// Counts returns the summary figures.
func (db *DB) Counts(ctx context.Context, now time.Time) (Counts, error) {
	a := &args{}
	status := strings.Replace(statusSQL, "?", a.add(cantUpdateCutoff(now)), 1)
	c := Counts{ByStatus: map[domain.Status]int{}, BySource: map[int64]int{}}
	for _, s := range domain.AllStatuses {
		c.ByStatus[s] = 0
	}
	tx, err := db.r.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'revision'`).Scan(&c.Revision); err != nil {
		return c, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+status+` AS s, COUNT(*) FROM repos r WHERE r.removed_at IS NULL GROUP BY s`, a.list...)
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var s domain.Status
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			rows.Close()
			return c, err
		}
		c.ByStatus[s] = n
		c.Total += n
	}
	rows.Close()
	saved := fmt.Sprintf(`CAST(r.upstream_size_kb * 1024 * %g AS INTEGER)`, domain.FullDiskFactor-domain.CurrentDiskFactor)
	err = tx.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN r.last_updated_at IS NOT NULL THEN r.disk_bytes ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN r.last_updated_at IS NULL AND r.upstream = 'present'
				AND `+notHeldSQL+` THEN `+sizeExpr+` ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN r.history = 'current' AND `+notHeldSQL+` THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN r.history = 'current' AND `+notHeldSQL+` THEN `+saved+` ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN `+unstarredSQL+` THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN `+unfollowedSQL+` THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN r.last_updated_at IS NULL AND r.upstream = 'present'
				AND `+notHeldSQL+` THEN 1 ELSE 0 END), 0)
		FROM repos r WHERE r.removed_at IS NULL`).Scan(&c.KeptBytes, &c.RemainingBytes, &c.CurrentOnly, &c.CurrentOnlySavedBytes, &c.Unstarred, &c.Unfollowed, &c.ToDownload)
	if err != nil {
		return c, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT m.source_id, COUNT(*) FROM memberships m JOIN repos r ON r.id = m.repo_id
		WHERE r.removed_at IS NULL AND `+followedSQL+` GROUP BY m.source_id`)
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return c, err
		}
		c.BySource[id] = n
	}
	rows.Close()
	var checked sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT MAX(last_checked_at) FROM sources WHERE removed_at IS NULL`).Scan(&checked); err != nil {
		return c, err
	}
	c.LastCheckedAt = parseTS(checked)
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN `+irreplaceableSQL+` = '' THEN r.disk_bytes ELSE 0 END), 0)
		FROM repos r WHERE r.removed_at IS NOT NULL AND r.purged_at IS NULL`).Scan(&c.Removed, &c.RemovedBytes); err != nil {
		return c, err
	}
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM operations`).Scan(&c.Running)
	return c, err
}
