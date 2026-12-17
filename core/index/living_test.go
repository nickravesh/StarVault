package index

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"starvault/core/domain"
)

// A phase 1 index migrates to phase 2 and keeps its data.
func TestMigrateFromPhase1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := migrations.ReadFile("migrations/0001_init.sql")
	for _, q := range []string{string(body), `PRAGMA user_version = 1`,
		`INSERT INTO sources (kind, github_user_id, login, page_etags_json, created_at) VALUES ('stars', 7, 'maya-dev', '{"1":"W/\"x\""}', '2026-12-01T00:00:00.000000000Z')`,
		`INSERT INTO repos (github_id, full_name, folder, history, first_seen_at, last_updated_at, upstream_pushed_at, pushed_at_seen)
			VALUES (100, 'o/kept', 'o/kept', 'full', '2026-12-01T00:00:00.000000000Z', '2026-12-01T00:00:00.000000000Z',
			'2026-11-01T00:00:00.000000000Z', '2026-11-01T00:00:00.000000000Z')`,
		`INSERT INTO repos (github_id, full_name, history, first_seen_at) VALUES (101, 'o/waiting', 'full', '2026-12-01T00:00:00.000000000Z')`,
		`INSERT INTO memberships (source_id, repo_id, starred_at) VALUES (1, 1, '2026-11-01T00:00:00.000000000Z'), (1, 2, '2026-11-02T00:00:00.000000000Z')`,
		`INSERT INTO activity (at, kind, source_id) VALUES ('2026-12-01T00:00:00.000000000Z', 'vaultCreated', 1)`,
	} {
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
	if err != nil || len(srcs) != 1 || srcs[0].Login != "maya-dev" || srcs[0].Cursor != 2 {
		t.Fatalf("sources %+v %v", srcs, err)
	}
	p, err := db.ListRepos(ctx, ListRequest{Sort: SortName}, now)
	if err != nil || p.Total != 2 {
		t.Fatalf("repos %+v %v", p, err)
	}
	d, err := db.Repo(ctx, 1, now)
	if err != nil || d.Folder != "o/kept" || d.NextCheckAt.IsZero() || d.FolderState != "" || d.Preserved == nil {
		t.Fatalf("kept repo %+v %v", d, err)
	}
	if d.NextCheckAt.Before(time.Now().Add(-time.Minute)) || d.NextCheckAt.After(time.Now().Add(25*time.Hour)) {
		t.Errorf("first check should be spread over the next day: %v", d.NextCheckAt)
	}
	a, err := db.Activity(ctx, 0, 10)
	if err != nil || len(a.Entries) != 1 || a.Entries[0].SourceLogin != "maya-dev" {
		t.Fatalf("activity %+v %v", a, err)
	}
	var n int
	if err := db.r.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('sources') WHERE name = 'page_etags_json'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("page_etags_json should be gone: %d %v", n, err)
	}
}

func members(t *testing.T, db *DB, sourceID int64) map[int64]int {
	t.Helper()
	rows, err := db.r.Query(`SELECT repo_id, absent_listings FROM memberships WHERE source_id = ? AND left_at IS NULL`, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		rows.Scan(&id, &n)
		out[id] = n
	}
	return out
}

