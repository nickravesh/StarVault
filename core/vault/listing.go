package vault

import (
	"errors"
	"log/slog"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
)

// ListingState is the progress of the first reading of a source's star
// list, for "Finding your stars… 600 of 1,284".
type ListingState struct {
	SourceID   int64  `json:"sourceId"`
	Login      string `json:"login"`
	PagesDone  int    `json:"pagesDone"`
	PagesTotal int    `json:"pagesTotal"`
	Done       bool   `json:"done"`
}

// maxPages stops a reading that never ends (100,000 stars).
const maxPages = 1000

// startListings starts reading every star list that's due: hourly, or right
// away while a source's first reading isn't finished.
func (v *openVault) startListings(now time.Time) {
	v.mu.Lock()
	offline := now.Before(v.offlineUntil)
	v.mu.Unlock()
	if offline || v.s.tokenPending() {
		return
	}
	srcs, err := v.db.Sources(v.ctx)
	if err != nil {
		return
	}
	for _, src := range srcs {
		if src.Kind != domain.SourceStars {
			continue
		}
		due := src.LastCheckedAt.Add(v.s.cfg.ListEvery)
		if src.CompleteListings == 0 {
			due = time.Time{}
		}
		v.mu.Lock()
		if at, ok := v.listAt[src.ID]; ok {
			due = at
		}
		if v.listing[src.ID] || now.Before(due) {
			v.mu.Unlock()
			continue
		}
		v.listing[src.ID] = true
		v.mu.Unlock()
		v.wg.Add(1)
		go func(src index.Source) {
			defer v.wg.Done()
			began := time.Now()
			retry := v.list(src)
			attrs := []any{"source", src.ID, "ms", time.Since(began).Milliseconds()}
			if !retry.IsZero() {
				attrs = append(attrs, "again", retry.UTC().Format(time.RFC3339))
			}
			v.s.log.Info("star list read", attrs...)
			v.mu.Lock()
			delete(v.listing, src.ID)
			if retry.IsZero() {
				delete(v.listAt, src.ID)
			} else {
				v.listAt[src.ID] = retry
			}
			v.mu.Unlock()
			v.kick()
		}(src)
	}
}

// listPass is one reading of a star list in progress.
type listPass struct {
	v      *openVault
	src    index.Source
	stored map[int]index.PageRecord
	now    time.Time

	seen    []int64 // GitHub ids on every page read
	news    []int64
	renamed []index.Rename
	back    []int64
}

// read reads one page, conditionally if StarVault has its ETag. It returns
// the GitHub ids on it and the last page number if GitHub said.
func (p *listPass) read(page int) (ids []int64, last int, prob *domain.Problem) {
	v := p.v
	rec, have := p.stored[page]
	etag := ""
	if have {
		etag = rec.ETag
	}
	sp, prob := v.s.cfg.GitHub.Stars(v.ctx, p.src.Login, page, etag)
	v.spent(p.src.ID)
	if prob != nil {
		return nil, 0, prob
	}
	if sp.NotModified {
		if !have {
			// A 304 for a page StarVault has no record of can't happen
			// without an ETag; treat it as an unreadable reply.
			return nil, 0, domain.NewProblem(domain.CodeGitHubFailed, domain.ScopeSource, "GitHub sent a reply StarVault couldn't read.", "304 without an ETag")
		}
		_ = v.db.TouchPage(v.ctx, p.src.ID, page, p.now)
		p.seen = append(p.seen, rec.GitHubIDs...)
		return rec.GitHubIDs, sp.LastPage, nil
	}
	res, rev, err := v.db.UpsertStars(v.ctx, p.src.ID, sp.Repos, p.now)
	if errors.Is(err, index.ErrSourceStopped) {
		return nil, 0, domain.NewProblem(codeSourceStopped, domain.ScopeSource, "", err.Error())
	}
	if err != nil {
		return nil, 0, domain.Internal(err)
	}
	ids = githubIDs(sp.Repos)
	_ = v.db.RecordPage(v.ctx, p.src.ID, page, sp.ETag, ids, p.now)
	p.stored[page] = index.PageRecord{Page: page, ETag: sp.ETag, GitHubIDs: ids, CheckedAt: p.now}
	p.seen = append(p.seen, ids...)
	p.news = append(p.news, res.New...)
	p.renamed = append(p.renamed, res.Renamed...)
	p.back = append(p.back, res.Back...)
	if len(res.Changed) > 0 {
		v.s.changed(rev, res.Changed...)
		v.kick()
	}
	return ids, sp.LastPage, nil
}

