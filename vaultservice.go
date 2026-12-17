package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/index"
	"starvault/core/platform"
	"starvault/core/vault"
)

// version is StarVault's version, sent in the User-Agent.
const version = "0.2.0"

// Event names the window listens for.
const (
	eventChange   = "vault:change"
	eventProgress = "vault:progress"
)

func init() {
	application.RegisterEvent[vault.Change](eventChange)
	application.RegisterEvent[vault.Progress](eventProgress)
}

// VaultService exposes the core Vault API to the window. It holds no logic:
// each method forwards to core/vault and turns a *domain.Problem into the
// error the frontend receives as the rejection's cause.
type VaultService struct {
	app  *application.App
	svc  *vault.Service
	test *selfTest // the development self-test; nil otherwise
}

// ServiceStartup creates the core service and forwards its events.
func (s *VaultService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	dataDir, err := platform.DataDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	ov := overrides()
	gh := github.New(github.Options{BaseURL: ov.githubAPI, UserAgent: "StarVault/" + version})
	s.svc = vault.New(vault.Config{
		DataDir: dataDir,
		GitHub:  gh,
		NewGit:  func(vaultPath string) (vault.Git, error) { return newGit(dataDir, vaultPath, ov) },
		NewDisk: func(vaultPath string) vault.Disk { return newDisk(vaultPath, ov) },
		Opener:  s.test.opener(systemOpener{}),
	})
	s.test.watch(s.svc)
	s.svc.Subscribe(func(e vault.Event) {
		switch {
		case e.Change != nil:
			s.app.Event.Emit(eventChange, *e.Change)
		case e.Progress != nil:
			s.app.Event.Emit(eventProgress, *e.Progress)
		}
	})
	return nil
}

// ServiceShutdown stops all work. Downloads in flight are abandoned
// cleanly and resume at next launch.
func (s *VaultService) ServiceShutdown() error {
	if s.svc == nil {
		return nil
	}
	return s.svc.Close()
}

// fail turns a possibly-nil problem into an error without the typed-nil trap.
func fail(p *domain.Problem) error {
	if p == nil {
		return nil
	}
	if p.Code == domain.CodeInternal {
		log.Printf("internal problem: %s", p.Detail)
	}
	return p
}

// LookupProfile finds a GitHub user and starts estimating their space.
func (s *VaultService) LookupProfile(ctx context.Context, input string) (domain.Profile, error) {
	p, prob := s.svc.LookupProfile(ctx, input)
	if prob == nil {
		s.test.note("profile")
	}
	return p, fail(prob)
}

// Estimate returns the space estimate for a looked-up user.
func (s *VaultService) Estimate(login string) (vault.Estimate, error) {
	e, prob := s.svc.Estimate(login)
	return e, fail(prob)
}

// DefaultFolder is where a new vault goes unless the user chooses another.
func (s *VaultService) DefaultFolder() string {
	if f := s.test.folder(); f != "" {
		return f
	}
	d, err := platform.DefaultVaultDir()
	if err != nil {
		return ""
	}
	return d
}

// CheckFolder validates a candidate vault folder and reports its space.
func (s *VaultService) CheckFolder(path string) vault.FolderSpace {
	return s.svc.CheckFolder(path)
}

// ChooseFolder asks for a vault folder with the native dialog. It returns
// "" if the user cancels.
func (s *VaultService) ChooseFolder(current string) (string, error) {
	d := s.app.Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		SetTitle("Choose a folder for your vault").
		SetButtonText("Choose")
	if current != "" {
		dir := current
		for dir != filepath.Dir(dir) {
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				break
			}
			dir = filepath.Dir(dir)
		}
		d = d.SetDirectory(dir)
	}
	if w := s.app.Window.Current(); w != nil {
		d = d.AttachToWindow(w)
	}
	path, err := d.PromptForSingleSelection()
	if errors.Is(err, context.Canceled) {
		return "", nil
	}
	return path, err
}

// CreateVault creates a vault keeping login's stars and starts downloading.
func (s *VaultService) CreateVault(ctx context.Context, path, login string) (vault.VaultInfo, error) {
	s.test.note("start")
	v, prob := s.svc.CreateVault(ctx, path, login)
	return v, fail(prob)
}

// OpenVault opens an existing vault folder ("I already have a vault…").
func (s *VaultService) OpenVault(ctx context.Context, path string) (vault.VaultInfo, error) {
	v, prob := s.svc.OpenVault(ctx, path)
	return v, fail(prob)
}

