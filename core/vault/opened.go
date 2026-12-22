package vault

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/github"
	"starvault/core/index"
)

// A preserved version opens as a folder of its own under .starvault/opened/,
// so the repo's folder is never disturbed and scripts that walk the vault
// see only real repos (system design §3.5).

const openedDir = ".starvault/opened"

// changesListed is how many changed files, and commits, Show changes lists.
const changesListed = 200

// openedPath returns the folder of an opened version. The index may have
// come with the vault from elsewhere, and closing deletes the folder, so
// only a folder directly inside .starvault/opened counts.
func (v *openVault) openedPath(rel string) (string, error) {
	dir, name := path.Split(rel)
	if path.Clean(dir) != openedDir || !filepath.IsLocal(name) || strings.ContainsAny(name, `/\:`) || name == "." {
		return "", fmt.Errorf("unexpected folder for an opened version: %q", rel)
	}
	parent := filepath.Join(v.path, filepath.FromSlash(openedDir))
	for _, p := range []string{parent, filepath.Join(parent, name)} {
		if st, err := os.Lstat(p); err == nil && !st.IsDir() {
			return "", fmt.Errorf("%s isn't a folder", p)
		}
	}
	return filepath.Join(parent, name), nil
}

// version finds a repo's preserved version.
func version(rv RepoView, id int64) (index.PreservedVersion, *domain.Problem) {
	for _, p := range rv.Preserved {
		if p.ID == id {
			return p, nil
		}
	}
	return index.PreservedVersion{}, domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeRepo, "That version isn't in the vault any more.", "")
}

// OpenPreserved opens a preserved version with an opener from Openers. The
// first time, it's checked out into a folder of its own; Close removes that.
func (s *Service) OpenPreserved(ctx context.Context, repoID, versionID int64, opener string) *domain.Problem {
	dir, prob := s.keptPath(ctx, repoID)
	if prob != nil {
		return prob
	}
	rv, prob := s.keptRepo(ctx, repoID)
	if prob != nil {
		return prob
	}
	p, prob := version(rv, versionID)
	if prob != nil {
		return prob
	}
	v, prob := s.vault()
	if prob != nil {
		return prob
	}
	to := ""
	if p.OpenedPath != "" {
		if at, err := v.openedPath(p.OpenedPath); err == nil && exists(at) {
			to = at
		}
	}
	if to == "" {
		if prob := v.writable(); prob != nil {
			return prob
		}
		prob = v.holdRepo(repoID, func() *domain.Problem {
			to, prob = v.checkOut(dir, rv, p)
			return prob
		})
		if prob != nil {
			return prob
		}
	}
	if err := s.cfg.Opener.Open(opener, to); err != nil {
		return domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "StarVault couldn't open that app.", err.Error())
	}
	return nil
}

// checkOut makes an opened version's folder and records it.
func (v *openVault) checkOut(dir string, rv RepoView, p index.PreservedVersion) (string, *domain.Problem) {
	size, err := v.git.VersionSize(v.ctx, dir, p.Commit)
	if err != nil {
		return "", domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "StarVault couldn't read that version.", err.Error())
	}
	room, err := v.disk.Reserve(size)
	if err != nil {
		var full *diskguard.ErrNoRoom
		if errors.As(err, &full) {
			return "", domain.NewProblem(domain.CodeDiskMargin, domain.ScopeRepo,
				fmt.Sprintf("There isn't enough free space to open this version. It needs about %s.", humanBytes(size)), err.Error())
		}
		return "", domain.Internal(err)
	}
	defer room.Release()

	// engine@2026-03-02, for the day it was preserved.
	name := safeComponent(repoName(rv.FullName)) + "@" + p.PreservedAt.UTC().Format(time.DateOnly)
	rel, to := "", ""
	for i := 1; ; i++ {
		rel = openedDir + "/" + name
		if i > 1 {
			rel += fmt.Sprintf(" (%d)", i)
		}
		if to, err = v.openedPath(rel); err != nil {
			return "", domain.Internal(err)
		}
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil || i == 1000 {
			return "", domain.Internalf("no free folder for %s: %v", name, err)
		}
	}
	undo := func() {
		_ = v.setAside(to)
		_ = v.git.ForgetVersion(dir, to)
	}
	if err := v.git.OpenVersion(v.ctx, dir, p.PreservedRef, p.Commit, to); err != nil {
		undo()
		return "", problemOf(err)
	}
	size, _ = gitengine.DiskUsage(to)
	rev, err := v.db.SetOpened(context.Background(), p.ID, rel, size)
	if err != nil {
		undo()
		return "", domain.Internal(err)
	}
	v.s.changed(rev, rv.ID)
	return to, nil
}

