package vault

import (
	"context"

	"starvault/core/domain"
)

// This file is the command line's add and update, which name repos instead
// of using their ids.

// NamedResult is AddResult with names.
type NamedResult struct {
	Added, Restored, InVault []string
	Problems                 []RepoCandidate
}

// AddNamed is AddRepos for the command line.
func (s *Service) AddNamed(ctx context.Context, text string, history domain.History) (NamedResult, *domain.Problem) {
	res, prob := s.AddRepos(ctx, text, history)
	if prob != nil {
		return NamedResult{}, prob
	}
	out := NamedResult{Problems: res.Problems}
	for _, g := range []struct {
		ids  []int64
		into *[]string
	}{{res.Added, &out.Added}, {res.Restored, &out.Restored}, {res.InVault, &out.InVault}} {
		*g.into = []string{}
		for _, id := range g.ids {
			rv, prob := s.Repo(ctx, id)
			if prob != nil {
				return out, prob
			}
			*g.into = append(*g.into, rv.FullName)
		}
	}
	return out, nil
}

// UpdateNamed is UpdateNow for the command line. It returns the names of the
// repos being checked, or none for all of them. One name that isn't in the
// vault stops it before anything is checked.
func (s *Service) UpdateNamed(ctx context.Context, repos []string) ([]string, *domain.Problem) {
	names := []string{}
	var ids []int64
	for _, text := range repos {
		r, prob := s.FindRepo(ctx, text)
		if prob != nil {
			return nil, prob
		}
		names, ids = append(names, r.FullName), append(ids, r.ID)
	}
	return names, s.UpdateNow(ctx, ids)
}
