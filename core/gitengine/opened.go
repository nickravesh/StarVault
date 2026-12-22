package gitengine

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"starvault/core/domain"
)

// A preserved version is opened as a git worktree: a second folder that
// shares the repo's history, so opening one costs only its files.

// openedReason starts the note git keeps with StarVault's worktrees, which
// ends with the preserved ref. They're locked, so git doesn't forget them
// while the vault's drive is away, and a rebuilt index can find them.
const openedReason = "Opened by StarVault: "

// OpenVersion checks a preserved version out into path, a new folder.
func (e *Engine) OpenVersion(ctx context.Context, dir, ref, commit, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	_, err := e.run(ctx, dir, "worktree", "add", "-q", "--detach", "--lock", "--reason", openedReason+ref, path, commit+"^{commit}")
	if err != nil {
		return localError(err, "StarVault couldn't open that version.")
	}
	return nil
}

// localError says what failed in something that needs no network, so it
// isn't tried again on its own.
func localError(err error, sentence string) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if low := strings.ToLower(err.Error()); strings.Contains(low, "no space left") || strings.Contains(low, "disk quota") {
		return domain.NewProblem(domain.CodeDiskMargin, domain.ScopeRepo, "The disk is full.", err.Error())
	}
	return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, sentence, err.Error())
}

// VersionSize is how much space a version's files take.
func (e *Engine) VersionSize(ctx context.Context, dir, commit string) (int64, error) {
	n, _, err := e.treeSize(ctx, dir, commit)
	return n, err
}

// OpenedVersion is a worktree StarVault made.
type OpenedVersion struct {
	Ref  string // the preserved ref it shows
	Name string // its folder's name

	record string // what git keeps about it, in the repo's .git folder
	path   string // where git thinks it is
}

// OpenedVersions lists the worktrees StarVault made of a repo, wherever
// they are now. It reads git's own files, because git can't follow them
// after the vault has moved.
func (e *Engine) OpenedVersions(dir string) ([]OpenedVersion, error) {
	records := filepath.Join(dir, ".git", "worktrees")
	entries, err := os.ReadDir(records)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []OpenedVersion
	for _, entry := range entries {
		record := filepath.Join(records, entry.Name())
		reason, err := os.ReadFile(filepath.Join(record, "locked"))
		if err != nil {
			continue
		}
		ref, ours := strings.CutPrefix(strings.TrimSpace(string(reason)), openedReason)
		gitFile, err := os.ReadFile(filepath.Join(record, "gitdir"))
		if !ours || err != nil {
			continue
		}
		path := filepath.Dir(filepath.FromSlash(strings.TrimSpace(string(gitFile))))
		out = append(out, OpenedVersion{Ref: ref, Name: filepath.Base(path), record: record, path: path})
	}
	return out, nil
}

// ForgetVersion removes what a repo's git folder knows about an opened
// version whose folder is gone.
func (e *Engine) ForgetVersion(dir, path string) error {
	all, err := e.OpenedVersions(dir)
	if err != nil {
		return err
	}
	for _, o := range all {
		if o.Name == filepath.Base(path) {
			if err := os.RemoveAll(o.record); err != nil {
				return err
			}
			_ = os.Remove(filepath.Dir(o.record)) // if it was the last
		}
	}
	return nil
}

// RelinkVersion makes an opened version and its repo find each other again
// after either was moved. It does nothing if they already do.
func (e *Engine) RelinkVersion(ctx context.Context, dir, path string) error {
	all, err := e.OpenedVersions(dir)
	if err != nil {
		return err
	}
	for _, o := range all {
		if o.Name != filepath.Base(path) {
			continue
		}
		gitFile := filepath.Join(path, ".git")
		b, _ := os.ReadFile(gitFile)
		to := filepath.FromSlash(strings.TrimSpace(strings.TrimPrefix(string(b), "gitdir:")))
		if sameFile(to, o.record) && sameFile(filepath.Join(o.path, ".git"), gitFile) {
			return nil
		}
	}
	if _, err := e.run(ctx, dir, "worktree", "repair", path); err != nil {
		return localError(err, "StarVault couldn't connect that version to its repo again.")
	}
	return nil
}

func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// VersionEdited reports whether an opened version has changes or commits
// of the user's.
func (e *Engine) VersionEdited(ctx context.Context, path, commit string) (bool, error) {
	if edited, err := e.dirty(ctx, path); edited || err != nil {
		return edited, err
	}
	head := e.revParse(ctx, path, "HEAD")
	return head == "" || head != e.revParse(ctx, path, commit+"^{commit}"), nil
}

