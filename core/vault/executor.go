package vault

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/index"
	"starvault/core/platform"
)

// The executor runs one operation for one repo: a first download or an
// update (system design §3.2). Every outcome is recorded as facts; the
// reconciler decides what's next.

// download keeps one repo for the first time: clone into staging, then
// move into place. A crash at any point leaves only staging behind.
func (v *openVault) download(ctx context.Context, w index.Work, staging string, res *diskguard.Reservation) {
	_ = os.RemoveAll(staging)
	_ = os.MkdirAll(filepath.Dir(staging), 0o755)

	var treeBytes int64
	cr, err := v.git.Clone(ctx, gitengine.CloneRequest{
		FullName: w.FullName,
		History:  w.History,
		Dir:      staging,
		Progress: v.progress(w.RepoID),
		Room: func(tree int64) error {
			treeBytes = tree
			if limit := v.oversizeLimit(w.SizeKB, w.History, w.HeldBytes); tree > limit {
				return errOversized{tree, limit}
			}
			return v.disk.Fits(tree, res)
		},
	})
	if err == nil {
		err = v.place(ctx, w, staging, cr)
	}
	if err == nil {
		return
	}
	_ = os.RemoveAll(staging)
	var big errOversized
	if errors.As(err, &big) && ctx.Err() == nil {
		// Far larger than GitHub said: wait for the user's OK (§3.7).
		bg := context.Background()
		v.ended(w.RepoID, outcomeHeld, domain.NewProblem(string(domain.HoldOversized), domain.ScopeRepo, "", big.Error()))
		_, _ = v.db.CancelOperation(bg, w.RepoID)
		if rev, err := v.db.HoldOversized(bg, w.RepoID, big.tree); err == nil {
			v.s.changed(rev, w.RepoID)
			v.activity("oversized", w.RepoID, 0, map[string]any{"bytes": big.tree})
		}
		return
	}
	var nr *diskguard.ErrNoRoom
	breach := diskBreach(ctx)
	if breach != nil || (errors.As(err, &nr) && ctx.Err() == nil) {
		// Bigger than GitHub said: wait for room (system design §3.7). A
		// download the disk watch stopped outgrew its reservation, so it
		// waits for twice that.
		bg := context.Background()
		need := treeBytes
		if breach != nil {
			need = 2 * res.Bytes()
			v.setProblem(diskProblem(breach))
		}
		v.mu.Lock()
		v.diskNeed[w.RepoID] = need
		v.mu.Unlock()
		v.ended(w.RepoID, outcomeHeld, domain.NewProblem(domain.CodeDiskMargin, domain.ScopeRepo, "", err.Error()))
		_, _ = v.db.CancelOperation(bg, w.RepoID)
		if rev, err := v.db.SetHold(bg, w.RepoID, domain.HoldDisk); err == nil {
			v.s.changed(rev, w.RepoID)
		}
		return
	}
	v.failed(ctx, w, err)
}

func (v *openVault) progress(repoID int64) func(gitengine.Progress) {
	v.mu.Lock()
	j := v.active[repoID]
	v.mu.Unlock()
	return func(p gitengine.Progress) {
		if j != nil && p.Bytes > j.bytes.Load() {
			j.bytes.Store(p.Bytes)
		}
		v.s.emit(Event{Progress: &Progress{RepoID: repoID, Phase: p.Phase, Percent: p.Percent, Bytes: p.Bytes}})
	}
}

// place moves a finished clone from staging into its folder and records it.
func (v *openVault) place(ctx context.Context, w index.Work, staging string, cr gitengine.CloneResult) error {
	folder, err := v.chooseFolder(ctx, w.FullName)
	if err != nil {
		return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "StarVault couldn't make a folder for this repo.", err.Error())
	}
	now := v.s.cfg.Now()
	sc := gitengine.Sidecar{GitHubID: w.GitHubID, FullName: w.FullName, History: w.History, KeptAt: now.UTC(), UpdatedAt: now.UTC(),
		Head: cr.Head, Branch: cr.DefaultBranch}
	sc.Stars, _ = v.db.StarsOf(ctx, w.RepoID)
	if err := gitengine.WriteSidecar(staging, sc); err != nil {
		return domain.Internal(err)
	}
	size, _ := gitengine.DiskUsage(staging)
	v.received(w.RepoID, size)
	head, branch, at, lfs, subs := v.git.FolderFacts(ctx, staging)
	final := filepath.Join(v.path, filepath.FromSlash(folder))
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return domain.Internal(err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := platform.Rename(staging, final); err != nil {
		return domain.Internal(err)
	}
	// From here the copy exists; record it even if StarVault is quitting.
	rev, err := v.db.FinishDownload(context.Background(), w.RepoID, index.CopyFacts{
		Folder: folder, DiskBytes: size, History: w.History, PushedAtSeen: w.PushedAt, Checked: true,
		NextCheck: v.nextCheck(w.Archived, now), FolderHead: head, FolderBranch: branch, FolderAt: at, LFS: lfs, Submodules: subs,
	}, now)
	if err != nil {
		return nil // the folder is in place; adoption records it next time
	}
	v.readmeMayDiffer()
	v.clearProblem(domain.CodeOffline)
	v.s.changed(rev, w.RepoID)
	return nil
}

