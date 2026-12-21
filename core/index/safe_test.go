package index

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"starvault/core/domain"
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

// A snapshot is a complete copy that opens as an index; a damaged file is
// reported as ErrCorrupt.
func TestSnapshotAndCorrupt(t *testing.T) {
	db := openTest(t)
	now := time.Now().UTC()
	src, err := db.EnsureStarSource(ctx, 7, "maya-dev", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{{ID: 1, FullName: "a/b", SizeKB: 5, StarredAt: now}}, now); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "index-snapshot.db")
	if err := db.Snapshot(ctx, dest); err != nil {
		t.Fatal(err)
	}
	if err := db.Snapshot(ctx, dest); err != nil {
		t.Fatalf("a second snapshot replaces the first: %v", err)
	}
	cp, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	if err := cp.AfterImport(ctx); err != nil {
		t.Fatal(err)
	}
	if c, err := cp.Counts(ctx, now); err != nil || c.Total != 1 {
		t.Fatalf("snapshot counts %+v %v", c, err)
	}

	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, bytes.Repeat([]byte("not sqlite "), 500), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bad); !errors.Is(err, ErrCorrupt) {
		t.Errorf("a damaged index: %v", err)
	}
}

// Adopt adds a copy the index doesn't know, with its stars, and takes newer
// facts from a sidecar for one it does.
func TestAdoptFoundCopies(t *testing.T) {
	db := openTest(t)
	now := time.Now().UTC()
	if _, err := db.EnsureStarSource(ctx, 7, "maya-dev", now); err != nil {
		t.Fatal(err)
	}
	left := now.Add(-time.Hour)
	added, _, err := db.Adopt(ctx, FoundCopy{GitHubID: 9, FullName: "o/gone", History: domain.HistoryFull, Folder: "o/gone",
		KeptAt: now.Add(-48 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour), Head: "abc",
		Stars: []Star{{Login: "maya-dev", StarredAt: now.Add(-72 * time.Hour), LeftAt: left}}}, now)
	if err != nil || !added {
		t.Fatalf("adopt: %v %v", added, err)
	}
	page, err := db.ListRepos(ctx, ListRequest{Query: "is:unstarred", Limit: 10}, now)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].FullName != "o/gone" {
		t.Fatalf("adopted as no longer starred: %+v %v", page.Rows, err)
	}
	if c, _ := db.Counts(ctx, now); c.ByStatus[domain.StatusSafe] != 1 {
		t.Errorf("an adopted copy is kept: %+v", c.ByStatus)
	}
	// Newer facts win; older ones don't.
	if _, ch, _ := db.Adopt(ctx, FoundCopy{GitHubID: 9, History: domain.HistoryCurrent, UpdatedAt: now.Add(-3 * time.Hour)}, now); ch {
		t.Error("an older sidecar changed the index")
	}
	if added, ch, _ := db.Adopt(ctx, FoundCopy{GitHubID: 9, History: domain.HistoryCurrent, UpdatedAt: now.Add(-time.Minute), Head: "def"}, now); !ch || added {
		t.Error("a newer sidecar didn't change the index")
	}
	// A copy found in the Removed area is added as removed.
	if _, _, err := db.Adopt(ctx, FoundCopy{GitHubID: 10, FullName: "o/old", Folder: "o/old", Removed: true, RemovedAt: now}, now); err != nil {
		t.Fatal(err)
	}
	if rs, _ := db.RemovedRepos(ctx, nil); len(rs) != 1 || rs[0].FullName != "o/old" || !rs[0].Kept {
		t.Errorf("removed: %+v", rs)
	}
}
