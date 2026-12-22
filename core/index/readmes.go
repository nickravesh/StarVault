package index

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"modernc.org/sqlite"
)

// README text for Find is kept in its own file beside the index. It would
// make the index, and the copy of it in every vault, many times larger, and
// it can always be read again from the folders. Only which words each README
// has is stored, not the text.

// readmeWord is the shortest word looked for in READMEs. Shorter ones are in
// nearly all of them.
const readmeWord = 3

const readmeSchema = `
CREATE TABLE owner (uid TEXT NOT NULL) STRICT;
CREATE TABLE readmes (repo_id INTEGER PRIMARY KEY, head TEXT NOT NULL) STRICT;
CREATE VIRTUAL TABLE readme_fts USING fts5 (
  text, content = '', contentless_delete = 1, detail = none,
  tokenize = 'unicode61 remove_diacritics 2'
);`

func readmePath(indexPath string) string {
	return filepath.Join(filepath.Dir(indexPath), "readme.db")
}

// openReadmes opens the README words that belong to an index. Ones that
// belong to another (it was rebuilt, and its repos have new ids), or that
// can't be read, are started again.
func openReadmes(ctx context.Context, w *sql.DB, indexPath string) (*sql.DB, error) {
	var uid string
	err := w.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'uid'`).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		b := make([]byte, 16)
		rand.Read(b)
		uid = hex.EncodeToString(b)
		_, err = w.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('uid', ?)`, uid)
	}
	if err != nil {
		return nil, err
	}
	path := readmePath(indexPath)
	open := func() (*sql.DB, string, error) {
		db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate")
		if err != nil {
			return nil, "", err
		}
		db.SetMaxOpenConns(1)
		var owner string
		err = db.QueryRowContext(ctx, `SELECT uid FROM owner`).Scan(&owner)
		return db, owner, err
	}
	db, owner, err := open()
	if err == nil && owner == uid {
		return db, nil
	}
	if db != nil {
		db.Close()
	}
	if err := ForgetReadmes(indexPath); err != nil {
		return nil, err
	}
	db, _, _ = open() // there's no owner yet
	if db == nil {
		return nil, errors.New("can't create " + path)
	}
	if _, err := db.ExecContext(ctx, readmeSchema+`INSERT INTO owner (uid) VALUES ('`+uid+`');`); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// reader opens connections that read the index with the README words
// attached, unless readmes is "".
type reader struct {
	dsn, readmes string
}

func (r reader) Driver() driver.Driver { return &sqlite.Driver{} }

func (r reader) Connect(ctx context.Context) (driver.Conn, error) {
	c, err := r.Driver().Open(r.dsn)
	if err != nil {
		return nil, err
	}
	if r.readmes == "" {
		return c, nil
	}
	ex, ok := c.(driver.ExecerContext)
	if !ok {
		c.Close()
		return nil, errors.New("the SQLite driver can't run statements on a new connection")
	}
	if _, err := ex.ExecContext(ctx, `ATTACH DATABASE ? AS words`, []driver.NamedValue{{Ordinal: 1, Value: r.readmes}}); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// readmeMatch is the FTS5 query for a word somebody types, or "" if it has
// too few letters to look for in READMEs: "c++" would find every word that
// starts with c.
func readmeMatch(word string) string {
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }
	n := 0
	for _, r := range word {
		if letter(r) {
			n++
		}
	}
	if n < readmeWord {
		return ""
	}
	// Divided where the tokenizer divides text: only words can be looked for,
	// because their positions aren't stored.
	parts := strings.FieldsFunc(word, func(r rune) bool {
		accent := r >= 0x300 && r <= 0x331
		return !letter(r) && !accent
	})
	return `"` + strings.Join(parts, `" "`) + `"*`
}

// readmeIDs returns the repos whose README has a word that starts with this
// one. READMEs are an extra: when their words can't be read, Find goes on
// without them, and a damaged file is started again at the next launch.
func (db *DB) readmeIDs(ctx context.Context, tx *sql.Tx, word string) ([]int64, error) {
	match := readmeMatch(word)
	if match == "" {
		return nil, nil
	}
	ids, err := selectIDs(ctx, tx, `SELECT rowid AS id FROM words.readme_fts WHERE readme_fts MATCH ?`, []any{match})
	if err != nil && ctx.Err() == nil {
		db.disownReadmes(err)
		return nil, nil
	}
	return ids, err
}

// disownReadmes has openReadmes start again if the file is damaged.
func (db *DB) disownReadmes(err error) {
	if corrupt(err) && db.readmes != nil {
		_, _ = db.readmes.Exec(`UPDATE owner SET uid = ''`)
	}
}

// Readme is a README whose words are to be stored.
type Readme struct {
	RepoID int64
	Folder string
	Head   string // the commit in the folder
	Text   string
}

// ReadmesDue returns up to limit kept repos whose README hasn't been read
// since their folder last changed.
func (db *DB) ReadmesDue(ctx context.Context, limit int) ([]Readme, error) {
	rows, err := db.r.QueryContext(ctx, `
		SELECT r.id, r.folder, r.folder_head FROM repos r LEFT JOIN words.readmes w ON w.repo_id = r.id
		WHERE r.last_updated_at IS NOT NULL AND r.folder IS NOT NULL AND r.removed_at IS NULL
			AND (w.repo_id IS NULL OR w.head != r.folder_head)
		ORDER BY r.last_updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Readme
	for rows.Next() {
		var d Readme
		if err := rows.Scan(&d.RepoID, &d.Folder, &d.Head); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetReadmes stores READMEs' words, so that Find finds them, and forgets
// those of repos that are no longer kept. It returns the new revision, or 0
// if nothing Find could show has changed.
func (db *DB) SetReadmes(ctx context.Context, docs []Readme) (int64, error) {
	rows, err := db.r.QueryContext(ctx, `SELECT repo_id FROM words.readmes WHERE repo_id NOT IN
		(SELECT id FROM repos WHERE folder IS NOT NULL AND removed_at IS NULL)`)
	if err != nil {
		return 0, err
	}
	gone, err := scanIDs(rows)
	if err != nil {
		return 0, err
	}
	changed, err := db.storeReadmes(ctx, docs, gone)
	if err != nil {
		db.disownReadmes(err)
		return 0, err
	}
	if !changed {
		return 0, nil
	}
	return db.write(ctx, func(*sql.Tx) (bool, error) { return true, nil })
}

func (db *DB) storeReadmes(ctx context.Context, docs []Readme, gone []int64) (changed bool, err error) {
	tx, err := db.readmes.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	forget := func(id int64) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM readme_fts WHERE rowid = ?`, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = changed || n > 0
		_, err = tx.ExecContext(ctx, `DELETE FROM readmes WHERE repo_id = ?`, id)
		return err
	}
	for _, id := range gone {
		if err := forget(id); err != nil {
			return false, err
		}
	}
	for _, d := range docs {
		if err := forget(d.RepoID); err != nil {
			return false, err
		}
		if d.Text != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO readme_fts (rowid, text) VALUES (?, ?)`, d.RepoID, d.Text); err != nil {
				return false, err
			}
			changed = true
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO readmes (repo_id, head) VALUES (?, ?)`, d.RepoID, d.Head); err != nil {
			return false, err
		}
	}
	return changed, tx.Commit()
}

// ForgetReadmes removes the README words beside an index that isn't there
// any more: a new index numbers its repos afresh.
func ForgetReadmes(indexPath string) error {
	path := readmePath(indexPath)
	for _, side := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + side); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
