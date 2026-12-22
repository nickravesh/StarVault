package vault

import (
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/index"
)

// kindUpkeep is a job that checks or repacks a copy. It isn't an operation
// in the index: the repo stays Safe while it runs, a crash only means it's
// still due, and it gives way to anything the user asks for.
const kindUpkeep = "upkeep"

// VerifyProgress is how far Verify Vault Now got.
type VerifyProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// VerifyVault checks every copy fully, now (Help → Verify Vault Now).
func (s *Service) VerifyVault(ctx context.Context) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	_, rev, err := v.db.VerifyAll(ctx, s.cfg.Now())
	if err != nil {
		return domain.Internal(err)
	}
	s.changed(rev)
	v.kick()
	return nil
}

// upkeep starts the maintenance that's due (system design §3.6), after
// everything else took its slots. On its own it's one repo at a time while
// nothing else runs; Verify Vault Now uses every slot but one.
func (v *openVault) upkeep(now time.Time) {
	_, all, err := v.db.VerifyProgress(v.ctx)
	if err != nil {
		return
	}
	v.mu.Lock()
	if now.Before(v.upkeepAfter) {
		v.mu.Unlock()
		return
	}
	limit := v.conc.limit(now)
	running, low := len(v.active), 0
	for _, j := range v.active {
		if j.class >= classDownload {
			low++
		}
	}
	v.mu.Unlock()
	free := min(limit-running, max(limit-1, 1)-low)
	if all == 0 {
		free = min(free, 1-running)
	}
	if free <= 0 {
		return
	}
	// Repos that are busy with something else are skipped below, so look
	// past them.
	due, err := v.db.DueUpkeep(v.ctx, free+running, v.s.cfg.VerifyFullEvery, now)
	if err != nil {
		return
	}
	for _, u := range due {
		if free <= 0 {
			return
		}
		if v.startUpkeep(u) {
			free--
		}
	}
}

func (v *openVault) startUpkeep(u index.Upkeep) bool {
	ctx, cancelCause := context.WithCancelCause(v.ctx)
	j := &job{cancel: func() { cancelCause(context.Canceled) }, class: classRoutine, kind: kindUpkeep}
	v.mu.Lock()
	_, busy := v.active[u.RepoID]
	if busy || v.probing[u.RepoID] || v.locked[u.RepoID] || v.requested[u.RepoID] {
		v.mu.Unlock()
		j.cancel()
		return false
	}
	v.active[u.RepoID] = j
	v.mu.Unlock()
	kind, began := "check", time.Now()
	if !u.Verify {
		kind = "repack"
	}
	v.wg.Add(1)
	go func() {
		defer v.wg.Done()
		defer func() {
			if ctx.Err() != nil {
				v.ended(u.RepoID, outcomeCancelled, nil)
			}
			v.logOp(kind, u.RepoID, j, began)
			j.cancel()
			v.mu.Lock()
			delete(v.active, u.RepoID)
			v.mu.Unlock()
			v.kick()
		}()
		// A check only reads; what writes watches the disk (§3.7).
		watch := func() { go v.watchDisk(ctx, cancelCause) }
		if u.Verify && !v.verify(ctx, u, j, watch) {
			return
		}
		if u.Repack {
			watch()
			v.repack(ctx, u)
		}
	}()
	return true
}

// yieldUpkeep stops a check or repack in the way of something the user
// asked for or a change to fetch; it's still due, and starts over later.
// The caller holds v.mu.
func (v *openVault) yieldUpkeep(id int64) {
	if j, ok := v.active[id]; ok && j.kind == kindUpkeep {
		j.cancel()
	}
}