func TestDisappearanceRules(t *testing.T) {
	db := openTest(t)
	src, _ := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	var page []domain.UpstreamRepo
	for i := 1; i <= 40; i++ {
		page = append(page, repo(int64(i), fmt.Sprintf("o/r%d", i), 10))
	}
	db.UpsertStars(ctx, src.ID, page, now)
	ids := func(skip ...int64) []int64 {
		var out []int64
	next:
		for i := int64(1); i <= 40; i++ {
			for _, s := range skip {
				if s == i {
					continue next
				}
			}
			out = append(out, i)
		}
		return out
	}
	breaker := func(absent, members int) bool { return absent >= 5 && (absent*20 > members || absent > 50) }

	// One listing without repo 3: absent once, nothing to check yet.
	out, _, err := db.ApplyCompleteListing(ctx, src.ID, ids(3), now, breaker)
	if err != nil || out.Suspect || len(out.Absent) != 1 || len(out.ToCheck) != 0 {
		t.Fatalf("first absence: %+v %v", out, err)
	}
	if members(t, db, src.ID)[3] != 1 {
		t.Fatal("absent_listings should be 1")
	}
	// Seen again: the count resets.
	db.UpsertStars(ctx, src.ID, page[2:3], now)
	if members(t, db, src.ID)[3] != 0 {
		t.Fatal("being listed resets absence")
	}
	// Two complete listings in a row without it: checked by id.
	db.ApplyCompleteListing(ctx, src.ID, ids(3), now, breaker)
	out, _, _ = db.ApplyCompleteListing(ctx, src.ID, ids(3), now, breaker)
	if fmt.Sprint(out.ToCheck) != "[3]" {
		t.Fatalf("to check: %+v", out)
	}
	probes, _ := db.DueProbes(ctx, 10, now)
	if len(probes) != 1 || probes[0].Reason != "absent" || probes[0].GitHubID != 3 {
		t.Fatalf("probes %+v", probes)
	}
	// The circuit breaker: six vanish at once out of 40 (15%) changes nothing.
	out, _, _ = db.ApplyCompleteListing(ctx, src.ID, ids(3, 10, 11, 12, 13, 14), now, breaker)
	if !out.Suspect || members(t, db, src.ID)[10] != 0 {
		t.Fatalf("breaker should trip and change nothing: %+v", out)
	}
	// 200 from /repositories/{id}: unstarred, kept.
	po, _, err := db.ProbePresent(ctx, 3, domain.UpstreamRepo{ID: 3, FullName: "o/r3"}, now)
	if err != nil || fmt.Sprint(po.Unstarred) != fmt.Sprint([]int64{src.ID}) || po.Back || po.Renamed != nil {
		t.Fatalf("unstarred %+v %v", po, err)
	}
	p, _ := db.ListRepos(ctx, ListRequest{Query: "is:unstarred"}, now)
	if p.Total != 1 || !p.Rows[0].Unstarred {
		t.Fatalf("is:unstarred %+v", p)
	}
	c, _ := db.Counts(ctx, now)
	if c.Unstarred != 1 {
		t.Errorf("unstarred count %d", c.Unstarred)
	}
	// Re-starring reopens the membership.
	res, _, _ := db.UpsertStars(ctx, src.ID, page[2:3], now)
	if fmt.Sprint(res.Restarred) != "[3]" {
		t.Errorf("restarred %+v", res)
	}
}

func TestGoneAndBack(t *testing.T) {
	db := openTest(t)
	src, _ := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{repo(1, "o/a", 10), repo(2, "o/b", 10)}, now)
	db.FinishDownload(ctx, 1, CopyFacts{Folder: "o/a", History: domain.HistoryFull}, now)
	db.ScheduleProbe(ctx, 1, "git", now)

	// The first 404 is a suspicion; another an hour later confirms it.
	gone, _, err := db.ProbeMissing(ctx, 1, now, time.Hour, 24*time.Hour)
	if err != nil || gone {
		t.Fatalf("first 404 must not confirm: %v %v", gone, err)
	}
	if ps, _ := db.DueProbes(ctx, 10, now.Add(30*time.Minute)); len(ps) != 0 {
		t.Fatal("re-check waits an hour")
	}
	ps, _ := db.DueProbes(ctx, 10, now.Add(time.Hour))
	if len(ps) != 1 {
		t.Fatalf("re-check due: %+v", ps)
	}
	gone, _, _ = db.ProbeMissing(ctx, 1, now.Add(time.Hour), time.Hour, 24*time.Hour)
	if !gone {
		t.Fatal("second 404 an hour later confirms")
	}
	d, _ := db.Repo(ctx, 1, now.Add(time.Hour))
	if d.Status != domain.StatusGone || d.GoneReason != "deleted" {
		t.Fatalf("gone: %s %q", d.Status, d.GoneReason)
	}
	// Gone repos are frozen: no update work.
	if ws, _ := db.RoutineChecks(ctx, 10, now.Add(48*time.Hour)); len(ws) != 0 {
		t.Fatalf("gone repo must be frozen: %+v", ws)
	}
	db.AddPreserved(ctx, 1, []PreservedVersion{{Kind: "repoGone", OriginalRef: "refs/heads/main", PreservedRef: "refs/starvault/preserved/repoGone/x/heads/main", Commit: "abc"}}, now)
	// The daily probe finds the same id again: back, quietly.
	ps, _ = db.DueProbes(ctx, 10, now.Add(26*time.Hour))
	if len(ps) != 1 || ps[0].Reason != "gone" {
		t.Fatalf("daily probe: %+v", ps)
	}
	po, _, _ := db.ProbePresent(ctx, 1, domain.UpstreamRepo{ID: 1, FullName: "neworg/a"}, now)
	if !po.Back || po.Renamed == nil || po.Renamed.To != "neworg/a" {
		t.Fatalf("back and renamed: %+v", po)
	}
	d, _ = db.Repo(ctx, 1, now)
	if d.Status != domain.StatusSafe || d.PreviousName != "o/a" || d.FullName != "neworg/a" || d.PreservedCount != 1 || len(d.Preserved) != 1 {
		t.Fatalf("after return: %+v", d)
	}
	// Blocked is gone with GitHub's reason, at once.
	first, _, _ := db.ProbeBlocked(ctx, 2, "dmca", now, 24*time.Hour)
	d, _ = db.Repo(ctx, 2, now)
	if !first || d.Status != domain.StatusGone || d.GoneReason != "dmca" {
		t.Fatalf("blocked: %v %+v", first, d)
	}
}

