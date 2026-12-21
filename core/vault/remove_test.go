package vault

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
	"starvault/core/testsupport"
)

func removedNames(t *testing.T, s *Service) map[string]index.Removal {
	t.Helper()
	rs, prob := s.Removed(ctx)
	if prob != nil {
		t.Fatal(prob)
	}
	out := map[string]index.Removal{}
	for _, r := range rs {
		out[r.FullName] = r
	}
	return out
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// Remove is a rename into .starvault/removed/, its sources never add the
// repo back, and Restore is a rename back with no download (spec §3.6).
func TestRemoveAndRestore(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	rv := repoNamed(t, s, "owner1/repo1")
	if err := os.WriteFile(filepath.Join(rv.Path, "NOTE.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, prob := s.Remove(ctx, []int64{rv.ID}, false)
	if prob != nil {
		t.Fatal(prob)
	}
	if len(res.Removed) != 1 || res.Names[0] != "owner1/repo1" {
		t.Fatalf("result %+v", res)
	}
	moved := filepath.Join(w.vaultDir, ".starvault", "removed", "101", "repo1")
	if exists(rv.Path) || !exists(filepath.Join(moved, "NOTE.txt")) {
		t.Fatalf("the folder moves into Removed: %v %v", exists(rv.Path), exists(moved))
	}
	if exists(filepath.Dir(rv.Path)) {
		t.Error("an owner folder left empty is tidied")
	}
	if c := counts(t, s); c.Total != 2 || c.Removed != 1 || c.RemovedBytes <= 0 {
		t.Errorf("counts after removing: total %d removed %d (%d bytes)", c.Total, c.Removed, c.RemovedBytes)
	}
	if r, ok := removedNames(t, s)["owner1/repo1"]; !ok || r.Reason != index.RemovedByUser || r.Irreplaceable != "" {
		t.Errorf("Removed lists it: %+v", r)
	}
	if !hasActivity(t, s, "removed") {
		t.Error("Activity says it was removed")
	}

	// Several star listings later it's still removed.
	time.Sleep(time.Second)
	if c := counts(t, s); c.Total != 2 {
		t.Errorf("a source added the removed repo back: total %d", c.Total)
	}

	if prob := s.Restore(ctx, []int64{rv.ID}); prob != nil {
		t.Fatal(prob)
	}
	back := repoNamed(t, s, "owner1/repo1")
	if back.Path != rv.Path || back.Status != domain.StatusSafe {
		t.Errorf("restored at %s (%s), want %s", back.Path, back.Status, rv.Path)
	}
	if b, _ := os.ReadFile(filepath.Join(rv.Path, "NOTE.txt")); string(b) != "mine" {
		t.Error("restoring is a rename back, so the folder is as it was")
	}
	if exists(filepath.Join(w.vaultDir, ".starvault", "removed", "101")) {
		t.Error("its removed folder is tidied")
	}
	if c := counts(t, s); c.Total != 3 || c.Removed != 0 {
		t.Errorf("counts after restoring: total %d removed %d", c.Total, c.Removed)
	}
}

// Removing a repo that may be the only copy asks first (spec §3.6).
func TestRemoveAsksForIrreplaceable(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	w.gh.Delete(102)
	waitFor(t, "gone confirmed", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusGone] == 1 })
	gone := repoNamed(t, s, "owner2/repo2")
	other := repoNamed(t, s, "owner0/repo0")

	_, prob := s.Remove(ctx, []int64{gone.ID, other.ID}, false)
	if prob == nil || prob.Code != domain.CodeIrreplaceable || prob.Sentence != "repo2 is gone from GitHub. This may be the only copy that exists. Remove it anyway?" {
		t.Fatalf("problem %+v", prob)
	}
	if c := counts(t, s); c.Total != 3 {
		t.Fatal("asking removes nothing")
	}
	res, prob := s.Remove(ctx, []int64{gone.ID, other.ID}, true)
	if prob != nil || len(res.Removed) != 2 {
		t.Fatalf("confirmed: %+v %v", res, prob)
	}
	if r := removedNames(t, s)["owner2/repo2"]; r.Irreplaceable != index.IrreplaceableGone {
		t.Errorf("irreplaceable %q", r.Irreplaceable)
	}

	// Empty removed deletes the ordinary one only.
	er, prob := s.EmptyRemoved(ctx)
	if prob != nil || er.Deleted != 1 || er.Kept != 1 || er.Bytes <= 0 {
		t.Fatalf("empty: %+v %v", er, prob)
	}
	if exists(filepath.Join(w.vaultDir, ".starvault", "removed", "100")) || !exists(filepath.Join(w.vaultDir, ".starvault", "removed", "102")) {
		t.Error("Empty removed deletes ordinary repos only")
	}
	if _, ok := removedNames(t, s)["owner0/repo0"]; ok {
		t.Error("a deleted repo leaves the Removed list")
	}

	// Restoring a gone repo whose files are kept works; deleting it
	// permanently is explicit.
	if prob := s.DeletePermanently(ctx, []int64{gone.ID}); prob != nil {
		t.Fatal(prob)
	}
	if exists(filepath.Join(w.vaultDir, ".starvault", "removed", "102")) || len(removedNames(t, s)) != 0 {
		t.Error("Delete permanently deletes it")
	}
	if !hasActivity(t, s, "deleted") {
		t.Error("Activity says it was deleted")
	}
	// The name is free again, and the tombstone keeps it out of the vault.
	if c := counts(t, s); c.Total != 1 || c.Removed != 0 {
		t.Errorf("counts %d %d", c.Total, c.Removed)
	}
}

// Removing cancels a download in flight; restoring a repo that was never
// kept downloads it.
func TestRemoveCancelsDownload(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, nil)
	g := gated(s)
	w.keepAll(t, s, 2)
	if err := w.fx.Add(testsupport.FixtureSpec{FullName: "new/star", Commits: 1}); err != nil {
		t.Fatal(err)
	}
	g.hold("new/star", true)
	w.gh.Star("maya-dev", &testsupport.FakeRepo{ID: 500, FullName: "new/star", SizeKB: 5, DefaultBranch: "main", PushedAt: time.Now()}, time.Now())
	waitFor(t, "the download to start", 20*time.Second, func() bool {
		r := repoNamed(t, s, "new/star")
		return r.ID != 0 && isActive(t, s, r.ID)
	})
	id := repoNamed(t, s, "new/star").ID
	if _, prob := s.Remove(ctx, []int64{id}, false); prob != nil {
		t.Fatal(prob)
	}
	if isActive(t, s, id) || exists(filepath.Join(w.vaultDir, ".starvault", "staging", "500")) {
		t.Error("the download stops and its staging goes")
	}
	g.hold("new/star", false)
	if prob := s.Restore(ctx, []int64{id}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "downloaded after restoring", 20*time.Second, func() bool { return repoNamed(t, s, "new/star").Status == domain.StatusSafe })
}