// codeSourceStopped ends a reading whose profile the user just stopped
// following. It's never shown.
const codeSourceStopped = "source.stopped"

// list reads a source's star list once (system design §3.2): page 1 first,
// then every other page if the hourly budget allows, otherwise as many as
// it allows, round-robin. Only a complete reading, every page answered and
// ending on a page that isn't full, can say a repo is no longer listed. It
// returns when to try again after a problem, or zero for the normal schedule.
func (v *openVault) list(src index.Source) time.Time {
	now := v.s.cfg.Now()
	recs, err := v.db.Pages(v.ctx, src.ID)
	if err != nil {
		return now.Add(v.s.cfg.Recheck)
	}
	p := &listPass{v: v, src: src, stored: map[int]index.PageRecord{}, now: now}
	for _, r := range recs {
		p.stored[r.Page] = r
	}
	if src.CompleteListings == 0 {
		return v.firstListing(p)
	}

	ids, last, prob := p.read(1)
	if prob != nil {
		return v.listProblem(src.ID, prob)
	}
	total := max(src.Pages, 1)
	if last > 0 {
		total = last
	}
	st := index.ListingState{Pages: total, Cursor: max(src.Cursor, 2), CycleStartedAt: src.CycleStartedAt, LastCheckedAt: now}
	srcs, err := v.db.Sources(v.ctx)
	if err != nil {
		return now.Add(v.s.cfg.Recheck)
	}
	allowed := v.allot(srcs, src.ID, total-1, now)
	defer v.unallot(src.ID)
	switch {
	case len(ids) < domain.StarsPerPage:
		st.Pages, st.Cursor, st.CycleStartedAt = 1, 2, now
		v.finishListing(st, p, true)
	case allowed >= total-1:
		// A full pass: every page, until one isn't full.
		for page := 2; page <= maxPages; page++ {
			ids, last, prob := p.read(page)
			if prob != nil {
				v.finishListing(st, p, false)
				return v.listProblem(src.ID, prob)
			}
			if len(ids) < domain.StarsPerPage {
				total = page
				break
			}
			if last > 0 {
				total = last
			} else if page >= total {
				// GitHub doesn't name the last page on the last page: this
				// one is exactly full, or the list grew. Look one further.
				total = page + 1
			}
		}
		st.Pages, st.Cursor, st.CycleStartedAt = total, 2, now
		v.finishListing(st, p, true)
	default:
		// Round-robin: as many other pages as the budget allows this hour.
		for n := allowed; n > 0 && total > 1; n-- {
			page := st.Cursor
			if page < 2 || page > total {
				page, st.CycleStartedAt = 2, now
			}
			ids, _, prob := p.read(page)
			if prob != nil {
				v.finishListing(st, p, false)
				return v.listProblem(src.ID, prob)
			}
			st.Cursor = page + 1
			if len(ids) < domain.StarsPerPage {
				total, st.Pages, st.Cursor = page, page, 2
			}
		}
		v.finishListing(st, p, false)
	}
	return time.Time{}
}

// firstListing carries on reading a new vault's star list from the first
// page it hasn't read (the welcome screen may have read some), to the end.
// Absences aren't judged from it: it may be spread over hours.
func (v *openVault) firstListing(p *listPass) time.Time {
	src := p.src
	page, done := 1, false
	for rec, ok := p.stored[page]; ok; rec, ok = p.stored[page] {
		if len(rec.GitHubIDs) < domain.StarsPerPage {
			done = true
			break
		}
		page++
	}
	v.mu.Lock()
	ls := &ListingState{SourceID: src.ID, Login: src.Login, PagesDone: page - 1, PagesTotal: max(src.Pages, page-1)}
	v.listings[src.ID] = ls
	v.mu.Unlock()
	for !done && page <= maxPages {
		ids, last, prob := p.read(page)
		if prob != nil {
			_, _ = v.db.SetListingState(v.ctx, src.ID, index.ListingState{Pages: max(src.Pages, page-1), Cursor: 2, LastCheckedAt: p.now})
			return v.listProblem(src.ID, prob)
		}
		v.mu.Lock()
		ls.PagesDone = page
		if last > 0 {
			ls.PagesTotal = last
		}
		ls.PagesTotal = max(ls.PagesTotal, page)
		v.mu.Unlock()
		v.listingWorks(src.ID)
		if len(ids) < domain.StarsPerPage {
			break
		}
		page++
	}
	now := v.s.cfg.Now()
	if _, err := v.db.SetListingState(v.ctx, src.ID, index.ListingState{Pages: page, Cursor: 2, CycleStartedAt: now, LastCheckedAt: now}); err != nil {
		return now.Add(v.s.cfg.Recheck)
	}
	if rev, err := v.db.MarkListingComplete(v.ctx, src.ID, now); err == nil {
		v.activity("listingComplete", 0, src.ID, map[string]any{"pages": page})
		v.s.changed(rev)
	}
	v.mu.Lock()
	ls.Done, ls.PagesDone, ls.PagesTotal = true, page, page
	v.mu.Unlock()
	return time.Time{}
}

