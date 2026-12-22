//go:build !production

package vault

import (
	"testing"
	"time"

	"starvault/core/index"
)

// Find knows the words of a README from the download on, follows its
// changes, and learns them again with a new index.
func TestReadmeWordsInFind(t *testing.T) {
	w := newWorld(t, 3, nil)
	if _, err := w.fx.PushFiles("owner1/repo1", "main", map[string]string{"README.md": "# Repo\n\nA **zanzibarite** lamp.\n"}); err != nil {
		t.Fatal(err)
	}
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 3)
	id := repoNamed(t, s, "owner1/repo1").ID
	found := func(s *Service, word string) func() bool {
		return func() bool {
			ids, prob := s.ListIDs(ctx, word, index.SortName)
			if prob != nil {
				t.Fatal(prob)
			}
			return len(ids) == 1 && ids[0] == id
		}
	}
	waitFor(t, "a word in a README", 10*time.Second, found(s, "zanzibarite"))

	if _, err := w.fx.PushFiles("owner1/repo1", "main", map[string]string{"README.md": "# Repo\n\nNow a quokkaesque lamp.\n"}); err != nil {
		t.Fatal(err)
	}
	w.gh.Touch(101, time.Now())
	waitFor(t, "the README's new word", 20*time.Second, found(s, "quokkaesque"))
	if found(s, "zanzibarite")() {
		t.Error("a word that's no longer in the README is still found")
	}

	if _, prob := s.Remove(ctx, []int64{id}, false); prob != nil {
		t.Fatal(prob)
	}
	if found(s, "quokkaesque")() {
		t.Error("a removed repo is found by its README")
	}
	if prob := s.Restore(ctx, []int64{id}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "a restored repo's README", 10*time.Second, found(s, "quokkaesque"))

	if _, prob := s.RebuildIndex(ctx); prob != nil {
		t.Fatal(prob)
	}
	id = repoNamed(t, s, "owner1/repo1").ID
	waitFor(t, "the words in a rebuilt index", 20*time.Second, found(s, "quokkaesque"))
}
