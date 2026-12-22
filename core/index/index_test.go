package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
)

var ctx = context.Background()

func openTest(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

var now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func repo(id int64, name string, kb int64) domain.UpstreamRepo {
	return domain.UpstreamRepo{ID: id, FullName: name, SizeKB: kb, DefaultBranch: "main",
		PushedAt: now.Add(-time.Duration(id) * time.Hour), StarredAt: now.Add(-time.Duration(id) * 24 * time.Hour)}
}

func TestMigrateReopenAndNewer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path) // reopening is a no-op
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.w.Exec(fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion()+1)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Open(path); err != ErrNewerFormat {
		t.Fatalf("want ErrNewerFormat, got %v", err)
	}
}

func TestUpsertStars(t *testing.T) {
	db := openTest(t)
	src, err := db.EnsureStarSource(ctx, 42, "maya-dev", now)
	if err != nil {
		t.Fatal(err)
	}
	page := []domain.UpstreamRepo{repo(1, "a/small", 100), repo(2, "b/big", 2<<20), repo(3, "c/huge", 9<<20)}
	res, rev1, err := db.UpsertStars(ctx, src.ID, page, now)
	if err != nil || len(res.Changed) != 3 || len(res.New) != 3 {
		t.Fatalf("changed=%+v err=%v", res, err)
	}
	res, rev2, _ := db.UpsertStars(ctx, src.ID, page, now)
	if len(res.Changed) != 0 || len(res.New) != 0 || rev2 != rev1 {
		t.Fatalf("unchanged page should change nothing: %+v rev %d→%d", res, rev1, rev2)
	}
	page[0].Description = "now described"
	res, rev3, _ := db.UpsertStars(ctx, src.ID, page, now)
	if len(res.Changed) != 1 || rev3 != rev1+1 {
		t.Fatalf("one change expected: %+v rev %d→%d", res, rev1, rev3)
	}
	p, err := db.ListRepos(ctx, ListRequest{Sort: SortName}, now)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(p); !strings.Contains(string(b), `"notes":[]`) {
		t.Errorf("lists must reach the window as [], not null: %s", b)
	}
	got := map[string]RepoRow{}
	for _, r := range p.Rows {
		got[r.FullName] = r
	}
	if got["a/small"].History != domain.HistoryFull || got["a/small"].Status != domain.StatusUpdating {
		t.Errorf("small: %+v", got["a/small"])
	}
	if got["b/big"].History != domain.HistoryCurrent || got["b/big"].Hold != domain.HoldNone {
		t.Errorf("big: %+v", got["b/big"])
	}
	if got["c/huge"].Status != domain.StatusNeedsOK {
		t.Errorf("huge: %+v", got["c/huge"])
	}
	// renaming a source's login keeps its identity
	src2, _ := db.EnsureStarSource(ctx, 42, "maya", now)
	if src2.ID != src.ID || src2.Login != "maya" {
		t.Errorf("source identity: %+v vs %+v", src2, src)
	}
}

