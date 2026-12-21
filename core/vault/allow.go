package vault

import (
	"context"
	"fmt"

	"starvault/core/domain"
)

// Allow lets held repos download (spec §3.3): "Download full history" or
// "Download current version only". A repo held for runaway rewrites keeps
// its history and continues. The disk margin still applies: a download that
// doesn't fit waits for room like any other.
func (s *Service) Allow(ctx context.Context, ids []int64, h domain.History) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	if !h.Valid() {
		return domain.NewProblem(domain.CodeInternal, domain.ScopeInput, "StarVault doesn't know that kind of history.", string(h))
	}
	allowed, rev, err := v.db.Allow(ctx, ids, h)
	if err != nil {
		return domain.Internal(err)
	}
	if len(allowed) == 0 {
		return nil
	}
	got := make([]int64, 0, len(allowed))
	v.mu.Lock()
	for _, a := range allowed {
		v.requested[a.ID] = true
		got = append(got, a.ID)
	}
	v.mu.Unlock()
	for _, a := range allowed {
		v.activity("allowed", a.ID, 0, map[string]any{"history": string(h), "continued": a.Continued})
	}
	s.changed(rev, got...)
	v.kick()
	return nil
}

// GetFullHistory upgrades repos kept as current version only to full
// history (spec §3.9); with no ids, every one. It runs as an update that
// fetches every earlier version, so until it succeeds the repo stays
// current version only, and cancelling or a failure changes nothing.
func (s *Service) GetFullHistory(ctx context.Context, ids []int64) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	got, rev, err := v.db.RequestUpgrade(ctx, ids, s.cfg.Now())
	if err != nil {
		return domain.Internal(err)
	}
	if len(got) == 0 && len(ids) > 0 {
		return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo,
			"Only a repo kept as current version only, and still on GitHub, can get its full history.", "")
	}
	if len(ids) > 0 {
		v.mu.Lock()
		for _, id := range got {
			v.requested[id] = true
		}
		v.mu.Unlock()
	}
	s.changed(rev, got...)
	v.kick()
	return nil
}

// Cancel stops an allowed download, discarding what it downloaded, and
// returns the repo to Needs your OK (spec §3.3); or it stops getting a
// repo's full history, which stays current version only.
func (s *Service) Cancel(ctx context.Context, id int64) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	changed, rev, err := v.db.Disallow(ctx, id)
	if err == nil && !changed {
		changed, rev, err = v.db.CancelUpgrade(ctx, id)
	}
	if err != nil {
		return domain.Internal(err)
	}
	if !changed {
		return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo, "There's nothing to cancel for this repo.", "")
	}
	v.mu.Lock()
	delete(v.requested, id)
	j := v.active[id]
	v.mu.Unlock()
	if j != nil {
		j.cancel() // the download discards its staging folder and ends
	}
	s.changed(rev, id)
	return nil
}

// errOversized stops a download whose files are far larger than estimated:
// a bad estimate or a decompression bomb (system design §3.7).
type errOversized struct{ tree, limit int64 }

func (e errOversized) Error() string {
	return fmt.Sprintf("working files %d bytes, more than the %d bytes allowed without asking", e.tree, e.limit)
}

// oversizeLimit is the largest working tree a download may check out
// without asking: OversizeFactor times its estimate, at least the floor,
// and at least what an allowed oversized download measured.
func (v *openVault) oversizeLimit(sizeKB int64, h domain.History, heldBytes int64) int64 {
	est := float64(domain.EstimateDiskBytes(sizeKB, h)) * domain.OversizeFactor
	return max(int64(est), v.s.cfg.OversizeMinBytes, heldBytes+heldBytes/10)
}

// Estimates are what a held repo would need, for the detail pane's
// "Download full history (≈31 GB)" and "Download current version only".
type Estimates struct {
	FullBytes    int64 `json:"fullBytes"`
	CurrentBytes int64 `json:"currentBytes"`
}

func estimates(sizeKB, heldBytes int64) Estimates {
	e := Estimates{FullBytes: domain.EstimateDiskBytes(sizeKB, domain.HistoryFull), CurrentBytes: domain.EstimateDiskBytes(sizeKB, domain.HistoryCurrent)}
	if heldBytes > 0 {
		// The files alone are this big; history adds GitHub's size.
		e.CurrentBytes = max(e.CurrentBytes, heldBytes)
		e.FullBytes = max(e.FullBytes, heldBytes+sizeKB*1024)
	}
	return e
}
