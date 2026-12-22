package testsupport

import (
	"context"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
)

// World changes a FakeGitHub and its GitFixtures together, the way things
// change on GitHub: a push moves pushed_at and the repo's branch; a rename
// moves the API name and the clone URL. The fakegithub tool's control
// endpoint and the soak run drive it.
type World struct {
	GH    *FakeGitHub
	Git   *GitFixtures
	Login string
	// Now is the clock for pushed_at and starred_at; time.Now by default.
	Now func() time.Time

	mu        sync.Mutex
	repos     map[int64]*FakeRepo
	unstarred map[int64]bool
	branches  map[int64][]string // side branches the world created
	log       []string
}

// NewWorld wraps a fake whose user already has its stars.
func NewWorld(gh *FakeGitHub, fx *GitFixtures, login string) *World {
	w := &World{GH: gh, Git: fx, Login: login, Now: time.Now,
		repos: map[int64]*FakeRepo{}, unstarred: map[int64]bool{}, branches: map[int64][]string{}}
	gh.Change(func() {
		for _, s := range gh.users[strings.ToLower(login)].Starred {
			w.repos[s.Repo.ID] = s.Repo
		}
	})
	return w
}

// IDs lists the world's repos, in id order.
func (w *World) IDs() []int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids := make([]int64, 0, len(w.repos))
	for id := range w.repos {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Find returns a repo's id by its current full name (case-insensitive),
// also of one that isn't starred.
func (w *World) Find(fullName string) (id int64, ok bool) {
	w.GH.Change(func() {
		for i, r := range w.GH.repos {
			if strings.EqualFold(r.FullName, fullName) {
				id, ok = i, true
			}
		}
	})
	return id, ok
}

// Name is a repo's current full name.
func (w *World) Name(id int64) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.name(w.repos[id])
}

func (w *World) name(r *FakeRepo) string {
	if r == nil {
		return ""
	}
	var n string
	w.GH.Change(func() { n = r.FullName })
	return n
}

// Log is what the world changed, oldest first.
func (w *World) Log() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.log...)
}

func (w *World) note(format string, a ...any) {
	w.mu.Lock()
	w.log = append(w.log, w.Now().UTC().Format(time.TimeOnly)+" "+fmt.Sprintf(format, a...))
	w.mu.Unlock()
}

func (w *World) repo(id int64) (*FakeRepo, string, error) {
	w.mu.Lock()
	r := w.repos[id]
	w.mu.Unlock()
	if r == nil {
		r = w.GH.Repo(id) // one nobody starred
	}
	if r == nil {
		return nil, "", fmt.Errorf("no repo %d", id)
	}
	return r, w.name(r), nil
}

// Push adds a commit to the default branch.
func (w *World) Push(id int64) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	if _, err := w.Git.Push(name, "main"); err != nil {
		return err
	}
	w.GH.Touch(id, w.Now())
	w.note("push %s", name)
	return nil
}

// Rewrite force-pushes the default branch.
func (w *World) Rewrite(id int64) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	if _, err := w.Git.Rewrite(name, "main", 0); err != nil {
		return err
	}
	w.GH.Touch(id, w.Now())
	w.note("rewrite %s", name)
	return nil
}

// Branch creates a side branch at the default branch's tip.
func (w *World) Branch(id int64, branch string) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	if err := w.Git.CreateBranch(name, branch, "main"); err != nil {
		return err
	}
	w.mu.Lock()
	w.branches[id] = append(w.branches[id], branch)
	w.mu.Unlock()
	w.GH.Touch(id, w.Now())
	w.note("branch %s %s", name, branch)
	return nil
}

// DeleteBranch deletes a branch.
func (w *World) DeleteBranch(id int64, branch string) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	if err := w.Git.DeleteRef(name, branch); err != nil {
		return err
	}
	w.mu.Lock()
	bs := w.branches[id]
	for i, b := range bs {
		if b == branch {
			w.branches[id] = append(bs[:i:i], bs[i+1:]...)
			break
		}
	}
	w.mu.Unlock()
	w.GH.Touch(id, w.Now())
	w.note("delete branch %s %s", name, branch)
	return nil
}

