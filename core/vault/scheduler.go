package vault

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/index"
)

// backoff is how long a failed download waits before the next attempt:
// quick retries first, then daily (system design §4, git.failed).
var backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 24 * time.Hour}

// kick wakes the scheduler.
func (v *openVault) kick() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// schedule keeps the download workers busy, smallest repo first, until
// the vault closes. It re-plans whenever something changes, and at least
// every Recheck.
func (v *openVault) schedule() {
	defer v.wg.Done()
	t := time.NewTicker(v.s.cfg.Recheck)
	defer t.Stop()
	for {
		v.fill(false)
		select {
		case <-v.ctx.Done():
			return
		case <-v.wake:
		case <-t.C:
			v.fill(true)
		}
	}
}

// fill starts downloads while there are free workers and room on disk.
func (v *openVault) fill(periodic bool) {
	now := v.s.cfg.Now()
	v.mu.Lock()
	free := v.s.cfg.Workers - len(v.active)
	offline := now.Before(v.offlineUntil)
	v.mu.Unlock()
	if periodic {
		v.releaseDiskHolds()
	}
	if free <= 0 || offline || v.ctx.Err() != nil {
		return
	}
	next, err := v.db.NextDownloads(v.ctx, free, now)
	if err != nil {
		return
	}
	for _, d := range next {
		est := int64(float64(domain.EstimateDiskBytes(d.SizeKB, d.History)) * domain.ReserveFactor)
		if est < 1<<20 {
			est = 1 << 20
		}
		res, err := v.disk.Reserve(est)
		var nr *diskguard.ErrNoRoom
		if errors.As(err, &nr) {
			// Smallest first: if this doesn't fit, nothing after it does.
			v.setProblem(diskProblem(nr))
			return
		}
		if err != nil {
			v.setProblem(domain.Internal(err))
			return
		}
		v.clearProblem(domain.CodeDiskMargin)
		staging := filepath.Join(v.path, ".starvault", "staging", strconv.FormatInt(d.GitHubID, 10))
		rev, err := v.db.StartOperation(v.ctx, d.RepoID, "download", staging, now)
		if err != nil {
			res.Release()
			return
		}
		v.s.changed(rev, d.RepoID)
		dctx, cancel := context.WithCancel(v.ctx)
		v.mu.Lock()
		v.active[d.RepoID] = cancel
		v.mu.Unlock()
		v.wg.Add(1)
		go v.download(dctx, d, staging, res)
	}
}

func diskProblem(nr *diskguard.ErrNoRoom) *domain.Problem {
	p := domain.NewProblem(domain.CodeDiskMargin, domain.ScopeVault,
		"Paused: "+humanBytes(nr.Free)+" free. StarVault keeps "+humanBytes(nr.Margin)+" free for your computer.", nr.Error())
	p.Retry = domain.Retry{Kind: "auto"}
	p.Actions = []string{}
	return p
}

// releaseDiskHolds lets repos that didn't fit try again once there's room
// for them.
func (v *openVault) releaseDiskHolds() {
	v.mu.Lock()
	need := map[int64]int64{}
	for id, n := range v.diskNeed {
		need[id] = n
	}
	v.mu.Unlock()
	if len(need) == 0 {
		return
	}
	for id, n := range need {
		if err := v.disk.Fits(n, nil); err == nil {
			if rev, err := v.db.SetHold(v.ctx, id, domain.HoldNone); err == nil {
				v.mu.Lock()
				delete(v.diskNeed, id)
				v.mu.Unlock()
				v.s.changed(rev, id)
			}
		}
	}
}