// verify checks one copy, repairs what it can from GitHub and records the
// result. It returns false if the job should stop there.
func (v *openVault) verify(ctx context.Context, u index.Upkeep, j *job, watch func()) bool {
	bg := context.Background()
	soon := func() {
		// Not a fact about the copy: try again in a day.
		rev, err := v.db.PostponeVerify(bg, u.RepoID, v.s.cfg.Now().Add(v.s.cfg.CheckEvery))
		if err != nil {
			v.restUpkeep()
			return
		}
		v.s.changed(rev, u.RepoID)
		v.verifiedAll()
	}
	dir, err := v.repoPath(u.Folder)
	if err != nil {
		soon()
		return false
	}
	res, err := v.git.Verify(ctx, dir, u.Full)
	if ctx.Err() != nil {
		return false
	}
	// A drive unplugged or a folder deleted during the check looks like
	// damage, and isn't.
	if !v.present() {
		v.goMissing()
		return false
	}
	if err != nil || !exists(filepath.Join(dir, ".git")) {
		soon()
		return false
	}
	found, full := res.Damaged, u.Full
	next := v.nextUpkeep(v.s.cfg.VerifyEvery)
	if found > 0 && u.Repairable {
		watch()
		repaired, err := v.repair(ctx, u, j, dir)
		if ctx.Err() != nil || !v.present() {
			return false
		}
		if err != nil || !repaired {
			next = v.s.cfg.Now().Add(v.s.cfg.CheckEvery) // GitHub may be back tomorrow
		} else {
			full = true
			if res, err = v.git.Verify(ctx, dir, true); err != nil {
				if ctx.Err() == nil {
					soon()
				}
				return false
			}
		}
	}
	rev, err := v.db.RecordVerified(bg, u.RepoID, full, res.Damaged, next, v.s.cfg.Now())
	if err != nil {
		v.restUpkeep()
		return false
	}
	v.s.changed(rev, u.RepoID)
	switch {
	case res.Damaged > 0 && res.Damaged != u.Damaged:
		v.activity("damaged", u.RepoID, 0, map[string]any{"count": res.Damaged, "detail": res.Detail})
		if u.Damaged == 0 {
			v.s.notify(notice{kind: noticeCantUpdate, repo: u.FullName})
		}
	case res.Damaged == 0 && found > 0:
		v.activity("repaired", u.RepoID, 0, map[string]any{"count": found})
	}
	v.verifiedAll()
	return res.Damaged == 0
}

// repair fetches a damaged copy's objects from GitHub again. While it runs
// it's an update like any other: the repo shows Updating, and what it
// brings is recorded the same way.
func (v *openVault) repair(ctx context.Context, u index.Upkeep, j *job, dir string) (bool, error) {
	// The whole repo again, and once more while it's repacked.
	est := max(domain.EstimateDiskBytes(u.SizeKB, u.History), u.DiskBytes)
	r, err := v.disk.Reserve(max(int64(float64(est)*2*domain.ReserveFactor), 1<<20))
	if err != nil {
		return false, err
	}
	defer r.Release()
	rev, err := v.db.StartOperation(ctx, u.RepoID, "update", "", v.s.cfg.Now())
	if err != nil {
		return false, err
	}
	v.mu.Lock()
	j.kind = "update"
	v.mu.Unlock()
	v.s.changed(rev, u.RepoID)
	scratch := filepath.Join(v.path, ".starvault", "staging", "repair-"+strconv.FormatInt(u.GitHubID, 10))
	ok := v.updateWith(ctx, u.Work, func(ctx context.Context, req gitengine.UpdateRequest) (gitengine.UpdateResult, error) {
		return v.git.Repair(ctx, req, scratch)
	})
	v.measure(u.RepoID, dir)
	return ok, nil
}

// repack is a copy's weekly housekeeping. It needs room for what it
// rewrites, and is skipped until tomorrow without it.
func (v *openVault) repack(ctx context.Context, u index.Upkeep) {
	next := v.nextUpkeep(v.s.cfg.RepackEvery)
	dir, err := v.repoPath(u.Folder)
	if err != nil {
		_ = v.db.SetNextRepack(context.Background(), u.RepoID, next)
		return
	}
	var res *diskguard.Reservation
	if res, err = v.disk.Reserve(max(int64(float64(u.DiskBytes)*domain.ReserveFactor), 1<<20)); err == nil {
		err = v.git.Maintain(ctx, dir)
		res.Release()
	}
	if ctx.Err() != nil || !v.present() {
		return
	}
	if err != nil {
		next = v.s.cfg.Now().Add(v.s.cfg.CheckEvery)
	} else {
		v.measure(u.RepoID, dir)
	}
	if err := v.db.SetNextRepack(context.Background(), u.RepoID, next); err != nil {
		v.restUpkeep()
	}
}

// restUpkeep holds maintenance back for a while when the index couldn't
// record a result, so the same repo isn't checked over and over.
func (v *openVault) restUpkeep() {
	v.mu.Lock()
	v.upkeepAfter = v.s.cfg.Now().Add(time.Hour)
	v.mu.Unlock()
}

func (v *openVault) measure(repoID int64, dir string) {
	if n, err := gitengine.DiskUsage(dir); err == nil {
		if rev, err := v.db.SetDiskBytes(context.Background(), repoID, n); err == nil {
			v.s.changed(rev, repoID)
		}
	}
}

// nextUpkeep is when maintenance done now is next due, give or take a
// tenth, so repos don't bunch up.
func (v *openVault) nextUpkeep(every time.Duration) time.Time {
	return v.s.cfg.Now().Add(every + time.Duration((2*rand.Float64()-1)*float64(every)/10))
}

// verifiedAll notes the end of Verify Vault Now, once.
func (v *openVault) verifiedAll() {
	total, damaged, ok, err := v.db.FinishVerifyAll(context.Background())
	if err != nil || !ok {
		return
	}
	v.activity("verified", 0, 0, map[string]any{"count": total, "damaged": damaged})
}

// exists reports whether something is at path.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
