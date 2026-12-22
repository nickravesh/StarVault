package vault

import (
	"context"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/index"
)

// Priority classes (system design §3.8), highest first.
const (
	classCommand  = 1 // the user asked: Update now
	classChanged  = 2 // the star list shows a push StarVault hasn't fetched
	classDownload = 3 // first downloads, smallest first
	classRoutine  = 4 // daily (or weekly, if archived) checks
)

// job is one operation in flight.
type job struct {
	cancel context.CancelFunc
	class  int
	kind   string // "download", "update", "upgrade" or kindUpkeep
	// adds is what a download is expected to add to the vault, for the
	// space limit.
	adds int64
	// For the log: what it received so far, how it ended, and why.
	bytes   atomic.Int64
	outcome string
	problem *domain.Problem
}

// kick asks the reconciler for a pass soon.
func (v *openVault) kick() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// run is the reconciler (system design §3.2). It runs a pass on launch,
// every Recheck (30 s), after every finished operation and user command,
// and on wake. Each pass recomputes from facts which work is due and
// ensures one operation per repo, so asking twice does nothing twice.
func (v *openVault) run() {
	defer v.wg.Done()
	t := time.NewTicker(v.s.cfg.Recheck)
	defer t.Stop()
	// A missing vault is looked for more often than the pass runs.
	poll := time.NewTicker(v.s.cfg.MissingPoll)
	defer poll.Stop()
	last := time.Now()
	for {
		v.pass()
		if !v.waitNext(t, poll, &last) {
			return
		}
	}
}

// waitNext waits for the next reason for a pass; false when stopping.
func (v *openVault) waitNext(t, poll *time.Ticker, last *time.Time) bool {
	for {
		select {
		case <-v.ctx.Done():
			return false
		case <-poll.C:
			if mode, _ := v.modeNow(); mode != "" {
				return true
			}
		case <-v.wake:
			return true
		case now := <-t.C:
			if slept(*last, now, v.s.cfg.Recheck) {
				v.woke()
			}
			*last = now
			return true
		}
	}
}

// slept reports whether the computer slept between two ticks: the wall
// clock moved on further than the monotonic clock, which stops during
// sleep. It needs no OS hook.
func slept(last, now time.Time, tick time.Duration) bool {
	wall := now.Round(0).Sub(last.Round(0))
	mono := now.Sub(last)
	return wall-mono > 2*time.Minute || mono > 3*tick+time.Minute
}

// woke clears what sleeping made stale: an offline pause (DNS often fails
// for a moment after wake), the wait before looking for a missing vault,
// and the hourly star check, which runs now.
func (v *openVault) woke() {
	srcs, _ := v.db.Sources(v.ctx)
	v.mu.Lock()
	v.offlineUntil = time.Time{}
	v.modeCheck = time.Time{} // a drive is often reconnected during sleep
	for _, src := range srcs {
		v.listAt[src.ID] = time.Time{}
	}
	v.mu.Unlock()
}

// pass is one reconciliation.
func (v *openVault) pass() {
	if v.ctx.Err() != nil {
		return
	}
	now := v.s.cfg.Now()
	v.mu.Lock()
	slow := now.Sub(v.lastSlow) >= v.s.cfg.Recheck
	if slow {
		v.lastSlow = now
	}
	v.mu.Unlock()
	// A vault that's missing or in use elsewhere is read-only: no work.
	if v.checkMode(now, slow) {
		return
	}
	if slow {
		v.heartbeat(now)
		// Bookkeeping that needs no network runs even while paused.
		v.checkFolders()
		v.checkOpened()
		v.trashOld(now)
		v.snapshot(false)
		_ = v.db.SpreadUpkeep(v.ctx, v.s.cfg.VerifyEvery, v.s.cfg.RepackEvery, now)
		v.verifiedAll() // the last ones may have been removed instead
		v.readmeMayDiffer()
	}
	v.startWords()
	if v.paused(now) {
		return
	}
	if slow {
		v.releaseDiskHolds()
		v.releaseSpaceHolds()
		v.noteCantUpdate(now)
	}
	v.startListings(now)
	v.startProbes(now)
	v.fill(now)
	v.upkeep(now)
}

