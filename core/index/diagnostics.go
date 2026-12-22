package index

import (
	"context"
	"database/sql"
)

// Diagnostics are the index's numbers for a problem report. Only Names and
// Logins say what is in the library.
type Diagnostics struct {
	Schema   int
	Holds    map[string]int // repos waiting, by reason
	Problems map[string]int // repos with a problem, by code
	Folders  map[string]int // copies, by the state of their folder
	History  map[string]int // copies, by history
	// Removed repos still in the vault, preserved versions and those that
	// are open in a folder of their own.
	Removed, Preserved, Opened int
	Names, Logins              []string
}

// Diagnostics counts what a problem report needs.
func (db *DB) Diagnostics(ctx context.Context) (Diagnostics, error) {
	d := Diagnostics{}
	tx, err := db.r.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&d.Schema); err != nil {
		return d, err
	}
	for _, g := range []struct {
		to  *map[string]int
		sql string
	}{
		{&d.Holds, `SELECT hold, COUNT(*) FROM repos WHERE hold <> '' AND removed_at IS NULL GROUP BY 1`},
		{&d.Problems, `SELECT problem_code, COUNT(*) FROM repos WHERE problem_code <> '' AND removed_at IS NULL GROUP BY 1`},
		{&d.Folders, `SELECT folder_state, COUNT(*) FROM repos WHERE folder_state <> '' AND removed_at IS NULL GROUP BY 1`},
		{&d.History, `SELECT history, COUNT(*) FROM repos WHERE last_updated_at IS NOT NULL AND removed_at IS NULL GROUP BY 1`},
	} {
		m := map[string]int{}
		*g.to = m
		rows, err := tx.QueryContext(ctx, g.sql)
		if err != nil {
			return d, err
		}
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				rows.Close()
				return d, err
			}
			m[k] = n
		}
		if err := rows.Close(); err != nil {
			return d, err
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM repos WHERE removed_at IS NOT NULL AND purged_at IS NULL),
		(SELECT COUNT(*) FROM preserved_versions),
		(SELECT COUNT(*) FROM preserved_versions WHERE opened_path <> '')`).Scan(&d.Removed, &d.Preserved, &d.Opened)
	if err != nil {
		return d, err
	}
	// Removed repos and old names too: the log may be about them.
	for _, l := range []struct {
		to  *[]string
		sql string
	}{
		{&d.Names, `SELECT full_name FROM repos UNION SELECT folder FROM repos WHERE folder IS NOT NULL UNION SELECT previous_name FROM repos WHERE previous_name <> ''`},
		{&d.Logins, `SELECT login FROM sources WHERE login <> ''`},
	} {
		rows, err := tx.QueryContext(ctx, l.sql)
		if err != nil {
			return d, err
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				rows.Close()
				return d, err
			}
			*l.to = append(*l.to, s)
		}
		if err := rows.Close(); err != nil {
			return d, err
		}
	}
	return d, nil
}