func TestDueWorkClasses(t *testing.T) {
	db := openTest(t)
	src, _ := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{repo(1, "o/a", 10), repo(2, "o/b", 10), repo(3, "o/c", 10)}, now)
	for i := int64(1); i <= 2; i++ {
		db.FinishDownload(ctx, i, CopyFacts{Folder: fmt.Sprintf("o/%d", i), History: domain.HistoryFull, NextCheck: now.Add(24 * time.Hour)}, now)
	}
	if ws, _ := db.ChangedRepos(ctx, 10, now); len(ws) != 0 {
		t.Fatalf("nothing changed yet: %+v", ws)
	}
	// A push shows in the star list.
	r := repo(1, "o/a", 10)
	r.PushedAt = now.Add(time.Minute)
	db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{r}, now)
	ws, _ := db.ChangedRepos(ctx, 10, now)
	if len(ws) != 1 || ws[0].RepoID != 1 || !ws[0].IsUpdate() {
		t.Fatalf("changed: %+v", ws)
	}
	if ws, _ := db.RoutineChecks(ctx, 10, now); len(ws) != 0 {
		t.Fatalf("no routine check due: %+v", ws)
	}
	if ws, _ := db.RoutineChecks(ctx, 10, now.Add(25*time.Hour)); len(ws) != 2 {
		t.Fatalf("routine checks after a day: %+v", ws)
	}
	// An update records what it saw and preserved.
	db.StartOperation(ctx, 1, "update", "", now)
	if ws, _ := db.ChangedRepos(ctx, 10, now); len(ws) != 0 {
		t.Fatal("in-flight repo is skipped")
	}
	_, err := db.FinishUpdate(ctx, 1, CopyFacts{PushedAtSeen: r.PushedAt, NextCheck: now.Add(24 * time.Hour), Changed: true,
		FolderState: "rewritten", FolderHead: "aaa", FolderBranch: "main", RewrittenAt: now, LFS: true,
		Preserved:      []PreservedVersion{{Kind: "rewritten", OriginalRef: "refs/heads/main", PreservedRef: "refs/starvault/preserved/rewritten/t-aaa/heads/main", Commit: "aaa"}},
		PreservedBytes: 1000}, now)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := db.Repo(ctx, 1, now)
	if d.FolderState != "rewritten" || d.PreservedCount != 1 || d.PreservedBytes != 1000 || !d.LFS || d.Status != domain.StatusSafe {
		t.Fatalf("after update %+v", d)
	}
	for q, want := range map[string]int{"is:preserved": 1, "is:lfs": 1, "is:changed": 0} {
		if p, _ := db.ListRepos(ctx, ListRequest{Query: q}, now); p.Total != want {
			t.Errorf("%s: %d", q, p.Total)
		}
	}
	if ws, _ := db.ChangedRepos(ctx, 10, now); len(ws) != 0 {
		t.Fatal("pushed_at_seen recorded")
	}
	// Failures count up and survive; success resets them.
	p := domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "x", "")
	db.StartOperation(ctx, 2, "update", "", now)
	db.FailOperation(ctx, 2, p, now.Add(time.Minute), now)
	db.StartOperation(ctx, 2, "update", "", now)
	db.FailOperation(ctx, 2, p, now.Add(time.Minute), now)
	w, ok, _ := db.WorkFor(ctx, 2)
	if !ok || w.Attempts != 2 || !w.ProblemSince.Equal(now) {
		t.Fatalf("attempts %+v", w)
	}
	noted, _, _ := db.NoteCantUpdate(ctx, now.Add(25*time.Hour))
	if len(noted) != 1 || noted[0].ID != 2 {
		t.Fatalf("noted %+v", noted)
	}
	if noted, _, _ := db.NoteCantUpdate(ctx, now.Add(26*time.Hour)); len(noted) != 0 {
		t.Fatal("said once")
	}
}