// paused reports whether the user paused updates, and stops any work in
// flight the moment a pause begins.
func (v *openVault) paused(now time.Time) bool {
	v.mu.Lock()
	until := v.pausedUntil
	if !until.IsZero() && !now.Before(until) {
		v.pausedUntil = time.Time{}
		until = time.Time{}
	}
	var cancels []context.CancelFunc
	if !until.IsZero() {
		for _, j := range v.active {
			cancels = append(cancels, j.cancel)
		}
	}
	v.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	return !until.IsZero()
}

// heartbeat records that StarVault is running, so the next launch knows how
// long updates were paused while it was quit.
func (v *openVault) heartbeat(now time.Time) {
	_ = v.db.SetMeta(v.ctx, "last_running_at", now.UTC().Format(time.RFC3339))
}

// fill starts operations while there are free slots, highest priority
// class first. One slot is always kept for class 2, so changes are fetched
// within the hour even during a long first download (system design §3.8).
func (v *openVault) fill(now time.Time) {
	v.mu.Lock()
	limit := v.conc.limit(now)
	running := len(v.active)
	low, upkeep := 0, 0
	for _, j := range v.active {
		if j.class >= classDownload {
			low++
		}
		if j.kind == kindUpkeep {
			upkeep++
		}
	}
	offline := now.Before(v.offlineUntil)
	requested := make([]int64, 0, len(v.requested))
	for id := range v.requested {
		requested = append(requested, id)
	}
	v.mu.Unlock()
	if offline || v.ctx.Err() != nil {
		return
	}
	sort.Slice(requested, func(i, j int) bool { return requested[i] < requested[j] })
	free := limit - running
	for _, id := range requested {
		if free <= 0 {
			return
		}
		// A repo that's busy keeps its request until the work in flight
		// ends: that work may predate the request (Get full history asked
		// for during a routine check).
		v.mu.Lock()
		_, busy := v.active[id]
		busy = busy || v.probing[id] || v.locked[id]
		if !busy {
			delete(v.requested, id)
		} else {
			v.yieldUpkeep(id)
		}
		v.mu.Unlock()
		if busy {
			continue
		}
		w, ok, err := v.db.WorkFor(v.ctx, id)
		if err != nil || !ok {
			continue
		}
		if !w.IsUpdate() && v.holdForSpace(w, -1) {
			continue
		}
		if v.start(w, classCommand, now) {
			free--
		} else {
			return
		}
	}
	if free <= 0 {
		return
	}
	changed, err := v.db.ChangedRepos(v.ctx, free, now)
	if err != nil {
		return
	}
	v.noteCaughtUp(len(changed) == 0 && running == upkeep)
	for _, w := range changed {
		if !v.start(w, classChanged, now) {
			return
		}
		free--
	}
	// Low-priority work may use every slot but one; with a single slot, it
	// may use that one when nothing changed is waiting.
	lowFree := min(free, max(limit-1, 1)-low)
	if lowFree <= 0 {
		return
	}
	downloads, err := v.db.NextDownloads(v.ctx, lowFree, now)
	if err != nil {
		return
	}
	spaceLimit := v.spaceLimit()
	var used int64
	if spaceLimit > 0 && len(downloads) > 0 {
		if used, err = v.spaceUsed(v.ctx); err != nil {
			return
		}
	}
	// used counts this pass's downloads as they start.
	for _, w := range downloads {
		if v.adopt(w) {
			continue // already in the vault folder: recorded without downloading
		}
		if spaceLimit > 0 && v.holdForSpace(w, used) {
			continue
		}
		if !v.start(w, classDownload, now) {
			return
		}
		used += domain.EstimateDiskBytes(w.SizeKB, w.History)
		lowFree--
	}
	if lowFree <= 0 {
		return
	}
	checks, err := v.db.RoutineChecks(v.ctx, lowFree, now)
	if err != nil {
		return
	}
	for _, w := range checks {
		if !v.start(w, classRoutine, now) {
			return
		}
	}
}

// noteCaughtUp ends "catching up" once a star list was read since opening
// and nothing changed is waiting or running.
func (v *openVault) noteCaughtUp(idle bool) {
	v.mu.Lock()
	done := v.quitGap != nil && v.caughtUp && idle
	if done {
		v.quitGap = nil
	}
	v.mu.Unlock()
	if done {
		rev, _ := v.db.Revision(context.Background())
		v.s.changed(rev)
	}
}

