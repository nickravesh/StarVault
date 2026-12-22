package index

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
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
	lists []orderedList // last used last
}

func (c *listCache) get(k listKey, now time.Time) (orderedList, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, l := range c.lists {
		if age := now.Sub(l.at); l.key == k && age >= 0 && age < listAge {
			// It becomes the newest, or the sorted library, which every query
			// starts from, would be the first to go.
			copy(c.lists[i:], c.lists[i+1:])
			c.lists[len(c.lists)-1] = l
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
//
// Sorting costs more than finding, so the whole library is sorted once per
// revision, and each query keeps what it finds of that order. Each word is
// looked up on its own and compared here, which is several times faster than
// one statement with a subquery for each.
func (db *DB) orderedIDs(ctx context.Context, tx *sql.Tx, text string, sort Sort, now time.Time) (orderedList, error) {
	k := listKey{query: strings.TrimSpace(text), sort: sort}
	if err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'revision'`).Scan(&k.revision); err != nil {
		return orderedList{}, err
	}
	all := listKey{sort: sort, revision: k.revision}
	if k.query == "" {
		k = all
	}
	if l, ok := db.lists.get(k, now); ok {
		return l, nil
	}
	whole, ok := db.lists.get(all, now)
	if !ok {
		ids, err := sortedIDs(ctx, tx, sort, now)
		if err != nil {
			return orderedList{}, err
		}
		// The window reads a list of notes, never null.
		whole = orderedList{key: all, at: now, ids: ids, notes: []string{}}
		db.lists.put(whole)
	}
	if k == all {
		return whole, nil
	}

	q, notes := query.Parse(k.query)
	l := orderedList{key: k, at: now, ids: append([]int64{}, whole.ids...), notes: append([]string{}, notes...)}
	keep := func(found []int64, neg bool) {
		in := make(map[int64]struct{}, len(found))
		for _, id := range found {
			in[id] = struct{}{}
		}
		l.ids = slices.DeleteFunc(l.ids, func(id int64) bool {
			_, ok := in[id]
			return ok == neg
		})
	}
	var tokens query.Query
	for _, t := range q.Terms {
		if t.Key != "" {
			tokens.Terms = append(tokens.Terms, t)
			continue
		}
		found, err := db.wordIDs(ctx, tx, t.Value)
		if err != nil {
			return orderedList{}, err
		}
		keep(found, t.Neg)
	}
	if len(tokens.Terms) > 0 {
		a := &args{}
		where, err := compileFilter(tokens, a, strings.Replace(statusSQL, "?", a.add(cantUpdateCutoff(now)), 1))
		if err != nil {
			return orderedList{}, err
		}
		found, err := selectIDs(ctx, tx, `SELECT r.id FROM repos r WHERE `+where, a.list)
		if err != nil {
			return orderedList{}, err
		}
		keep(found, false)
	}
	db.lists.put(l)
	return l, nil
}

// wordIDs returns the repos a plain word finds: in their name, description,
// topics or language, or in their README.
func (db *DB) wordIDs(ctx context.Context, tx *sql.Tx, word string) ([]int64, error) {
	fts := `"` + strings.ReplaceAll(word, `"`, `""`) + `"*`
	ids, err := selectIDs(ctx, tx, `SELECT rowid AS id FROM repos_fts WHERE repos_fts MATCH ?
		UNION ALL SELECT id FROM repos WHERE full_name LIKE ? ESCAPE '\'`, []any{fts, "%" + likeEscape(word) + "%"})
	if err != nil {
		return nil, err
	}
	in, err := db.readmeIDs(ctx, tx, word)
	return append(ids, in...), err
}

// sortedIDs returns the whole library in order.
func sortedIDs(ctx context.Context, tx *sql.Tx, sort Sort, now time.Time) ([]int64, error) {
	a := &args{}
	var order string
	switch sort {
	case SortName:
		order = `lower(r.full_name), r.id`
	case SortUpdated:
		order = `r.last_updated_at DESC NULLS LAST, lower(r.full_name), r.id`
	case SortSize:
		order = sizeExpr + ` DESC, r.id`
	case SortStatus:
		order = fmt.Sprintf(statusRankSQL, strings.Replace(statusSQL, "?", a.add(cantUpdateCutoff(now)), 1)) + `, lower(r.full_name), r.id`
	default:
		order = arrivedSQL + ` DESC NULLS LAST, r.id DESC`
	}
	return selectIDs(ctx, tx, `SELECT r.id FROM repos r WHERE r.removed_at IS NULL ORDER BY `+order, a.list)
}

// selectIDs runs a query for ids and returns them in its order. They come
// as one value: a row each takes the driver longer than finding them.
func selectIDs(ctx context.Context, tx *sql.Tx, q string, list []any) ([]int64, error) {
	var joined sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT group_concat(id) FROM (`+q+`)`, list...).Scan(&joined); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, strings.Count(joined.String, ",")+1)
	for s := range strings.SplitSeq(joined.String, ",") {
		if s == "" {
			continue
		}
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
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
