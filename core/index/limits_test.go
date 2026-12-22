package index

import (
	"testing"

	"starvault/core/domain"
)

// The history policy in SQL and in Go must give the same answer, for every
// repo the limits apply to; copies and the user's own choices stay.
func TestRepolicyMatchesClassify(t *testing.T) {
	db := openTest(t)
	src, err := db.EnsureStarSource(ctx, 7, "maya-dev", now)
	if err != nil {
		t.Fatal(err)
	}
	sizes := []int64{0, 50, 100, 101, 200, 201, 1 << 20, 1<<20 + 1, 8 << 20, 8<<20 + 1, 40 << 20}
	var repos []domain.UpstreamRepo
	for i, kb := range sizes {
		repos = append(repos, repo(int64(i+1), "o/r"+string(rune('a'+i)), kb))
	}
	// Two that a change must leave alone: a copy, and one the user allowed.
	repos = append(repos, repo(100, "o/kept", 2<<20), repo(101, "o/allowed", 20<<20))
	if _, _, err := db.UpsertStars(ctx, src.ID, repos, now); err != nil {
		t.Fatal(err)
	}
	id := func(gh int64) (id int64) {
		if err := db.w.QueryRow(`SELECT id FROM repos WHERE github_id = ?`, gh).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if _, err := db.FinishDownload(ctx, id(100), CopyFacts{Folder: "o/kept", History: domain.HistoryCurrent}, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Allow(ctx, []int64{id(101)}, domain.HistoryCurrent); err != nil {
		t.Fatal(err)
	}
	for _, l := range []domain.HistoryLimits{
		{FullMaxKB: 100, AskAboveKB: 200}, {AlwaysFull: true}, {FullMaxKB: 100, AskAboveKB: 200, AlwaysFull: true},
		{FullMaxKB: 50 << 20, AskAboveKB: 50 << 20}, {},
	} {
		db.SetLimits(l)
		if _, _, err := db.Repolicy(ctx); err != nil {
			t.Fatal(err)
		}
		if ids, _, err := db.Repolicy(ctx); err != nil || len(ids) != 0 {
			t.Errorf("%+v: a second time changed %v, %v", l, ids, err)
		}
		for i, kb := range sizes {
			var got domain.Policy
			if err := db.w.QueryRow(`SELECT history, hold FROM repos WHERE github_id = ?`, i+1).Scan(&got.History, &got.Hold); err != nil {
				t.Fatal(err)
			}
			if want := l.Classify(kb); got != want {
				t.Errorf("%+v, %d KB: SQL says %+v, Go %+v", l, kb, got, want)
			}
		}
		for gh, want := range map[int64]domain.Policy{
			100: {History: domain.HistoryCurrent}, 101: {History: domain.HistoryCurrent, Hold: domain.HoldSize},
		} {
			var got domain.Policy
			if err := db.w.QueryRow(`SELECT history, hold FROM repos WHERE github_id = ?`, gh).Scan(&got.History, &got.Hold); err != nil || got != want {
				t.Errorf("%+v changed a repo it shouldn't (%d): %+v, %v", l, gh, got, err)
			}
		}
	}

	// New stars, and Cancel, follow the limits too.
	db.SetLimits(domain.HistoryLimits{FullMaxKB: 10, AskAboveKB: 1000, AlwaysFull: true})
	if _, _, err := db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{repo(200, "o/new", 900), repo(201, "o/huge", 1001)}, now); err != nil {
		t.Fatal(err)
	}
	if ok, _, err := db.Disallow(ctx, id(101)); err != nil || !ok {
		t.Fatalf("cancel: %v %v", ok, err)
	}
	for gh, want := range map[int64]domain.Policy{
		200: {History: domain.HistoryFull}, 201: {History: domain.HistoryFull, Hold: domain.HoldSize}, 101: {History: domain.HistoryFull, Hold: domain.HoldSize},
	} {
		var got domain.Policy
		if err := db.w.QueryRow(`SELECT history, hold FROM repos WHERE github_id = ?`, gh).Scan(&got.History, &got.Hold); err != nil || got != want {
			t.Errorf("%d: %+v, %v; want %+v", gh, got, err, want)
		}
	}
}

// A repo added by hand keeps the history that was chosen for it, unless it
// waits because of its size.
func TestRepolicyKeepsChosenHistory(t *testing.T) {
	db := openTest(t)
	src, err := db.EnsureAddedSource(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := db.AddRepo(ctx, src.ID, repo(1, "o/chosen", 500), domain.HistoryCurrent, now)
	if err != nil {
		t.Fatal(err)
	}
	db.SetLimits(domain.HistoryLimits{AlwaysFull: true})
	if ids, _, err := db.Repolicy(ctx); err != nil || len(ids) != 0 {
		t.Errorf("repo %d: changed %v, %v", id, ids, err)
	}
}
