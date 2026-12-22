package index

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"starvault/core/domain"
)

// keepRepos lists and downloads repos o/r1 … o/rn, with folder heads h1 … hn.
func keepRepos(t *testing.T, db *DB, n int64) {
	t.Helper()
	src, _ := db.EnsureStarSource(ctx, 42, "maya-dev", now)
	var batch []domain.UpstreamRepo
	for i := int64(1); i <= n; i++ {
		batch = append(batch, repo(i, fmt.Sprintf("o/r%d", i), 100))
	}
	if _, _, err := db.UpsertStars(ctx, src.ID, batch, now); err != nil {
		t.Fatal(err)
	}
	for i := int64(1); i <= n; i++ {
		if _, err := db.FinishDownload(ctx, i, CopyFacts{Folder: fmt.Sprintf("o/r%d", i), FolderHead: fmt.Sprintf("h%d", i), History: domain.HistoryFull}, now); err != nil {
			t.Fatal(err)
		}
	}
}

func finds(t *testing.T, db *DB, query string) []int64 {
	t.Helper()
	ids, err := db.ListIDs(ctx, query, SortName, now)
	if err != nil {
		t.Fatalf("Find %q: %v", query, err)
	}
	return ids
}

func TestFindReadmeWords(t *testing.T) {
	db := openTest(t)
	keepRepos(t, db, 4)
	due, err := db.ReadmesDue(ctx, 10)
	if err != nil || len(due) != 4 {
		t.Fatalf("due: %+v %v", due, err)
	}
	texts := map[int64]string{1: "A zanzibarite lamp for the café", 2: "Lamps, C++ and foo-bar. हिन्दी में", 3: "", 4: "the lamp's 設定ファイル"}
	for i := range due {
		due[i].Text = texts[due[i].RepoID]
	}
	rev, err := db.SetReadmes(ctx, due)
	if err != nil || rev == 0 {
		t.Fatalf("storing: revision %d, %v", rev, err)
	}
	if again, _ := db.ReadmesDue(ctx, 10); len(again) != 0 {
		t.Errorf("still due after storing: %+v", again)
	}
	for _, c := range []struct {
		query string
		want  []int64
	}{
		{"zanzibarite", []int64{1}},
		{"ZANZIB", []int64{1}},
		{"cafe", []int64{1}},       // accents don't matter
		{"cafe\u0301", []int64{1}}, // nor how they're written
		{"lamp", []int64{1, 2, 4}},
		{"lamp the", []int64{1, 4}},
		{"lamp -the", []int64{2}},
		{"-lamp", []int64{3}},
		{"foo-bar", []int64{2}},
		{`"zanzibarite lamp"`, []int64{1}},
		{"हिन्दी", []int64{2}},
		{"設定ファ", []int64{4}},
		{"c++", nil}, // not every word that starts with c
		{"la", nil},  // too short for READMEs
		{"r3", []int64{3}},
		{"lamp is:safe owner:o", []int64{1, 2, 4}},
		{"lamp owner:x", nil},
		{"…", nil}, {"\ue000\ue001\ue002", nil}, {"🜚🜚🜚🜚", nil},
	} {
		if got := finds(t, db, c.query); !slices.Equal(got, c.want) && len(got)+len(c.want) > 0 {
			t.Errorf("Find %q: %v, want %v", c.query, got, c.want)
		}
	}
}

// A README is read again when its folder changes, and forgotten with it.
func TestReadmesFollowTheFolder(t *testing.T) {
	db := openTest(t)
	keepRepos(t, db, 3)
	set := func(text string) int64 {
		t.Helper()
		due, err := db.ReadmesDue(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		for i := range due {
			due[i].Text = text
		}
		rev, err := db.SetReadmes(ctx, due)
		if err != nil {
			t.Fatal(err)
		}
		return rev
	}
	set("lantern")
	if _, err := db.FinishDownload(ctx, 2, CopyFacts{Folder: "o/r2", FolderHead: "new", History: domain.HistoryFull}, now); err != nil {
		t.Fatal(err)
	}
	if due, _ := db.ReadmesDue(ctx, 10); len(due) != 1 || due[0].RepoID != 2 {
		t.Fatalf("due after a change: %+v", due)
	}
	set("harbour")
	if got := finds(t, db, "lantern"); !slices.Equal(got, []int64{1, 3}) {
		t.Errorf("the old words: %v", got)
	}
	if got := finds(t, db, "harbour"); !slices.Equal(got, []int64{2}) {
		t.Errorf("the new words: %v", got)
	}
	if rev := set(""); rev != 0 {
		t.Errorf("nothing due, but the window is told of revision %d", rev)
	}

	// The row is gone, as after Stop following, and its number is used again.
	if _, err := db.w.Exec(`DELETE FROM operations; DELETE FROM memberships WHERE repo_id = 3; DELETE FROM repos WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	if rev := set(""); rev == 0 {
		t.Error("forgetting words is a change")
	}
	src, _ := db.EnsureStarSource(ctx, 42, "maya-dev", now)
	if _, _, err := db.UpsertStars(ctx, src.ID, []domain.UpstreamRepo{repo(90, "o/other", 100)}, now); err != nil {
		t.Fatal(err)
	}
	if got := finds(t, db, "lantern"); !slices.Equal(got, []int64{1}) {
		t.Errorf("a new repo has a forgotten one's words: %v", got)
	}
}

// The words belong to one index, survive closing, and are started again
// when they're another index's or damaged. Find works meanwhile.
func TestReadmesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	open := func() *DB {
		t.Helper()
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	store := func(db *DB) {
		t.Helper()
		due, _ := db.ReadmesDue(ctx, 10)
		for i := range due {
			due[i].Text = "lantern"
		}
		if _, err := db.SetReadmes(ctx, due); err != nil {
			t.Fatal(err)
		}
	}
	db := open()
	keepRepos(t, db, 2)
	store(db)
	db.Close()

	db = open()
	if got := finds(t, db, "lantern"); len(got) != 2 {
		t.Errorf("after closing and opening: %v", got)
	}
	db.Close()

	// Another index beside the same file.
	for _, side := range []string{"", "-wal", "-shm"} {
		os.Remove(path + side)
	}
	db = open()
	keepRepos(t, db, 1)
	if got := finds(t, db, "lantern"); len(got) != 0 {
		t.Errorf("another index's words were found: %v", got)
	}
	store(db)
	db.Close()

	// Not a database at all.
	if err := os.WriteFile(readmePath(path), []byte("this is no database, whatever it's called"), 0o600); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer db.Close()
	if got := finds(t, db, "r1"); len(got) != 1 {
		t.Errorf("Find with a damaged README file: %v", got)
	}
	if due, err := db.ReadmesDue(ctx, 10); err != nil || len(due) != 1 {
		t.Errorf("READMEs are read again: %+v %v", due, err)
	}
	store(db)

	// Its table goes while StarVault runs: Find goes on without it.
	if _, err := db.readmes.Exec(`DROP TABLE readme_fts`); err != nil {
		t.Fatal(err)
	}
	if got := finds(t, db, "r1 "); len(got) != 1 {
		t.Errorf("Find without the README table: %v", got)
	}
}