// start reserves room and begins one operation. It returns false when
// nothing more should start this pass (no room on disk).
func (v *openVault) start(w index.Work, class int, now time.Time) bool {
	v.mu.Lock()
	_, busy := v.active[w.RepoID]
	busy = busy || v.probing[w.RepoID] || v.locked[w.RepoID]
	if busy && class <= classChanged {
		v.yieldUpkeep(w.RepoID)
	}
	v.mu.Unlock()
	if busy {
		return true
	}
	kind := "download"
	est := int64(float64(domain.EstimateDiskBytes(w.SizeKB, w.History)) * domain.ReserveFactor)
	if w.HeldBytes > 0 {
		// An allowed oversized repo reserves what it measured.
		e := estimates(w.SizeKB, w.HeldBytes)
		need := e.FullBytes
		if w.History == domain.HistoryCurrent {
			need = e.CurrentBytes
		}
		est = max(est, int64(float64(need)*domain.ReserveFactor))
	}
	switch {
	case w.Upgrade:
		// Getting full history brings every earlier version.
		full := domain.EstimateDiskBytes(w.SizeKB, domain.HistoryFull) - domain.EstimateDiskBytes(w.SizeKB, domain.HistoryCurrent)
		kind, est = "upgrade", int64(float64(full)*domain.ReserveFactor)
	case w.IsUpdate():
		// An update brings only what changed; a tenth of the repo is plenty.
		kind, est = "update", int64(float64(w.SizeKB*1024)*domain.UpdateReserveFraction)
	}
	est = max(est, 1<<20)
	res, err := v.disk.Reserve(est)
	var nr *diskguard.ErrNoRoom
	if errors.As(err, &nr) {
		// Smallest first: if this doesn't fit, nothing after it does.
		v.setProblem(diskProblem(nr))
		return false
	}
	if err != nil {
		v.setProblem(domain.Internal(err))
		return false
	}
	v.clearProblem(domain.CodeDiskMargin)
	staging := ""
	if kind == "download" {
		staging = filepath.Join(v.path, ".starvault", "staging", strconv.FormatInt(w.GitHubID, 10))
	}
	rev, err := v.db.StartOperation(v.ctx, w.RepoID, kind, staging, now)
	if err != nil {
		res.Release()
		return true
	}
	v.s.changed(rev, w.RepoID)
	jctx, cancelCause := context.WithCancelCause(v.ctx)
	cancel := func() { cancelCause(context.Canceled) }
	v.mu.Lock()
	adds := int64(0)
	if kind == "download" {
		adds = domain.EstimateDiskBytes(w.SizeKB, w.History)
	}
	j := &job{cancel: cancel, class: class, kind: kind, adds: adds}
	v.active[w.RepoID] = j
	v.mu.Unlock()
	began := time.Now()
	v.wg.Add(1)
	go func() {
		defer v.wg.Done()
		defer res.Release()
		go v.watchDisk(jctx, cancelCause)
		defer func() {
			v.logOp(kind, w.RepoID, j, began)
			v.mu.Lock()
			if j, ok := v.active[w.RepoID]; ok {
				j.cancel()
				delete(v.active, w.RepoID)
			}
			v.mu.Unlock()
			v.kick()
		}()
		if kind == "download" {
			v.download(jctx, w, staging, res)
		} else {
			v.update(jctx, w, res)
		}
	}()
	return true
}

// aimd is adaptive concurrency (system design §3.8): start at Workers, add
// one every AIMDStep without a throttle signal, up to MaxWorkers, and halve
// on one (429, 5xx, a connection reset).
type aimd struct {
	mu       sync.Mutex
	cur, max int
	step     time.Duration
	last     time.Time
}

func newAIMD(start, maxN int, step time.Duration, now time.Time) *aimd {
	return &aimd{cur: start, max: max(start, maxN), step: step, last: now}
}

func (a *aimd) limit(now time.Time) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	for a.cur < a.max && now.Sub(a.last) >= a.step {
		a.cur++
		a.last = a.last.Add(a.step)
	}
	if a.cur >= a.max {
		a.last = now
	}
	return a.cur
}

