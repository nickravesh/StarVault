// Package index is the vault's local index: SQLite on the local disk
// (ADR-004), holding facts about sources and repos. Status is never stored;
// StatusSQL derives it in queries, mirroring domain.DeriveStatus.
//
// One connection writes and a small pool reads, in WAL mode, so the library
// stays fast while downloads record their results.
package index

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"starvault/core/domain"
)

//go:embed migrations/*.sql
var migrations embed.FS

// DB is an open index.
type DB struct {
	w *sql.DB // the single writer
	r *sql.DB // readers, with the README words attached

	readmes *sql.DB // the README words' writer (readmes.go)

	// OpenReader leaves w and readmes nil.

	lists listCache // recent orders of the library

	limits atomic.Pointer[domain.HistoryLimits] // SetLimits; nil for the defaults
}

// SetLimits sets the sizes at which new repos get only their current
// version, or wait for the user's OK. Repolicy applies them to repos that
// are already listed.
func (db *DB) SetLimits(l domain.HistoryLimits) { db.limits.Store(&l) }

func (db *DB) historyLimits() domain.HistoryLimits {
	if l := db.limits.Load(); l != nil {
		return l.OrDefault()
	}
	return domain.DefaultHistoryLimits()
}

// Open opens or creates the index at path and migrates it to the current
// schema. It refuses an index written by a newer StarVault, and one that's
// damaged (ErrCorrupt).
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + uriPath(path) + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_txlock=immediate"
	w, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	if err := migrate(w); err != nil {
		w.Close()
		if corrupt(err) {
			return nil, errors.Join(ErrCorrupt, err)
		}
		return nil, err
	}
	if err := quickCheck(w); err != nil {
		w.Close()
		if corrupt(err) && !errors.Is(err, ErrCorrupt) {
			return nil, errors.Join(ErrCorrupt, err)
		}
		return nil, err
	}
	words, err := openReadmes(context.Background(), w, path)
	if err != nil {
		w.Close()
		return nil, err
	}
	r := sql.OpenDB(reader{dsn: dsn + "&_pragma=query_only(1)", readmes: readmePath(path)})
	r.SetMaxOpenConns(4)
	return &DB{w: w, r: r, readmes: words}, nil
}

// Close closes the index.
func (db *DB) Close() error {
	var errs []error
	for _, c := range []*sql.DB{db.r, db.readmes, db.w} {
		if c != nil {
			errs = append(errs, c.Close())
		}
	}
	return errors.Join(errs...)
}

// ErrNewerFormat means the index was written by a newer StarVault.
var ErrNewerFormat = fmt.Errorf("index was written by a newer StarVault")

// SchemaVersion is the schema version this build writes.
func SchemaVersion() int {
	n, _ := migrationFiles()
	return len(n)
}

func migrationFiles() ([]string, error) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}

// migrate applies, in order and each in its own transaction, every
// migration newer than the index's user_version.
func migrate(db *sql.DB) error {
	names, err := migrationFiles()
	if err != nil {
		return err
	}
	var have int
	if err := db.QueryRow("PRAGMA user_version").Scan(&have); err != nil {
		return err
	}
	if have > len(names) {
		return ErrNewerFormat
	}
	for i := have; i < len(names); i++ {
		body, err := migrations.ReadFile(names[i])
		if err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", names[i], err)
		}
		if _, err := tx.Exec("PRAGMA user_version = " + strconv.Itoa(i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// timeLayout is fixed-width, so stored times compare correctly as strings.
const timeLayout = "2006-01-02T15:04:05.000000000Z"

func ts(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(timeLayout)
}

func parseTS(s sql.NullString) time.Time {
	if !s.Valid || s.String == "" {
		return time.Time{}
	}
	t, err := time.Parse(timeLayout, s.String)
	if err != nil {
		return time.Time{}
	}
	return t
}

// write runs fn in one write transaction and bumps the revision when fn
// reports a change. It returns the new revision.
func (db *DB) write(ctx context.Context, fn func(tx *sql.Tx) (changed bool, err error)) (int64, error) {
	tx, err := db.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	changed, err := fn(tx)
	if err != nil {
		return 0, err
	}
	var rev int64
	if changed {
		err = tx.QueryRowContext(ctx, `UPDATE meta SET value = CAST(value AS INTEGER) + 1 WHERE key = 'revision' RETURNING CAST(value AS INTEGER)`).Scan(&rev)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'revision'`).Scan(&rev)
	}
	if err != nil {
		return 0, err
	}
	return rev, tx.Commit()
}

// Revision is the index's change counter. It only grows, and persists across
// launches.
func (db *DB) Revision(ctx context.Context) (int64, error) {
	var rev int64
	err := db.r.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'revision'`).Scan(&rev)
	return rev, err
}

// likeEscape escapes s for use in a LIKE pattern with ESCAPE '\'.
func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// Meta returns a value from the meta table, or "" if it isn't set.
func (db *DB) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := db.r.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta stores a value in the meta table. It doesn't change the revision.
func (db *DB) SetMeta(ctx context.Context, key, value string) error {
	_, err := db.write(ctx, func(tx *sql.Tx) (bool, error) {
		_, err := tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
		return false, err
	})
	return err
}
