package vault

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/index"
	"starvault/core/platform"
)

// Removal (spec §3.6, system design §3.9). A removed repo's folder is
// renamed into .starvault/removed/<github id>/, keeping its name, so Undo
// and Restore are a rename back. Its files leave only by Delete permanently,
// Empty removed, or the Trash after 30 days; irreplaceable repos only by an
// explicit Delete permanently.

// RemoveResult says what Remove did, for its Undo banner.
type RemoveResult struct {
	Removed []int64  `json:"removed"`
	Names   []string `json:"names"`
	// Problem is set when some repos couldn't be removed.
	Problem *domain.Problem `json:"problem,omitempty"`
}

// Remove moves repos to the Removed area. Unless confirmed, removing a repo
// that may be the only copy that exists (gone from GitHub, with preserved
// versions, or with the user's changes) returns repo.irreplaceable with the
// question to ask, and removes nothing.
func (s *Service) Remove(ctx context.Context, ids []int64, confirmed bool) (RemoveResult, *domain.Problem) {
	res := RemoveResult{Removed: []int64{}, Names: []string{}}
	v, prob := s.writableVault()
	if prob != nil {
		return res, prob
	}
	rs, err := v.db.ToRemove(ctx, ids)
	if err != nil {
		return res, domain.Internal(err)
	}
	if !confirmed {
		if p := irreplaceableProblem(rs); p != nil {
			return res, p
		}
	}
	v.removedMu.Lock()
	defer v.removedMu.Unlock()
	for _, r := range rs {
		if p := v.remove(ctx, r); p != nil {
			if res.Problem == nil {
				res.Problem = p
			}
			continue
		}
		res.Removed = append(res.Removed, r.ID)
		res.Names = append(res.Names, r.FullName)
	}
	if len(res.Removed) == 0 && res.Problem != nil {
		return res, res.Problem
	}
	return res, nil
}

// irreplaceableProblem is the question Remove asks first (spec §3.6).
func irreplaceableProblem(rs []index.Removal) *domain.Problem {
	var risky []index.Removal
	for _, r := range rs {
		if r.Irreplaceable != "" {
			risky = append(risky, r)
		}
	}
	if len(risky) == 0 {
		return nil
	}
	name := repoName(risky[0].FullName)
	var sentence string
	switch {
	case len(risky) > 1:
		sentence = name + " and " + plural(len(risky)-1, "other repo") + " may be the only copies that exist. Remove them anyway?"
	case risky[0].Irreplaceable == index.IrreplaceableGone:
		sentence = name + " is gone from GitHub. This may be the only copy that exists. Remove it anyway?"
	case risky[0].Irreplaceable == index.IrreplaceablePreserved:
		sentence = name + " has preserved versions GitHub no longer has. This may be the only copy of them. Remove it anyway?"
	default:
		sentence = name + " has your changes, and they exist only in its folder. Remove it anyway?"
	}
	p := domain.NewProblem(domain.CodeIrreplaceable, domain.ScopeRepo, sentence, "")
	p.Actions = []string{"removeAnyway"}
	return p
}

