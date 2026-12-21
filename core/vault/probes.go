package vault

import (
	"time"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/index"
)

// maxProbes is how many lookups by id run at once. They're single API
// requests, so they don't take operation slots.
const maxProbes = 2

// startProbes starts the lookups by id that are due: repos absent from two
// complete listings, repos git couldn't find (G8), unconfirmed 404s, and
// the daily look at gone repos (system design §3.2).
func (v *openVault) startProbes(now time.Time) {
	v.mu.Lock()
	offline := now.Before(v.offlineUntil)
	free := maxProbes - len(v.probing)
	v.mu.Unlock()
	if offline || free <= 0 {
		return
	}
	due, err := v.db.DueProbes(v.ctx, free+maxProbes, now)
	if err != nil {
		return
	}
	for _, p := range due {
		v.mu.Lock()
		_, busy := v.active[p.RepoID]
		if busy || v.probing[p.RepoID] || v.locked[p.RepoID] || len(v.probing) >= maxProbes {
			v.mu.Unlock()
			continue
		}
		v.probing[p.RepoID] = true
		v.mu.Unlock()
		v.wg.Add(1)
		go func(p index.Probe) {
			defer v.wg.Done()
			v.probe(p)
			v.mu.Lock()
			delete(v.probing, p.RepoID)
			v.mu.Unlock()
			v.kick()
		}(p)
	}
}

// probe looks one repo up by id and records what GitHub said. Answers that
// say nothing change nothing: the repo is never called gone on a guess.
func (v *openVault) probe(p index.Probe) {
	ctx := v.ctx
	look, prob := v.s.cfg.GitHub.Repository(ctx, p.GitHubID)
	now := v.s.cfg.Now()
	if prob != nil {
		if ctx.Err() != nil {
			return
		}
		retry := now.Add(jitter(v.s.cfg.ConfirmAfter/4, 0.2))
		switch prob.Code {
		case domain.CodeRateLimited:
			v.setProblem(prob)
			retry = prob.Retry.At.Add(time.Second)
		case domain.CodeOffline:
			v.mu.Lock()
			v.offlineUntil = now.Add(v.s.cfg.Recheck)
			v.mu.Unlock()
			retry = now.Add(v.s.cfg.Recheck)
		}
		_ = v.db.ProbeUnknown(ctx, p.RepoID, retry)
		return
	}
	switch look.State {
	case github.RepoPresent:
		out, rev, err := v.db.ProbePresent(ctx, p.RepoID, look.Repo, now)
		if err != nil {
			return
		}
		v.s.changed(rev, p.RepoID)
		for _, src := range out.Unstarred {
			v.activity("unstarred", p.RepoID, src, nil)
		}
		if len(out.Unstarred) > 0 {
			v.refreshStars(p.RepoID)
		}
		if out.Back {
			v.activity("back", p.RepoID, 0, nil)
		}
		if out.Renamed != nil {
			v.activity("renamed", p.RepoID, 0, map[string]any{"from": out.Renamed.From, "to": out.Renamed.To})
		}
	case github.RepoGone:
		// A second 404 an hour after the first confirms it: preserve first,
		// so a crash can't leave a gone repo without its preserved versions.
		known := p.Upstream == domain.UpstreamGone || p.Upstream == domain.UpstreamBlocked
		if !known && !p.SuspectSince.IsZero() && now.Sub(p.SuspectSince) >= v.s.cfg.ConfirmAfter {
			v.preserveGone(p)
		}
		confirmed, rev, err := v.db.ProbeMissing(ctx, p.RepoID, now, v.s.cfg.ConfirmAfter, v.s.cfg.ProbeEvery)
		if err != nil {
			return
		}
		v.s.changed(rev, p.RepoID)
		if confirmed {
			v.announceGone(p, "deleted")
		}
	case github.RepoBlocked:
		if p.Upstream != domain.UpstreamGone && p.Upstream != domain.UpstreamBlocked {
			v.preserveGone(p)
		}
		first, rev, err := v.db.ProbeBlocked(ctx, p.RepoID, look.Reason, now, v.s.cfg.ProbeEvery)
		if err != nil {
			return
		}
		v.s.changed(rev, p.RepoID)
		if first && p.Upstream != domain.UpstreamGone {
			v.announceGone(p, look.Reason)
		}
	}
}

// preserveGone keeps every branch of a repo GitHub no longer serves as a
// preserved version (ADR-005). The copy is then frozen.
func (v *openVault) preserveGone(p index.Probe) {
	if p.Folder == "" {
		return
	}
	dir, err := v.repoPath(p.Folder)
	if err != nil {
		return
	}
	now := v.s.cfg.Now()
	refs, err := v.git.PreserveGone(v.ctx, dir, p.DefaultBranch, now)
	if err != nil || len(refs) == 0 {
		return
	}
	pv := make([]index.PreservedVersion, 0, len(refs))
	for _, r := range refs {
		pv = append(pv, index.PreservedVersion{Kind: r.Kind, OriginalRef: r.OriginalRef, PreservedRef: r.PreservedRef, Commit: r.Commit})
	}
	if rev, err := v.db.AddPreserved(v.ctx, p.RepoID, pv, now); err == nil {
		v.s.changed(rev, p.RepoID)
	}
}

// announceGone records a repo that just went from GitHub in Activity and
// sends one notification (spec §3.4).
func (v *openVault) announceGone(p index.Probe, reason string) {
	v.activity("gone", p.RepoID, 0, map[string]any{"reason": reason})
	v.s.notify(notice{kind: noticeGone, repo: p.FullName})
}
