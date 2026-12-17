package vault

import (
	"context"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
)

// ListingState is the progress of reading one source's star list.
type ListingState struct {
	SourceID   int64  `json:"sourceId"`
	Login      string `json:"login"`
	PagesDone  int    `json:"pagesDone"`
	PagesTotal int    `json:"pagesTotal"`
	Done       bool   `json:"done"`
}

// listSource reads a star list from page onwards, newest stars first, and
// records each page as it arrives so the library fills in progressively.
func (v *openVault) listSource(src index.Source, page int) {
	defer v.wg.Done()
	gh := v.s.cfg.GitHub
	for {
		if v.ctx.Err() != nil {
			return
		}
		// The first listing (or its resumption) reads every page in full.
		// Stored ETags are for the hourly checks of phase 2.
		sp, prob := gh.Stars(v.ctx, src.Login, page, "")
		if prob != nil {
			if v.ctx.Err() != nil {
				return
			}
			switch prob.Code {
			case domain.CodeUserNotFound:
				p := *prob
				p.Scope = domain.ScopeSource
				v.setProblem(&p)
				v.finishListing(src.ID)
				return
			case domain.CodeRateLimited:
				v.setProblem(prob)
				v.sleepUntil(prob.Retry.At)
			default:
				v.setProblem(prob)
				v.sleep(v.s.cfg.Recheck)
			}
			continue
		}
		v.clearProblem(domain.CodeRateLimited, domain.CodeOffline, domain.CodeGitHubFailed)
		now := v.s.cfg.Now()
		res, rev, err := v.db.UpsertStars(v.ctx, src.ID, sp.Repos, now)
		ids := res.Changed
		if err != nil {
			if v.ctx.Err() != nil {
				return
			}
			v.setProblem(domain.Internal(err))
			v.sleep(v.s.cfg.Recheck)
			continue
		}
		_ = v.db.RecordPage(v.ctx, src.ID, page, sp.ETag, githubIDs(sp.Repos), now)
		if len(ids) > 0 {
			v.s.changed(rev, ids...)
			v.kick()
		}
		v.mu.Lock()
		ls := v.listings[src.ID]
		ls.PagesDone = page
		if sp.LastPage > 0 {
			ls.PagesTotal = sp.LastPage
		}
		v.mu.Unlock()
		last := len(sp.Repos) < domain.StarsPerPage || (sp.LastPage > 0 && page >= sp.LastPage)
		if last {
			rev, err := v.db.MarkListingComplete(context.Background(), src.ID, now)
			if err == nil {
				_, _ = v.db.AddActivity(context.Background(), "listingComplete", 0, src.ID, map[string]any{"pages": page}, now)
				v.s.changed(rev)
			}
			v.finishListing(src.ID)
			return
		}
		page++
	}
}

func (v *openVault) finishListing(sourceID int64) {
	v.mu.Lock()
	if ls := v.listings[sourceID]; ls != nil {
		ls.Done = true
		ls.PagesTotal = ls.PagesDone
	}
	v.mu.Unlock()
	rev, _ := v.db.Revision(context.Background())
	v.s.changed(rev)
}

// sleep waits for d or until the vault closes.
func (v *openVault) sleep(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-v.ctx.Done():
	case <-t.C:
	}
}

// sleepUntil waits until at (plus a second), or until the vault closes.
func (v *openVault) sleepUntil(at time.Time) {
	d := time.Until(at) + time.Second
	if d < time.Second {
		d = time.Second
	}
	v.sleep(d)
}

// setProblem records a vault-scope problem for the summary line.
func (v *openVault) setProblem(p *domain.Problem) {
	v.mu.Lock()
	same := v.problem != nil && v.problem.Code == p.Code && v.problem.Sentence == p.Sentence
	v.problem = p
	v.mu.Unlock()
	if !same {
		rev, _ := v.db.Revision(context.Background())
		v.s.changed(rev)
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