func repoName(fullName string) string {
	if _, name, ok := strings.Cut(fullName, "/"); ok {
		return name
	}
	return fullName
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// remove moves one repo's folder to the Removed area and records it. Any
// operation on the repo is cancelled first.
func (v *openVault) remove(ctx context.Context, r index.Removal) *domain.Problem {
	release, prob := v.claim(ctx, r.ID)
	if prob != nil {
		return prob
	}
	defer release()
	if p := v.closeAllOpened(ctx, r.ID, repoName(r.FullName)); p != nil {
		return p
	}
	reason := index.RemovedByUser
	if r.Kept && r.Folder != "" {
		src := filepath.Join(v.path, filepath.FromSlash(r.Folder))
		if _, err := os.Lstat(src); err == nil {
			if p := v.moveToRemoved(r, src); p != nil {
				return p
			}
		} else {
			reason = index.RemovedMissing // nothing to keep: Restore downloads it again
		}
	}
	rev, err := v.db.MarkRemoved(context.Background(), r.ID, reason, v.s.cfg.Now())
	if err != nil {
		return domain.Internal(err)
	}
	v.s.changed(rev, r.ID)
	v.activity("removed", r.ID, 0, nil)
	return nil
}

func (v *openVault) moveToRemoved(r index.Removal, src string) *domain.Problem {
	dir := v.removedDir(r.GitHubID)
	if entries, _ := os.ReadDir(dir); len(entries) > 0 {
		return domain.Internalf("%s already has files in it", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return domain.Internal(err)
	}
	if err := platform.Rename(src, filepath.Join(dir, path.Base(r.Folder))); err != nil {
		_ = os.Remove(dir)
		return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo,
			"StarVault couldn't move "+repoName(r.FullName)+" to Removed. If a file in it is open in another app, close it and try again.", err.Error())
	}
	// Tidy an owner folder left empty; os.Remove never removes anything else.
	if owner := filepath.Dir(src); owner != v.path {
		_ = os.Remove(owner)
	}
	return nil
}

// removedDir is where a removed repo waits: .starvault/removed/<github id>/.
func (v *openVault) removedDir(githubID int64) string {
	return filepath.Join(v.path, ".starvault", "removed", strconv.FormatInt(githubID, 10))
}

// removedContent finds a removed repo's folder in its removed directory:
// the one folder there, whatever the OS added next to it.
func (v *openVault) removedContent(githubID int64) (string, bool) {
	dir := v.removedDir(githubID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	var found []string
	for _, e := range entries {
		if e.IsDir() {
			found = append(found, filepath.Join(dir, e.Name()))
		}
	}
	if len(found) != 1 {
		return "", false
	}
	return found[0], true
}

// claim takes a repo away from the reconciler for a command that moves its
// folder: it cancels any operation on the repo and waits for it to stop.
// release gives the repo back.
func (v *openVault) claim(ctx context.Context, id int64) (release func(), prob *domain.Problem) {
	busy := domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo, "StarVault is working on this repo. Try again in a moment.", "operation in flight")
	v.mu.Lock()
	if v.locked[id] {
		v.mu.Unlock()
		return nil, busy
	}
	v.locked[id] = true
	j := v.active[id]
	v.mu.Unlock()
	release = func() {
		v.mu.Lock()
		delete(v.locked, id)
		v.mu.Unlock()
		v.kick()
	}
	if j != nil {
		j.cancel()
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		v.mu.Lock()
		_, running := v.active[id]
		v.mu.Unlock()
		if !running {
			return release, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			release()
			return nil, busy
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Removed lists the Removed area, newest first (View → Removed).
func (s *Service) Removed(ctx context.Context) ([]index.Removal, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return nil, prob
	}
	rs, err := v.db.RemovedRepos(ctx, nil)
	if err != nil {
		return nil, domain.Internal(err)
	}
	if rs == nil {
		rs = []index.Removal{}
	}
	for i, r := range rs {
		if r.Irreplaceable == "" && r.Kept {
			rs[i].TrashAt = r.RemovedAt.Add(s.cfg.RemovedKeep)
		}
	}
	return rs, nil
}

// Restore brings removed repos back (Undo, View → Removed → Restore): a
// rename back to their folder, or to a free name if that's taken now. A
// repo whose files are gone downloads again, unless GitHub no longer has it.
func (s *Service) Restore(ctx context.Context, ids []int64) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	if len(ids) == 0 {
		return nil
	}
	rs, err := v.db.RemovedRepos(ctx, ids)
	if err != nil {
		return domain.Internal(err)
	}
	v.removedMu.Lock()
	defer v.removedMu.Unlock()
	var first *domain.Problem
	for _, r := range rs {
		if p := v.restore(ctx, r); p != nil && first == nil {
			first = p
		}
	}
	v.kick()
	return first
}

func (v *openVault) restore(ctx context.Context, r index.Removal) *domain.Problem {
	content, ok := v.removedContent(r.GitHubID)
	folder := ""
	if ok {
		folder = r.Folder
		if _, err := os.Lstat(filepath.Join(v.path, filepath.FromSlash(folder))); folder == "" || err == nil {
			f, err := v.chooseFolder(ctx, r.FullName)
			if err != nil {
				return domain.Internal(err)
			}
			folder = f
		}
		dst := filepath.Join(v.path, filepath.FromSlash(folder))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return domain.Internal(err)
		}
		if err := platform.Rename(content, dst); err != nil {
			return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo,
				"StarVault couldn't put "+repoName(r.FullName)+" back. If a file in it is open in another app, close it and try again.", err.Error())
		}
		_ = os.Remove(v.removedDir(r.GitHubID))
	} else if r.Upstream == domain.UpstreamGone || r.Upstream == domain.UpstreamBlocked {
		return domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeRepo,
			"GitHub no longer has "+repoName(r.FullName)+", so StarVault can't download it again.", "")
	}
	rev, err := v.db.Unremove(context.Background(), r.ID, folder)
	if err != nil {
		return domain.Internal(err)
	}
	if folder == "" {
		v.mu.Lock()
		v.requested[r.ID] = true // download it again now
		v.mu.Unlock()
	}
	v.s.changed(rev, r.ID)
	v.activity("restored", r.ID, 0, map[string]any{"downloads": folder == ""})
	return nil
}