// finishListing records where a reading stands and what it found.
func (v *openVault) finishListing(st index.ListingState, p *listPass, complete bool) {
	ctx, src := v.ctx, p.src
	v.mu.Lock()
	v.caughtUp = true
	v.mu.Unlock()
	if rev, err := v.db.SetListingState(ctx, src.ID, st); err == nil {
		v.s.changed(rev)
	}
	v.listingWorks(src.ID)
	if len(p.news) > 0 {
		v.activity("newStars", 0, src.ID, map[string]any{"count": len(p.news), "repoIds": p.news})
	}
	for _, r := range p.renamed {
		v.activity("renamed", r.RepoID, 0, map[string]any{"from": r.From, "to": r.To})
	}
	for _, id := range p.back {
		v.activity("back", id, 0, nil)
	}
	if !complete {
		return
	}
	now := v.s.cfg.Now()
	out, rev, err := v.db.ApplyCompleteListing(ctx, src.ID, p.seen, now, domain.BreakerTrips)
	if err != nil {
		return
	}
	v.s.changed(rev)
	if out.Suspect {
		v.mu.Lock()
		noted := now.Sub(v.suspectNoted[src.ID]) < 24*time.Hour
		if !noted {
			v.suspectNoted[src.ID] = now
		}
		v.mu.Unlock()
		if !noted {
			v.activity("listingSuspect", 0, src.ID, map[string]any{"absent": len(out.Absent), "members": out.Members})
		}
		return
	}
	if len(out.ToCheck) > 0 {
		v.kick()
	}
}

// listingWorks clears the problems an answered star list disproves.
func (v *openVault) listingWorks(sourceID int64) {
	v.clearProblem(domain.CodeRateLimited, domain.CodeOffline, domain.CodeGitHubFailed)
	v.mu.Lock()
	delete(v.sourceProblems, sourceID)
	v.mu.Unlock()
}

// listProblem records a problem reading a star list and says when to try
// again. Rate limits and offline are vault-wide, and downloads carry on; a
// profile GitHub no longer has is that source's own.
func (v *openVault) listProblem(sourceID int64, prob *domain.Problem) time.Time {
	now := v.s.cfg.Now()
	if v.ctx.Err() != nil {
		return time.Time{}
	}
	if prob.Code != codeSourceStopped {
		v.s.logProblem("star list", prob, slog.Int64("source", sourceID))
	}
	switch prob.Code {
	case domain.CodeRateLimited:
		v.setProblem(prob)
		return prob.Retry.At.Add(time.Second)
	case domain.CodeOffline:
		v.mu.Lock()
		v.offlineUntil = now.Add(v.s.cfg.Recheck)
		v.mu.Unlock()
		v.setProblem(prob)
		return now.Add(v.s.cfg.Recheck)
	case domain.CodeUserNotFound:
		p := *prob
		p.Scope = domain.ScopeSource
		v.mu.Lock()
		v.sourceProblems[sourceID] = &p
		v.mu.Unlock()
		rev, _ := v.db.Revision(v.ctx)
		v.s.changed(rev)
		return now.Add(v.s.cfg.ListEvery)
	case codeSourceStopped:
		return time.Time{}
	default:
		v.setProblem(prob)
		return now.Add(2 * v.s.cfg.Recheck)
	}
}