// Unstar takes the repo out of the user's stars.
func (w *World) Unstar(id int64) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	w.GH.Unstar(w.Login, id)
	w.mu.Lock()
	w.unstarred[id] = true
	w.mu.Unlock()
	w.note("unstar %s", name)
	return nil
}

// Star stars the repo again, at the top of the list.
func (w *World) Star(id int64) error {
	r, name, err := w.repo(id)
	if err != nil {
		return err
	}
	w.GH.Unstar(w.Login, id) // never twice in the list
	w.GH.Star(w.Login, r, w.Now())
	w.mu.Lock()
	delete(w.unstarred, id)
	w.mu.Unlock()
	w.note("star %s", name)
	return nil
}

// Add creates a new small repo on GitHub, and stars it.
func (w *World) Add(fullName string) (int64, error) {
	if _, ok := w.Find(fullName); ok {
		return 0, fmt.Errorf("%s exists", fullName)
	}
	if err := w.Git.Add(FixtureSpec{FullName: fullName, Commits: 2, Files: map[string]string{"README.md": "# " + fullName + "\n"}}); err != nil {
		return 0, err
	}
	id := int64(1)
	if ids := w.IDs(); len(ids) > 0 {
		id = ids[len(ids)-1] + 1
	}
	r := &FakeRepo{ID: id, FullName: fullName, SizeKB: 30, DefaultBranch: "main", PushedAt: w.Now()}
	w.mu.Lock()
	w.repos[id] = r
	w.mu.Unlock()
	w.GH.Star(w.Login, r, w.Now())
	w.note("add %s", fullName)
	return id, nil
}

// Rename gives the repo a new name on GitHub and a new clone URL.
func (w *World) Rename(id int64, to string) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	if err := w.Git.Rename(name, to); err != nil {
		return err
	}
	w.GH.Rename(id, to)
	w.note("rename %s → %s", name, to)
	return nil
}

// Delete makes GitHub answer 404 for the repo. Its git repo stays, so
// Restore can bring it back.
func (w *World) Delete(id int64) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	w.GH.Delete(id)
	w.note("delete %s", name)
	return nil
}

// Block makes GitHub answer 451 for the repo with a block reason.
func (w *World) Block(id int64, reason string) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	w.GH.BlockRepo(id, reason)
	w.note("block %s (%s)", name, reason)
	return nil
}

// Restore serves a deleted or blocked repo again.
func (w *World) Restore(id int64) error {
	_, name, err := w.repo(id)
	if err != nil {
		return err
	}
	w.GH.Restore(id)
	w.note("restore %s", name)
	return nil
}

// Churn changes random repos every interval until ctx ends: mostly pushes,
// some rewrites and branches, now and then an unstar, rename or deletion,
// each later undone. skip leaves repos alone (for example large ones).
// It returns the first error, or nil when ctx ends.
func (w *World) Churn(ctx context.Context, every time.Duration, seed int64, skip func(int64) bool) error {
	rnd := rand.New(rand.NewSource(seed))
	t := time.NewTicker(every)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		var ids []int64
		for _, id := range w.IDs() {
			if skip == nil || !skip(id) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		id := ids[rnd.Intn(len(ids))]
		r, _, _ := w.repo(id)
		var gone bool
		w.GH.Change(func() { gone = r.Gone || r.Block != "" })
		w.mu.Lock()
		unstarred, branches := w.unstarred[id], append([]string(nil), w.branches[id]...)
		w.mu.Unlock()
		n++
		var err error
		switch roll := rnd.Intn(100); {
		case gone:
			err = w.Restore(id)
		case unstarred:
			err = w.Star(id)
		case roll < 55:
			err = w.Push(id)
		case roll < 65:
			err = w.Rewrite(id)
		case roll < 75:
			err = w.Branch(id, fmt.Sprintf("churn-%d", n))
		case roll < 85 && len(branches) > 0:
			err = w.DeleteBranch(id, branches[rnd.Intn(len(branches))])
		case roll < 90:
			err = w.Unstar(id)
		case roll < 93:
			owner, repo, _ := strings.Cut(w.Name(id), "/")
			err = w.Rename(id, fmt.Sprintf("%s/%s-r%d", owner, strings.Split(repo, "-r")[0], n))
		case roll < 95:
			err = w.Delete(id)
		default:
			err = w.Push(id)
		}
		if err != nil {
			return err
		}
	}
}
