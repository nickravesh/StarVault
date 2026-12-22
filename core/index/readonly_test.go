package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
)

// TestOpenReader reads the library beside an open index, after it's closed,
// and refuses one in another format, without changing a file.
func TestOpenReader(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "with a # and 100%", "index.db")
	if _, err := OpenReader(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no index: %v", err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	src, err := db.EnsureStarSource(ctx, 1, "maya-dev", now)
	if err != nil {
		t.Fatal(err)
	}
	var stars []domain.UpstreamRepo
	for i, n := range []string{"spf13/cobra", "other/Cobra", "charmbracelet/gum"} {
		stars = append(stars, domain.UpstreamRepo{ID: int64(i + 1), FullName: n, SizeKB: 100, DefaultBranch: "main", StarredAt: now})
	}
	if _, _, err := db.UpsertStars(ctx, src.ID, stars, now); err != nil {
		t.Fatal(err)
	}
	gum, _ := db.Named(ctx, "charmbracelet/gum")
	if len(gum) != 1 {
		t.Fatalf("gum: %v", gum)
	}
	if _, err := db.SetReadmes(ctx, []Readme{{RepoID: gum[0].ID, Head: "abc", Text: "a peculiar zeppelin"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddActivity(ctx, "renamed", gum[0].ID, 0, map[string]any{"from": "charm/chewing", "to": "charmbracelet/gum"}, now); err != nil {
		t.Fatal(err)
	}
	look := func(when string) {
		t.Helper()
		r, err := OpenReader(path)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		defer r.Close()
		for q, want := range map[string]int{"": 3, "cobra": 2, "zeppelin": 1, "owner:spf13": 1, "nothing": 0} {
			rows, _, err := r.All(ctx, q, SortName, now)
			if err != nil || len(rows) != want {
				t.Errorf("%s: %q found %d, %v; want %d", when, q, len(rows), err, want)
			}
		}
		for name, want := range map[string]string{"SPF13/cobra": "spf13/cobra", "cobra": "other/Cobra spf13/cobra", "gum": "charmbracelet/gum",
			"charm/chewing": "charmbracelet/gum", "chewing": "charmbracelet/gum", "charm/gum": "", "gu": ""} {
			rs, err := r.Named(ctx, name)
			var got []string
			for _, x := range rs {
				got = append(got, x.FullName)
			}
			if err != nil || strings.Join(got, " ") != want {
				t.Errorf("%s: %q is %q, %v; want %q", when, name, got, err, want)
			}
		}
		if c, err := r.Counts(ctx, now); err != nil || c.Total != 3 {
			t.Errorf("%s: counts %+v, %v", when, c, err)
		}
		if _, err := r.r.Exec(`UPDATE repos SET stars = 1`); err == nil {
			t.Errorf("%s: a reader changed the index", when)
		}
	}
	look("while it's open")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	look("once it's closed")
	look("again")

	// Without the README words, or with another index's, Find goes on.
	if err := ForgetReadmes(path); err != nil {
		t.Fatal(err)
	}
	r, err := OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	if rows, _, err := r.All(ctx, "gum", SortName, now); err != nil || len(rows) != 1 {
		t.Errorf("without README words: %d, %v", len(rows), err)
	}
	r.Close()
	if _, err := os.Stat(readmePath(path)); err == nil {
		t.Error("a reader made the README words' file")
	}

	for v, want := range map[string]error{"1": ErrOlderFormat, "99": ErrNewerFormat} {
		w, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.w.Exec("PRAGMA user_version = " + v); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenReader(path); !errors.Is(err, want) {
			t.Errorf("version %s: %v", v, err)
		}
		w.w.Exec("PRAGMA user_version = 4")
		w.Close()
	}
}
