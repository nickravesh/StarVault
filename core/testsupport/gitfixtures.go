package testsupport

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// GitFixtures builds bare repos laid out as <Root>/<owner>/<repo>.git, so a
// git engine pointed at BaseURL() downloads them as if from GitHub.
type GitFixtures struct {
	Root string
}

// NewGitFixtures creates fixtures under root.
func NewGitFixtures(root string) *GitFixtures { return &GitFixtures{Root: root} }

// BaseURL is the file:// URL that stands in for https://github.com/.
// On Windows the drive letter needs a leading slash: file:///C:/….
func (g *GitFixtures) BaseURL() string {
	p := filepath.ToSlash(g.Root)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + p + "/"
}

// FixtureSpec describes a fixture repo.
type FixtureSpec struct {
	FullName string
	// Files in the latest commit (path → content).
	Files map[string]string
	// Commits is how many commits to create (at least 1 unless Empty).
	Commits int
	// Branches and Tags to create at the latest commit, besides main.
	Branches []string
	Tags     []string
	// Empty makes a repo with no commits.
	Empty bool
	// BigFileBytes adds a file of that many incompressible bytes.
	BigFileBytes int64
	// DotGitAttack adds a tree entry named ".git", which fsck must reject.
	DotGitAttack bool
}

// Add creates a fixture repo.
func (g *GitFixtures) Add(s FixtureSpec) error {
	bare := filepath.Join(g.Root, filepath.FromSlash(s.FullName)+".git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		return err
	}
	if _, err := fixtureGit("", "init", "-q", "--bare", "-b", "main", bare); err != nil {
		return err
	}
	if s.Empty {
		return nil
	}
	work, err := os.MkdirTemp("", "sv-fixture-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if _, err := fixtureGit("", "init", "-q", "-b", "main", work); err != nil {
		return err
	}
	if s.Commits < 1 {
		s.Commits = 1
	}
	for i := 1; i <= s.Commits; i++ {
		if err := os.WriteFile(filepath.Join(work, "HISTORY.txt"), []byte(fmt.Sprintf("commit %d\n", i)), 0o644); err != nil {
			return err
		}
		if i == s.Commits {
			files := s.Files
			if files == nil {
				files = map[string]string{"README.md": "# " + s.FullName + "\n"}
			}
			for p, c := range files {
				full := filepath.Join(work, filepath.FromSlash(p))
				os.MkdirAll(filepath.Dir(full), 0o755)
				if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
					return err
				}
			}
			if s.BigFileBytes > 0 {
				b := make([]byte, s.BigFileBytes)
				x := uint32(2463534242)
				for j := range b {
					x ^= x << 13
					x ^= x >> 17
					x ^= x << 5
					b[j] = byte(x)
				}
				if err := os.WriteFile(filepath.Join(work, "big.bin"), b, 0o644); err != nil {
					return err
				}
			}
		}
		if _, err := fixtureGit(work, "add", "-A"); err != nil {
			return err
		}
		if _, err := fixtureGit(work, "commit", "-q", "-m", fmt.Sprintf("commit %d", i)); err != nil {
			return err
		}
	}
	if s.DotGitAttack {
		if err := addDotGitCommit(work); err != nil {
			return err
		}
	}
	for _, b := range s.Branches {
		if _, err := fixtureGit(work, "branch", b); err != nil {
			return err
		}
	}
	for _, t := range s.Tags {
		if _, err := fixtureGit(work, "tag", "-a", "-m", t, t); err != nil {
			return err
		}
	}
	_, err = fixtureGit(work, "push", "-q", "--mirror", bare)
	return err
}

// addDotGitCommit commits a tree containing an entry named ".git".
func addDotGitCommit(work string) error {
	blob, err := fixtureGitIn(work, "hello\n", "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	inner, err := fixtureGitIn(work, "100644 blob "+blob+"\tconfig\n", "mktree")
	if err != nil {
		return err
	}
	raw, _ := hex.DecodeString(inner)
	var tree bytes.Buffer
	tree.WriteString("40000 .git\x00")
	tree.Write(raw)
	bad, err := fixtureGitIn(work, tree.String(), "hash-object", "-w", "-t", "tree", "--literally", "--stdin")
	if err != nil {
		return err
	}
	commit, err := fixtureGit(work, "commit-tree", bad, "-p", "HEAD", "-m", "evil")
	if err != nil {
		return err
	}
	_, err = fixtureGit(work, "update-ref", "refs/heads/main", strings.TrimSpace(commit))
	return err
}

func fixtureGit(dir string, args ...string) (string, error) {
	return fixtureGitIn(dir, "", args...)
}

func fixtureGitIn(dir, stdin string, args ...string) (string, error) {
	return fixtureGitEnv(dir, stdin, nil, args...)
}

func fixtureGitEnv(dir, stdin string, extra []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), extra...), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, errb.String())
	}
	return strings.TrimSpace(out.String()), nil
}
