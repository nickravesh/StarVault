package index

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// A phase 2 index migrates to phase 3 and keeps its data. Kept copies get
// their first verification spread over the month and their first repack
// over the week.
func TestMigrateFromPhase2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	var stmts []string
	for _, name := range []string{"migrations/0001_init.sql", "migrations/0002_living.sql"} {
		body, _ := migrations.ReadFile(name)
		stmts = append(stmts, string(body))
	}
	stmts = append(stmts, `PRAGMA user_version = 2`,
		`INSERT INTO sources (kind, github_user_id, login, created_at) VALUES ('stars', 7, 'maya-dev', '2026-12-01T00:00:00.000000000Z')`,
		`INSERT INTO repos (github_id, full_name, folder, history, first_seen_at, last_updated_at, preserved_count, hold, allowed)
			VALUES (100, 'o/kept', 'o/kept', 'full', '2026-12-01T00:00:00.000000000Z', '2026-12-01T00:00:00.000000000Z', 2, 'runaway', 'full')`,
		`INSERT INTO repos (github_id, full_name, history, hold, first_seen_at) VALUES (101, 'o/big', 'current', 'size', '2026-12-01T00:00:00.000000000Z')`,
		`INSERT INTO memberships (source_id, repo_id, starred_at) VALUES (1, 1, '2026-11-01T00:00:00.000000000Z'), (1, 2, '2026-11-02T00:00:00.000000000Z')`,
		`INSERT INTO preserved_versions (repo_id, kind, original_ref, preserved_ref, commit_id, preserved_at)
			VALUES (1, 'rewritten', 'refs/heads/main', 'refs/starvault/preserved/rewritten/x', 'abc', '2026-12-02T00:00:00.000000000Z')`,
	)
	for _, q := range stmts {
		if _, err := raw.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.ListRepos(ctx, ListRequest{Sort: SortName}, now)
	if err != nil || p.Total != 2 {
		t.Fatalf("repos %+v %v", p, err)
	}
	d, err := db.Repo(ctx, 1, now)
	if err != nil || d.Folder != "o/kept" || len(d.Preserved) != 1 || d.Status != "safe" {
		t.Fatalf("kept repo %+v %v", d, err)
	}
	if big, err := db.Repo(ctx, 2, now); err != nil || big.Status != "needsOK" {
		t.Fatalf("held repo %+v %v", big, err)
	}
	var verify, repack sql.NullString
	var reason string
	if err := db.r.QueryRow(`SELECT next_verify_at, next_repack_at, removed_reason FROM repos WHERE id = 1`).Scan(&verify, &repack, &reason); err != nil {
		t.Fatal(err)
	}
	soon := time.Now().Add(-time.Minute)
	if v := parseTS(verify); v.Before(soon) || v.After(time.Now().Add(31*24*time.Hour)) {
		t.Errorf("first verification should be spread over the month: %v", v)
	}
	if r := parseTS(repack); r.Before(soon) || r.After(time.Now().Add(8*24*time.Hour)) {
		t.Errorf("first repack should be spread over the week: %v", r)
	}
	if reason != "" {
		t.Errorf("removed_reason = %q", reason)
	}
	if err := db.r.QueryRow(`SELECT next_verify_at FROM repos WHERE id = 2`).Scan(&verify); err != nil || verify.Valid {
		t.Errorf("a repo with no copy has nothing to verify: %v %v", verify, err)
	}
	var moves int
	if err := db.r.QueryRow(`SELECT COUNT(*) FROM vault_move`).Scan(&moves); err != nil || moves != 0 {
		t.Errorf("vault_move: %d %v", moves, err)
	}
}
