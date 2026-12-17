package vault

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/index"
	"starvault/core/platform"
)

// Summary is everything the summary line and sidebar need.
type Summary struct {
	Revision  int64            `json:"revision"`
	Vault     VaultInfo        `json:"vault"`
	Counts    index.Counts     `json:"counts"`
	Active    []int64          `json:"active"` // repos downloading now
	Listings  []ListingState   `json:"listings"`
	Problem   *domain.Problem  `json:"problem,omitempty"`
	Disk      DiskState        `json:"disk"`
	RateLimit github.RateLimit `json:"rateLimit"`
}

// DiskState is the vault volume's space.
type DiskState struct {
	Free     int64 `json:"free"`
	Total    int64 `json:"total"`
	Margin   int64 `json:"margin"`
	Reserved int64 `json:"reserved"`
}

// Summary returns the summary line's facts.
func (s *Service) Summary(ctx context.Context) (Summary, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return Summary{}, prob
	}
	info, prob := s.VaultInfo(ctx)
	if prob != nil {
		return Summary{}, prob
	}
	c, err := v.db.Counts(ctx, s.cfg.Now())
	if err != nil {
		return Summary{}, domain.Internal(err)
	}
	sum := Summary{Revision: c.Revision, Vault: info, Counts: c, Active: []int64{}, Listings: []ListingState{}, RateLimit: s.cfg.GitHub.RateLimit()}
	v.mu.Lock()
	for id := range v.active {
		sum.Active = append(sum.Active, id)
	}
	for _, l := range v.listings {
		sum.Listings = append(sum.Listings, *l)
	}
	sum.Problem = v.problem
	v.mu.Unlock()
	sort.Slice(sum.Active, func(i, j int) bool { return sum.Active[i] < sum.Active[j] })
	sort.Slice(sum.Listings, func(i, j int) bool { return sum.Listings[i].SourceID < sum.Listings[j].SourceID })
	if sp, margin, reserved, err := v.disk.Status(); err == nil {
		sum.Disk = DiskState{Free: sp.Free, Total: sp.Total, Margin: margin, Reserved: reserved}
	}
	return sum, nil
}

// ListRepos returns one page of the library.
func (s *Service) ListRepos(ctx context.Context, req index.ListRequest) (index.Page, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return index.Page{}, prob
	}
	p, err := v.db.ListRepos(ctx, req, s.cfg.Now())
	if err != nil {
		return index.Page{}, domain.Internal(err)
	}
	return p, nil
}

// RepoView is the detail pane's data.
type RepoView struct {
	index.RepoDetail
	// Path is the repo's absolute folder, once kept.
	Path string `json:"path"`
	// Progress is the download's latest progress, if it's downloading.
	Downloading bool `json:"downloading"`
}

// Repo returns one repo's details.
func (s *Service) Repo(ctx context.Context, id int64) (RepoView, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return RepoView{}, prob
	}
	d, err := v.db.Repo(ctx, id, s.cfg.Now())
	if errors.Is(err, index.ErrNotFound) {
		return RepoView{}, domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeRepo, "That repo isn't in the vault.", "")
	}
	if err != nil {
		return RepoView{}, domain.Internal(err)
	}
	rv := RepoView{RepoDetail: d}
	if d.Folder != "" {
		rv.Path, _ = v.repoPath(d.Folder)
	}
	v.mu.Lock()
	_, rv.Downloading = v.active[id]
	v.mu.Unlock()
	return rv, nil
}

// repoPath turns a stored folder into an absolute path inside the vault.
func (v *openVault) repoPath(folder string) (string, error) {
	p := filepath.Join(v.path, filepath.FromSlash(folder))
	rel, err := filepath.Rel(v.path, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", errors.New("folder outside the vault")
	}
	return p, nil
}

// keptPath returns a kept repo's absolute folder.
func (s *Service) keptPath(ctx context.Context, id int64) (string, *domain.Problem) {
	rv, prob := s.Repo(ctx, id)
	if prob != nil {
		return "", prob
	}
	if rv.Path == "" || rv.UpdatedAt.IsZero() {
		return "", domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "This repo isn't downloaded yet.", "")
	}
	return rv.Path, nil
}

// Openers lists the apps a repo can be opened with.
func (s *Service) Openers() []platform.Opener {
	return s.cfg.Opener.Openers()
}

// Open opens a kept repo with an opener from Openers.
func (s *Service) Open(ctx context.Context, id int64, opener string) *domain.Problem {
	path, prob := s.keptPath(ctx, id)
	if prob != nil {
		return prob
	}
	if err := s.cfg.Opener.Open(opener, path); err != nil {
		return domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "StarVault couldn't open that app.", err.Error())
	}
	return nil
}

// Reveal shows a kept repo's folder in the file manager.
func (s *Service) Reveal(ctx context.Context, id int64) *domain.Problem {
	path, prob := s.keptPath(ctx, id)
	if prob != nil {
		return prob
	}
	if err := s.cfg.Opener.Reveal(path); err != nil {
		return domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "StarVault couldn't show the folder.", err.Error())
	}
	return nil
}

// humanBytes formats a size for sentences, e.g. "9 GB" or "340 MB".
func humanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return itoa(n) + " bytes"
	}
	units := []string{"KB", "MB", "GB", "TB"}
	f := float64(n)
	i := -1
	for f >= unit && i < len(units)-1 {
		f /= unit
		i++
	}
	if f >= 10 {
		return itoa(int64(f+0.5)) + " " + units[i]
	}
	return strings.TrimSuffix(strings.TrimSuffix(ftoa1(f), "0"), ".") + " " + units[i]
}

// Activity returns a page of Activity, newest first. before is the cursor
// from the previous page, or 0 for the newest.
func (s *Service) Activity(ctx context.Context, before int64, limit int) (index.ActivityPage, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return index.ActivityPage{}, prob
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	p, err := v.db.Activity(ctx, before, limit)
	if err != nil {
		return index.ActivityPage{}, domain.Internal(err)
	}
	return p, nil
}
