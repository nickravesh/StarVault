package vault

import (
	"context"
	"strings"
	"sync"
	"time"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/index"
)

// Repos added by hand (Add → Repos…, a dropped link, `starvault add`):
// story 1.4. They're one more source, "Added by you", with no star list, so
// they're looked up by id instead (startProbes).

// MaxAddRepos is how many repos can be added in one go. Each needs a
// request, and there are 60 an hour without a token.
const MaxAddRepos = 100

// What adding a repo would do.
const (
	CandidateNew     = "new"     // it's added and downloads
	CandidateRemoved = "removed" // it's in Removed, and comes back
	CandidateInVault = "inVault" // nothing: it's already there
	CandidateProblem = "problem" // it can't be added: see Problem
)

// RepoCandidate is one repo named in the Add dialog's text.
type RepoCandidate struct {
	Input string `json:"input"`
	State string `json:"state"`
	// RepoID is set when the vault already has it.
	RepoID      int64          `json:"repoId"`
	FullName    string         `json:"fullName"`
	Description string         `json:"description"`
	SizeKB      int64          `json:"sizeKb"`
	History     domain.History `json:"history"` // what the history policy gives it
	Hold        domain.Hold    `json:"hold"`    // why it would wait for an OK
	Estimates   Estimates      `json:"estimates"`
	// Problem says why it can't be added.
	Problem *domain.Problem `json:"problem,omitempty"`
}

// lookedUp is a repo's answer from GitHub, reused for a while so typing in
// the Add dialog, and then adding, asks for each repo once.
type lookedUp struct {
	look github.RepoLookup
	at   time.Time
}

// LookupRepos finds the repos named in pasted text: names, URLs or git
// addresses, one or more a line. The error is for problems that stop them
// all (offline, GitHub's hourly limit); each repo's own is in its candidate.
func (s *Service) LookupRepos(ctx context.Context, text string) ([]RepoCandidate, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return nil, prob
	}
	refs := github.ParseRepoRefs(text)
	if len(refs) > MaxAddRepos {
		return nil, domain.NewProblem(domain.CodeNotARepo, domain.ScopeInput,
			"That's "+itoa(int64(len(refs)))+" repos. Add up to "+itoa(MaxAddRepos)+" at a time.", "")
	}
	out := make([]RepoCandidate, len(refs))
	fatal := make([]*domain.Problem, len(refs))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, ref := range refs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			out[i], fatal[i] = s.candidate(ctx, v, ref)
		}()
	}
	wg.Wait()
	for _, p := range fatal {
		if p != nil {
			return nil, p
		}
	}
	// Two names of one repo (its old and its new one) are one repo.
	seen := map[string]bool{}
	kept := out[:0]
	for _, c := range out {
		key := strings.ToLower(c.FullName)
		if key != "" && seen[key] {
			continue
		}
		seen[key] = true
		kept = append(kept, c)
	}
	return kept, nil
}

// candidate looks one repo up. The problem returned is one that would stop
// every other lookup too.
func (s *Service) candidate(ctx context.Context, v *openVault, ref github.RepoRef) (RepoCandidate, *domain.Problem) {
	c := RepoCandidate{Input: ref.Input, FullName: ref.FullName, State: CandidateProblem}
	switch {
	case ref.OtherHost != "":
		c.Problem = domain.NewProblem(domain.CodeNotARepo, domain.ScopeInput, "StarVault keeps repos from GitHub only, not "+ref.OtherHost+".", ref.Input)
		return c, nil
	case ref.FullName == "":
		c.Problem = domain.NewProblem(domain.CodeNotARepo, domain.ScopeInput, "That isn't a GitHub repo's address.", ref.Input)
		return c, nil
	}
	look, prob := s.lookRepo(ctx, ref.FullName)
	if prob != nil {
		return c, prob
	}
	switch look.State {
	case github.RepoGone:
		c.Problem = domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeInput,
			"GitHub has no public repo called "+ref.FullName+". It may be private, renamed or deleted.", "")
		return c, nil
	case github.RepoBlocked:
		c.Problem = domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeInput, "GitHub blocked "+ref.FullName+", so it can't be downloaded.", look.Reason)
		return c, nil
	}
	r := look.Repo
	pol := v.historyLimits().Classify(r.SizeKB)
	c.FullName, c.Description, c.SizeKB = r.FullName, r.Description, r.SizeKB
	c.History, c.Hold, c.Estimates = pol.History, pol.Hold, estimates(r.SizeKB, 0)
	id, place, err := v.db.Place(ctx, r.ID)
	if err != nil {
		return c, domain.Internal(err)
	}
	c.RepoID, c.State = id, CandidateNew
	switch place {
	case index.PlaceLibrary:
		c.State = CandidateInVault
	case index.PlaceRemoved:
		c.State = CandidateRemoved
	}
	return c, nil
}

