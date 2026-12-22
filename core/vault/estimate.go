package vault

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/platform"
)

// Estimate is the welcome screen's space breakdown, filled in as the star
// list arrives (spec §3.1).
type Estimate struct {
	Login      string `json:"login"`
	Stars      int    `json:"stars"` // from the profile; -1 if unknown
	PagesDone  int    `json:"pagesDone"`
	PagesTotal int    `json:"pagesTotal"` // 0 until known
	Done       bool   `json:"done"`
	// InVault counts the listed repos the open vault already has. They, and
	// repos the user removed, aren't in Breakdown: they won't download.
	InVault   int                   `json:"inVault"`
	Breakdown domain.SpaceBreakdown `json:"breakdown"`
	Problem   *domain.Problem       `json:"problem,omitempty"`
}

// estimate fetches a star list ahead of vault creation. Its pages are
// reused by CreateVault, so nothing is fetched twice.
type estimate struct {
	at     time.Time // when it was started
	mu     sync.Mutex
	state  Estimate
	pages  []github.StarPage
	cancel context.CancelFunc
	done   chan struct{}
}

// LookupProfile finds a GitHub user for the welcome screen, then starts
// reading their star list in the background to estimate the space needed.
func (s *Service) LookupProfile(ctx context.Context, input string) (domain.Profile, *domain.Problem) {
	p, prob := s.cfg.GitHub.LookupProfile(ctx, input)
	if prob != nil {
		return p, prob
	}
	s.startEstimate(p)
	return p, nil
}

// estimateFor is how long an estimate is reused: after that the star list
// may have changed, and so may the vault it's compared with.
const estimateFor = 10 * time.Minute

func (s *Service) startEstimate(p domain.Profile) *estimate {
	key := strings.ToLower(p.Login)
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.ests[key]; ok {
		e.mu.Lock()
		failed := e.state.Problem != nil && !e.state.Done
		e.mu.Unlock()
		if !failed && s.cfg.Now().Sub(e.at) < estimateFor {
			return e
		}
		e.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &estimate{at: s.cfg.Now(), state: Estimate{Login: p.Login, Stars: p.Stars}, cancel: cancel, done: make(chan struct{})}
	s.ests[key] = e
	go s.runEstimate(ctx, e)
	return e
}

func (s *Service) runEstimate(ctx context.Context, e *estimate) {
	defer close(e.done)
	for page := 1; ; page++ {
		sp, prob := s.cfg.GitHub.Stars(ctx, e.state.Login, page, "")
		if prob != nil {
			e.mu.Lock()
			e.state.Problem = prob
			e.mu.Unlock()
			s.emit(Event{Change: &Change{Estimate: e.state.Login}})
			return
		}
		known := s.known(ctx, githubIDs(sp.Repos))
		limits := domain.DefaultHistoryLimits()
		if v, prob := s.vault(); prob == nil {
			limits = v.historyLimits()
		}
		e.mu.Lock()
		e.pages = append(e.pages, sp)
		e.state.PagesDone = page
		if sp.LastPage > 0 {
			e.state.PagesTotal = sp.LastPage
		} else if e.state.PagesTotal < page {
			e.state.PagesTotal = page
		}
		for _, r := range sp.Repos {
			switch inLibrary, ok := known[r.ID]; {
			case inLibrary:
				e.state.InVault++
			case !ok:
				e.state.Breakdown.Add(r.SizeKB, limits)
			}
		}
		last := len(sp.Repos) < domain.StarsPerPage || (sp.LastPage > 0 && page >= sp.LastPage)
		if last {
			e.state.Done = true
			e.state.PagesTotal = page
		}
		e.mu.Unlock()
		s.emit(Event{Change: &Change{Estimate: e.state.Login}})
		if last || ctx.Err() != nil {
			return
		}
	}
}

// known says which repos the open vault knows, and which of those are in its
// library rather than removed. With no vault open it knows none.
func (s *Service) known(ctx context.Context, githubIDs []int64) map[int64]bool {
	v, prob := s.vault()
	if prob != nil {
		return nil
	}
	known, _ := v.db.Known(ctx, githubIDs)
	return known
}

// Estimate returns the current estimate for a login, or a problem if no
// lookup started one.
func (s *Service) Estimate(login string) (Estimate, *domain.Problem) {
	s.mu.Lock()
	e, ok := s.ests[strings.ToLower(strings.TrimPrefix(strings.TrimSpace(login), "@"))]
	s.mu.Unlock()
	if !ok {
		return Estimate{}, domain.NewProblem(domain.CodeInvalidLogin, domain.ScopeInput, "Look up a GitHub user first.", login)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state, nil
}

// takePages hands the fetched pages to CreateVault and stops the estimate.
func (s *Service) takePages(login string) []github.StarPage {
	s.mu.Lock()
	e, ok := s.ests[strings.ToLower(login)]
	delete(s.ests, strings.ToLower(login))
	s.mu.Unlock()
	if !ok {
		return nil
	}
	e.cancel()
	<-e.done
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pages
}

// FolderSpace is what the welcome screen says about a candidate folder.
type FolderSpace struct {
	Path   string `json:"path"`
	Free   int64  `json:"free"`
	Total  int64  `json:"total"`
	Margin int64  `json:"margin"`
	// OfferLimitAbove is the estimate above which the welcome screen
	// offers a space limit: a share of the free space (spec §3.1).
	OfferLimitAbove int64 `json:"offerLimitAbove"`
	// Warning is a sentence about a folder that works but isn't a good
	// place for a vault: cloud-synced, or on a network drive. It never
	// stops the user (spec §1, system design §5.2).
	Warning string `json:"warning,omitempty"`
	// Problem is set when the folder can't be used, with the reason.
	Problem *domain.Problem `json:"problem,omitempty"`
}

// CheckFolder validates a candidate vault folder and reports the space on
// its volume.
func (s *Service) CheckFolder(path string) FolderSpace {
	fs := FolderSpace{Path: path}
	clean, prob := validateVaultPath(path, s.cfg.DataDir)
	if prob != nil {
		fs.Problem = prob
		return fs
	}
	fs.Path = clean
	switch k := platform.KindOf(clean); k.Kind {
	case "cloud":
		fs.Warning = "This folder is synced by " + k.Name + ". Sync clients can damage git folders; a folder on this computer is safer."
	case "network":
		fs.Warning = "This folder is on a network drive. A lost connection can damage git folders; a folder on this computer is safer."
	}
	probe := clean
	for {
		if _, err := os.Stat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	if sp, margin, _, err := s.cfg.NewDisk(probe).Status(); err == nil {
		fs.Free, fs.Total, fs.Margin = sp.Free, sp.Total, margin
		fs.OfferLimitAbove = int64(float64(sp.Free) * domain.SpaceLimitOfferFraction)
	}
	return fs
}
