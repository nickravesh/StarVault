package vault

import (
	"context"

	"starvault/core/domain"
	"starvault/core/index"
	"starvault/core/readme"
)

// ListIDs returns the ids of everything a query finds, in the list's order,
// for Select All and ranges.
func (s *Service) ListIDs(ctx context.Context, query string, sort index.Sort) ([]int64, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return nil, prob
	}
	ids, err := v.db.ListIDs(ctx, query, sort, s.cfg.Now())
	if err != nil {
		return nil, domain.Internal(err)
	}
	return ids, nil
}

// Selection is what the detail pane says about several selected repos, and
// which bulk actions apply to how many of them.
type Selection struct {
	// Missing are the ids that aren't in the library any more.
	Missing   []int64 `json:"missing"`
	Total     int     `json:"total"`
	Kept      int     `json:"kept"`
	KeptBytes int64   `json:"keptBytes"`
	// ByStatus counts the repos with each status.
	ByStatus map[domain.Status]int `json:"byStatus"`
	// Updatable repos have a copy and are still on GitHub.
	Updatable int `json:"updatable"`
	// Waiting repos need the user's OK to download; Estimates are what all
	// of them would need with each history.
	Waiting   []int64   `json:"waiting"`
	Estimates Estimates `json:"estimates"`
	// Runaway repos are held because their history keeps being rewritten.
	Runaway []int64 `json:"runaway"`
	// Upgradable repos are kept as current version only; UpgradeBytes is
	// about how much more their full history needs.
	Upgradable   []int64 `json:"upgradable"`
	UpgradeBytes int64   `json:"upgradeBytes"`
}

// Selection sums up the selected repos.
func (s *Service) Selection(ctx context.Context, ids []int64) (Selection, *domain.Problem) {
	sel := Selection{Missing: []int64{}, ByStatus: map[domain.Status]int{}, Waiting: []int64{}, Runaway: []int64{}, Upgradable: []int64{}}
	v, prob := s.vault()
	if prob != nil {
		return sel, prob
	}
	repos, err := v.db.Selected(ctx, ids, s.cfg.Now())
	if err != nil {
		return sel, domain.Internal(err)
	}
	found := make(map[int64]bool, len(repos))
	for _, r := range repos {
		found[r.ID] = true
		sel.Total++
		sel.ByStatus[r.Status]++
		if r.Kept {
			sel.Kept++
			sel.KeptBytes += r.SizeBytes
			if r.Status != domain.StatusGone {
				sel.Updatable++
			}
		}
		e := estimates(r.UpstreamSizeKB, r.HeldBytes)
		switch {
		case r.Status == domain.StatusNeedsOK && r.Hold == domain.HoldRunaway:
			sel.Runaway = append(sel.Runaway, r.ID)
		case r.Status == domain.StatusNeedsOK && !r.Kept && r.Hold != domain.HoldDisk:
			sel.Waiting = append(sel.Waiting, r.ID)
			sel.Estimates.FullBytes += e.FullBytes
			sel.Estimates.CurrentBytes += e.CurrentBytes
		}
		if r.Kept && r.History == domain.HistoryCurrent && !r.Upgrading && r.Status != domain.StatusGone {
			sel.Upgradable = append(sel.Upgradable, r.ID)
			sel.UpgradeBytes += max(e.FullBytes-e.CurrentBytes, 0)
		}
	}
	for _, id := range ids {
		if !found[id] {
			sel.Missing = append(sel.Missing, id)
		}
	}
	return sel, nil
}

// Links are a repo's folder and its address on GitHub, to copy.
type Links struct {
	// Paths are the folders of the repos that have one, URLs every repo's
	// page on GitHub, both by name.
	Paths []string `json:"paths"`
	URLs  []string `json:"urls"`
}

// Links returns the selected repos' folders and addresses (Copy path, Copy
// GitHub URL).
func (s *Service) Links(ctx context.Context, ids []int64) (Links, *domain.Problem) {
	l := Links{Paths: []string{}, URLs: []string{}}
	v, prob := s.vault()
	if prob != nil {
		return l, prob
	}
	repos, err := v.db.Selected(ctx, ids, s.cfg.Now())
	if err != nil {
		return l, domain.Internal(err)
	}
	for _, r := range repos {
		l.URLs = append(l.URLs, "https://github.com/"+r.FullName)
		if r.Kept {
			if p, err := v.repoPath(r.Folder); err == nil {
				l.Paths = append(l.Paths, p)
			}
		}
	}
	return l, nil
}

// ReadmeSource says where a kept repo's README is read from.
func (s *Service) ReadmeSource(ctx context.Context, id int64) (readme.Repo, *domain.Problem) {
	path, prob := s.keptPath(ctx, id)
	if prob != nil {
		return readme.Repo{}, prob
	}
	rv, prob := s.Repo(ctx, id)
	if prob != nil {
		return readme.Repo{}, prob
	}
	return readme.Repo{Dir: path, FullName: rv.FullName, Branch: rv.DefaultBranch}, nil
}

// OpenTerminal opens a terminal in a kept repo's folder.
func (s *Service) OpenTerminal(ctx context.Context, id int64) *domain.Problem {
	path, prob := s.keptPath(ctx, id)
	if prob != nil {
		return prob
	}
	terminal := ""
	if all := s.Terminals(); len(all) > 0 {
		terminal = all[0].ID
	}
	if err := s.cfg.Opener.Terminal(terminal, path); err != nil {
		return domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "StarVault couldn't open a terminal.", err.Error())
	}
	return nil
}