// FolderChanges is what the user did in a repo's folder.
type FolderChanges struct {
	Branch  string         `json:"branch"` // "" when it's on no branch
	Files   []FileChange   `json:"files"`
	Commits []FolderCommit `json:"commits"` // the user's own, newest first
	// How many more there are than listed.
	MoreFiles   int `json:"moreFiles"`
	MoreCommits int `json:"moreCommits"`
}

// FileChange is one changed file, or a new folder (its path ends in "/").
type FileChange struct {
	Path string `json:"path"`
	Kind string `json:"kind"`           // changed, new, deleted or renamed
	From string `json:"from,omitempty"` // a renamed file's old path
}

// FolderCommit is a commit that's only in the folder.
type FolderCommit struct {
	ID      string    `json:"id"`
	Subject string    `json:"subject"`
	At      time.Time `json:"at,omitzero"`
}

// Changes lists what's in the folder that StarVault didn't put there, up to
// limit files and limit commits.
func (e *Engine) Changes(ctx context.Context, dir string, limit int) (FolderChanges, error) {
	c := FolderChanges{Files: []FileChange{}, Commits: []FolderCommit{}}
	head, _ := e.run(ctx, dir, "symbolic-ref", "-q", "HEAD")
	c.Branch = strings.TrimPrefix(strings.TrimSpace(string(head)), "refs/heads/")
	out, err := e.run(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=all")
	if err != nil {
		return c, localError(err, "StarVault couldn't read what changed in this folder.")
	}
	files := parseStatus(string(out))
	c.MoreFiles = max(len(files)-limit, 0)
	c.Files = append(c.Files, files[:len(files)-c.MoreFiles]...)

	if e.revParse(ctx, dir, "HEAD") == "" {
		return c, nil // nothing committed yet
	}
	own := []string{"HEAD", "--not", "--glob=refs/starvault", "--remotes=origin"}
	out, err = e.run(ctx, dir, append([]string{"log", "-z", "--format=%H%n%ct%n%s", "--max-count=" + strconv.Itoa(limit)}, own...)...)
	if err != nil {
		return c, localError(err, "StarVault couldn't read what changed in this folder.")
	}
	for entry := range strings.SplitSeq(strings.TrimRight(string(out), "\x00"), "\x00") {
		f := strings.SplitN(entry, "\n", 3)
		if len(f) != 3 {
			continue
		}
		at, _ := strconv.ParseInt(f[1], 10, 64)
		c.Commits = append(c.Commits, FolderCommit{ID: f[0], Subject: f[2], At: time.Unix(at, 0).UTC()})
	}
	if len(c.Commits) == limit {
		if out, err = e.run(ctx, dir, append([]string{"rev-list", "--count"}, own...)...); err == nil {
			n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
			c.MoreCommits = max(n-limit, 0)
		}
	}
	return c, nil
}

// parseStatus reads git status --porcelain=v1 -z.
func parseStatus(out string) []FileChange {
	var files []FileChange
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		if len(parts[i]) < 4 {
			continue
		}
		code, f := parts[i][:2], FileChange{Path: parts[i][3:], Kind: "changed"}
		switch {
		case strings.ContainsAny(code, "RC"):
			if i++; i < len(parts) { // the old path follows
				f.From = parts[i]
			}
			f.Kind = "renamed"
			if strings.Contains(code, "C") {
				f.Kind, f.From = "new", ""
			}
		case strings.Contains(code, "D"):
			f.Kind = "deleted"
		case code == "??" || strings.Contains(code, "A"):
			f.Kind = "new"
		}
		files = append(files, f)
	}
	return files
}

// SubmoduleURLs lists where a repo's submodules come from, as its
// .gitmodules says: possibly relative to the repo's own address.
func (e *Engine) SubmoduleURLs(ctx context.Context, dir string) []string {
	out, err := e.run(ctx, dir, "config", "--blob", "HEAD:.gitmodules", "-z", "--get-regexp", `^submodule\..*\.url$`)
	if err != nil {
		return nil // no .gitmodules, or none in it
	}
	var urls []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if _, url, ok := strings.Cut(entry, "\n"); ok && url != "" {
			urls = append(urls, url)
		}
	}
	return urls
}