func TestActivityCollapsesAndPages(t *testing.T) {
	db := openTest(t)
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	db.AddActivity(ctx, "newStars", 0, 0, map[string]any{"count": 3}, day.Add(time.Hour))
	for i := int64(1); i <= 3; i++ {
		db.AddDailyActivity(ctx, "updated", i, 1, false, day, day.Add(time.Duration(i+1)*time.Hour))
	}
	db.AddDailyActivity(ctx, "updated", 9, 1, false, day.Add(24*time.Hour), day.Add(25*time.Hour))
	a, err := db.Activity(ctx, 0, 2)
	if err != nil || len(a.Entries) != 2 || a.Next == 0 {
		t.Fatalf("page 1: %+v %v", a, err)
	}
	if a.Entries[0].Kind != "updated" || a.Entries[0].Data["count"].(float64) != 1 {
		t.Errorf("newest first: %+v", a.Entries[0])
	}
	if a.Entries[1].Data["count"].(float64) != 3 || len(a.Entries[1].Data["repoIds"].([]any)) != 3 {
		t.Errorf("collapsed: %+v", a.Entries[1])
	}
	b, _ := db.Activity(ctx, a.Next, 2)
	if len(b.Entries) != 1 || b.Entries[0].Kind != "newStars" || b.Next != 0 {
		t.Errorf("page 2: %+v", b)
	}
}

func TestActivityCollapsesPerRepo(t *testing.T) {
	db := openTest(t)
	src, _ := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{repo(1, "o/a", 10), repo(2, "o/b", 10)}, now)
	day := now.Truncate(24 * time.Hour)
	db.AddDailyActivity(ctx, "preservedSide", 1, 3, true, day, now)
	db.AddDailyActivity(ctx, "preservedSide", 2, 1, true, day, now)
	db.AddDailyActivity(ctx, "preservedSide", 1, 2, true, day, now.Add(time.Minute))
	a, _ := db.Activity(ctx, 0, 10)
	if len(a.Entries) != 2 {
		t.Fatalf("one line per repo: %+v", a.Entries)
	}
	for _, e := range a.Entries {
		want := map[string]float64{"o/a": 5, "o/b": 1}[e.RepoName]
		if e.Data["count"].(float64) != want {
			t.Errorf("%s: %v", e.RepoName, e.Data)
		}
	}
}

func TestPagesAndListingState(t *testing.T) {
	db := openTest(t)
	src, _ := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	db.RecordPage(ctx, src.ID, 1, `W/"a"`, []int64{1, 2}, now)
	db.RecordPage(ctx, src.ID, 2, `W/"b"`, []int64{3}, now)
	db.RecordPage(ctx, src.ID, 3, `W/"c"`, []int64{4}, now)
	db.TouchPage(ctx, src.ID, 1, now.Add(time.Hour))
	if _, err := db.SetListingState(ctx, src.ID, ListingState{Pages: 2, Cursor: 2, LastCheckedAt: now}); err != nil {
		t.Fatal(err)
	}
	ps, _ := db.Pages(ctx, src.ID)
	if len(ps) != 2 || ps[0].ETag != `W/"a"` || fmt.Sprint(ps[0].GitHubIDs) != "[1 2]" || !ps[0].CheckedAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("pages %+v", ps)
	}
	s, _ := db.Source(ctx, src.ID)
	if s.Pages != 2 || !s.LastCheckedAt.Equal(now) {
		t.Fatalf("source %+v", s)
	}
	c, _ := db.Counts(ctx, now)
	if !c.LastCheckedAt.Equal(now) {
		t.Errorf("last checked %v", c.LastCheckedAt)
	}
}