// download keeps one repo for the first time: clone into staging, then
// move into place. A crash at any point leaves only staging behind.
func (v *openVault) download(ctx context.Context, d index.Download, staging string, res *diskguard.Reservation) {
	defer v.wg.Done()
	defer res.Release()
	defer func() {
		v.mu.Lock()
		if cancel, ok := v.active[d.RepoID]; ok {
			cancel()
			delete(v.active, d.RepoID)
		}
		v.mu.Unlock()
		v.kick()
	}()
	if v.adopt(d) {
		return
	}
	_ = os.RemoveAll(staging)
	_ = os.MkdirAll(filepath.Dir(staging), 0o755)

	var treeBytes int64
	cr, err := v.git.Clone(ctx, gitengine.CloneRequest{
		FullName: d.FullName,
		History:  d.History,
		Dir:      staging,
		Progress: func(p gitengine.Progress) {
			v.s.emit(Event{Progress: &Progress{RepoID: d.RepoID, Phase: p.Phase, Percent: p.Percent, Bytes: p.Bytes}})
		},
		Room: func(tree int64) error {
			treeBytes = tree
			return v.disk.Fits(tree, res)
		},
	})
	if err == nil {
		err = v.place(ctx, d, staging, cr)
	}
	if err == nil {
		return
	}
	_ = os.RemoveAll(staging)
	bg := context.Background()
	now := v.s.cfg.Now()
	var nr *diskguard.ErrNoRoom
	var p *domain.Problem
	switch {
	case ctx.Err() != nil:
		// Quitting or cancelled: not a failure of the repo.
		if rev, err := v.db.CancelOperation(bg, d.RepoID); err == nil {
			v.s.changed(rev, d.RepoID)
		}
	case errors.As(err, &nr):
		// Bigger than GitHub said: wait for room (system design §3.7).
		v.mu.Lock()
		v.diskNeed[d.RepoID] = treeBytes
		v.mu.Unlock()
		v.db.CancelOperation(bg, d.RepoID)
		if rev, err := v.db.SetHold(bg, d.RepoID, domain.HoldDisk); err == nil {
			v.s.changed(rev, d.RepoID)
		}
	case errors.As(err, &p) && (p.Code == domain.CodeOffline || p.Code == domain.CodeDiskMargin):
		// Offline failures never count against a repo (system design §3.8).
		v.mu.Lock()
		v.offlineUntil = now.Add(v.s.cfg.Recheck)
		v.mu.Unlock()
		v.setProblem(p)
		if rev, err := v.db.CancelOperation(bg, d.RepoID); err == nil {
			v.s.changed(rev, d.RepoID)
		}
	default:
		if p == nil {
			p = domain.Internal(err)
			p.Scope = domain.ScopeRepo
		}
		v.mu.Lock()
		n := v.attempts[d.RepoID]
		v.attempts[d.RepoID] = n + 1
		v.mu.Unlock()
		wait := backoff[min(n, len(backoff)-1)]
		if rev, err := v.db.FailOperation(bg, d.RepoID, p, now.Add(wait), now); err == nil {
			v.s.changed(rev, d.RepoID)
		}
	}
}

// place moves a finished clone from staging into its folder and records it.
func (v *openVault) place(ctx context.Context, d index.Download, staging string, cr gitengine.CloneResult) error {
	folder, err := v.chooseFolder(ctx, d.FullName)
	if err != nil {
		return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "StarVault couldn't make a folder for this repo.", err.Error())
	}
	now := v.s.cfg.Now()
	sc := gitengine.Sidecar{GitHubID: d.GitHubID, FullName: d.FullName, History: d.History, KeptAt: now.UTC(), Head: cr.Head, Branch: cr.DefaultBranch}
	if err := gitengine.WriteSidecar(staging, sc); err != nil {
		return domain.Internal(err)
	}
	size, _ := gitengine.DiskUsage(staging)
	final := filepath.Join(v.path, filepath.FromSlash(folder))
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return domain.Internal(err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := os.Rename(staging, final); err != nil {
		return domain.Internal(err)
	}
	// From here the copy exists; record it even if StarVault is quitting.
	rev, err := v.db.FinishDownload(context.Background(), d.RepoID, index.CopyFacts{Folder: folder, DiskBytes: size, History: d.History}, now)
	if err != nil {
		return nil // the folder is in place; the next launch's reconciliation (phase 3) records it
	}
	v.mu.Lock()
	delete(v.attempts, d.RepoID)
	v.mu.Unlock()
	v.clearProblem(domain.CodeOffline)
	v.s.changed(rev, d.RepoID)
	return nil
}

// adopt records a copy that's already in the vault folder instead of
// downloading it again: a vault opened on a new computer, or an index that
// was lost. Only a folder whose sidecar names this exact GitHub repo counts.
func (v *openVault) adopt(d index.Download) bool {
	owner, name, ok := strings.Cut(d.FullName, "/")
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
		if sc.GitHubID != d.GitHubID {
			continue
		}
		if taken, err := v.db.FolderTaken(v.ctx, folder); err != nil || taken {
			continue
		}
		size, _ := gitengine.DiskUsage(dir)
		rev, err := v.db.FinishDownload(context.Background(), d.RepoID, index.CopyFacts{Folder: folder, DiskBytes: size, History: sc.History}, v.s.cfg.Now())
		if err != nil {
			return false
		}
		_, _ = v.db.AddActivity(context.Background(), "adopted", d.RepoID, 0, map[string]any{"folder": folder}, v.s.cfg.Now())
		v.s.changed(rev, d.RepoID)
		return true
	}
	return false
}