// OpenLastVault reopens the last vault; vault.none means show the welcome.
func (s *VaultService) OpenLastVault(ctx context.Context) (vault.VaultInfo, error) {
	v, prob := s.svc.OpenLastVault(ctx)
	return v, fail(prob)
}

// Summary returns the summary line and sidebar facts.
func (s *VaultService) Summary(ctx context.Context) (vault.Summary, error) {
	sum, prob := s.svc.Summary(ctx)
	return sum, fail(prob)
}

// ListRepos returns one page of the library.
func (s *VaultService) ListRepos(ctx context.Context, req index.ListRequest) (index.Page, error) {
	p, prob := s.svc.ListRepos(ctx, req)
	return p, fail(prob)
}

// Repo returns one repo's details.
func (s *VaultService) Repo(ctx context.Context, id int64) (vault.RepoView, error) {
	r, prob := s.svc.Repo(ctx, id)
	return r, fail(prob)
}

// Openers lists the apps a repo can be opened with, preferred first.
func (s *VaultService) Openers() []platform.Opener {
	return s.svc.Openers()
}

// Open opens a kept repo with an opener.
func (s *VaultService) Open(ctx context.Context, id int64, opener string) error {
	return fail(s.svc.Open(ctx, id, opener))
}

// Reveal shows a kept repo's folder in the file manager.
func (s *VaultService) Reveal(ctx context.Context, id int64) error {
	return fail(s.svc.Reveal(ctx, id))
}

// OpenOnGitHub opens a repo's GitHub page in the browser.
func (s *VaultService) OpenOnGitHub(ctx context.Context, id int64) error {
	r, prob := s.svc.Repo(ctx, id)
	if prob != nil {
		return fail(prob)
	}
	if !github.ValidFullName(r.FullName) {
		return fail(domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "That repo's name looks wrong.", r.FullName))
	}
	return s.app.Browser.OpenURL("https://github.com/" + r.FullName)
}

// Activity returns a page of Activity, newest first; before is the
// previous page's cursor, or 0.
func (s *VaultService) Activity(ctx context.Context, before int64) (index.ActivityPage, error) {
	p, prob := s.svc.Activity(ctx, before, 100)
	return p, fail(prob)
}

// UpdateNow checks the given repos now, or with none, the whole vault.
func (s *VaultService) UpdateNow(ctx context.Context, ids []int64) error {
	return fail(s.svc.UpdateNow(ctx, ids))
}

// Pause pauses updates for an hour, until tomorrow, or until resumed.
func (s *VaultService) Pause(ctx context.Context, choice vault.PauseChoice) (time.Time, error) {
	until, prob := s.svc.Pause(ctx, choice)
	return until, fail(prob)
}

// Resume ends a pause.
func (s *VaultService) Resume(ctx context.Context) error {
	return fail(s.svc.Resume(ctx))
}

// SwitchToGitHubsVersion moves a rewritten repo's folder to GitHub's version.
func (s *VaultService) SwitchToGitHubsVersion(ctx context.Context, id int64) error {
	return fail(s.svc.SwitchToGitHubsVersion(ctx, id))
}

// MoveFolder gives a renamed repo's folder its new name.
func (s *VaultService) MoveFolder(ctx context.Context, id int64) error {
	return fail(s.svc.MoveFolder(ctx, id))
}

// Settings returns the Behaviour settings.
func (s *VaultService) Settings() vault.Settings {
	return s.svc.Settings()
}

// UpdateSettings changes the Behaviour settings.
func (s *VaultService) UpdateSettings(patch vault.SettingsPatch) (vault.Settings, error) {
	st, prob := s.svc.UpdateSettings(patch)
	return st, fail(prob)
}

// ReportError writes an error from the window to StarVault's log, so a
// problem in the interface can be diagnosed like one in the core.
func (s *VaultService) ReportError(message string) {
	log.Printf("window error: %s", domain.CleanDetail(message))
	s.test.windowError(message)
}

// systemOpener adapts core/platform to the vault's Opener interface.
type systemOpener struct{}

func (systemOpener) Openers() []platform.Opener { return platform.Openers() }
func (systemOpener) Open(id, dir string) error  { return platform.Open(id, dir) }
func (systemOpener) Reveal(path string) error   { return platform.Reveal(path) }