// TestStatusSQLMatchesDerive checks the SQL status expression against
// domain.DeriveStatus on every combination of facts (ADR-010).
func TestStatusSQLMatchesDerive(t *testing.T) {
	db := openTest(t)
	type combo struct {
		f  domain.StatusFacts
		id int64
	}
	var combos []combo
	upstreams := []domain.Upstream{domain.UpstreamPresent, domain.UpstreamGone, domain.UpstreamBlocked, domain.UpstreamUnknown}
	problems := []time.Time{{}, now.Add(-2 * time.Hour), now.Add(-30 * time.Hour)}
	holds := domain.AllHolds
	allowed := []domain.History{"", domain.HistoryFull}
	id := int64(0)
	for _, u := range upstreams {
		for _, ps := range problems {
			for _, h := range holds {
				for _, al := range allowed {
					for _, copy := range []bool{false, true} {
						for _, busy := range []bool{false, true} {
							id++
							// A third of the copies are damaged, spread over
							// every other fact.
							f := domain.StatusFacts{Upstream: u, ProblemSince: ps, Hold: h, Allowed: al, HasCopy: copy, Busy: busy, Damaged: copy && id%3 == 0}
							if !ps.IsZero() {
								f.ProblemCode = domain.CodeGitFailed
							}
							combos = append(combos, combo{f, id})
							var updated any
							if copy {
								updated = ts(now.Add(-time.Hour))
							}
							_, err := db.w.Exec(`INSERT INTO repos (id, github_id, full_name, history, hold, allowed, upstream, problem_code, problem_since, last_updated_at, first_seen_at, damaged)
								VALUES (?, ?, ?, 'full', ?, ?, ?, ?, ?, ?, ?, ?)`, id, id, fmt.Sprintf("o/r%d", id), string(h), string(al), string(u), f.ProblemCode, ts(ps), updated, ts(now), f.Damaged)
							if err != nil {
								t.Fatal(err)
							}
							if busy {
								if _, err := db.w.Exec(`INSERT INTO operations (repo_id, kind, started_at) VALUES (?, 'download', ?)`, id, ts(now)); err != nil {
									t.Fatal(err)
								}
							}
						}
					}
				}
			}
		}
	}
	if want := len(upstreams) * len(problems) * len(holds) * len(allowed) * 4; len(combos) != want {
		t.Fatalf("expected %d combinations, got %d", want, len(combos))
	}
	p, err := db.ListRepos(ctx, ListRequest{Limit: 1000, Sort: SortName}, now)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]domain.Status{}
	for _, r := range p.Rows {
		byID[r.ID] = r.Status
	}
	for _, c := range combos {
		if want := domain.DeriveStatus(c.f, now); byID[c.id] != want {
			t.Errorf("facts %+v: SQL says %s, DeriveStatus says %s", c.f, byID[c.id], want)
		}
	}
	// filters by status agree with the derived column
	for _, s := range []string{"safe", "updating", "gone", "held", "cant-update"} {
		fp, err := db.ListRepos(ctx, ListRequest{Query: "is:" + s, Limit: 1000}, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range fp.Rows {
			want := domain.Status(s)
			switch s {
			case "held":
				want = domain.StatusNeedsOK
			case "cant-update":
				want = domain.StatusCantUpdate
			}
			if r.Status != want {
				t.Errorf("is:%s returned a %s repo", s, r.Status)
			}
		}
	}
}

func seedLibrary(t *testing.T, db *DB) Source {
	t.Helper()
	src, _ := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	other, _ := db.EnsureStarSource(ctx, 2, "sam-ops", now)
	a := repo(10, "charmbracelet/bubbletea", 3000)
	a.Description, a.Topics, a.Language = "A powerful little TUI framework", []string{"tui", "terminal"}, "Go"
	b := repo(11, "toolsmith/fastjson", 500)
	b.Description, b.Topics, b.Language = "Fast JSON parser", []string{"json", "parser"}, "Rust"
	c := repo(12, "acme/monorepo", 3<<20)
	c.Language = "TypeScript"
	c.PushedAt = time.Date(2019, 5, 1, 0, 0, 0, 0, time.UTC)
	if _, _, err := db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{a, b, c}, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.UpsertStars(ctx, other.ID, []domain.UpstreamRepo{b}, now); err != nil {
		t.Fatal(err)
	}
	return src
}

func names(p Page) []string {
	var out []string
	for _, r := range p.Rows {
		out = append(out, r.FullName)
	}
	return out
}

func TestFind(t *testing.T) {
	db := openTest(t)
	seedLibrary(t, db)
	cases := map[string][]string{
		"":                          {"acme/monorepo", "charmbracelet/bubbletea", "toolsmith/fastjson"},
		"bubb":                      {"charmbracelet/bubbletea"},
		"tea":                       {"charmbracelet/bubbletea"}, // substring of the name
		"pars":                      {"toolsmith/fastjson"},      // description prefix
		"terminal":                  {"charmbracelet/bubbletea"}, // topic
		"owner:charmbracelet":       {"charmbracelet/bubbletea"},
		"topic:json":                {"toolsmith/fastjson"},
		"lang:rust":                 {"toolsmith/fastjson"},
		"from:@sam-ops":             {"toolsmith/fastjson"},
		"from:added":                nil,
		"is:current-only":           {"acme/monorepo"},
		"-is:current-only":          {"charmbracelet/bubbletea", "toolsmith/fastjson"},
		"size:>1gb":                 {"acme/monorepo"},
		"pushed:<2020":              {"acme/monorepo"},
		"fast lang:rust -topic:tui": {"toolsmith/fastjson"},
		`"little tui"`:              {"charmbracelet/bubbletea"},
		`50%`:                       nil, // LIKE metacharacters are escaped
		`a"b`:                       nil, // quotes can't break FTS syntax
	}
	for q, want := range cases {
		p, err := db.ListRepos(ctx, ListRequest{Query: q, Sort: SortName}, now)
		if err != nil {
			t.Errorf("%q: %v", q, err)
			continue
		}
		got := names(p)
		if fmt.Sprint(got) != fmt.Sprint(want) || p.Total != len(want) {
			t.Errorf("%q: got %v (total %d), want %v", q, got, p.Total, want)
		}
	}
}