// adopt records a copy that's already in the vault folder instead of
// downloading it again: a vault opened on a new computer, or an index that
// was lost. Only a folder whose sidecar names this exact GitHub repo counts.
// It runs before any disk reservation, so a full disk doesn't stop it.
func (v *openVault) adopt(w index.Work) bool {
	owner, name, ok := strings.Cut(w.FullName, "/")
	if !ok {
		return false
	}
	base := safeComponent(owner) + "/" + safeComponent(name)
	for i := 1; i < 10; i++ {
		folder := base
		if i > 1 {
			folder = fmt.Sprintf("%s (%d)", base, i)
		}
		dir := filepath.Join(v.path, filepath.FromSlash(folder))
		sc, err := gitengine.ReadSidecar(dir)
		if err != nil {
			if os.IsNotExist(err) && i > 1 {
				return false
			}
			continue
		}
		if sc.GitHubID != w.GitHubID {
			continue
		}
		if taken, err := v.db.FolderTaken(v.ctx, folder); err != nil || taken {
			continue
		}
		size, _ := gitengine.DiskUsage(dir)
		now := v.s.cfg.Now()
		head, branch, at, lfs, subs := v.git.FolderFacts(v.ctx, dir)
		// The copy's own record of what StarVault put there wins over what
		// the folder shows now, so the user's commits aren't mistaken for ours.
		if sc.Head != "" {
			head = sc.Head
		}
		if sc.Branch != "" {
			branch = sc.Branch
		}
		// pushed_at_seen stays unknown, so the first pass checks it for news.
		rev, err := v.db.FinishDownload(context.Background(), w.RepoID, index.CopyFacts{
			Folder: folder, DiskBytes: size, History: sc.History, NextCheck: now,
			FolderHead: head, FolderBranch: branch, FolderAt: at, LFS: lfs, Submodules: subs,
		}, now)
		if err != nil {
			return false
		}
		v.readmeMayDiffer()
		v.activity("adopted", w.RepoID, 0, map[string]any{"folder": folder})
		v.s.changed(rev, w.RepoID)
		return true
	}
	return false
}

// update brings a kept repo up to date: fetch, preserve what upstream lost,
// promote, and move the working folder only if that's safe (ADR-005,
// system design §3.6).
func (v *openVault) update(ctx context.Context, w index.Work, res *diskguard.Reservation) {
	v.updateWith(ctx, w, v.git.Update)
}

// updateWith runs an update, or a repair, which is an update that fetches
// everything again, and records what it brought. It reports success.
func (v *openVault) updateWith(ctx context.Context, w index.Work, run func(context.Context, gitengine.UpdateRequest) (gitengine.UpdateResult, error)) bool {
	dir, err := v.repoPath(w.Folder)
	if err != nil {
		v.failed(ctx, w, domain.Internal(err))
		return false
	}
	now := v.s.cfg.Now()
	ur, err := run(ctx, gitengine.UpdateRequest{
		Dir: dir, FullName: w.FullName, History: w.History, DefaultBranch: w.DefaultBranch,
		FolderHead: w.FolderHead, FolderBranch: w.FolderBranch, KeepFolder: v.advanced().KeepFolders, Progress: v.progress(w.RepoID), Now: now,
	})
	if err != nil {
		v.failed(ctx, w, err)
		return false
	}
	bg := context.Background()
	facts := index.CopyFacts{
		PushedAtSeen: w.PushedAt, NextCheck: v.nextCheck(w.Archived, now),
		FolderState: ur.Folder.State, FolderHead: ur.Folder.Head, FolderBranch: ur.Folder.Branch, FolderAt: ur.Folder.At,
		DefaultBranch: w.DefaultBranch, LFS: ur.LFS, Submodules: ur.Submodules, Changed: ur.Changed(),
		RunawaySince: w.RunawaySince, RunawayBytes: w.RunawayBytes, History: w.History,
	}
	var rewrites, side int
	for _, p := range ur.Preserved {
		facts.Preserved = append(facts.Preserved, index.PreservedVersion{Kind: p.Kind, OriginalRef: p.OriginalRef, PreservedRef: p.PreservedRef, Commit: p.Commit})
		if p.Kind == gitengine.KindRewritten {
			rewrites++
		} else {
			side++
		}
	}
	folderBranch := w.FolderBranch
	if folderBranch == "" {
		folderBranch = w.DefaultBranch
	}
	if ur.RewroteFolderBranch(folderBranch) {
		facts.RewrittenAt = now
	}
	runaway := false
	if len(ur.Preserved) > 0 {
		facts.PreservedBytes = max(ur.Growth, 0)
		// The runaway guard: preserved versions that grow too much within a
		// day hold the repo; everything already preserved stays (§3.7).
		if facts.RunawaySince.IsZero() || now.Sub(facts.RunawaySince) > domain.RunawayWindow {
			facts.RunawaySince, facts.RunawayBytes = now, 0
		}
		facts.RunawayBytes += facts.PreservedBytes
		runaway = facts.RunawayBytes > max(v.s.cfg.RunawayMinBytes, w.SizeKB*1024)
	}
	if facts.Changed || w.Upgrade {
		facts.DiskBytes, _ = gitengine.DiskUsage(dir)
		v.rewriteSidecar(dir, w, ur.Folder)
	}
	rev, err := v.db.FinishUpdate(bg, w.RepoID, facts, now)
	if err != nil {
		return false
	}
	v.readmeMayDiffer()
	v.clearProblem(domain.CodeOffline)
	v.s.changed(rev, w.RepoID)
	if rewrites > 0 {
		v.activity("rewritten", w.RepoID, 0, map[string]any{"count": rewrites, "folderKept": ur.Folder.State == gitengine.FolderRewritten})
	}
	if side > 0 {
		v.daily("preservedSide", w.RepoID, side, true)
	}
	if w.Upgrade {
		v.activity("fullHistory", w.RepoID, 0, nil)
	} else if facts.Changed && rewrites == 0 {
		v.daily("updated", w.RepoID, 1, false)
	}
	if runaway {
		if rev, err := v.db.HoldRunaway(bg, w.RepoID); err == nil {
			v.s.changed(rev, w.RepoID)
			v.activity("runaway", w.RepoID, 0, map[string]any{"bytes": facts.RunawayBytes})
		}
	}
	return true
}