// setAside deletes a folder in two steps: it's moved to staging whole, so a
// file that's open in another app stops it before anything is deleted, and
// what a crash leaves behind is swept at the next launch.
func (v *openVault) setAside(dir string) error {
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	staging := filepath.Join(v.path, ".starvault", "staging")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}
	aside, err := os.MkdirTemp(staging, "closed-")
	if err != nil {
		return err
	}
	if err := os.Rename(dir, filepath.Join(aside, filepath.Base(dir))); err != nil {
		_ = os.Remove(aside)
		return err
	}
	_ = os.RemoveAll(aside)
	return nil
}

// ClosePreserved deletes an opened version's folder. The version itself
// stays preserved. Unless confirmed, one with the user's changes returns
// version.edited with the question to ask, and stays.
func (s *Service) ClosePreserved(ctx context.Context, repoID, versionID int64, confirmed bool) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	return v.holdRepo(repoID, func() *domain.Problem {
		opened, err := v.db.OpenedVersions(ctx, repoID)
		if err != nil {
			return domain.Internal(err)
		}
		i := slices.IndexFunc(opened, func(o index.Opened) bool { return o.VersionID == versionID })
		if i < 0 {
			return nil // closed already
		}
		if !confirmed && v.edited(ctx, opened[i]) {
			p := domain.NewProblem(domain.CodeVersionEdited, domain.ScopeRepo,
				"You've changed files in this opened version. Closing it deletes them. Close it anyway?", opened[i].Path)
			p.Actions = []string{"closeAnyway"}
			return p
		}
		return v.closeOpened(opened[i])
	})
}

// edited reports whether an opened version may have the user's work in it.
// One that can't be read counts, because closing would delete it.
func (v *openVault) edited(ctx context.Context, o index.Opened) bool {
	at, err := v.openedPath(o.Path)
	if err != nil {
		return false // closeOpened won't touch it either
	}
	if _, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if dir, err := v.repoPath(o.Folder); err == nil {
		_ = v.git.RelinkVersion(ctx, dir, at)
	}
	edited, err := v.git.VersionEdited(ctx, at, o.Commit)
	return edited || err != nil
}

func (v *openVault) closeOpened(o index.Opened) *domain.Problem {
	if at, err := v.openedPath(o.Path); err == nil {
		if err := v.setAside(at); err != nil {
			return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo,
				"StarVault couldn't close this version. If a file in it is open in another app, close it there and try again.", err.Error())
		}
		if dir, err := v.repoPath(o.Folder); err == nil && o.Folder != "" {
			_ = v.git.ForgetVersion(dir, at)
		}
	}
	rev, err := v.db.SetOpened(context.Background(), o.VersionID, "", 0)
	if err != nil {
		return domain.Internal(err)
	}
	v.s.changed(rev, o.RepoID)
	return nil
}

// closeAllOpened closes a repo's opened versions before its folder goes
// away. One with the user's changes stops it: they'd exist nowhere else.
func (v *openVault) closeAllOpened(ctx context.Context, repoID int64, name string) *domain.Problem {
	opened, err := v.db.OpenedVersions(ctx, repoID)
	if err != nil {
		return domain.Internal(err)
	}
	for _, o := range opened {
		if v.edited(ctx, o) {
			return domain.NewProblem(domain.CodeVersionEdited, domain.ScopeRepo,
				fmt.Sprintf("You've changed files in an opened version of %s. Close that version first, then remove the repo.", name), o.Path)
		}
	}
	for _, o := range opened {
		if p := v.closeOpened(o); p != nil {
			return p
		}
	}
	return nil
}

