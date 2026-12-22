package main

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"starvault/core/applog"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/github"
	"starvault/core/index"
	"starvault/core/platform"
	"starvault/core/readme"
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
	app   *application.App
	svc   *vault.Service
	shell *shell
	test  *selfTest // the development self-test; nil otherwise

	readmes *readme.Server
	logs    *applog.File // nil if the log couldn't be opened
}

// newVaultService returns the service with what the window's handler needs
// before the app starts.
func newVaultService() *VaultService {
	s := &VaultService{}
	s.readmes = readme.NewServer(func(url string) error {
		return s.test.browser(s.app.Browser.OpenURL)(url)
	})
	return s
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
	logger := s.startLog(filepath.Join(dataDir, "logs"))
	ov := overrides()
	gh := github.New(github.Options{BaseURL: ov.githubAPI, UserAgent: "StarVault/" + version})
	cfg := vault.Config{
		DataDir:  dataDir,
		GitHub:   gh,
		NewGit:   func(vaultPath string) (vault.Git, error) { return newGit(dataDir, vaultPath, ov) },
		NewDisk:  func(vaultPath string) vault.Disk { return newDisk(vaultPath, ov) },
		Opener:   s.test.opener(systemOpener{}),
		Notifier: s.test.notifier(&osNotifier{}),
		Secrets:  newSecrets(),
		Log:      logger,
		Version:  version,
	}
	if s.logs != nil {
		cfg.LogTail = s.logs.Tail
	}
	ov.apply(&cfg)
	s.svc = vault.New(cfg)
	s.test.watch(s.svc)
	if s.shell != nil {
		s.shell.watch(s.svc)
	}
	s.svc.LoadToken()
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

// startLog opens StarVault's log and sends Go's own log lines there too. A
// log that can't be written never stops the app.
func (s *VaultService) startLog(dir string) *slog.Logger {
	f, err := applog.Open(dir, applog.MaxBytes, applog.Keep)
	if err != nil {
		log.Printf("no log: %v", err)
		return nil
	}
	s.logs = f
	l := applog.New(f)
	// The log first: a Windows app has no standard error to write to.
	log.SetOutput(io.MultiWriter(applog.Lines(l), os.Stderr))
	l.Info("started", "version", version, "system", platform.OSVersion(), "arch", runtime.GOARCH)
	return l
}

// ServiceShutdown stops all work. Downloads in flight are abandoned
// cleanly and resume at next launch.
func (s *VaultService) ServiceShutdown() error {
	if s.svc == nil {
		return nil
	}
	err := s.svc.Close()
	if s.logs != nil {
		log.SetOutput(os.Stderr)
		s.logs.Close()
	}
	return err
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
	if f := devVaultFolder(); f != "" {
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
	if f := s.test.chosen(); f != "" {
		return f, nil
	}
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

// SaveActivity asks where to save an export of Activity, and writes it
// there. The window has the words, so it makes the text. It returns the
// file's path, or "" if the user cancels.
func (s *VaultService) SaveActivity(text string) (string, error) {
	path := s.test.saveTo()
	if path == "" {
		d := s.app.Dialog.SaveFile().
			SetFilename("StarVault activity "+time.Now().Format(time.DateOnly)+".csv").
			AddFilter("Spreadsheet (CSV)", "*.csv").
			CanCreateDirectories(true).
			SetButtonText("Export")
		if w := s.app.Window.Current(); w != nil {
			d = d.AttachToWindow(w)
		}
		var err error
		if path, err = d.PromptForSingleSelection(); errors.Is(err, context.Canceled) || (err == nil && path == "") {
			return "", nil
		} else if err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", domain.NewProblem(domain.CodeInvalidPath, domain.ScopeInput, "StarVault couldn't save the file there.", err.Error())
	}
	return path, nil
}

// Diagnostics returns a report about StarVault for the user to look at and
// copy; names says whether to include the names of repos and profiles.
func (s *VaultService) Diagnostics(ctx context.Context, names bool) string {
	return s.svc.Diagnostics(ctx, names)
}

// CreateVault creates a vault keeping login's stars and starts downloading.
// spaceLimit is in bytes, 0 for none.
func (s *VaultService) CreateVault(ctx context.Context, path, login string, spaceLimit int64) (vault.VaultInfo, error) {
	s.test.note("start")
	v, prob := s.svc.CreateVaultWithLimit(ctx, path, login, spaceLimit)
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

// ForgetEstimate drops the estimate of a profile the user didn't add.
func (s *VaultService) ForgetEstimate(login string) { s.svc.ForgetEstimate(login) }

// AddSource follows another profile's stars (Add → GitHub profile…).
func (s *VaultService) AddSource(ctx context.Context, login string) (index.Source, error) {
	src, prob := s.svc.AddSource(ctx, login)
	return src, fail(prob)
}

// LookupRepos finds the repos named in the Add dialog's text.
func (s *VaultService) LookupRepos(ctx context.Context, text string) ([]vault.RepoCandidate, error) {
	cs, prob := s.svc.LookupRepos(ctx, text)
	return cs, fail(prob)
}

// AddRepos adds the repos named in text (Add → Repos…). history is "" for
// what the history policy says.
func (s *VaultService) AddRepos(ctx context.Context, text string, history domain.History) (vault.AddResult, error) {
	res, prob := s.svc.AddRepos(ctx, text, history)
	return res, fail(prob)
}

// PreviewStop says what stopping a profile would concern.
func (s *VaultService) PreviewStop(ctx context.Context, sourceID int64) (vault.StopPreview, error) {
	p, prob := s.svc.PreviewStop(ctx, sourceID)
	return p, fail(prob)
}

// RemoveSource stops following a profile, and keeps or removes the repos
// only it lists. Unless confirmed, removing one that may be the only copy
// asks first (repo.irreplaceable).
func (s *VaultService) RemoveSource(ctx context.Context, sourceID int64, keepRepos, confirmed bool) (vault.RemoveResult, error) {
	res, prob := s.svc.RemoveSource(ctx, sourceID, keepRepos, confirmed)
	return res, fail(prob)
}

// RebuildIndex builds the vault's index again from the vault folder (Help →
// Rebuild Index…, or when the index is damaged).
func (s *VaultService) RebuildIndex(ctx context.Context) (vault.VaultInfo, error) {
	v, prob := s.svc.RebuildIndex(ctx)
	return v, fail(prob)
}

// VerifyVault checks every copy fully, now (Help → Verify Vault Now).
func (s *VaultService) VerifyVault(ctx context.Context) error {
	return fail(s.svc.VerifyVault(ctx))
}

// MoveVault moves the vault to an empty or new folder (Settings → Vault →
// Move vault…). Across volumes it copies in the background.
func (s *VaultService) MoveVault(ctx context.Context, path string) error {
	return fail(s.svc.MoveVault(ctx, path))
}

// CancelMove stops a move that's still copying.
func (s *VaultService) CancelMove(ctx context.Context) error {
	return fail(s.svc.CancelMove(ctx))
}

// UseVault closes this vault and opens another existing one (Settings →
// Vault → Use existing vault folder…).
func (s *VaultService) UseVault(ctx context.Context, path string) (vault.VaultInfo, error) {
	v, prob := s.svc.UseVault(ctx, path)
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

// ListIDs returns the ids of everything a query finds, in the list's order,
// for Select All and ranges.
func (s *VaultService) ListIDs(ctx context.Context, query string, sort index.Sort) ([]int64, error) {
	ids, prob := s.svc.ListIDs(ctx, query, sort)
	return ids, fail(prob)
}

// Selection sums up several selected repos for the detail pane.
func (s *VaultService) Selection(ctx context.Context, ids []int64) (vault.Selection, error) {
	sel, prob := s.svc.Selection(ctx, ids)
	return sel, fail(prob)
}

// Links returns repos' folders and GitHub addresses, to copy.
func (s *VaultService) Links(ctx context.Context, ids []int64) (vault.Links, error) {
	l, prob := s.svc.Links(ctx, ids)
	return l, fail(prob)
}

// Readme renders a kept repo's README for its frame. With images, the ones
// on other servers are loaded. A repo without a README has no address.
func (s *VaultService) Readme(ctx context.Context, id int64, images bool) (readme.View, error) {
	repo, prob := s.svc.ReadmeSource(ctx, id)
	if prob != nil {
		return readme.View{}, fail(prob)
	}
	v, err := s.readmes.Show(repo, images)
	if errors.Is(err, readme.ErrNone) {
		return readme.View{}, nil
	}
	if err != nil {
		return v, fail(domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "StarVault couldn't read the README.", err.Error()))
	}
	return v, nil
}

// OpenTerminal opens a terminal in a kept repo's folder.
func (s *VaultService) OpenTerminal(ctx context.Context, id int64) error {
	return fail(s.svc.OpenTerminal(ctx, id))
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

// Terminals lists the terminals found on this computer, preferred first.
func (s *VaultService) Terminals() []platform.Opener {
	return s.svc.Terminals()
}

// Open opens a kept repo with an opener.
func (s *VaultService) Open(ctx context.Context, id int64, opener string) error {
	return fail(s.svc.Open(ctx, id, opener))
}

// OpenPreserved opens a preserved version with an opener, in a folder of its
// own that ClosePreserved removes.
func (s *VaultService) OpenPreserved(ctx context.Context, id, version int64, opener string) error {
	return fail(s.svc.OpenPreserved(ctx, id, version, opener))
}

// ClosePreserved removes an opened version's folder; the version stays
// preserved. Unless confirmed, one with the user's changes returns
// version.edited with the question.
func (s *VaultService) ClosePreserved(ctx context.Context, id, version int64, confirmed bool) error {
	return fail(s.svc.ClosePreserved(ctx, id, version, confirmed))
}

// Changes lists what the user changed in a repo's folder.
func (s *VaultService) Changes(ctx context.Context, id int64) (gitengine.FolderChanges, error) {
	c, prob := s.svc.Changes(ctx, id)
	return c, fail(prob)
}

// Submodules lists the repos a repo uses as submodules.
func (s *VaultService) Submodules(ctx context.Context, id int64) (vault.Submodules, error) {
	m, prob := s.svc.Submodules(ctx, id)
	return m, fail(prob)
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

// Allow lets held repos download with the chosen history, or lets a
// runaway repo keep updating.
func (s *VaultService) Allow(ctx context.Context, ids []int64, history domain.History) error {
	return fail(s.svc.Allow(ctx, ids, history))
}

// GetFullHistory upgrades current-only repos to full history; with no ids,
// every one.
func (s *VaultService) GetFullHistory(ctx context.Context, ids []int64) error {
	return fail(s.svc.GetFullHistory(ctx, ids))
}

// Remove moves repos to the Removed area. Unless confirmed, a repo that may
// be the only copy that exists returns repo.irreplaceable with the question.
func (s *VaultService) Remove(ctx context.Context, ids []int64, confirmed bool) (vault.RemoveResult, error) {
	r, prob := s.svc.Remove(ctx, ids, confirmed)
	return r, fail(prob)
}

// Restore brings removed repos back (Undo, View → Removed).
func (s *VaultService) Restore(ctx context.Context, ids []int64) error {
	return fail(s.svc.Restore(ctx, ids))
}

// Removed lists the Removed area, newest first.
func (s *VaultService) Removed(ctx context.Context) ([]index.Removal, error) {
	rs, prob := s.svc.Removed(ctx)
	return rs, fail(prob)
}

// DeletePermanently deletes removed repos' files.
func (s *VaultService) DeletePermanently(ctx context.Context, ids []int64) error {
	return fail(s.svc.DeletePermanently(ctx, ids))
}

// EmptyRemoved deletes every ordinary removed repo's files.
func (s *VaultService) EmptyRemoved(ctx context.Context) (vault.EmptyResult, error) {
	r, prob := s.svc.EmptyRemoved(ctx)
	return r, fail(prob)
}

// SetSpaceLimit sets the vault's space limit in bytes; 0 removes it.
func (s *VaultService) SetSpaceLimit(ctx context.Context, limit int64) error {
	return fail(s.svc.SetSpaceLimit(ctx, limit))
}

// Cancel stops an allowed download, or getting a repo's full history.
func (s *VaultService) Cancel(ctx context.Context, id int64) error {
	return fail(s.svc.Cancel(ctx, id))
}

// Token returns what's known about the GitHub token. The token itself never
// goes to the window.
func (s *VaultService) Token() vault.TokenState { return s.svc.Token() }

// SetToken checks a token with GitHub, keeps it in the system's secret
// store and uses it (Settings → GitHub, or the offer in the library).
func (s *VaultService) SetToken(ctx context.Context, token string) (vault.TokenState, error) {
	st, prob := s.svc.SetToken(ctx, token)
	return st, fail(prob)
}

// RemoveToken stops using the token and deletes it from this computer.
func (s *VaultService) RemoveToken() error { return fail(s.svc.RemoveToken()) }

// DismissTokenNotice records that a notice about the token was seen.
func (s *VaultService) DismissTokenNotice(notice string) { s.svc.DismissTokenNotice(notice) }

// GitHub's pages for making a token and for revoking one.
const (
	newTokenURL    = "https://github.com/settings/personal-access-tokens/new?name=StarVault&description=Read-only+access+to+public+repositories&expires_in=366"
	fineTokensURL  = "https://github.com/settings/personal-access-tokens"
	classicTokens  = "https://github.com/settings/tokens"
	tokenPageNew   = "new"
	tokenPageFine  = "fine"
	tokenPageOlder = "classic"
)

// OpenTokenPage opens one of GitHub's token pages in the browser.
func (s *VaultService) OpenTokenPage(page string) error {
	switch page {
	case tokenPageNew:
		return s.app.Browser.OpenURL(newTokenURL)
	case tokenPageFine:
		return s.app.Browser.OpenURL(fineTokensURL)
	case tokenPageOlder:
		return s.app.Browser.OpenURL(classicTokens)
	}
	return nil
}

// Settings returns the Behaviour settings.
func (s *VaultService) Settings() vault.Settings {
	return s.svc.Settings()
}

// UpdateSettings changes this computer's settings. Start at login is
// registered with the OS here.
func (s *VaultService) UpdateSettings(patch vault.SettingsPatch) (vault.Settings, error) {
	st, prob := s.svc.UpdateSettings(patch)
	if prob == nil && patch.StartAtLogin != nil && s.shell != nil {
		s.shell.applyAutostart(st.StartAtLogin)
	}
	return st, fail(prob)
}

// SetAdvanced changes the vault's advanced settings.
func (s *VaultService) SetAdvanced(ctx context.Context, patch vault.AdvancedPatch) (vault.Advanced, error) {
	a, prob := s.svc.SetAdvanced(ctx, patch)
	return a, fail(prob)
}

// AnswerFirstClose records the first-close sheet's answer (spec §3.1):
// keep updating in the background (the window hides) or quit when the
// window closes (StarVault quits now).
func (s *VaultService) AnswerFirstClose(keepRunning, startAtLogin bool) error {
	if _, err := s.UpdateSettings(vault.SettingsPatch{KeepRunning: &keepRunning, StartAtLogin: &startAtLogin}); err != nil {
		return err
	}
	if s.shell == nil {
		return nil
	}
	if keepRunning {
		s.shell.hide()
	} else {
		go s.shell.quit()
	}
	return nil
}

// Shell says what the shell can do on this computer.
func (s *VaultService) Shell() ShellInfo {
	if s.shell == nil {
		return ShellInfo{HasTray: true}
	}
	return ShellInfo{HasTray: s.shell.hasTray}
}

// HideWindow closes the window the way its close button does.
func (s *VaultService) HideWindow() {
	if s.shell != nil {
		s.shell.closeRequested()
	}
}

// Quit quits StarVault (the File menu and the tray's Quit StarVault).
func (s *VaultService) Quit() {
	if s.shell != nil {
		go s.shell.quit()
	}
}

// ReportError writes an error from the window to StarVault's log, so a
// problem in the interface can be diagnosed like one in the core.
func (s *VaultService) ReportError(message string) {
	if s.test.pageDone(message) {
		return
	}
	log.Printf("window error: %s", domain.CleanDetail(message))
	s.test.windowError(message)
}

// systemOpener adapts core/platform to the vault's Opener interface.
type systemOpener struct{}

func (systemOpener) Openers() []platform.Opener { return platform.Openers() }
func (systemOpener) Open(id, dir string) error  { return platform.Open(id, dir) }
func (systemOpener) Reveal(path string) error   { return platform.Reveal(path) }
func (systemOpener) Terminals() []platform.Opener {
	return platform.Terminals()
}
func (systemOpener) Run(c platform.Command, dir string) error { return c.Run(dir) }
func (systemOpener) Terminal(id, dir string) error            { return platform.OpenTerminal(id, dir) }
