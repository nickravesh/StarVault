//go:build !production

package vault

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
)

// library is what a rebuild must not lose: every kept repo and its history,
// preserved versions, the Removed area, who starred what, and the sources.
type library struct {
	kept      map[string]domain.History
	preserved map[string]int
	removed   map[string]bool
	unstarred map[string]bool
	sources   []string
}

func libraryOf(t *testing.T, s *Service) library {
	t.Helper()
	lib := library{kept: map[string]domain.History{}, preserved: map[string]int{}, removed: map[string]bool{}, unstarred: map[string]bool{}}
	page, prob := s.ListRepos(ctx, index.ListRequest{Sort: index.SortName, Limit: 500})
	if prob != nil {
		t.Fatal(prob)
	}
	for _, r := range page.Rows {
		rv, prob := s.Repo(ctx, r.ID)
		if prob != nil {
			t.Fatal(prob)
		}
		if rv.Path != "" {
			lib.kept[r.FullName] = rv.History
		}
		if rv.PreservedCount > 0 {
			lib.preserved[r.FullName] = rv.PreservedCount
		}
		if rv.Unstarred {
			lib.unstarred[r.FullName] = true
		}
	}
	for name, r := range removedNames(t, s) {
		lib.removed[name] = r.Kept
	}
	info, prob := s.VaultInfo(ctx)
	if prob != nil {
		t.Fatal(prob)
	}
	for _, src := range info.Sources {
		lib.sources = append(lib.sources, src.Login)
	}
	return lib
}

func sameLibrary(a, b library) bool {
	eq := func(x, y map[string]bool) bool {
		if len(x) != len(y) {
			return false
		}
		for k, v := range x {
			if y[k] != v {
				return false
			}
		}
		return true
	}
	if len(a.kept) != len(b.kept) || len(a.preserved) != len(b.preserved) || len(a.sources) != len(b.sources) {
		return false
	}
	for k, v := range a.kept {
		if b.kept[k] != v {
			return false
		}
	}
	for k, v := range a.preserved {
		if b.preserved[k] != v {
			return false
		}
	}
	for i := range a.sources {
		if a.sources[i] != b.sources[i] {
			return false
		}
	}
	return eq(a.removed, b.removed) && eq(a.unstarred, b.unstarred)
}

// openElsewhere opens the vault as another computer would: with its own,
// empty data folder.
func openElsewhere(t *testing.T, w *world) *Service {
	t.Helper()
	w.dataDir = t.TempDir()
	s, _ := w.living(t, nil)
	if _, prob := s.OpenVault(ctx, w.vaultDir); prob != nil {
		t.Fatal(prob)
	}
	return s
}

// An index rebuilt on another computer, from the vault's snapshot or from
// its folders alone, loses no repo, preserved version, removal or source
// (system design §3.3).
func TestRebuildLosesNothing(t *testing.T) {
	w := newWorld(t, 5, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 5)
	w.fx.Rewrite("owner0/repo0", "main", 0)
	w.gh.Touch(100, time.Now())
	waitFor(t, "rewrite preserved", 20*time.Second, func() bool { return repoNamed(t, s, "owner0/repo0").PreservedCount == 1 })
	w.gh.Unstar("maya-dev", 104)
	waitFor(t, "unstarred", 20*time.Second, func() bool { return repoNamed(t, s, "owner1/repo4").Unstarred })
	if _, prob := s.Remove(ctx, []int64{repoNamed(t, s, "owner1/repo1").ID}, false); prob != nil {
		t.Fatal(prob)
	}
	want := libraryOf(t, s)
	if len(want.kept) != 4 || len(want.preserved) != 1 || len(want.removed) != 1 || len(want.unstarred) != 1 {
		t.Fatalf("the library before: %+v", want)
	}
	s.Close() // writes the snapshot
	snap := filepath.Join(w.vaultDir, ".starvault", snapshotName)
	if !exists(snap) {
		t.Fatal("closing writes the snapshot")
	}

	// From the snapshot.
	s2 := openElsewhere(t, w)
	if got := libraryOf(t, s2); !sameLibrary(got, want) {
		t.Errorf("from the snapshot:\n got %+v\nwant %+v", got, want)
	}
	if !hasActivity(t, s2, "vaultOpened") {
		t.Error("opening another computer's vault is noted")
	}
	s2.Close()

	// From the folders alone: each copy's sidecar and refs.
	if err := os.Remove(snap); err != nil {
		t.Fatal(err)
	}
	s3 := openElsewhere(t, w)
	waitFor(t, "the folders learned", 20*time.Second, func() bool { return sameLibrary(libraryOf(t, s3), want) })
	waitFor(t, "all safe again", 20*time.Second, func() bool { return counts(t, s3).ByStatus[domain.StatusSafe] == 4 })
	if c := counts(t, s3); c.Total != 4 || c.Removed != 1 {
		t.Errorf("counts from the folders: %+v", c)
	}
	rv := repoNamed(t, s3, "owner0/repo0")
	if rv.SizeIsEstimate || rv.SizeBytes <= 0 || len(rv.Preserved) != 1 || rv.Preserved[0].Kind != "rewritten" {
		t.Errorf("a copy found in the folder is measured and its preserved version known: %d %+v", rv.SizeBytes, rv.Preserved)
	}
	// Restore works on a removal learned from the folder.
	if prob := s3.Restore(ctx, []int64{removedNames(t, s3)["owner1/repo1"].ID}); prob != nil {
		t.Fatal(prob)
	}
	if rv := repoNamed(t, s3, "owner1/repo1"); rv.Path == "" || !exists(rv.Path) {
		t.Errorf("restored from a learned removal: %q", rv.Path)
	}
}

