//go:build !production

package vault

import (
	"os"
	"slices"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
)

// The command line names repos; the running app finds them, and a reader
// beside it sees the same library.
func TestNamedRepos(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	w.loose(t, 700, "acme/new", 12)
	w.loose(t, 701, "acme/repo1", 12)

	added, prob := s.AddNamed(ctx, "acme/new\nacme/repo1\nowner0/repo0\nacme/nothing", "")
	if prob != nil {
		t.Fatal(prob)
	}
	if !slices.Equal(added.Added, []string{"acme/new", "acme/repo1"}) || !slices.Equal(added.InVault, []string{"owner0/repo0"}) ||
		len(added.Restored) != 0 || len(added.Problems) != 1 || added.Problems[0].Problem.Code != domain.CodeRepoNotFound {
		t.Errorf("added %+v", added)
	}
	waitFor(t, "acme/new kept", 20*time.Second, func() bool { return repoNamed(t, s, "acme/new").Status == domain.StatusSafe })

	r, prob := OpenReader(w.dataDir, w.opener, time.Now)
	if prob != nil {
		t.Fatal(prob)
	}
	defer r.Close()
	repo, prob := r.FindRepo(ctx, "new")
	if prob != nil {
		t.Fatal(prob)
	}
	path, prob := r.Path(ctx, repo.ID)
	if prob != nil {
		t.Fatal(prob)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
	if all, _, prob := r.Find(ctx, "", index.SortName); prob != nil || len(all) != 5 {
		t.Errorf("the reader sees %d repos, %v", len(all), prob)
	}
	if _, prob := r.s.writableVault(); prob != nil {
		t.Errorf("the vault is there: %v", prob)
	}

	if names, prob := s.UpdateNamed(ctx, []string{"new", "OWNER2/repo2"}); prob != nil || !slices.Equal(names, []string{"acme/new", "owner2/repo2"}) {
		t.Errorf("updating %v, %v", names, prob)
	}
	for text, code := range map[string]string{"repo1": domain.CodeAmbiguousRepo, "acme/nothing": domain.CodeRepoNotFound} {
		if _, prob := s.UpdateNamed(ctx, []string{"new", text}); prob == nil || prob.Code != code {
			t.Errorf("%s: %v, want %s", text, prob, code)
		}
	}
	if names, prob := s.UpdateNamed(ctx, nil); prob != nil || len(names) != 0 {
		t.Errorf("everything: %v, %v", names, prob)
	}
}
