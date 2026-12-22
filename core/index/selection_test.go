package index

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"starvault/core/domain"
)

func TestListIDs(t *testing.T) {
	db := openTest(t)
	src, _ := db.EnsureStarSource(ctx, 42, "maya-dev", now)
	var batch []domain.UpstreamRepo
	for i := int64(1); i <= 250; i++ {
		batch = append(batch, repo(i, fmt.Sprintf("o/r%03d", i), 100))
	}
	if _, _, err := db.UpsertStars(ctx, src.ID, batch, now); err != nil {
		t.Fatal(err)
	}
	all, err := db.ListIDs(ctx, "", SortName, now)
	if err != nil || len(all) != 250 {
		t.Fatalf("all: %d %v", len(all), err)
	}
	// Pages are slices of the same order, also past the end.
	var paged []int64
	for off := 0; off <= 300; off += 100 {
		p, err := db.ListRepos(ctx, ListRequest{Sort: SortName, Offset: off, Limit: 100}, now)
		if err != nil || p.Total != 250 {
			t.Fatalf("page at %d: %+v %v", off, p.Total, err)
		}
		for _, r := range p.Rows {
			paged = append(paged, r.ID)
		}
	}
	if !slices.Equal(all, paged) {
		t.Errorf("pages and ids disagree: %d vs %d", len(paged), len(all))
	}
	// The caller's copy is its own.
	got, _ := db.ListIDs(ctx, "", SortName, now)
	got[0] = -1
	if again, _ := db.ListIDs(ctx, "", SortName, now); again[0] != all[0] {
		t.Error("changing a result changed the cached order")
	}

	// A change to the index shows at once.
	if _, _, err := db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{repo(900, "a/first", 100)}, now); err != nil {
		t.Fatal(err)
	}
	if ids, _ := db.ListIDs(ctx, "", SortName, now); len(ids) != 251 || ids[0] == all[0] {
		t.Errorf("after a change: %d ids, first %d", len(ids), ids[0])
	}
	if len(db.lists.lists) > listsKept {
		t.Errorf("%d orders remembered", len(db.lists.lists))
	}
}

// Every search starts from the sorted library, so typing a long one doesn't
// push it out: sorting it again would take longer than the search.
func TestSearchesKeepTheLibrarysOrder(t *testing.T) {
	db := openTest(t)
	seedLibrary(t, db)
	sorted := func() *int64 {
		db.lists.mu.Lock()
		defer db.lists.mu.Unlock()
		for _, l := range db.lists.lists {
			if l.key.query == "" && l.key.sort == SortName {
				return &l.ids[0]
			}
		}
		return nil
	}
	if _, err := db.ListIDs(ctx, "", SortName, now); err != nil {
		t.Fatal(err)
	}
	first := sorted()
	for i := range 3 * listsKept {
		if _, err := db.ListIDs(ctx, fmt.Sprintf("search%d", i), SortName, now); err != nil {
			t.Fatal(err)
		}
		if sorted() != first {
			t.Fatalf("the library was sorted again, or forgotten, after %d searches", i+1)
		}
	}
}

// Can't update depends on the time too, so an order isn't trusted for long.
func TestListIDsAge(t *testing.T) {
	db := openTest(t)
	seedLibrary(t, db)
	count := func(at time.Time) int {
		ids, err := db.ListIDs(ctx, "is:cant-update", SortName, at)
		if err != nil {
			t.Fatal(err)
		}
		return len(ids)
	}
	if _, err := db.w.Exec(`UPDATE repos SET last_updated_at = ?, problem_code = 'git.failed', problem_since = ? WHERE id = 1`,
		ts(now.Add(-48*time.Hour)), ts(now.Add(-domain.CantUpdateAfter+30*time.Second))); err != nil {
		t.Fatal(err)
	}
	before := count(now)
	if after := count(now.Add(2 * time.Minute)); after != before+1 {
		t.Errorf("can't update: %d, then %d two minutes later", before, after)
	}
}
