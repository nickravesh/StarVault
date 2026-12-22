package index

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"starvault/core/domain"
)

// A phase 3 index migrates to phase 4 and keeps its data: its one star
// list, its repos, a removal and an unfinished opened version.
func TestMigrateFromPhase3(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	var stmts []string
	for _, name := range []string{"migrations/0001_init.sql", "migrations/0002_living.sql", "migrations/0003_safe.sql"} {
		body, _ := migrations.ReadFile(name)
		stmts = append(stmts, string(body))
	}
	const day = `'2026-12-01T00:00:00.000000000Z'`
	stmts = append(stmts, `PRAGMA user_version = 3`,
		`INSERT INTO sources (kind, github_user_id, login, created_at, complete_listings) VALUES ('stars', 7, 'maya-dev', `+day+`, 4)`,
		`INSERT INTO repos (github_id, full_name, folder, history, first_seen_at, last_updated_at, preserved_count)
			VALUES (100, 'o/kept', 'o/kept', 'full', `+day+`, `+day+`, 1)`,
		`INSERT INTO repos (github_id, full_name, folder, history, first_seen_at, last_updated_at, removed_at, removed_reason)
			VALUES (101, 'o/gone', 'o/gone', 'full', `+day+`, `+day+`, `+day+`, 'user')`,
		`INSERT INTO memberships (source_id, repo_id, starred_at) VALUES (1, 1, `+day+`), (1, 2, `+day+`)`,
		`INSERT INTO preserved_versions (repo_id, kind, original_ref, preserved_ref, commit_id, preserved_at)
			VALUES (1, 'rewritten', 'refs/heads/main', 'refs/starvault/preserved/rewritten/x', 'abc', `+day+`)`)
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
	srcs, err := db.Sources(ctx)
	if err != nil || len(srcs) != 1 || srcs[0].Login != "maya-dev" || srcs[0].CompleteListings != 4 {
		t.Fatalf("sources: %+v %v", srcs, err)
	}
	c, err := db.Counts(ctx, now)
	if err != nil || c.Total != 1 || c.Removed != 1 || c.BySource[srcs[0].ID] != 1 || c.Unfollowed != 0 {
		t.Errorf("counts: %+v %v", c, err)
	}
	r, err := db.Repo(ctx, 1, now)
	if err != nil || len(r.Preserved) != 1 || fmt.Sprint(r.Sources) != "[stars:maya-dev]" {
		t.Errorf("repo: %+v %v", r, err)
	}
	// There's one "Added by you", however often it's asked for.
	a, err := db.EnsureAddedSource(ctx, now)
	if err != nil || a.Kind != domain.SourceAdded {
		t.Fatalf("added source: %+v %v", a, err)
	}
	if b, err := db.EnsureAddedSource(ctx, now); err != nil || b.ID != a.ID {
		t.Errorf("a second added source: %+v %v", b, err)
	}
}

func find(t *testing.T, db *DB, q string) []string {
	t.Helper()
	p, err := db.ListRepos(ctx, ListRequest{Query: q, Sort: SortName}, now)
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	return names(p)
}

func wantFind(t *testing.T, db *DB, q string, want ...string) {
	t.Helper()
	if got := find(t, db, q); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%q: got %v, want %v", q, got, want)
	}
}

