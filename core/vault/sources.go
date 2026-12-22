package vault

import (
	"context"
	"time"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/index"
)

// Sources (spec §3.6, story 1.4): the profiles whose stars the vault keeps.
// vault.json is the record of them; the index follows it.

// AddSource follows another profile's stars. What its estimate already read
// of the star list is reused, so nothing is fetched twice. A profile the
// user stopped following is followed again, and its repos come back from
// "No longer followed".
func (s *Service) AddSource(ctx context.Context, login string) (index.Source, *domain.Problem) {
	v, prob := s.writableVault()
	if prob != nil {
		return index.Source{}, prob
	}
	profile, prob := s.cfg.GitHub.LookupProfile(ctx, login)
	if prob != nil {
		return index.Source{}, prob
	}
	srcs, err := v.db.Sources(ctx)
	if err != nil {
		return index.Source{}, domain.Internal(err)
	}
	for _, src := range srcs {
		if src.Kind == domain.SourceStars && src.GitHubUserID == profile.ID {
			return src, domain.NewProblem(domain.CodeAlreadyFollowed, domain.ScopeInput, "Your vault already keeps the stars of @"+profile.Login+".", "")
		}
	}
	if err := v.recordSource(fileSource{Kind: domain.SourceStars, Login: profile.Login, GitHubUserID: profile.ID}); err != nil {
		return index.Source{}, domain.Internal(err)
	}
	now := s.cfg.Now()
	src, err := v.db.EnsureStarSource(ctx, profile.ID, profile.Login, now)
	if err != nil {
		return index.Source{}, domain.Internal(err)
	}
	if err := adoptPages(ctx, v.db, src.ID, s.takePages(profile.Login), now); err != nil {
		return index.Source{}, domain.Internal(err)
	}
	v.mu.Lock()
	delete(v.listAt, src.ID)
	delete(v.sourceProblems, src.ID)
	v.mu.Unlock()
	v.activity("sourceAdded", 0, src.ID, nil)
	rev, _ := v.db.Revision(ctx)
	s.changed(rev)
	v.kick()
	return src, nil
}

// adoptPages records star-list pages an estimate already fetched. If they
// reach the end of the list they're its first complete reading, and no
// request is repeated; otherwise the reconciler carries on from the first
// page not read.
func adoptPages(ctx context.Context, db *index.DB, sourceID int64, pages []github.StarPage, now time.Time) error {
	if len(pages) == 0 {
		return nil
	}
	complete := false
	for i, sp := range pages {
		if _, _, err := db.UpsertStars(ctx, sourceID, sp.Repos, now); err != nil {
			return err
		}
		_ = db.RecordPage(ctx, sourceID, i+1, sp.ETag, githubIDs(sp.Repos), now)
		if len(sp.Repos) < domain.StarsPerPage || (sp.LastPage > 0 && i+1 >= sp.LastPage) {
			complete = true
		}
	}
	_, _ = db.SetListingState(ctx, sourceID, index.ListingState{Pages: len(pages), Cursor: 2, CycleStartedAt: now, LastCheckedAt: now})
	if complete {
		_, _ = db.MarkListingComplete(ctx, sourceID, now)
	}
	return nil
}

// StopPreview is what stopping a profile would concern: the question in the
// window names these.
type StopPreview struct {
	Login string `json:"login"`
	// Kept counts the repos with a copy that no other source has, and
	// KeptBytes their size; Pending those not downloaded yet.
	Kept      int   `json:"kept"`
	KeptBytes int64 `json:"keptBytes"`
	Pending   int   `json:"pending"`
}

// PreviewStop says what stopping a profile would concern.
func (s *Service) PreviewStop(ctx context.Context, sourceID int64) (StopPreview, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return StopPreview{}, prob
	}
	src, prob := v.starSource(ctx, sourceID)
	if prob != nil {
		return StopPreview{}, prob
	}
	kept, pending, err := v.db.OnlyFrom(ctx, sourceID)
	if err != nil {
		return StopPreview{}, domain.Internal(err)
	}
	bytes, err := v.db.DiskBytesOf(ctx, kept)
	if err != nil {
		return StopPreview{}, domain.Internal(err)
	}
	return StopPreview{Login: src.Login, Kept: len(kept), KeptBytes: bytes, Pending: len(pending)}, nil
}

func (v *openVault) starSource(ctx context.Context, id int64) (index.Source, *domain.Problem) {
	srcs, err := v.db.Sources(ctx)
	if err != nil {
		return index.Source{}, domain.Internal(err)
	}
	for _, src := range srcs {
		if src.ID == id && src.Kind == domain.SourceStars {
			return src, nil
		}
	}
	return index.Source{}, domain.NewProblem(domain.CodeUserNotFound, domain.ScopeSource, "Your vault doesn't follow that profile any more.", "")
}

