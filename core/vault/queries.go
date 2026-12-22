package vault

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/index"
	"starvault/core/platform"
)

// Summary is everything the summary line and sidebar need.
type Summary struct {
	Revision int64          `json:"revision"`
	Vault    VaultInfo      `json:"vault"`
	Counts   index.Counts   `json:"counts"`
	Active   []int64        `json:"active"` // repos downloading now
	Listings []ListingState `json:"listings"`
	// SourceProblems are problems with one profile, by source id: GitHub no
	// longer has an account by that name.
	SourceProblems map[int64]*domain.Problem `json:"sourceProblems"`
	Problem        *domain.Problem           `json:"problem,omitempty"`
	Disk           DiskState                 `json:"disk"`
	RateLimit      github.RateLimit          `json:"rateLimit"`
	// PausedUntil is set while the user paused updates; the year 9999 means
	// until resumed.
	PausedUntil time.Time `json:"pausedUntil,omitzero"`
	// Offline is set while the network is unreachable.
	Offline bool `json:"offline"`
	// CatchingUp is set after a launch that followed time StarVault wasn't
	// running, until it has caught up.
	CatchingUp *QuitGap `json:"catchingUp,omitempty"`
	// FullPassHours is how long checking every star takes when the hourly
	// budget is too small to read every page each hour; 0 otherwise.
	FullPassHours int `json:"fullPassHours"`
	// Token is the GitHub token's state, and what to say about it, if
	// anything. Stars is how many starred repos the vault's profiles list.
	Token TokenState `json:"token"`
	Stars int        `json:"stars"`
	// Mode is "" normally. "missing": the vault's drive isn't connected
	// (Drive names it); "lockedElsewhere": StarVault on Holder uses it.
	// Either way the library is read-only.
	Mode   string `json:"mode"`
	Holder string `json:"holder,omitempty"`
	Drive  string `json:"drive,omitempty"`
	// Move is set while Move vault runs.
	Move *MoveProgress `json:"move,omitempty"`
	// Verifying is set while Verify Vault Now runs.
	Verifying *VerifyProgress `json:"verifying,omitempty"`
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
	for id, j := range v.active {
		if j.kind != kindUpkeep {
			sum.Active = append(sum.Active, id)
		}
	}
	for _, l := range v.listings {
		sum.Listings = append(sum.Listings, *l)
	}
	sum.Problem = v.problem
	sum.SourceProblems = maps.Clone(v.sourceProblems)
	now := s.cfg.Now()
	if now.Before(v.pausedUntil) {
		sum.PausedUntil = v.pausedUntil
	}
	sum.Offline = now.Before(v.offlineUntil) || (v.problem != nil && v.problem.Code == domain.CodeOffline)
	if v.quitGap != nil {
		g := *v.quitGap
		sum.CatchingUp = &g
	}
	sum.Mode, sum.Holder = v.mode, v.holder
	if v.move != nil {
		m := *v.move
		sum.Move = &m
	}
	v.mu.Unlock()
	if sum.Mode == modeMissing {
		sum.Drive = vaultDrive(v.path)
	}
	sum.FullPassHours = v.fullPassHours(ctx)
	for _, src := range info.Sources {
		if src.Kind == domain.SourceStars {
			sum.Stars += c.BySource[src.ID]
		}
	}
	sum.Token = s.tokenOffer(s.Token(), sum.Stars)
	if done, total, err := v.db.VerifyProgress(ctx); err == nil && total > 0 {
		sum.Verifying = &VerifyProgress{Done: done, Total: total}
	}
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
	// Downloading is set while any operation runs for it; Operation says
	// which: "download" or "update".
	Downloading bool   `json:"downloading"`
	Operation   string `json:"operation"`
	// Estimates are what the repo would need with each history, for Allow.
	Estimates Estimates `json:"estimates"`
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
	rv := RepoView{RepoDetail: d, Estimates: estimates(d.UpstreamSizeKB, d.HeldBytes)}
	if d.Folder != "" && d.RemovedAt.IsZero() {
		rv.Path, _ = v.repoPath(d.Folder)
	}
	v.mu.Lock()
	if j, ok := v.active[id]; ok && j.kind != kindUpkeep {
		rv.Downloading, rv.Operation = true, j.kind
	}
	v.mu.Unlock()
	return rv, nil
}

// fullPassHours estimates how many hours reading every page of the longest
// star list takes on the current budget (spec §3.5's token offer).
func (v *openVault) fullPassHours(ctx context.Context) int {
	rl := v.s.cfg.GitHub.RateLimit()
	if !rl.Known || rl.Limit <= 0 {
		return 0
	}
	srcs, err := v.db.Sources(ctx)
	if err != nil {
		return 0
	}
	pages := 0
	for _, src := range srcs {
		pages += src.Pages
	}
	perHour := rl.Limit - domain.ListingReserve
	if pages <= perHour || perHour <= len(srcs) {
		return 0
	}
	// Each hour reads every page 1, then round-robin with what's left.
	others := pages - len(srcs)
	return (others + perHour - len(srcs) - 1) / (perHour - len(srcs))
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
	// A vault in use elsewhere can still be read; a missing one can't.
	if v, _ := s.vault(); v != nil {
		if mode, _ := v.modeNow(); mode == modeMissing {
			return "", v.writable()
		}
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
