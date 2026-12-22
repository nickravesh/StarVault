package index

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"time"
)

// ErrOlderFormat means the index was last opened by an older StarVault, and
// a reader can't bring it up to date.
var ErrOlderFormat = errors.New("index was written by an older StarVault")

// OpenReader opens the index at path for reading only, whether StarVault is
// running or not (the command line). It creates and changes nothing, so an
// index in another format is refused rather than migrated.
func OpenReader(path string) (*DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	const readOnly = "?mode=ro&_pragma=busy_timeout(10000)"
	dsn := "file:" + uriPath(path) + readOnly
	r := sql.OpenDB(reader{dsn: dsn, readmes: readableReadmes(path, dsn)})
	r.SetMaxOpenConns(2)
	db := &DB{r: r}
	names, err := migrationFiles()
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	var have int
	err = r.QueryRow("PRAGMA user_version").Scan(&have)
	switch {
	case corrupt(err):
		err = errors.Join(ErrCorrupt, err)
	case err == nil && have > len(names):
		err = ErrNewerFormat
	case err == nil && have < len(names):
		err = ErrOlderFormat
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// readableReadmes is the address to attach the README words at, or "" when
// there are none for this index: Find then goes on without them.
func readableReadmes(path, indexDSN string) string {
	file := readmePath(path)
	if _, err := os.Stat(file); err != nil {
		return ""
	}
	one := func(dsn, q string) (s string) {
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			return ""
		}
		defer db.Close()
		_ = db.QueryRow(q).Scan(&s)
		return s
	}
	attach := "file:" + uriPath(file) + "?mode=ro"
	uid := one(indexDSN, `SELECT value FROM meta WHERE key = 'uid'`)
	if uid == "" || uid != one(attach+"&_pragma=busy_timeout(10000)", `SELECT uid FROM owner`) {
		return ""
	}
	return attach
}

// uriPath writes a file path so that it can be part of an SQLite URI.
func uriPath(path string) string {
	return strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)
}

// NamedRepo is a repo found by a name.
type NamedRepo struct {
	ID       int64
	FullName string
}

// Named returns the library's repos with a name: "owner/repo", or only
// "repo". A name a repo had before it was renamed on GitHub counts when no
// repo has it now, so scripts survive renames.
func (db *DB) Named(ctx context.Context, name string) ([]NamedRepo, error) {
	name = strings.ToLower(name)
	part := func(col string) string {
		if strings.Contains(name, "/") {
			return "lower(" + col + ")"
		}
		return "lower(substr(" + col + ", instr(" + col + ", '/') + 1))"
	}
	for _, q := range []string{
		`SELECT id, full_name FROM repos WHERE removed_at IS NULL AND ` + part("full_name") + ` = ?1 ORDER BY 2`,
		`SELECT id, full_name FROM repos WHERE removed_at IS NULL AND (` + part("previous_name") + ` = ?1
			OR id IN (SELECT repo_id FROM activity WHERE kind = 'renamed' AND ` + part("json_extract(data_json, '$.from')") + ` = ?1)) ORDER BY 2`,
	} {
		rows, err := db.r.QueryContext(ctx, q, name)
		if err != nil {
			return nil, err
		}
		var out []NamedRepo
		for rows.Next() {
			var r NamedRepo
			if err := rows.Scan(&r.ID, &r.FullName); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, r)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil || len(out) > 0 {
			return out, err
		}
	}
	return nil, nil
}

// All returns every repo a Find query matches, in order, with the notes
// about what in the query wasn't understood.
func (db *DB) All(ctx context.Context, query string, sort Sort, now time.Time) ([]RepoRow, []string, error) {
	const size = 1000
	for try := 0; ; try++ {
		rows := []RepoRow{}
		var first Page
		same := true
		for {
			p, err := db.ListRepos(ctx, ListRequest{Query: query, Sort: sort, Offset: len(rows), Limit: size}, now)
			if err != nil {
				return nil, nil, err
			}
			if len(rows) == 0 {
				first = p
			}
			same = same && p.Revision == first.Revision
			rows = append(rows, p.Rows...)
			if len(p.Rows) < size {
				break
			}
		}
		// The library changed between two pages: read it again, a few times.
		if same || try == 4 {
			return rows, first.Notes, nil
		}
	}
}
