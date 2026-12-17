package testsupport

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Changes made to fixture repos after they're created, the way an upstream
// changes on GitHub: pushes, force-pushes, deleted and new branches, moved
// tags, emptied, deleted and renamed repos. They work directly on the bare
// repo with plumbing, so no working copy is needed.

var fixtureSeq atomic.Int64

// Bare is the bare repo's folder for a full name.
func (g *GitFixtures) Bare(fullName string) string {
	return filepath.Join(g.Root, filepath.FromSlash(fullName)+".git")
}

// Head returns the commit (or tag object) a ref points at, or "" if it
// doesn't exist. Short names are tried as branches.
func (g *GitFixtures) Head(fullName, ref string) string {
	if !strings.HasPrefix(ref, "refs/") {
		ref = "refs/heads/" + ref
	}
	out, err := fixtureGit(g.Bare(fullName), "rev-parse", "-q", "--verify", ref)
	if err != nil {
		return ""
	}
	return out
}

// commit makes a commit in a bare repo on top of parent ("" for none),
// adding or replacing files, and returns its id. It doesn't move any ref.
func (g *GitFixtures) commit(bare, parent string, files map[string]string, msg string) (string, error) {
	idx, err := os.CreateTemp("", "sv-index-*")
	if err != nil {
		return "", err
	}
	idx.Close()
	os.Remove(idx.Name())
	defer os.Remove(idx.Name())
	env := []string{"GIT_INDEX_FILE=" + idx.Name()}
	if parent != "" {
		if _, err := fixtureGitEnv(bare, "", env, "read-tree", parent); err != nil {
			return "", err
		}
	}
	for p, c := range files {
		blob, err := fixtureGitEnv(bare, c, env, "hash-object", "-w", "--stdin")
		if err != nil {
			return "", err
		}
		if _, err := fixtureGitEnv(bare, "", env, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+p); err != nil {
			return "", err
		}
	}
	tree, err := fixtureGitEnv(bare, "", env, "write-tree")
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", tree, "-m", msg}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	return fixtureGitEnv(bare, "", env, args...)
}

// Push adds a commit to a branch, as a fast-forward. A branch that doesn't
// exist yet starts from the default branch. It returns the new commit.
func (g *GitFixtures) Push(fullName, branch string) (string, error) {
	return g.PushFiles(fullName, branch, nil)
}

// PushFiles is Push with specific file contents.
func (g *GitFixtures) PushFiles(fullName, branch string, files map[string]string) (string, error) {
	bare := g.Bare(fullName)
	parent := g.Head(fullName, branch)
	if parent == "" {
		parent, _ = fixtureGit(bare, "rev-parse", "-q", "--verify", "HEAD")
	}
	n := fixtureSeq.Add(1)
	all := map[string]string{"HISTORY.txt": fmt.Sprintf("push %d\n", n)}
	for k, v := range files {
		all[k] = v
	}
	sha, err := g.commit(bare, parent, all, fmt.Sprintf("push %d", n))
	if err != nil {
		return "", err
	}
	_, err = fixtureGit(bare, "update-ref", "refs/heads/"+branch, sha)
	return sha, err
}

// Rewrite force-pushes a branch: its tip is replaced by a different commit
// on the tip's parent, so the old tip is no longer in the branch's history.
// extraBytes, if positive, adds that many incompressible bytes.
func (g *GitFixtures) Rewrite(fullName, branch string, extraBytes int64) (string, error) {
	bare := g.Bare(fullName)
	tip := g.Head(fullName, branch)
	if tip == "" {
		return "", fmt.Errorf("%s has no branch %s", fullName, branch)
	}
	parent, _ := fixtureGit(bare, "rev-parse", "-q", "--verify", tip+"^")
	n := fixtureSeq.Add(1)
	files := map[string]string{"HISTORY.txt": fmt.Sprintf("rewritten %d\n", n)}
	if extraBytes > 0 {
		files[fmt.Sprintf("noise-%d.bin", n)] = string(noise(extraBytes, uint32(n)))
	}
	sha, err := g.commit(bare, parent, files, fmt.Sprintf("rewritten %d", n))
	if err != nil {
		return "", err
	}
	_, err = fixtureGit(bare, "update-ref", "refs/heads/"+branch, sha)
	return sha, err
}

func noise(n int64, seed uint32) []byte {
	b := make([]byte, n)
	x := 2463534242 ^ seed*2654435761
	if x == 0 {
		x = 1
	}
	for j := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[j] = byte(x)
	}
	return b
}

// CreateBranch creates a branch at another ref's commit.
func (g *GitFixtures) CreateBranch(fullName, branch, from string) error {
	sha := g.Head(fullName, from)
	if sha == "" {
		return fmt.Errorf("%s has no %s", fullName, from)
	}
	_, err := fixtureGit(g.Bare(fullName), "update-ref", "refs/heads/"+branch, sha)
	return err
}

// DeleteRef deletes a branch ("feature") or any full ref ("refs/tags/v1").
func (g *GitFixtures) DeleteRef(fullName, ref string) error {
	if !strings.HasPrefix(ref, "refs/") {
		ref = "refs/heads/" + ref
	}
	_, err := fixtureGit(g.Bare(fullName), "update-ref", "-d", ref)
	return err
}

// MoveTag points an annotated tag at another ref's commit.
func (g *GitFixtures) MoveTag(fullName, tag, to string) error {
	sha := g.Head(fullName, to)
	if sha == "" {
		return fmt.Errorf("%s has no %s", fullName, to)
	}
	n := fixtureSeq.Add(1)
	_, err := fixtureGit(g.Bare(fullName), "tag", "-f", "-a", "-m", fmt.Sprintf("%s moved %d", tag, n), tag, sha)
	return err
}

// SetDefaultBranch changes which branch the repo's HEAD names.
func (g *GitFixtures) SetDefaultBranch(fullName, branch string) error {
	_, err := fixtureGit(g.Bare(fullName), "symbolic-ref", "HEAD", "refs/heads/"+branch)
	return err
}

// MakeEmpty deletes every ref, leaving a repo with no commits.
func (g *GitFixtures) MakeEmpty(fullName string) error {
	bare := g.Bare(fullName)
	out, err := fixtureGit(bare, "for-each-ref", "--format=%(refname)")
	if err != nil {
		return err
	}
	for _, ref := range strings.Fields(out) {
		if _, err := fixtureGit(bare, "update-ref", "-d", ref); err != nil {
			return err
		}
	}
	return nil
}

// Remove deletes the repo, so downloading it fails as if it were gone.
func (g *GitFixtures) Remove(fullName string) error {
	return os.RemoveAll(g.Bare(fullName))
}

// Rename moves the repo to a new full name.
func (g *GitFixtures) Rename(from, to string) error {
	dst := g.Bare(to)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(g.Bare(from), dst)
}

// Refs lists a repo's refs and what they point at.
func (g *GitFixtures) Refs(fullName string) (map[string]string, error) {
	out, err := fixtureGit(g.Bare(fullName), "for-each-ref", "--format=%(objectname) %(refname)")
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if sha, ref, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			m[ref] = sha
		}
	}
	return m, nil
}
