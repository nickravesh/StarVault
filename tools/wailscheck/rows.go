package main

import (
	"context"
	"fmt"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
)

// Rows serves the page's 10,000-row list from StarVault's real index, so the
// list and Find checks (P3) measure the queries the app runs.
type Rows struct {
	db *index.DB
}

const totalRows = 10000

func (rs *Rows) setup(r *results, path string) {
	ctx := context.Background()
	now := time.Now()
	db, err := index.Open(path)
	if err != nil {
		r.check("SQLite index with FTS5", true, false, err.Error())
		return
	}
	rs.db = db
	src, err := db.EnsureStarSource(ctx, 1, "checklist", now)
	if err != nil {
		r.check("SQLite index with FTS5", true, false, err.Error())
		return
	}
	words := []string{"fast", "json", "parser", "terminal", "ui", "rust", "go", "web", "server", "graph", "audio", "vector", "tiny", "async", "kit"}
	t0 := time.Now()
	for page := 0; page < totalRows/100; page++ {
		batch := make([]domain.UpstreamRepo, 0, 100)
		for j := 0; j < 100; j++ {
			i := page*100 + j
			batch = append(batch, domain.UpstreamRepo{
				ID:            int64(i + 1),
				FullName:      fmt.Sprintf("owner%d/%s-%s-%d", i%300, words[i%15], words[(i*7)%15], i),
				Description:   fmt.Sprintf("A %s %s library for %s", words[(i*3)%15], words[(i*5)%15], words[(i*11)%15]),
				Topics:        []string{words[(i*13)%15]},
				Language:      "Go",
				DefaultBranch: "main",
				SizeKB:        int64((i * 7919) % 500000),
				PushedAt:      now.Add(-time.Duration(i) * time.Hour),
				StarredAt:     now.Add(-time.Duration(i) * time.Minute),
				HTMLURL:       "https://github.com/x/y",
			})
		}
		if _, _, err := db.UpsertStars(ctx, src.ID, batch, now); err != nil {
			r.check("SQLite index with FTS5", true, false, err.Error())
			return
		}
	}
	r.metric("sqlite_insert_10k_ms", time.Since(t0).Milliseconds())

	// Find runs one query per keystroke; the budget is 30 ms (P3).
	var worst time.Duration
	worstQuery := ""
	for _, q := range []string{"j", "js", "jso", "json", "json pars", "term", "vec asy", "owner:owner12", "size:>100mb"} {
		t := time.Now()
		p, err := db.ListRepos(ctx, index.ListRequest{Query: q, Sort: index.SortStarred, Limit: 100}, now)
		if err != nil {
			r.check("SQLite index with FTS5", true, false, fmt.Sprintf("Find %q: %v", q, err))
			return
		}
		if d := time.Since(t); d > worst {
			worst, worstQuery = d, fmt.Sprintf("%q (%d matches)", q, p.Total)
		}
	}
	t := time.Now()
	if _, err := db.ListRepos(ctx, index.ListRequest{Sort: index.SortName, Offset: 5000, Limit: 100}, now); err != nil {
		r.check("SQLite index with FTS5", true, false, err.Error())
		return
	}
	pageMs := float64(time.Since(t).Microseconds()) / 1000
	worstMs := float64(worst.Microseconds()) / 1000
	r.metric("find_worst_ms", worstMs)
	r.metric("find_page_ms", pageMs)
	// Both run as the list scrolls: Find per keystroke, a page per scroll (P3).
	r.check("SQLite index with FTS5", true, worstMs <= 30 && pageMs <= 30,
		fmt.Sprintf("10,000 repos; slowest Find %.1f ms for %s; a page at offset 5,000 %.1f ms (budget 30 ms)", worstMs, worstQuery, pageMs))
}

// Page returns rows for the page's virtual list.
func (rs *Rows) Page(offset, limit int) (index.Page, error) {
	if rs.db == nil {
		return index.Page{}, fmt.Errorf("no index")
	}
	return rs.db.ListRepos(context.Background(), index.ListRequest{Sort: index.SortName, Offset: offset, Limit: limit}, time.Now())
}

func (rs *Rows) close() {
	if rs.db != nil {
		rs.db.Close()
	}
}