// lookedUpFor is how long a repo's answer is reused.
const lookedUpFor = 10 * time.Minute

func (s *Service) lookRepo(ctx context.Context, fullName string) (github.RepoLookup, *domain.Problem) {
	key := strings.ToLower(fullName)
	now := s.cfg.Now()
	s.mu.Lock()
	have, ok := s.looked[key]
	s.mu.Unlock()
	if ok && now.Sub(have.at) < lookedUpFor {
		return have.look, nil
	}
	look, prob := s.cfg.GitHub.RepositoryNamed(ctx, fullName)
	if prob != nil {
		return look, prob
	}
	s.mu.Lock()
	for k, l := range s.looked {
		if now.Sub(l.at) >= lookedUpFor {
			delete(s.looked, k)
		}
	}
	s.looked[key] = lookedUp{look, now}
	s.mu.Unlock()
	return look, nil
}

// AddResult says what AddRepos did.
type AddResult struct {
	// Added are the repos that are new to the library, and Restored those
	// that came back from Removed.
	Added    []int64 `json:"added"`
	Restored []int64 `json:"restored"`
	// InVault are those that were there already.
	InVault []int64 `json:"inVault"`
	// Problems are the ones that couldn't be added, and why.
	Problems []RepoCandidate `json:"problems"`
}

// AddRepos adds the repos named in text to the vault. history is what to
// keep of each, or "" for what the history policy says. Choosing one is
// also the OK a large repo waits for; the disk margin and the space limit
// still apply.
func (s *Service) AddRepos(ctx context.Context, text string, history domain.History) (AddResult, *domain.Problem) {
	res := AddResult{Added: []int64{}, Restored: []int64{}, InVault: []int64{}, Problems: []RepoCandidate{}}
	v, prob := s.writableVault()
	if prob != nil {
		return res, prob
	}
	if history != "" && !history.Valid() {
		return res, domain.NewProblem(domain.CodeInternal, domain.ScopeInput, "Choose full history or the current version only.", string(history))
	}
	cs, prob := s.LookupRepos(ctx, text)
	if prob != nil {
		return res, prob
	}
	var src index.Source
	for _, c := range cs {
		switch c.State {
		case CandidateProblem:
			res.Problems = append(res.Problems, c)
			continue
		case CandidateInVault:
			res.InVault = append(res.InVault, c.RepoID)
			continue
		}
		if src.ID == 0 {
			if err := v.recordSource(fileSource{Kind: domain.SourceAdded}); err != nil {
				return res, domain.Internal(err)
			}
			var err error
			if src, err = v.db.EnsureAddedSource(ctx, s.cfg.Now()); err != nil {
				return res, domain.Internal(err)
			}
		}
		look, prob := s.lookRepo(ctx, c.FullName)
		if prob != nil {
			return res, prob
		}
		id, rev, err := v.db.AddRepo(ctx, src.ID, look.Repo, history, s.cfg.Now())
		if err != nil {
			return res, domain.Internal(err)
		}
		s.changed(rev, id)
		if c.State == CandidateRemoved {
			if p := s.Restore(ctx, []int64{id}); p != nil {
				c.State, c.Problem = CandidateProblem, p
				res.Problems = append(res.Problems, c)
				continue
			}
			res.Restored = append(res.Restored, id)
			continue
		}
		v.mu.Lock()
		v.requested[id] = true // now, not after everything else
		v.mu.Unlock()
		res.Added = append(res.Added, id)
	}
	if n := len(res.Added); n > 0 {
		v.activity("added", res.Added[0], 0, map[string]any{"count": n, "repoIds": res.Added})
	}
	v.kick()
	return res, nil
}