// rewriteSidecar keeps a copy's own record current: its name, history and
// what StarVault last put in the folder (system design §3.3).
func (v *openVault) rewriteSidecar(dir string, w index.Work, fr gitengine.FolderResult) {
	sc, err := gitengine.ReadSidecar(dir)
	if err != nil {
		sc = gitengine.Sidecar{GitHubID: w.GitHubID, KeptAt: v.s.cfg.Now().UTC()}
	}
	sc.FullName, sc.History, sc.UpdatedAt = w.FullName, w.History, v.s.cfg.Now().UTC()
	if fr.Head != "" {
		sc.Head, sc.Branch = fr.Head, fr.Branch
	}
	if stars, err := v.db.StarsOf(context.Background(), w.RepoID); err == nil {
		sc.Stars = stars
	}
	_ = gitengine.WriteSidecar(dir, sc)
}

// failed records an operation that didn't succeed. Being offline or out of
// room never counts against a repo; anything else backs off and, after a
// day, shows as Can't update (system design §3.8).
func (v *openVault) failed(ctx context.Context, w index.Work, err error) {
	bg := context.Background()
	now := v.s.cfg.Now()
	var p *domain.Problem
	errors.As(err, &p)
	if nr := diskBreach(ctx); nr != nil {
		// The disk watch stopped it: not the repo's fault (§3.7).
		p = diskProblem(nr)
	}
	// A vault that went away (a drive unplugged) fails every operation:
	// not the repos' fault, so nothing is recorded against them.
	if !v.present() {
		v.ended(w.RepoID, outcomePostponed, domain.NewProblem(domain.CodeVaultMissing, domain.ScopeVault, "", ""))
		if rev, err := v.db.CancelOperation(bg, w.RepoID); err == nil {
			v.s.changed(rev, w.RepoID)
		}
		v.goMissing()
		return
	}
	switch {
	case ctx.Err() != nil && (p == nil || p.Code != domain.CodeDiskMargin):
		// Quitting, paused or cancelled: not a failure of the repo.
		v.ended(w.RepoID, outcomeCancelled, nil)
		if rev, err := v.db.CancelOperation(bg, w.RepoID); err == nil {
			v.s.changed(rev, w.RepoID)
		}
		return
	case p != nil && (p.Code == domain.CodeOffline || p.Code == domain.CodeDiskMargin):
		v.ended(w.RepoID, outcomePostponed, p)
		v.mu.Lock()
		v.offlineUntil = now.Add(v.s.cfg.Recheck)
		v.mu.Unlock()
		v.setProblem(p)
		if rev, err := v.db.CancelOperation(bg, w.RepoID); err == nil {
			v.s.changed(rev, w.RepoID)
		}
		return
	}
	if p == nil {
		p = domain.Internal(err)
		p.Scope = domain.ScopeRepo
	}
	v.ended(w.RepoID, outcomeFailed, p)
	switch p.Code {
	case domain.CodeGitThrottled:
		v.conc.throttle(now)
	case domain.CodeGitNotFound:
		// A public repo that git can't find may be gone: ask the API (G8).
		if rev, err := v.db.ScheduleProbe(bg, w.RepoID, "git", now); err == nil {
			v.s.changed(rev, w.RepoID)
		}
	}
	wait := retryAfter(w.Attempts, w.ProblemSince, now)
	if rev, err := v.db.FailOperation(bg, w.RepoID, p, now.Add(wait), now); err == nil {
		v.s.changed(rev, w.RepoID)
	}
}