func (a *aimd) throttle(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cur = max(1, a.cur/2)
	a.last = now
}

// retryAfter is when a repo that just failed is tried again: exponential
// backoff from 1 minute to 6 hours, with jitter; once the problem has
// lasted longer than a day (Can't update), once a day (system design §3.8).
func retryAfter(attempts int, problemSince, now time.Time) time.Duration {
	if !problemSince.IsZero() && now.Sub(problemSince) > domain.CantUpdateAfter {
		return jitter(domain.CheckEvery, 0.1)
	}
	steps := domain.RetryBackoff
	return jitter(steps[min(attempts, len(steps)-1)], 0.1)
}

// jitter spreads d by ±frac, so many repos don't retry at the same moment.
func jitter(d time.Duration, frac float64) time.Duration {
	return time.Duration(float64(d) * (1 + frac*(2*rand.Float64()-1)))
}

// nextCheck is when a kept repo's routine check is next due: daily with
// ±2 h of jitter, or weekly for archived repos, which can't change until
// they're unarchived (G12).
func (v *openVault) nextCheck(archived bool, now time.Time) time.Time {
	every, spread := v.s.cfg.CheckEvery, v.s.cfg.CheckJitter
	if archived {
		every, spread = every*7, spread*6
	}
	return now.Add(every + time.Duration((2*rand.Float64()-1)*float64(spread)))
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

// noteCantUpdate announces repos whose problem has just lasted a day: one
// Activity line and one notification per run of failures.
func (v *openVault) noteCantUpdate(now time.Time) {
	briefs, rev, err := v.db.NoteCantUpdate(v.ctx, now)
	if err != nil || len(briefs) == 0 {
		return
	}
	for _, b := range briefs {
		v.activity("cantUpdate", b.ID, 0, map[string]any{"sentence": b.Sentence})
		v.s.notify(notice{kind: noticeCantUpdate, repo: b.FullName})
	}
	v.s.changed(rev)
}

// setProblem records a vault-scope problem for the summary line.
func (v *openVault) setProblem(p *domain.Problem) {
	v.mu.Lock()
	same := v.problem != nil && v.problem.Code == p.Code && v.problem.Sentence == p.Sentence
	newDisk := p.Code == domain.CodeDiskMargin && (v.problem == nil || v.problem.Code != domain.CodeDiskMargin)
	if newDisk {
		// At most one disk notification a day, however often space comes and goes.
		now := v.s.cfg.Now()
		newDisk = now.Sub(v.diskNotedAt) >= 24*time.Hour
		if newDisk {
			v.diskNotedAt = now
		}
	}
	v.problem = p
	v.mu.Unlock()
	if !same {
		v.s.logProblem("vault problem", p)
		rev, _ := v.db.Revision(context.Background())
		v.s.changed(rev)
	}
	if newDisk {
		v.s.notify(notice{kind: noticeDisk, text: p.Sentence})
	}
}

// clearProblem clears the vault problem if it has one of the codes.
func (v *openVault) clearProblem(codes ...string) {
	v.mu.Lock()
	cleared := false
	if v.problem != nil {
		for _, c := range codes {
			if v.problem.Code == c {
				v.problem = nil
				cleared = true
				break
			}
		}
	}
	v.mu.Unlock()
	if cleared {
		rev, _ := v.db.Revision(context.Background())
		v.s.changed(rev)
	}
}

// activity records an Activity line and tells the window.
func (v *openVault) activity(kind string, repoID, sourceID int64, data map[string]any) {
	if rev, err := v.db.AddActivity(context.Background(), kind, repoID, sourceID, data, v.s.cfg.Now()); err == nil {
		v.s.changed(rev)
	}
}

// daily adds to today's collapsed Activity line of a kind, or with
// perRepo, to today's line for that repo.
func (v *openVault) daily(kind string, repoID int64, n int, perRepo bool) {
	now := v.s.cfg.Now()
	local := now.Local()
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	if rev, err := v.db.AddDailyActivity(context.Background(), kind, repoID, n, perRepo, day, now); err == nil {
		v.s.changed(rev)
	}
}
