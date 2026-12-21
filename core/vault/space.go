package vault

import (
	"context"
	"errors"
	"fmt"
	"time"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/index"
)

// The space limit (spec §3.1, system design §3.7): optional, stored in
// vault.json. Once the vault reaches it, new downloads wait under Needs
// your OK; updates continue, and the user can allow a repo past it.

// SetSpaceLimit sets the vault's space limit in bytes; 0 means none. Repos
// waiting for the old limit are looked at again.
func (s *Service) SetSpaceLimit(ctx context.Context, limit int64) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	if limit < 0 {
		return domain.NewProblem(domain.CodeInternal, domain.ScopeInput, "A space limit can't be negative.", fmt.Sprint(limit))
	}
	v.mu.Lock()
	vf := v.file
	vf.SpaceLimitBytes = limit
	if err := writeVaultFile(v.path, vf); err != nil {
		v.mu.Unlock()
		return domain.Internal(err)
	}
	v.file = vf
	v.mu.Unlock()
	// Held repos are released and the rule applies again, smallest first.
	ids, rev, err := v.db.ReleaseHolds(ctx, domain.HoldSpaceLimit)
	if err != nil {
		return domain.Internal(err)
	}
	v.clearProblem(domain.CodeSpaceLimit)
	v.activity("spaceLimit", 0, 0, map[string]any{"bytes": limit})
	if rev == 0 {
		rev, _ = v.db.Revision(ctx)
	}
	s.changed(rev, ids...)
	v.kick()
	return nil
}

func (v *openVault) spaceLimit() int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.file.SpaceLimitBytes
}

// spaceUsed is the vault's measured size plus what downloads in flight
// are expected to add.
func (v *openVault) spaceUsed(ctx context.Context) (int64, error) {
	used, err := v.db.VaultBytes(ctx)
	if err != nil {
		return 0, err
	}
	v.mu.Lock()
	for _, j := range v.active {
		used += j.adds
	}
	v.mu.Unlock()
	return used, nil
}

func spaceLimitProblem(limit int64) *domain.Problem {
	p := domain.NewProblem(domain.CodeSpaceLimit, domain.ScopeVault,
		"Your vault reached its "+humanBytes(limit)+" limit. New repos wait for your OK.", fmt.Sprintf("limit %d bytes", limit))
	p.Retry = domain.Retry{Kind: "user"}
	p.Actions = []string{"changeLimit"}
	return p
}

// releaseSpaceHolds lets held repos try again once the smallest of them
// fits under the limit (repos were removed, or the limit went away).
func (v *openVault) releaseSpaceHolds() {
	sizeKB, h, ok, err := v.db.SmallestHeld(v.ctx, domain.HoldSpaceLimit)
	if err != nil || !ok {
		v.clearProblem(domain.CodeSpaceLimit)
		return
	}
	if limit := v.spaceLimit(); limit > 0 {
		used, err := v.spaceUsed(v.ctx)
		if err != nil || used+domain.EstimateDiskBytes(sizeKB, h) > limit {
			return
		}
	}
	ids, rev, err := v.db.ReleaseHolds(v.ctx, domain.HoldSpaceLimit)
	if err == nil && len(ids) > 0 {
		v.clearProblem(domain.CodeSpaceLimit)
		v.s.changed(rev, ids...)
	}
}

// holdForSpace applies the space limit to a new download: if it would take
// the vault past the limit, it waits for the user's OK (system design
// §3.7). used is the vault's size so far, or -1 to read it. A repo the user
// allowed isn't held.
func (v *openVault) holdForSpace(w index.Work, used int64) bool {
	limit := v.spaceLimit()
	if limit <= 0 || w.Allowed {
		return false
	}
	if used < 0 {
		var err error
		if used, err = v.spaceUsed(v.ctx); err != nil {
			return false
		}
	}
	if used+domain.EstimateDiskBytes(w.SizeKB, w.History) <= limit {
		return false
	}
	if rev, err := v.db.SetHold(v.ctx, w.RepoID, domain.HoldSpaceLimit); err == nil {
		v.s.changed(rev, w.RepoID)
	}
	v.setProblem(spaceLimitProblem(limit))
	return true
}

// watchDisk stops an operation if free space drops below the margin while
// it runs (system design §3.7): a download bigger than GitHub said, or
// another app filling the disk. It checks every DiskWatchEvery until the
// operation ends, and cancels it with the ErrNoRoom as the cause.
func (v *openVault) watchDisk(ctx context.Context, cancel context.CancelCauseFunc) {
	t := time.NewTicker(v.s.cfg.DiskWatchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sp, margin, _, err := v.disk.Status()
			if err == nil && sp.Free < margin {
				cancel(&diskguard.ErrNoRoom{Free: sp.Free, Margin: margin})
				return
			}
		}
	}
}

// diskBreach returns the ErrNoRoom an operation was stopped for, if the
// disk watch stopped it.
func diskBreach(ctx context.Context) *diskguard.ErrNoRoom {
	var nr *diskguard.ErrNoRoom
	if errors.As(context.Cause(ctx), &nr) {
		return nr
	}
	return nil
}
