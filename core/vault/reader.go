package vault

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/index"
)

// Reader reads the library from this computer's index alone, whether or not
// StarVault is running. The command line's list, find, path, open and
// status use it (system design §3.4). It changes nothing.
type Reader struct {
	s *Service
	v *openVault
}

// OpenReader opens the last vault StarVault had open on this computer.
// opener is what Open uses; now is the clock.
func OpenReader(dataDir string, opener Opener, now func() time.Time) (*Reader, *domain.Problem) {
	s := &Service{cfg: Config{DataDir: dataDir, Opener: opener, Now: now}}
	st := s.readSettings()
	if st.LastVault == "" || st.LastVaultID == "" {
		return nil, domain.NewProblem(domain.CodeNoVault, domain.ScopeVault, "There's no vault on this computer yet. Open StarVault to make one.", "")
	}
	db, err := index.OpenReader(s.indexFor(st.LastVaultID))
	if err != nil {
		code, sentence := domain.CodeInternal, "StarVault couldn't read its index."
		switch {
		case errors.Is(err, index.ErrNewerFormat):
			code, sentence = domain.CodeVaultNewer, "A newer StarVault made this index. Use the command that came with it."
		case errors.Is(err, index.ErrOlderFormat):
			code, sentence = domain.CodeIndexOlder, "StarVault was updated since it last ran. Open it once, then try again."
		case errors.Is(err, index.ErrCorrupt):
			code, sentence = domain.CodeIndexCorrupt, "StarVault's index is damaged. Open StarVault to rebuild it."
		case errors.Is(err, fs.ErrNotExist):
			code, sentence = domain.CodeNoVault, "StarVault has no index of your vault. Open StarVault once, then try again."
		}
		return nil, domain.NewProblem(code, domain.ScopeVault, sentence, err.Error())
	}
	v := &openVault{s: s, path: st.LastVault, id: st.LastVaultID, db: db}
	if !v.present() {
		v.mode = modeMissing
	}
	s.v = v
	return &Reader{s: s, v: v}, nil
}

// Close closes the index.
func (r *Reader) Close() error { return r.v.db.Close() }

// ReaderStatus is how the vault is doing, as far as its index knows.
type ReaderStatus struct {
	Vault string
	// Missing says why the vault's folder can't be reached; nil if it can.
	Missing     *domain.Problem
	Sources     []index.Source
	Counts      index.Counts
	PausedUntil time.Time // zero when updates aren't paused
}

// Status returns the vault's figures.
func (r *Reader) Status(ctx context.Context) (ReaderStatus, *domain.Problem) {
	now := r.s.cfg.Now()
	st := ReaderStatus{Vault: r.v.path, Missing: r.v.writable()}
	if until := r.s.readSettings().PausedUntil; now.Before(until) {
		st.PausedUntil = until
	}
	var err error
	if st.Sources, err = r.v.db.Sources(ctx); err == nil {
		st.Counts, err = r.v.db.Counts(ctx, now)
	}
	if err != nil {
		return st, domain.Internal(err)
	}
	return st, nil
}

// ReaderRepo is one repo of the library.
type ReaderRepo struct {
	index.RepoRow
	Path string // its folder; "" until it's downloaded
}

// Find returns every repo a Find query matches ("" for all of them), and
// notes about what in the query wasn't understood.
func (r *Reader) Find(ctx context.Context, query string, sort index.Sort) ([]ReaderRepo, []string, *domain.Problem) {
	now := r.s.cfg.Now()
	rows, notes, err := r.v.db.All(ctx, query, sort, now)
	if err != nil {
		return nil, nil, domain.Internal(err)
	}
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	selected, err := r.v.db.Selected(ctx, ids, now)
	if err != nil {
		return nil, nil, domain.Internal(err)
	}
	paths := make(map[int64]string, len(selected))
	for _, sel := range selected {
		if sel.Kept {
			paths[sel.ID], _ = r.v.repoPath(sel.Folder)
		}
	}
	out := make([]ReaderRepo, len(rows))
	for i, row := range rows {
		out[i] = ReaderRepo{RepoRow: row, Path: paths[row.ID]}
	}
	return out, notes, nil
}

// FindRepo finds the one repo that text names; see Service.FindRepo.
func (r *Reader) FindRepo(ctx context.Context, text string) (index.NamedRepo, *domain.Problem) {
	return r.s.FindRepo(ctx, text)
}

// Path returns a kept repo's folder.
func (r *Reader) Path(ctx context.Context, id int64) (string, *domain.Problem) {
	return r.s.keptPath(ctx, id)
}

// Open opens a kept repo in the app chosen in Settings, and returns the
// app's name.
func (r *Reader) Open(ctx context.Context, id int64) (string, *domain.Problem) {
	all := r.s.Openers()
	if len(all) == 0 {
		return "", domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "StarVault found no app to open repos with. Choose one in its settings.", "")
	}
	return all[0].Name, r.s.Open(ctx, id, all[0].ID)
}

// OpenTerminal opens a terminal in a kept repo's folder.
func (r *Reader) OpenTerminal(ctx context.Context, id int64) *domain.Problem {
	return r.s.OpenTerminal(ctx, id)
}

// FindRepo finds the library's repo that text names: owner/repo, one of its
// addresses on GitHub, or only the repo's name when no other has it. Names
// from before a rename work too.
func (s *Service) FindRepo(ctx context.Context, text string) (index.NamedRepo, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return index.NamedRepo{}, prob
	}
	name := strings.TrimSpace(text)
	if ref := github.ParseRepoRef(name); ref.FullName != "" {
		name = ref.FullName
	}
	found, err := v.db.Named(ctx, name)
	if err != nil {
		return index.NamedRepo{}, domain.Internal(err)
	}
	switch len(found) {
	case 0:
		return index.NamedRepo{}, domain.NewProblem(domain.CodeRepoNotFound, domain.ScopeInput, name+" isn't in your vault.", "")
	case 1:
		return found[0], nil
	}
	names := make([]string, len(found))
	for i, f := range found {
		names[i] = f.FullName
	}
	last := len(names) - 1
	return index.NamedRepo{}, domain.NewProblem(domain.CodeAmbiguousRepo, domain.ScopeInput,
		itoa(int64(len(names)))+" repos are called "+name+". Say which one: "+strings.Join(names[:last], ", ")+" or "+names[last]+".", "")
}