// RemoveSource stops following a profile. Its repos that no other source
// has are kept, and go on updating under "No longer followed", or removed
// as Remove does (with its question first, unless confirmed). Repos not
// downloaded yet leave the library either way: there's nothing to keep.
func (s *Service) RemoveSource(ctx context.Context, sourceID int64, keepRepos, confirmed bool) (RemoveResult, *domain.Problem) {
	res := RemoveResult{Removed: []int64{}, Names: []string{}}
	v, prob := s.writableVault()
	if prob != nil {
		return res, prob
	}
	src, prob := v.starSource(ctx, sourceID)
	if prob != nil {
		return res, prob
	}
	if !keepRepos && !confirmed {
		kept, _, err := v.db.OnlyFrom(ctx, sourceID)
		if err != nil {
			return res, domain.Internal(err)
		}
		rs, err := v.db.ToRemove(ctx, kept)
		if err != nil {
			return res, domain.Internal(err)
		}
		if p := irreplaceableProblem(rs); p != nil {
			return res, p
		}
	}
	now := s.cfg.Now()
	if err := v.recordSource(fileSource{Kind: domain.SourceStars, Login: src.Login, GitHubUserID: src.GitHubUserID, StoppedAt: now.UTC()}); err != nil {
		return res, domain.Internal(err)
	}
	rev, err := v.db.StopSource(ctx, sourceID, now)
	if err != nil {
		return res, domain.Internal(err)
	}
	v.mu.Lock()
	delete(v.listings, sourceID)
	delete(v.listAt, sourceID)
	delete(v.sourceProblems, sourceID)
	v.mu.Unlock()
	v.activity("sourceStopped", 0, sourceID, map[string]any{"kept": keepRepos})
	s.changed(rev)

	// Asked again now that no page of its list can add to it.
	kept, pending, err := v.db.OnlyFrom(ctx, sourceID)
	if err != nil {
		return res, domain.Internal(err)
	}
	if prob := v.forget(ctx, pending); prob != nil {
		return res, prob
	}
	if keepRepos || len(kept) == 0 {
		v.kick()
		return res, nil
	}
	return s.Remove(ctx, kept, true)
}

// forget drops repos that have no copy from the library, stopping their
// downloads. One that finished downloading meanwhile stays.
func (v *openVault) forget(ctx context.Context, ids []int64) *domain.Problem {
	if len(ids) == 0 {
		return nil
	}
	var releases []func()
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	// Mark them all first, so stopping one doesn't start the next.
	var free []int64
	for _, id := range ids {
		release, prob := v.claim(ctx, id)
		if prob != nil {
			continue // it's busy: it stays, and shows under No longer followed
		}
		releases = append(releases, release)
		free = append(free, id)
	}
	rev, err := v.db.Forget(ctx, free)
	if err != nil {
		return domain.Internal(err)
	}
	v.s.changed(rev, free...)
	return nil
}

// ForgetEstimate drops an estimate the user turned away from, so asking for
// the same profile later reads its star list again.
func (s *Service) ForgetEstimate(login string) {
	s.takePages(login)
}

// allot decides how many API requests reading a star list may spend now, out
// of the want it asks for. The hourly budget is shared by every list the
// vault follows: a list gets what the others don't need, and never less
// than an equal share.
func (v *openVault) allot(srcs []index.Source, sourceID int64, want int, now time.Time) int {
	rl := v.s.cfg.GitHub.RateLimit()
	unlimited := !rl.Known || !now.Before(rl.Reset)
	v.mu.Lock()
	defer v.mu.Unlock()
	if unlimited {
		v.allotted[sourceID] = want
		return want
	}
	left := rl.Remaining - domain.ListingReserve
	others, sharing := 0, 1
	for _, o := range srcs {
		if o.Kind != domain.SourceStars || o.ID == sourceID {
			continue
		}
		if n, reading := v.allotted[o.ID]; reading {
			left -= n
			continue
		}
		others += max(o.Pages, 1)
		sharing++
	}
	n := min(max(left-others, left/sharing, 0), want)
	v.allotted[sourceID] = n
	return n
}

// spent counts one request against a list's allotment, and unallot returns
// what it didn't use.
func (v *openVault) spent(sourceID int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if n := v.allotted[sourceID]; n > 0 {
		v.allotted[sourceID] = n - 1
	}
}

func (v *openVault) unallot(sourceID int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.allotted, sourceID)
}