// checkOpened looks after the opened versions: one whose folder the user
// deleted is closed, and one that lost its repo because either was moved
// is connected to it again.
func (v *openVault) checkOpened() {
	opened, err := v.db.OpenedVersions(v.ctx, 0)
	if err != nil || len(opened) == 0 || !v.present() {
		return
	}
	for _, o := range opened {
		if v.ctx.Err() != nil {
			return
		}
		if !v.tryLock(o.RepoID) {
			continue
		}
		v.checkOneOpened(o)
		v.unlock(o.RepoID)
	}
}

func (v *openVault) checkOneOpened(o index.Opened) {
	at, err := v.openedPath(o.Path)
	if err != nil {
		return
	}
	if _, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) {
		_ = v.closeOpened(o)
		return
	}
	if dir, err := v.repoPath(o.Folder); err == nil && o.Folder != "" && exists(dir) {
		_ = v.git.RelinkVersion(v.ctx, dir, at)
	}
}

// findOpened records the versions of a repo that were open when its index
// was lost.
func (v *openVault) findOpened(repoID int64, dir string) {
	found, err := v.git.OpenedVersions(dir)
	if err != nil || len(found) == 0 {
		return
	}
	known, err := v.db.PreservedVersions(v.ctx, repoID)
	if err != nil {
		return
	}
	for _, f := range found {
		rel := openedDir + "/" + f.Name
		at, err := v.openedPath(rel)
		if err != nil || !exists(at) {
			continue
		}
		for _, p := range known {
			if p.PreservedRef == f.Ref && p.OpenedPath == "" {
				size, _ := gitengine.DiskUsage(at)
				if rev, err := v.db.SetOpened(v.ctx, p.ID, rel, size); err == nil {
					v.s.changed(rev, repoID)
				}
			}
		}
	}
}

// Changes lists what the user changed in a repo's folder (Show changes).
func (s *Service) Changes(ctx context.Context, id int64) (gitengine.FolderChanges, *domain.Problem) {
	dir, prob := s.keptPath(ctx, id)
	if prob != nil {
		return gitengine.FolderChanges{}, prob
	}
	v, prob := s.vault()
	if prob != nil {
		return gitengine.FolderChanges{}, prob
	}
	c, err := v.git.Changes(ctx, dir, changesListed)
	if err != nil {
		return c, problemOf(err)
	}
	return c, nil
}

// Submodules are the repos a repo's submodules come from.
type Submodules struct {
	Repos     []string `json:"repos"`     // on GitHub, as owner/name
	Elsewhere int      `json:"elsewhere"` // on other sites, which StarVault can't add
}

// Submodules lists the repos a kept repo uses as submodules, so they can be
// added to the vault too.
func (s *Service) Submodules(ctx context.Context, id int64) (Submodules, *domain.Problem) {
	out := Submodules{Repos: []string{}}
	dir, prob := s.keptPath(ctx, id)
	if prob != nil {
		return out, prob
	}
	rv, prob := s.Repo(ctx, id)
	if prob != nil {
		return out, prob
	}
	v, prob := s.vault()
	if prob != nil {
		return out, prob
	}
	for _, address := range v.git.SubmoduleURLs(ctx, dir) {
		ref := github.ParseRepoRef(submoduleURL(rv.FullName, address))
		switch {
		case ref.FullName == "":
			out.Elsewhere++
		case !slices.ContainsFunc(out.Repos, func(r string) bool { return strings.EqualFold(r, ref.FullName) }):
			out.Repos = append(out.Repos, ref.FullName)
		}
	}
	return out, nil
}

// submoduleURL resolves an address that's relative to the repo's own, such
// as ../other.git, the way git does.
func submoduleURL(fullName, address string) string {
	if !strings.HasPrefix(address, "./") && !strings.HasPrefix(address, "../") {
		return address
	}
	return (&url.URL{Scheme: "https", Host: "github.com", Path: path.Join("/", fullName, address)}).String()
}