// After RemovedKeep, ordinary removed repos go to the Trash; if the Trash
// refuses, they stay in Removed.
func TestRemovedGoToTrash(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, func(c *Config) { c.RemovedKeep = time.Millisecond })
	w.keepAll(t, s, 2)
	refuse := func(string) error { return os.ErrPermission }
	w.trash.Store(&refuse)
	id := repoNamed(t, s, "owner0/repo0").ID
	if _, prob := s.Remove(ctx, []int64{id}, false); prob != nil {
		t.Fatal(prob)
	}
	again := func() {
		s.v.mu.Lock()
		s.v.nextTrash = time.Time{}
		s.v.lastSlow = time.Time{}
		s.v.mu.Unlock()
		s.v.kick()
	}
	again()
	time.Sleep(300 * time.Millisecond)
	if _, ok := removedNames(t, s)["owner0/repo0"]; !ok {
		t.Fatal("a refused Trash leaves it in Removed")
	}

	bin := t.TempDir()
	accept := func(p string) error { return os.Rename(p, filepath.Join(bin, filepath.Base(p))) }
	w.trash.Store(&accept)
	again()
	waitFor(t, "trashed", 5*time.Second, func() bool { _, ok := removedNames(t, s)["owner0/repo0"]; return !ok })
	if !exists(filepath.Join(bin, "repo0", ".git")) || exists(filepath.Join(w.vaultDir, ".starvault", "removed", "100")) {
		t.Error("the folder went to the Trash, named as it was")
	}
	if !hasActivity(t, s, "trashed") {
		t.Error("Activity says it went to the Trash")
	}
}

// Folders changed by hand (system design §3.9): a folder moved inside the
// vault is found by its sidecar; one deleted is recorded as removed and
// Restore downloads it again. A Remove or Restore a crash interrupted is
// finished.
func TestFoldersChangedByHand(t *testing.T) {
	w := newWorld(t, 4, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 4)

	moved := repoNamed(t, s, "owner0/repo0")
	to := filepath.Join(w.vaultDir, "mine", "repo0-copy")
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved.Path, to); err != nil {
		t.Fatal(err)
	}
	deleted := repoNamed(t, s, "owner1/repo1")
	if err := os.RemoveAll(deleted.Path); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the moved folder found", 5*time.Second, func() bool { return repoNamed(t, s, "owner0/repo0").Path == to })
	waitFor(t, "the deleted one removed", 5*time.Second, func() bool {
		r, ok := removedNames(t, s)["owner1/repo1"]
		return ok && r.Reason == index.RemovedMissing && !r.Kept
	})
	if !hasActivity(t, s, "folderFound") || !hasActivity(t, s, "folderMissing") {
		t.Errorf("Activity: %v", activityKinds(t, s))
	}
	if prob := s.Restore(ctx, []int64{deleted.ID}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "downloaded again", 20*time.Second, func() bool { return repoNamed(t, s, "owner1/repo1").Status == domain.StatusSafe })

	// A crash after the rename into Removed, before the index knew.
	half := repoNamed(t, s, "owner2/repo2")
	dir := filepath.Join(w.vaultDir, ".starvault", "removed", "102")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(half.Path, filepath.Join(dir, "repo2")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the removal finished", 5*time.Second, func() bool {
		r, ok := removedNames(t, s)["owner2/repo2"]
		return ok && r.Reason == index.RemovedByUser
	})
	// A crash after the rename back, before the index knew.
	if err := os.Rename(filepath.Join(dir, "repo2"), half.Path); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(dir)
	waitFor(t, "the restore finished", 5*time.Second, func() bool { return repoNamed(t, s, "owner2/repo2").Status == domain.StatusSafe })
}