// Stopping a profile leaves its repos in the library, says where they came
// from, and keeps its star list out of every question about now.
func TestStopFollowing(t *testing.T) {
	db := openTest(t)
	maya := seedLibrary(t, db) // maya: all three; sam: fastjson
	srcs, _ := db.Sources(ctx)
	sam := srcs[1]
	only := repo(20, "kept/alone", 10)
	only.StarredAt = now.Add(time.Hour)
	if _, _, err := db.UpsertStars(ctx, sam.ID, []domain.UpstreamRepo{only, repo(21, "kept/pending", 10)}, now); err != nil {
		t.Fatal(err)
	}
	id := func(name string) int64 {
		var id int64
		if err := db.r.QueryRow(`SELECT id FROM repos WHERE full_name = ?`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	alone, pending := id("kept/alone"), id("kept/pending")
	if _, err := db.w.Exec(`UPDATE repos SET folder = 'kept/alone', last_updated_at = ? WHERE id = ?`, ts(now), alone); err != nil {
		t.Fatal(err)
	}
	kept, waiting, err := db.OnlyFrom(ctx, sam.ID)
	if err != nil || fmt.Sprint(kept, waiting) != fmt.Sprint([]int64{alone}, []int64{pending}) {
		t.Fatalf("only from sam: %v %v %v", kept, waiting, err)
	}

	if _, err := db.StopSource(ctx, sam.ID, now); err != nil {
		t.Fatal(err)
	}
	wantFind(t, db, "is:unfollowed", "kept/alone", "kept/pending")
	wantFind(t, db, "is:unstarred")
	wantFind(t, db, "from:@sam-ops")
	wantFind(t, db, "starred:>=2026-12-10") // sam's star doesn't count any more
	r, _ := db.Repo(ctx, alone, now)
	if fmt.Sprint(r.Sources) != "[stopped:sam-ops]" || !r.Unfollowed || !r.StarredAt.IsZero() {
		t.Errorf("kept/alone: %v unfollowed %v starred %v", r.Sources, r.Unfollowed, r.StarredAt)
	}
	r, _ = db.Repo(ctx, id("toolsmith/fastjson"), now)
	if fmt.Sprint(r.Sources) != "[stars:maya-dev stopped:sam-ops]" || r.Unfollowed {
		t.Errorf("fastjson is still followed through maya: %v %v", r.Sources, r.Unfollowed)
	}
	c, _ := db.Counts(ctx, now)
	if c.Unfollowed != 2 || c.BySource[maya.ID] != 3 || c.BySource[sam.ID] != 0 {
		t.Errorf("counts: %+v", c)
	}

	// A reading that was under way adds nothing after the stop.
	if _, _, err := db.UpsertStars(ctx, sam.ID, []domain.UpstreamRepo{repo(30, "late/one", 1)}, now); !errors.Is(err, ErrSourceStopped) {
		t.Errorf("a late page: %v", err)
	}
	wantFind(t, db, "late")

	// Repos without a copy are forgotten; those with one, or with another
	// source, stay whatever is asked.
	if _, err := db.Forget(ctx, []int64{alone, pending, id("toolsmith/fastjson")}); err != nil {
		t.Fatal(err)
	}
	wantFind(t, db, "", "acme/monorepo", "charmbracelet/bubbletea", "kept/alone", "toolsmith/fastjson")

	// Following again starts the star list from the beginning.
	if _, err := db.w.Exec(`UPDATE sources SET complete_listings = 5, pages = 3 WHERE id = ?`, sam.ID); err != nil {
		t.Fatal(err)
	}
	again, err := db.EnsureStarSource(ctx, 2, "sam-operations", now)
	if err != nil || again.ID != sam.ID || again.Login != "sam-operations" || again.CompleteListings != 0 || again.Pages != 0 {
		t.Errorf("followed again: %+v %v", again, err)
	}
	wantFind(t, db, "from:@sam-operations", "kept/alone", "toolsmith/fastjson")
	wantFind(t, db, "is:unfollowed")
	// Following a profile that's already followed changes nothing.
	if _, err := db.w.Exec(`UPDATE sources SET complete_listings = 5 WHERE id = ?`, sam.ID); err != nil {
		t.Fatal(err)
	}
	if s, _ := db.EnsureStarSource(ctx, 2, "sam-ops", now); s.CompleteListings != 5 {
		t.Errorf("already followed: %+v", s)
	}
}

// A copy's sidecar says who starred the repo and whether it was added by
// hand, and an index built from sidecars alone knows both again, for a
// profile no longer followed too.
func TestSourcesSurviveRebuild(t *testing.T) {
	db := openTest(t)
	sam, _ := db.EnsureStarSource(ctx, 2, "sam-ops", now)
	added, _ := db.EnsureAddedSource(ctx, now)
	if _, _, err := db.UpsertStars(ctx, sam.ID, []domain.UpstreamRepo{repo(20, "o/both", 10)}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.w.Exec(`INSERT INTO memberships (source_id, repo_id, starred_at) VALUES (?, 1, ?)`, added.ID, ts(now)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StopSource(ctx, sam.ID, now); err != nil {
		t.Fatal(err)
	}
	stars, err := db.StarsOf(ctx, 1)
	if err != nil || len(stars) != 2 || stars[0].Login != "sam-ops" || stars[0].Added || !stars[1].Added || !stars[1].StarredAt.Equal(now) {
		t.Fatalf("stars: %+v %v", stars, err)
	}

	fresh := openTest(t)
	if err := fresh.EnsureStoppedSource(ctx, 2, "sam-ops", now); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.EnsureAddedSource(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fresh.Adopt(ctx, FoundCopy{GitHubID: 20, FullName: "o/both", History: domain.HistoryFull, Folder: "o/both",
		KeptAt: now, UpdatedAt: now, Stars: stars}, now); err != nil {
		t.Fatal(err)
	}
	r, err := fresh.Repo(ctx, 1, now)
	if err != nil || fmt.Sprint(r.Sources) != "[added stopped:sam-ops]" || r.Unfollowed {
		t.Errorf("rebuilt: %v unfollowed %v %v", r.Sources, r.Unfollowed, err)
	}
	wantFind(t, fresh, "from:added", "o/both")
}