// A damaged index is reported as such, and Rebuild index moves it aside,
// never deleting it, and builds a new one from the vault.
func TestRebuildDamagedIndex(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	info, _ := s.VaultInfo(ctx)
	s.Close()
	idx := filepath.Join(w.dataDir, "vaults", info.ID, "index.db")
	for _, suffix := range []string{"-wal", "-shm"} {
		os.Remove(idx + suffix)
	}
	if err := os.WriteFile(idx, []byte("SQLite format 3\x00 but damaged beyond repair, as a disk might leave it"), 0o600); err != nil {
		t.Fatal(err)
	}

	s2, _ := w.living(t, nil)
	_, prob := s2.OpenLastVault(ctx)
	if prob == nil || prob.Code != domain.CodeIndexCorrupt {
		t.Fatalf("a damaged index: %+v", prob)
	}
	if _, prob := s2.RebuildIndex(ctx); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "rebuilt", 20*time.Second, func() bool { return counts(t, s2).ByStatus[domain.StatusSafe] == 3 })
	old, _ := filepath.Glob(idx + ".old-*")
	if len(old) == 0 {
		t.Error("the damaged index is kept aside")
	}
	if !hasActivity(t, s2, "indexRebuilt") {
		t.Error("the rebuild is noted")
	}

	// Rebuild index on an open vault, from the menu.
	if _, prob := s2.RebuildIndex(ctx); prob != nil {
		t.Fatal(prob)
	}
	if c := counts(t, s2); c.Total != 3 {
		t.Errorf("rebuilt while open: %+v", c)
	}
}

// Use existing vault folder closes this vault and opens the other; if the
// other can't be opened, this one stays open.
func TestUseVault(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 2)
	first := w.vaultDir

	if _, prob := s.UseVault(ctx, t.TempDir()); prob == nil || prob.Code != domain.CodeInvalidPath {
		t.Errorf("a folder that isn't a vault: %+v", prob)
	}
	if info, prob := s.VaultInfo(ctx); prob != nil || info.Path != first {
		t.Fatalf("the first vault stays open: %+v %v", info, prob)
	}

	// A second vault, made by another service.
	w2 := newWorld(t, 1, nil)
	other, _ := w2.living(t, nil)
	w2.keepAll(t, other, 1)
	other.Close()

	info, prob := s.UseVault(ctx, w2.vaultDir)
	if prob != nil || info.Path != w2.vaultDir {
		t.Fatalf("using the other vault: %+v %v", info, prob)
	}
	if st := s.readSettings(); st.LastVault != w2.vaultDir {
		t.Errorf("the other vault is the one opened next time: %q", st.LastVault)
	}
}
