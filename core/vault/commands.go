package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/index"
	"starvault/core/platform"
)

// User commands (system design §3.4). Each records intent and wakes the
// reconciler; none runs git work on the caller's goroutine except the two
// that change a folder the user is looking at, which hold the repo while
// they do.

// UpdateNow checks the given repos right away, ignoring their retry wait
// ("Try again" in the detail pane, ⌘R), or with no ids every repo and every
// star list (⇧⌘R). Updates paused by the user resume.
func (s *Service) UpdateNow(ctx context.Context, ids []int64) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	if v.isPaused(s.cfg.Now()) {
		if prob := s.Resume(ctx); prob != nil {
			return prob
		}
	}
	if _, err := v.db.DueNow(ctx, ids, s.cfg.Now()); err != nil {
		return domain.Internal(err)
	}
	v.mu.Lock()
	if len(ids) == 0 {
		srcs, _ := v.db.Sources(ctx)
		for _, src := range srcs {
			v.listAt[src.ID] = time.Time{}
		}
		v.offlineUntil = time.Time{}
	}
	for _, id := range ids {
		v.requested[id] = true
	}
	v.mu.Unlock()
	v.kick()
	return nil
}

// PauseChoice is how long to pause updates: the tray's Pause updates ▸.
type PauseChoice string

const (
	PauseHour     PauseChoice = "hour"
	PauseTomorrow PauseChoice = "tomorrow"
	PauseResumed  PauseChoice = "resumed" // until the user resumes
)

// pauseForever stands for "until resumed".
var pauseForever = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// Pause stops all network work until the chosen time. Work in flight stops
// cleanly and resumes later; nothing counts as a failure.
func (s *Service) Pause(ctx context.Context, choice PauseChoice) (time.Time, *domain.Problem) {
	now := s.cfg.Now()
	var until time.Time
	switch choice {
	case PauseHour:
		until = now.Add(time.Hour)
	case PauseTomorrow:
		l := now.Local()
		until = time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, time.Local)
	case PauseResumed:
		until = pauseForever
	default:
		return time.Time{}, domain.NewProblem(domain.CodeInternal, domain.ScopeInput, "StarVault doesn't know that pause.", string(choice))
	}
	if err := s.updateSettings(func(st *settings) { st.PausedUntil = until }); err != nil {
		return time.Time{}, domain.Internal(err)
	}
	s.setPause(until)
	return until, nil
}

// Resume undoes Pause.
func (s *Service) Resume(ctx context.Context) *domain.Problem {
	if err := s.updateSettings(func(st *settings) { st.PausedUntil = time.Time{} }); err != nil {
		return domain.Internal(err)
	}
	s.setPause(time.Time{})
	return nil
}

func (s *Service) setPause(until time.Time) {
	s.mu.Lock()
	v := s.v
	s.mu.Unlock()
	if v == nil {
		return
	}
	v.mu.Lock()
	v.pausedUntil = until
	v.mu.Unlock()
	v.kick()
	rev, _ := v.db.Revision(context.Background())
	s.changed(rev)
}

func (v *openVault) isPaused(now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return now.Before(v.pausedUntil)
}

// holdRepo keeps the reconciler away from a repo while fn changes its
// folder. It refuses if work on the repo is already running.
func (v *openVault) holdRepo(id int64, fn func() *domain.Problem) *domain.Problem {
	v.mu.Lock()
	j, busy := v.active[id]
	if busy && j.kind == kindUpkeep {
		// A check or repack gives way.
		v.mu.Unlock()
		release, prob := v.claim(context.Background(), id)
		if prob != nil {
			return prob
		}
		defer release()
		return fn()
	}
	if busy || v.probing[id] || v.locked[id] {
		v.mu.Unlock()
		return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo, "StarVault is working on this repo. Try again in a moment.", "operation in flight")
	}
	v.locked[id] = true
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		delete(v.locked, id)
		v.mu.Unlock()
		v.kick()
	}()
	return fn()
}

// problemOf turns an error into a repo problem.
func problemOf(err error) *domain.Problem {
	var p *domain.Problem
	if errors.As(err, &p) {
		return p
	}
	p = domain.Internal(err)
	p.Scope = domain.ScopeRepo
	return p
}

// SwitchToGitHubsVersion moves a repo's folder to GitHub's version after a
// rewrite (spec §3.8). It's safe: the old version is a preserved version,
// and the engine refuses if the folder has changes or commits of the user's.
func (s *Service) SwitchToGitHubsVersion(ctx context.Context, id int64) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	rv, prob := s.keptRepo(ctx, id)
	if prob != nil {
		return prob
	}
	return v.holdRepo(id, func() *domain.Problem {
		fr, err := v.git.SwitchToUpstream(ctx, rv.Path, rv.DefaultBranch)
		if err != nil {
			return problemOf(err)
		}
		rev, err := v.db.SetFolderState(ctx, id, gitengine.FolderCurrent, fr.Head, fr.Branch, fr.At)
		if err != nil {
			return domain.Internal(err)
		}
		v.rewriteSidecar(rv.Path, index.Work{RepoID: rv.ID, GitHubID: rv.GitHubID, FullName: rv.FullName, History: rv.History}, fr)
		s.changed(rev, id)
		return nil
	})
}