// DeletePermanently deletes removed repos' files (View → Removed). Only the
// repos named, and only from the Removed area: the one deletion of a copy
// StarVault does because the user asked (principle 12).
func (s *Service) DeletePermanently(ctx context.Context, ids []int64) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	if len(ids) == 0 {
		return nil
	}
	rs, err := v.db.RemovedRepos(ctx, ids)
	if err != nil {
		return domain.Internal(err)
	}
	v.removedMu.Lock()
	defer v.removedMu.Unlock()
	var first *domain.Problem
	for _, r := range rs {
		if p := v.purge(r); p != nil && first == nil {
			first = p
		}
	}
	return first
}

// EmptyResult says what Empty removed did.
type EmptyResult struct {
	Deleted int   `json:"deleted"`
	Bytes   int64 `json:"bytes"`
	// Kept counts irreplaceable repos left for Delete permanently.
	Kept int `json:"kept"`
}

// EmptyRemoved deletes every ordinary removed repo's files. Irreplaceable
// ones stay until they're deleted permanently one by one.
func (s *Service) EmptyRemoved(ctx context.Context) (EmptyResult, *domain.Problem) {
	var res EmptyResult
	v, prob := s.writableVault()
	if prob != nil {
		return res, prob
	}
	rs, err := v.db.RemovedRepos(ctx, nil)
	if err != nil {
		return res, domain.Internal(err)
	}
	v.removedMu.Lock()
	defer v.removedMu.Unlock()
	var first *domain.Problem
	for _, r := range rs {
		if r.Irreplaceable != "" {
			res.Kept++
			continue
		}
		if p := v.purge(r); p != nil {
			if first == nil {
				first = p
			}
			continue
		}
		res.Deleted++
		res.Bytes += r.DiskBytes
	}
	if res.Deleted == 0 && first != nil {
		return res, first
	}
	return res, nil
}

// purge deletes a removed repo's files and records it.
func (v *openVault) purge(r index.Removal) *domain.Problem {
	if err := os.RemoveAll(v.removedDir(r.GitHubID)); err != nil {
		return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo,
			"StarVault couldn't delete "+repoName(r.FullName)+". If a file in it is open in another app, close it and try again.", err.Error())
	}
	rev, err := v.db.MarkPurged(context.Background(), r.ID, v.s.cfg.Now())
	if err != nil {
		return domain.Internal(err)
	}
	v.s.changed(rev, r.ID)
	v.activity("deleted", r.ID, 0, map[string]any{"bytes": r.DiskBytes})
	return nil
}

// trashOld moves ordinary repos removed more than RemovedKeep ago to the
// system Trash, once a day. If the Trash refuses (some volumes have none),
// the repo stays in Removed and is tried again the next day: nothing is
// ever deleted automatically.
func (v *openVault) trashOld(now time.Time) {
	v.mu.Lock()
	due := !now.Before(v.nextTrash)
	if due {
		v.nextTrash = now.Add(24 * time.Hour)
	}
	v.mu.Unlock()
	if !due {
		return
	}
	rs, err := v.db.RemovedRepos(v.ctx, nil)
	if err != nil {
		return
	}
	v.removedMu.Lock()
	defer v.removedMu.Unlock()
	for _, r := range rs {
		if r.Irreplaceable != "" || now.Sub(r.RemovedAt) < v.s.cfg.RemovedKeep || v.ctx.Err() != nil {
			continue
		}
		if content, ok := v.removedContent(r.GitHubID); ok {
			if err := v.s.cfg.Trash(content); err != nil {
				continue
			}
			_ = os.Remove(v.removedDir(r.GitHubID))
		} else if entries, _ := os.ReadDir(v.removedDir(r.GitHubID)); len(entries) > 0 {
			continue // something unexpected there: leave it
		}
		if rev, err := v.db.MarkPurged(v.ctx, r.ID, now); err == nil {
			v.s.changed(rev, r.ID)
			v.activity("trashed", r.ID, 0, map[string]any{"bytes": r.DiskBytes})
		}
	}
}

// present reports whether the vault folder is reachable and is still this
// vault, so a missing drive or a swapped folder is never read as every
// repo's folder deleted.
func (v *openVault) present() bool {
	b, err := os.ReadFile(filepath.Join(v.path, ".starvault", "vault.json"))
	if err != nil {
		return false
	}
	var vf vaultFile
	return json.Unmarshal(b, &vf) == nil && vf.ID == v.id
}