func TestSortAndPaging(t *testing.T) {
	db := openTest(t)
	seedLibrary(t, db)
	p, _ := db.ListRepos(ctx, ListRequest{Sort: SortStarred}, now)
	if fmt.Sprint(names(p)) != "[charmbracelet/bubbletea toolsmith/fastjson acme/monorepo]" {
		t.Errorf("starred order: %v", names(p))
	}
	p, _ = db.ListRepos(ctx, ListRequest{Sort: SortSize}, now)
	if names(p)[0] != "acme/monorepo" {
		t.Errorf("size order: %v", names(p))
	}
	p, _ = db.ListRepos(ctx, ListRequest{Sort: SortName, Offset: 1, Limit: 1}, now)
	if fmt.Sprint(names(p)) != "[charmbracelet/bubbletea]" || p.Total != 3 || p.Offset != 1 {
		t.Errorf("paging: %v total %d", names(p), p.Total)
	}
}

// TestPagesMatchOneBigPage walks every sort a row at a time and checks each
// row, every column included, against one page of everything: ListRepos pages
// on ids, then selects the columns for those ids.
func TestPagesMatchOneBigPage(t *testing.T) {
	db := openTest(t)
	src := seedLibrary(t, db)
	var more []domain.UpstreamRepo
	for i := int64(0); i < 9; i++ {
		r := repo(20+i, fmt.Sprintf("o%d/r%d", i%3, i), (i*7919)%5000+1)
		r.StarredAt = now.Add(-time.Duration(i%4) * time.Hour) // ties, so the id breaks them
		more = append(more, r)
	}
	if _, _, err := db.UpsertStars(ctx, src.ID, more, now); err != nil {
		t.Fatal(err)
	}
	// Facts that change the derived columns: one copy kept, one no longer
	// starred, one folder with the user's changes.
	for _, q := range []string{
		`UPDATE repos SET last_updated_at = '2026-12-01T00:00:00.000000000Z', disk_bytes = 1234 WHERE github_id = 21`,
		`UPDATE memberships SET left_at = '2026-12-02T00:00:00.000000000Z' WHERE repo_id = (SELECT id FROM repos WHERE github_id = 22)`,
		`UPDATE repos SET folder_state = 'yourChanges' WHERE github_id = 23`,
	} {
		if _, err := db.w.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, sort := range []Sort{SortStarred, SortName, SortUpdated, SortSize, SortStatus} {
		for _, q := range []string{"", "o1", "is:unstarred"} {
			all, err := db.ListRepos(ctx, ListRequest{Sort: sort, Query: q, Limit: 1000}, now)
			if err != nil {
				t.Fatal(err)
			}
			if len(all.Rows) != all.Total {
				t.Fatalf("%s %q: %d rows, total %d", sort, q, len(all.Rows), all.Total)
			}
			for i, want := range all.Rows {
				p, err := db.ListRepos(ctx, ListRequest{Sort: sort, Query: q, Offset: i, Limit: 1}, now)
				if err != nil {
					t.Fatal(err)
				}
				if len(p.Rows) != 1 || fmt.Sprintf("%+v", p.Rows[0]) != fmt.Sprintf("%+v", want) {
					t.Errorf("%s %q, row %d: got %+v, want %+v", sort, q, i, p.Rows, want)
				}
			}
		}
	}
	p, _ := db.ListRepos(ctx, ListRequest{Query: "is:unstarred", Limit: 10}, now)
	if len(p.Rows) != 1 || !p.Rows[0].Unstarred {
		t.Errorf("is:unstarred: %+v", p.Rows)
	}
	p, _ = db.ListRepos(ctx, ListRequest{Sort: SortName, Offset: 50, Limit: 10}, now)
	if len(p.Rows) != 0 || p.Total != 12 {
		t.Errorf("past the end: %d rows, total %d", len(p.Rows), p.Total)
	}
}

func TestDownloadLifecycle(t *testing.T) {
	db := openTest(t)
	src, _ := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{repo(1, "o/mid", 5000), repo(2, "o/tiny", 10), repo(3, "o/huge", 9<<20), repo(4, "o/small", 100)}, now)

	next, err := db.NextDownloads(ctx, 10, now)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, d := range next {
		order = append(order, d.FullName)
	}
	if fmt.Sprint(order) != "[o/tiny o/small o/mid]" {
		t.Fatalf("smallest first, huge held: %v", order)
	}
	tiny, small := next[0], next[1]
	if _, err := db.StartOperation(ctx, tiny.RepoID, "download", "/staging/2", now); err != nil {
		t.Fatal(err)
	}
	next, _ = db.NextDownloads(ctx, 10, now)
	if len(next) != 2 {
		t.Fatalf("in-flight repo must be skipped: %+v", next)
	}
	if _, err := db.FinishDownload(ctx, tiny.RepoID, CopyFacts{Folder: "o/tiny", DiskBytes: 12345, History: domain.HistoryFull}, now); err != nil {
		t.Fatal(err)
	}
	d, err := db.Repo(ctx, tiny.RepoID, now)
	if err != nil || d.Status != domain.StatusSafe || d.Folder != "o/tiny" || d.SizeBytes != 12345 || d.SizeIsEstimate {
		t.Fatalf("after finish: %+v %v", d, err)
	}
	if fmt.Sprint(d.Sources) != "[stars:maya-dev]" {
		t.Errorf("sources: %v", d.Sources)
	}

	// a failure waits until its retry time, and becomes Can't update after 24 h
	db.StartOperation(ctx, small.RepoID, "download", "", now)
	p := domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "GitHub closed the connection.", "fatal: early EOF")
	db.FailOperation(ctx, small.RepoID, p, now.Add(time.Minute), now)
	next, _ = db.NextDownloads(ctx, 10, now)
	for _, n := range next {
		if n.RepoID == small.RepoID {
			t.Fatal("failed repo must wait for its retry time")
		}
	}
	next, _ = db.NextDownloads(ctx, 10, now.Add(2*time.Minute))
	if len(next) != 2 {
		t.Fatalf("retry time passed: %+v", next)
	}
	db.FailOperation(ctx, small.RepoID, p, now.Add(26*time.Hour), now.Add(25*time.Hour))
	d, _ = db.Repo(ctx, small.RepoID, now.Add(25*time.Hour))
	if d.Status != domain.StatusCantUpdate || !d.ProblemSince.Equal(now) {
		t.Errorf("can't update after 24 h, keeping the first failure time: %s since %v", d.Status, d.ProblemSince)
	}
	if !d.NextAttemptAt.Equal(now.Add(26 * time.Hour)) {
		t.Errorf("next attempt %v", d.NextAttemptAt)
	}

	// disk holds are released together
	db.SetHold(ctx, small.RepoID, domain.HoldDisk)
	ids, _, _ := db.ReleaseHolds(ctx, domain.HoldDisk)
	if len(ids) != 1 || ids[0] != small.RepoID {
		t.Errorf("released %v", ids)
	}

	c, err := db.Counts(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if c.Total != 4 || c.ByStatus[domain.StatusSafe] != 1 || c.ByStatus[domain.StatusNeedsOK] != 1 || c.KeptBytes != 12345 || c.ToDownload != 2 {
		t.Errorf("counts: %+v", c)
	}
	if n, _ := db.ClearOperations(ctx); n == 0 {
		t.Log("nothing to clear is fine")
	}

	taken, _ := db.FolderTaken(ctx, "O/TINY")
	if !taken {
		t.Error("folders must collide ignoring case")
	}
}

func TestReadersSeeWrites(t *testing.T) {
	db := openTest(t)
	src, _ := db.EnsureStarSource(ctx, 1, "x", now)
	var wg = make(chan error)
	go func() {
		for i := 0; i < 50; i++ {
			if _, _, err := db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{repo(int64(i+1), fmt.Sprintf("o/r%d", i), 10)}, now); err != nil {
				wg <- err
				return
			}
		}
		wg <- nil
	}()
	for i := 0; i < 50; i++ {
		if _, err := db.ListRepos(ctx, ListRequest{Query: "r1"}, now); err != nil && err != sql.ErrNoRows {
			t.Fatal(err)
		}
	}
	if err := <-wg; err != nil {
		t.Fatal(err)
	}
	p, _ := db.ListRepos(ctx, ListRequest{Limit: 100}, now)
	if p.Total != 50 {
		t.Errorf("total %d", p.Total)
	}
}