// MoveFolder renames a renamed repo's folder to its new name (spec: "Now
// called x/y · Move folder"). The folder keeps working the same; only its
// place in the vault changes.
func (s *Service) MoveFolder(ctx context.Context, id int64) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	rv, prob := s.keptRepo(ctx, id)
	if prob != nil {
		return prob
	}
	if rv.PreviousName == "" {
		return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo, "This folder already has the repo's name.", rv.Folder)
	}
	return v.holdRepo(id, func() *domain.Problem {
		owner, name, _ := strings.Cut(rv.FullName, "/")
		folder := safeComponent(owner) + "/" + safeComponent(name)
		caseOnly := strings.EqualFold(folder, rv.Folder)
		if !caseOnly {
			var err error
			if folder, err = v.chooseFolder(ctx, rv.FullName); err != nil {
				return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo, "StarVault couldn't find a folder name for this repo.", err.Error())
			}
		}
		to := filepath.Join(v.path, filepath.FromSlash(folder))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return domain.Internal(err)
		}
		from := rv.Path
		if caseOnly {
			// Case-insensitive disks need a step through another name.
			tmp := from + ".moving"
			if err := platform.Rename(from, tmp); err != nil {
				return moveProblem(err)
			}
			from = tmp
		}
		if err := platform.Rename(from, to); err != nil {
			if caseOnly {
				_ = platform.Rename(from, rv.Path)
			}
			return moveProblem(err)
		}
		rev, err := v.db.SetFolder(ctx, id, folder)
		if err != nil {
			_ = platform.Rename(to, rv.Path)
			return domain.Internal(err)
		}
		_ = os.Remove(filepath.Dir(rv.Path)) // the old owner folder, if now empty
		if opened, err := v.db.OpenedVersions(ctx, id); err == nil {
			for _, o := range opened {
				v.checkOneOpened(o)
			}
		}
		v.rewriteSidecar(to, index.Work{RepoID: rv.ID, GitHubID: rv.GitHubID, FullName: rv.FullName, History: rv.History}, gitengine.FolderResult{})
		v.activity("folderMoved", id, 0, map[string]any{"from": rv.Folder, "to": folder})
		s.changed(rev, id)
		return nil
	})
}

func moveProblem(err error) *domain.Problem {
	return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo,
		"StarVault couldn't move the folder. If it's open in another app, close it and try again.", err.Error())
}

// keptRepo returns a repo that has a copy in the vault.
func (s *Service) keptRepo(ctx context.Context, id int64) (RepoView, *domain.Problem) {
	rv, prob := s.Repo(ctx, id)
	if prob != nil {
		return rv, prob
	}
	if rv.Path == "" || rv.UpdatedAt.IsZero() {
		return rv, domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "This repo isn't downloaded yet.", "")
	}
	return rv, nil
}

// Settings are the choices the Behaviour section and the first-close sheet
// make. They belong to this computer, not the vault.
type Settings struct {
	// KeepRunning is null until the first-close sheet is answered.
	KeepRunning   *bool     `json:"keepRunning"`
	StartAtLogin  bool      `json:"startAtLogin"`
	Notifications bool      `json:"notifications"`
	PausedUntil   time.Time `json:"pausedUntil,omitzero"`
	// Opener and Terminal are the chosen apps' ids, "" for the first found,
	// and OpenCommand the user's own command.
	Opener      string `json:"opener"`
	Terminal    string `json:"terminal"`
	OpenCommand string `json:"openCommand"`
	// CodeNoteSeen is set once the window has said, on the first Open, that
	// what's in a repo is other people's code.
	CodeNoteSeen bool `json:"codeNoteSeen"`
}

// SettingsPatch changes some settings; nil fields stay as they are.
type SettingsPatch struct {
	KeepRunning   *bool `json:"keepRunning,omitempty"`
	StartAtLogin  *bool `json:"startAtLogin,omitempty"`
	Notifications *bool `json:"notifications,omitempty"`

	Opener       *string `json:"opener,omitempty"`
	Terminal     *string `json:"terminal,omitempty"`
	OpenCommand  *string `json:"openCommand,omitempty"`
	CodeNoteSeen *bool   `json:"codeNoteSeen,omitempty"`
}

// Settings returns the current settings.
func (s *Service) Settings() Settings {
	st := s.readSettings()
	return Settings{KeepRunning: st.KeepRunning, StartAtLogin: st.StartAtLogin, Notifications: st.notificationsOn(), PausedUntil: st.PausedUntil,
		Opener: st.Opener, Terminal: st.Terminal, OpenCommand: st.OpenCommand, CodeNoteSeen: st.CodeNoteSeen}
}

// UpdateSettings applies a patch and returns the result. Starting at login
// is applied by the shell, which owns the OS integration.
func (s *Service) UpdateSettings(p SettingsPatch) (Settings, *domain.Problem) {
	if prob := s.checkOpening(p); prob != nil {
		return Settings{}, prob
	}
	err := s.updateSettings(func(st *settings) {
		if p.Opener != nil {
			st.Opener = *p.Opener
		}
		if p.Terminal != nil {
			st.Terminal = *p.Terminal
		}
		if p.OpenCommand != nil {
			st.OpenCommand = strings.TrimSpace(*p.OpenCommand)
			if st.OpenCommand == "" && st.Opener == platform.CustomOpener {
				st.Opener = ""
			}
		}
		if p.CodeNoteSeen != nil {
			st.CodeNoteSeen = *p.CodeNoteSeen
		}
		if p.KeepRunning != nil {
			v := *p.KeepRunning
			st.KeepRunning = &v
		}
		if p.StartAtLogin != nil {
			st.StartAtLogin = *p.StartAtLogin
		}
		if p.Notifications != nil {
			v := *p.Notifications
			st.Notifications = &v
		}
	})
	if err != nil {
		return Settings{}, domain.Internal(err)
	}
	return s.Settings(), nil
}