// checkFolders notices folders changed by hand (system design §3.9) and
// finishes a Remove or Restore that a crash interrupted:
//   - a kept repo whose folder is in the Removed area was being removed;
//   - one whose sidecar is in another folder of the vault was moved there;
//   - one whose folder is gone was deleted outside StarVault: it's recorded
//     as removed, and Restore downloads it again;
//   - a removed repo whose folder is back in place was being restored;
//   - one whose files left the Removed area was being trashed.
func (v *openVault) checkFolders() {
	if !v.present() {
		return
	}
	kept, err := v.db.KeptFolders(v.ctx)
	if err != nil {
		return
	}
	removed, err := v.db.RemovedRepos(v.ctx, nil)
	if err != nil {
		return
	}
	v.removedMu.Lock()
	defer v.removedMu.Unlock()
	var sidecars map[int64]string
	found := func(githubID int64) (string, bool) {
		if sidecars == nil {
			sidecars = v.findSidecars()
		}
		f, ok := sidecars[githubID]
		return f, ok
	}
	gone := func(folder string) bool {
		_, err := os.Lstat(filepath.Join(v.path, filepath.FromSlash(folder)))
		return errors.Is(err, fs.ErrNotExist)
	}
	now := v.s.cfg.Now()
	for _, k := range kept {
		// The repo is locked while it's looked at, so a folder a command is
		// moving right now isn't taken for one deleted.
		if !gone(k.Folder) || !v.tryLock(k.ID) {
			continue
		}
		if f, ok, err := v.db.KeptFolderOf(v.ctx, k.ID); err == nil && ok && f == k.Folder && gone(f) {
			v.missingFolder(k, now, found)
		}
		v.unlock(k.ID)
	}
	for _, r := range removed {
		if r.Reason != index.RemovedByUser || !r.Kept {
			continue
		}
		if _, err := os.Stat(v.removedDir(r.GitHubID)); err == nil {
			continue
		}
		if r.Folder != "" {
			if sc, err := gitengine.ReadSidecar(filepath.Join(v.path, filepath.FromSlash(r.Folder))); err == nil && sc.GitHubID == r.GitHubID {
				if rev, err := v.db.Unremove(v.ctx, r.ID, r.Folder); err == nil {
					v.s.changed(rev, r.ID)
				}
				continue
			}
		}
		if f, ok := found(r.GitHubID); ok {
			if taken, err := v.db.FolderTaken(v.ctx, f); err == nil && !taken {
				if rev, err := v.db.Unremove(v.ctx, r.ID, f); err == nil {
					v.s.changed(rev, r.ID)
				}
				continue
			}
		}
		if rev, err := v.db.MarkPurged(v.ctx, r.ID, now); err == nil {
			v.s.changed(rev, r.ID)
		}
	}
}

// missingFolder handles a kept repo whose folder isn't where the index
// says: a Remove a crash interrupted, a folder moved inside the vault by
// hand, or one deleted outside StarVault.
func (v *openVault) missingFolder(k index.KeptFolder, now time.Time, found func(int64) (string, bool)) {
	if _, ok := v.removedContent(k.GitHubID); ok {
		if rev, err := v.db.MarkRemoved(v.ctx, k.ID, index.RemovedByUser, now); err == nil {
			v.s.changed(rev, k.ID)
			v.activity("removed", k.ID, 0, nil)
		}
		return
	}
	if f, ok := found(k.GitHubID); ok && !strings.EqualFold(f, k.Folder) {
		if taken, err := v.db.FolderTaken(v.ctx, f); err == nil && !taken {
			if rev, err := v.db.SetFolder(v.ctx, k.ID, f); err == nil {
				v.s.changed(rev, k.ID)
				v.activity("folderFound", k.ID, 0, map[string]any{"from": k.Folder, "to": f})
			}
			return
		}
	}
	// A vault whose drive went away mid-check looks like every folder was
	// deleted: look again just before deciding.
	if !v.present() {
		return
	}
	if rev, err := v.db.MarkRemoved(v.ctx, k.ID, index.RemovedMissing, now); err == nil {
		v.s.changed(rev, k.ID)
		v.activity("folderMissing", k.ID, 0, map[string]any{"folder": k.Folder})
	}
}

// tryLock locks a repo against the reconciler and other commands, unless
// something is already working on it.
func (v *openVault) tryLock(id int64) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, running := v.active[id]; running || v.locked[id] {
		return false
	}
	v.locked[id] = true
	return true
}

func (v *openVault) unlock(id int64) {
	v.mu.Lock()
	delete(v.locked, id)
	v.mu.Unlock()
}

// findSidecars maps GitHub ids to the folders, up to three levels into the
// vault, that hold a repo's sidecar. It never follows links.
func (v *openVault) findSidecars() map[int64]string {
	out := map[int64]string{}
	seen := 0
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || name == ".git" || (depth == 0 && name == ".starvault") {
				continue
			}
			if seen++; seen > 50000 {
				return
			}
			p := filepath.Join(dir, name)
			r := path.Join(rel, name)
			if sc, err := gitengine.ReadSidecar(p); err == nil && sc.GitHubID != 0 {
				if _, dup := out[sc.GitHubID]; !dup {
					out[sc.GitHubID] = r
				}
				continue
			}
			if depth < 2 {
				walk(p, r, depth+1)
			}
		}
	}
	walk(v.path, "", 0)
	return out
}
