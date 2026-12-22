package index

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"

	"starvault/core/domain"
	"starvault/core/query"
)

// The library's order is worked out once per query, sort and revision, and
// kept: a page is then a slice of it, wherever the scrollbar jumps, and
// Select All and ranges read the same ids the list shows.

const (
	// listsKept is how many orders are remembered: the one on screen and a
	// few to go back to while typing.
	listsKept = 8
	// listAge is how long one is trusted without a new revision. Can't
	// update depends on the time as well as on what's in the index.
	listAge = time.Minute
)

type listKey struct {
	query    string
	sort     Sort
	revision int64
}

type orderedList struct {
	key   listKey
	at    time.Time
	ids   []int64
	notes []string
}

type listCache struct {
	mu    sync.Mutex
	lists []orderedList // newest last
}

func (c *listCache) get(k listKey, now time.Time) (orderedList, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, l := range c.lists {
		if age := now.Sub(l.at); l.key == k && age >= 0 && age < listAge {
			return l, true
		}
	}
	return orderedList{}, false
}

func (c *listCache) put(l orderedList) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.lists[:0]
	for _, o := range c.lists {
		// An older revision is never asked for again.
		if o.key != l.key && o.key.revision >= l.key.revision {
			kept = append(kept, o)
		}
	}
	if n := len(kept) - (listsKept - 1); n > 0 {
		kept = append(kept[:0], kept[n:]...)
	}
	c.lists = append(kept, l)
}

// orderedIDs returns every repo a query finds, in the list's order, as tx
// sees the index. The result is shared: don't change it.
func (db *DB) orderedIDs(ctx context.Context, tx *sql.Tx, text string, sort Sort, now time.Time) (orderedList, error) {
	k := listKey{query: strings.TrimSpace(text), sort: sort}
	if err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'revision'`).Scan(&k.revision); err != nil {
		return orderedList{}, err
	}
	if l, ok := db.lists.get(k, now); ok {
		return l, nil
	}
	q, notes := query.Parse(k.query)
	if notes == nil {
		notes = []string{} // the window reads a list, never null
	}
	a := &args{}
	status := strings.Replace(statusSQL, "?", a.add(cantUpdateCutoff(now)), 1)
	where, err := compileFilter(q, a, status)
	if err != nil {
		return orderedList{}, err
	}
	var order string
	switch sort {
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
	ids, err := pageIDs(ctx, tx, `SELECT r.id FROM repos r WHERE `+where+` ORDER BY `+order, a.list)
	if err != nil {
		return orderedList{}, err
	}
	l := orderedList{key: k, at: now, ids: ids, notes: notes}
	db.lists.put(l)
	return l, nil
}

// ListIDs returns the ids of everything a query finds, in the list's order,
// for Select All and ranges.
func (db *DB) ListIDs(ctx context.Context, text string, sort Sort, now time.Time) ([]int64, error) {
	tx, err := db.r.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	l, err := db.orderedIDs(ctx, tx, text, sort, now)
	if err != nil {
		return nil, err
	}
	return append([]int64{}, l.ids...), nil
}

// SelectedRepo is what bulk actions need to know about a selected repo.
type SelectedRepo struct {
	ID             int64
	FullName       string
	Folder         string
	Status         domain.Status
	History        domain.History
	Hold           domain.Hold
	Allowed        domain.History
	Kept           bool // there's a copy
	Upgrading      bool // its full history was asked for
	SizeBytes      int64
	UpstreamSizeKB int64
	HeldBytes      int64
}

// Selected returns the given repos that are in the library, by name.
func (db *DB) Selected(ctx context.Context, ids []int64, now time.Time) ([]SelectedRepo, error) {
	a := &args{}
	status := strings.Replace(statusSQL, "?", a.add(cantUpdateCutoff(now)), 1)
	rows, err := db.r.QueryContext(ctx, `
		SELECT r.id, r.full_name, COALESCE(r.folder, ''), `+status+`, r.history, r.hold, r.allowed, r.last_updated_at IS NOT NULL,
			r.upgrade_requested_at IS NOT NULL, r.disk_bytes, r.upstream_size_kb, r.held_bytes
		FROM repos r WHERE r.id IN (SELECT value FROM json_each(`+a.add(jsonIDs(ids))+`)) AND r.removed_at IS NULL
		ORDER BY lower(r.full_name), r.id`, a.list...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SelectedRepo
	for rows.Next() {
		var r SelectedRepo
		if err := rows.Scan(&r.ID, &r.FullName, &r.Folder, &r.Status, &r.History, &r.Hold, &r.Allowed, &r.Kept,
			&r.Upgrading, &r.SizeBytes, &r.UpstreamSizeKB, &r.HeldBytes); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
