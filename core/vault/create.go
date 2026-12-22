package vault

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
)

// vaultFormat is the version of vault.json this build writes.
const vaultFormat = 1

// vaultFile is .starvault/vault.json: what the vault folder says about
// itself, so it can be understood without the index (system design §3.3).
type vaultFile struct {
	Format    int          `json:"format"`
	ID        string       `json:"id"`
	CreatedAt time.Time    `json:"createdAt"`
	Sources   []fileSource `json:"sources"`
	// Thresholds, DiskMarginBytes and KeepFolders are the advanced settings
	// (advanced.go). A margin of 0 is the usual one; KeepFolders is "Update
	// working folders: never".
	Thresholds      domain.HistoryLimits `json:"thresholds"`
	DiskMarginBytes int64                `json:"diskMarginBytes,omitempty"`
	KeepFolders     bool                 `json:"keepFolders,omitempty"`
	// SpaceLimitBytes caps the vault's size; 0 means no limit (spec §3.1).
	SpaceLimitBytes int64 `json:"spaceLimitBytes,omitempty"`
	// LastUsed says which computer used the vault last, for "Opened a vault
	// last used on …" (system design §3.3).
	LastUsed *lastUsed `json:"lastUsed,omitempty"`
	// MovedTo is set in the old folder once a move has committed, so the
	// two copies can never both act as the vault (system design §3.9).
	MovedTo string `json:"movedTo,omitempty"`
}

type lastUsed struct {
	Machine string    `json:"machine"`
	At      time.Time `json:"at"`
}

type fileSource struct {
	Kind         domain.SourceKind `json:"kind"`
	Login        string            `json:"login,omitempty"`
	GitHubUserID int64             `json:"githubUserId,omitempty"`
	// StoppedAt is set for a profile the user no longer follows, so a
	// rebuilt index still knows where its repos came from.
	StoppedAt time.Time `json:"stoppedAt,omitzero"`
}

// sameSource reports whether two entries are the same source, whatever its
// login is now.
func (a fileSource) sameSource(b fileSource) bool {
	return a.Kind == b.Kind && a.GitHubUserID == b.GitHubUserID
}

// withSource returns sources with src added, or replacing its older entry.
func withSource(sources []fileSource, src fileSource) []fileSource {
	out := slices.Clone(sources)
	for i, have := range out {
		if have.sameSource(src) {
			out[i] = src
			return out
		}
	}
	return append(out, src)
}

// recordSource writes a source to vault.json, the vault's own record of
// what it follows, before the index hears of it: a crash in between leaves
// a source the next launch adds, never one the vault has forgotten.
func (v *openVault) recordSource(src fileSource) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	vf := v.file
	vf.Sources = withSource(vf.Sources, src)
	if err := writeVaultFile(v.path, vf); err != nil {
		return err
	}
	v.file = vf
	return nil
}

// settings is StarVault's own small settings file, in the data folder.
type settings struct {
	LastVault string `json:"lastVault"`
	// LastVaultID is the last vault's id, so its library can be shown from
	// the index while its drive isn't connected (spec §4).
	LastVaultID string `json:"lastVaultId,omitempty"`
	// KeepRunning is nil until the first-close sheet is answered: true keeps
	// updating from the tray, false quits when the window closes.
	KeepRunning  *bool `json:"keepRunning,omitempty"`
	StartAtLogin bool  `json:"startAtLogin,omitempty"`
	// Notifications is nil for the default, on.
	Notifications *bool `json:"notifications,omitempty"`
	// PausedUntil is set while the user paused updates; the far future means
	// until resumed.
	PausedUntil time.Time `json:"pausedUntil,omitzero"`
	// Token is what GitHub said about the token, never the token.
	Token *tokenRecord `json:"token,omitempty"`
	// Opener and Terminal are ids of the apps the user chose; "" is the
	// first one found. OpenCommand is their own command, for the opener
	// platform.CustomOpener.
	Opener      string `json:"opener,omitempty"`
	Terminal    string `json:"terminal,omitempty"`
	OpenCommand string `json:"openCommand,omitempty"`
	// CodeNoteSeen is set once the note about other people's code was shown.
	CodeNoteSeen bool `json:"codeNoteSeen,omitempty"`
	// TokenOfferSeen is set once the offer of a token was dismissed.
	TokenOfferSeen bool `json:"tokenOfferSeen,omitempty"`
}

func (st settings) notificationsOn() bool { return st.Notifications == nil || *st.Notifications }

// VaultInfo describes the open vault.
type VaultInfo struct {
	ID      string         `json:"id"`
	Path    string         `json:"path"`
	Name    string         `json:"name"`
	Sources []index.Source `json:"sources"`
	// SpaceLimit is the vault's space limit in bytes, 0 for none, and
	// UsedBytes what its copies and Removed area use (system design §3.7).
	SpaceLimit int64    `json:"spaceLimit"`
	UsedBytes  int64    `json:"usedBytes"`
	Advanced   Advanced `json:"advanced"`
}

// openVault is a vault in use: its index, engines and running work.
type openVault struct {
	s    *Service
	path string
	file vaultFile
	db   *index.DB
	git  Git
	disk Disk

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}

	conc *aimd

	mu      sync.Mutex
	problem *domain.Problem // vault-scope, shown once in the summary line
	// listings is the first reading's progress, per source.
	listings map[int64]*ListingState
	// listing marks star lists being read; listAt overrides when a source's
	// next reading is due (after a problem, or now after a wake).
	listing map[int64]bool
	// allotted is how much of the hourly API budget each star list being
	// read may still spend; sourceProblems are problems with one profile
	// (its account is gone from GitHub), which don't concern the others.
	allotted       map[int64]int
	sourceProblems map[int64]*domain.Problem
	listAt         map[int64]time.Time
	suspectNoted   map[int64]time.Time
	active         map[int64]*job
	probing        map[int64]bool
	// locked are repos a user command is changing (Switch, Move folder).
	locked map[int64]bool
	// requested are repos the user asked to update now.
	requested    map[int64]bool
	diskNeed     map[int64]int64
	offlineUntil time.Time
	pausedUntil  time.Time
	lastSlow     time.Time
	diskNotedAt  time.Time
	upkeepAfter  time.Time // see restUpkeep
	// wordsDue says READMEs may have changed, readingWords that they're being
	// read for Find.
	wordsDue, readingWords bool
	// id is the vault's id, which never changes; file is guarded by mu.
	id string
	// lock is this computer's hold on the vault; nil in a read-only mode.
	lock *vaultLock
	// mode is "", modeMissing or modeLockedElsewhere; holder names the
	// computer using the vault, and modeCheck is when the way back was
	// last tried.
	mode      string
	holder    string
	modeCheck time.Time
	// move is a Move vault in progress; moveCancel and moveDone stop it.
	move       *MoveProgress
	moveCancel context.CancelFunc
	moveDone   chan struct{}
	// quitGap is set while catching up after StarVault wasn't running.
	quitGap  *QuitGap
	caughtUp bool // a star list was read since opening
	// nextTrash is when old removed repos next go to the Trash.
	nextTrash time.Time

	// removedMu serialises changes to the Removed area: Remove, Restore,
	// deleting, the Trash, and noticing folders changed by hand.
	removedMu sync.Mutex
}

func (s *Service) settingsPath() string { return filepath.Join(s.cfg.DataDir, "settings.json") }

func (s *Service) readSettings() settings {
	var st settings
	b, err := os.ReadFile(s.settingsPath())
	if err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

// updateSettings changes the settings file under a lock, keeping the
// fields fn doesn't touch.
func (s *Service) updateSettings(fn func(*settings)) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	st := s.readSettings()
	fn(&st)
	if err := os.MkdirAll(s.cfg.DataDir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	return writeFileAtomic(s.settingsPath(), b, 0o600)
}

// ignorable files don't make a folder "not empty".
var ignorable = map[string]bool{".DS_Store": true, "Thumbs.db": true, "desktop.ini": true, ".localized": true}

// validateVaultPath checks a candidate vault folder. It returns the cleaned
// absolute path. A folder that already holds a vault is accepted.
func validateVaultPath(input, dataDir string) (string, *domain.Problem) {
	bad := func(sentence string) (string, *domain.Problem) {
		return "", domain.NewProblem(domain.CodeInvalidPath, domain.ScopeInput, sentence, input)
	}
	p := strings.TrimSpace(input)
	if p == "" {
		return bad("Choose a folder for your vault.")
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return bad("StarVault couldn't find your home folder.")
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		return bad("Choose a full folder path, like ~/StarVault.")
	}
	p = filepath.Clean(p)
	home, _ := os.UserHomeDir()
	if p == filepath.VolumeName(p)+string(filepath.Separator) || p == home {
		return bad("Choose a folder of its own, not your whole disk or home folder.")
	}
	if dataDir != "" && (p == dataDir || strings.HasPrefix(p, dataDir+string(filepath.Separator))) {
		return bad("That folder is StarVault's own data folder. Choose another.")
	}
	for _, sys := range systemDirs() {
		if p == sys || strings.HasPrefix(p, sys+string(filepath.Separator)) {
			return bad("That's a system folder. Choose a folder in your home folder or on another drive.")
		}
	}
	st, err := os.Stat(p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return p, nil
	case err != nil:
		return bad("StarVault can't use that folder: " + err.Error())
	case !st.IsDir():
		return bad("That's a file, not a folder.")
	}
	if _, err := os.Stat(filepath.Join(p, ".starvault", "vault.json")); err == nil {
		return p, nil
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return bad("StarVault can't read that folder: " + err.Error())
	}
	for _, e := range entries {
		if !ignorable[e.Name()] {
			return bad("This folder already has files in it. Choose an empty folder, or a new one.")
		}
	}
	return p, nil
}

func systemDirs() []string {
	switch runtime.GOOS {
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		return []string{root, os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")}
	case "darwin":
		return []string{"/System", "/usr", "/bin", "/sbin", "/etc", "/private/etc", "/Library", "/Applications"}
	default:
		return []string{"/usr", "/bin", "/sbin", "/etc", "/boot", "/proc", "/sys", "/dev", "/lib", "/lib64", "/opt"}
	}
}

// CreateVault creates a vault at path that keeps login's stars, and starts
// downloading. If path already holds a vault, it's opened instead.
func (s *Service) CreateVault(ctx context.Context, path, login string) (VaultInfo, *domain.Problem) {
	return s.CreateVaultWithLimit(ctx, path, login, 0)
}

// CreateVaultWithLimit is CreateVault with a space limit in bytes (0 for
// none), set before anything downloads (spec §3.1). A folder that already
// holds a vault keeps its own limit.
func (s *Service) CreateVaultWithLimit(ctx context.Context, path, login string, spaceLimit int64) (VaultInfo, *domain.Problem) {
	if s.HasVault() {
		return VaultInfo{}, domain.NewProblem(domain.CodeVaultExists, domain.ScopeVault, "A vault is already open.", "")
	}
	clean, prob := validateVaultPath(path, s.cfg.DataDir)
	if prob != nil {
		return VaultInfo{}, prob
	}
	profile, prob := s.cfg.GitHub.LookupProfile(ctx, login)
	if prob != nil {
		return VaultInfo{}, prob
	}
	if _, err := os.Stat(filepath.Join(clean, ".starvault", "vault.json")); err == nil {
		s.takePages(profile.Login)
		return s.openAt(ctx, clean, &profile)
	}
	for _, d := range []string{clean, filepath.Join(clean, ".starvault", "staging")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return VaultInfo{}, domain.NewProblem(domain.CodeInvalidPath, domain.ScopeInput, "StarVault couldn't create that folder.", err.Error())
		}
	}
	vf := vaultFile{Format: vaultFormat, ID: newID(), CreatedAt: s.cfg.Now().UTC(),
		Sources: []fileSource{{Kind: domain.SourceStars, Login: profile.Login, GitHubUserID: profile.ID}}}
	vf.Thresholds = domain.DefaultHistoryLimits()
	vf.SpaceLimitBytes = max(spaceLimit, 0)
	vf.LastUsed = &lastUsed{Machine: s.cfg.Machine, At: vf.CreatedAt}
	if err := writeVaultFile(clean, vf); err != nil {
		return VaultInfo{}, domain.Internal(err)
	}
	lock, holder, err := s.takeLock(clean)
	if err != nil || holder != nil {
		return VaultInfo{}, domain.NewProblem(domain.CodeInvalidPath, domain.ScopeVault,
			"StarVault can't write to the vault folder. Check that the drive isn't read-only.", fmt.Sprint(err))
	}
	started := false
	defer func() {
		if !started {
			lock.release()
		}
	}()
	_ = os.WriteFile(filepath.Join(clean, ".starvault", "README.txt"), []byte(vaultReadme), 0o644)

	db, err := index.Open(s.indexFor(vf.ID))
	if err != nil {
		return VaultInfo{}, domain.Internal(err)
	}
	now := s.cfg.Now()
	src, err := db.EnsureStarSource(ctx, profile.ID, profile.Login, now)
	if err != nil {
		db.Close()
		return VaultInfo{}, domain.Internal(err)
	}
	_, _ = db.AddActivity(ctx, "vaultCreated", 0, src.ID, map[string]any{"path": clean}, now)
	// Reuse what the welcome screen already fetched.
	if err := adoptPages(ctx, db, src.ID, s.takePages(profile.Login), now); err != nil {
		db.Close()
		return VaultInfo{}, domain.Internal(err)
	}
	if err := s.updateSettings(func(st *settings) { st.LastVault, st.LastVaultID = clean, vf.ID }); err != nil {
		db.Close()
		return VaultInfo{}, domain.Internal(err)
	}
	info, prob := s.start(ctx, clean, vf, db, lock, "", "")
	started = prob == nil
	return info, prob
}

// OpenLastVault reopens the vault used last time. With no vault yet, it
// returns a vault.none problem, and the UI shows the welcome screen.
func (s *Service) OpenLastVault(ctx context.Context) (VaultInfo, *domain.Problem) {
	if s.HasVault() {
		return s.VaultInfo(ctx)
	}
	st := s.readSettings()
	if st.LastVault == "" {
		return VaultInfo{}, domain.NewProblem(domain.CodeNoVault, domain.ScopeVault, "No vault yet.", "")
	}
	return s.openAt(ctx, st.LastVault, nil)
}

// OpenVault opens an existing vault folder, for example one made on another
// computer. Repos already in it are recognised, not downloaded again.
func (s *Service) OpenVault(ctx context.Context, path string) (VaultInfo, *domain.Problem) {
	if s.HasVault() {
		return VaultInfo{}, domain.NewProblem(domain.CodeVaultExists, domain.ScopeVault, "A vault is already open.", "")
	}
	clean, prob := validateVaultPath(path, s.cfg.DataDir)
	if prob != nil {
		return VaultInfo{}, prob
	}
	if _, err := os.Stat(filepath.Join(clean, ".starvault", "vault.json")); err != nil {
		return VaultInfo{}, domain.NewProblem(domain.CodeInvalidPath, domain.ScopeInput, "That folder isn't a StarVault vault. Choose the folder that has your repos in it.", clean)
	}
	return s.openAt(ctx, clean, nil)
}

func hasSource(vf vaultFile, githubUserID int64) bool {
	for _, fs := range vf.Sources {
		if fs.Kind == domain.SourceStars && fs.GitHubUserID == githubUserID && fs.StoppedAt.IsZero() {
			return true
		}
	}
	return false
}

// openAt opens an existing vault folder.
func (s *Service) openAt(ctx context.Context, path string, add *domain.Profile) (VaultInfo, *domain.Problem) {
	info, prob := s.openVaultAt(ctx, path, add)
	if prob != nil {
		s.logProblem("the vault didn't open", prob)
	}
	return info, prob
}

func (s *Service) openVaultAt(ctx context.Context, path string, add *domain.Profile) (VaultInfo, *domain.Problem) {
	b, err := os.ReadFile(filepath.Join(path, ".starvault", "vault.json"))
	if err != nil {
		// A vault on a drive that isn't connected opens read-only from this
		// computer's index, and resumes when the drive is back (spec §4).
		if st := s.readSettings(); st.LastVaultID != "" && filepath.Clean(st.LastVault) == filepath.Clean(path) {
			if _, serr := os.Stat(s.indexFor(st.LastVaultID)); serr == nil {
				return s.openMissing(ctx, path, st.LastVaultID)
			}
		}
		p := domain.NewProblem(domain.CodeVaultMissing, domain.ScopeVault,
			fmt.Sprintf("StarVault can't find your vault at %s. If it's on a drive, connect it.", path), err.Error())
		p.Retry = domain.Retry{Kind: "user"}
		p.Actions = []string{"tryAgain", "chooseAnother"}
		return VaultInfo{}, p
	}
	var vf vaultFile
	if err := json.Unmarshal(b, &vf); err != nil || vf.ID == "" {
		return VaultInfo{}, domain.NewProblem(domain.CodeVaultMissing, domain.ScopeVault, "The vault's settings file is damaged.", fmt.Sprint(err))
	}
	if vf.Format > vaultFormat {
		return VaultInfo{}, domain.NewProblem(domain.CodeVaultNewer, domain.ScopeVault, "This vault was used by a newer StarVault. Update the app to open it.", fmt.Sprintf("format %d", vf.Format))
	}
	if vf.MovedTo != "" {
		p := domain.NewProblem(domain.CodeVaultMoved, domain.ScopeVault, fmt.Sprintf("This vault moved to %s.", vf.MovedTo), vf.MovedTo)
		p.Actions = []string{"openMoved", "chooseAnother"}
		return VaultInfo{}, p
	}
	// Nothing in the vault folder is written until its lock is ours: in
	// use elsewhere, the library opens read-only.
	lock, holder, err := s.takeLock(path)
	if err != nil {
		return VaultInfo{}, domain.NewProblem(domain.CodeInvalidPath, domain.ScopeVault,
			"StarVault can't write to the vault folder. Check that the drive isn't read-only.", err.Error())
	}
	if holder != nil && add != nil {
		return VaultInfo{}, domain.NewProblem(domain.CodeVaultInUse, domain.ScopeVault,
			fmt.Sprintf("This vault is in use by StarVault on %s.", holder.Machine), "")
	}
	fail := func(p *domain.Problem) (VaultInfo, *domain.Problem) {
		if lock != nil {
			lock.release()
		}
		return VaultInfo{}, p
	}
	db, fresh, prob := s.openIndex(path, vf.ID)
	if prob != nil {
		return fail(prob)
	}
	now := s.cfg.Now()
	// The vault folder is the record of its sources; a fresh index (a new
	// computer) learns them from vault.json.
	if add != nil && !hasSource(vf, add.ID) {
		vf.Sources = withSource(vf.Sources, fileSource{Kind: domain.SourceStars, Login: add.Login, GitHubUserID: add.ID})
		if err := writeVaultFile(path, vf); err != nil {
			db.Close()
			return fail(domain.Internal(err))
		}
	}
	for _, fs := range vf.Sources {
		var err error
		switch {
		case fs.Kind == domain.SourceAdded:
			_, err = db.EnsureAddedSource(ctx, now)
		case fs.Kind != domain.SourceStars || fs.GitHubUserID == 0:
		case !fs.StoppedAt.IsZero():
			err = db.EnsureStoppedSource(ctx, fs.GitHubUserID, fs.Login, fs.StoppedAt)
		default:
			_, err = db.EnsureStarSource(ctx, fs.GitHubUserID, fs.Login, now)
		}
		if err != nil {
			db.Close()
			return fail(domain.Internal(err))
		}
	}
	// A vault new to this index (another computer's, or a rebuild) is
	// learned from its folders: the copies decide what exists.
	var found int
	if fresh {
		found = adoptFolders(ctx, db, path, now)
	}
	// Whatever was running when StarVault stopped is recomputed from facts.
	if _, err := db.ClearOperations(ctx); err != nil {
		db.Close()
		return fail(domain.Internal(err))
	}
	elsewhere := vf.LastUsed
	if lock != nil {
		vf.LastUsed = &lastUsed{Machine: s.cfg.Machine, At: now.UTC()}
		if err := writeVaultFile(path, vf); err != nil {
			db.Close()
			return fail(domain.Internal(err))
		}
		sweepStaging(path)
	}
	// Disk holds are retried once per launch.
	_, _, _ = db.ReleaseHolds(ctx, domain.HoldDisk)
	_ = s.updateSettings(func(st *settings) { st.LastVault, st.LastVaultID = path, vf.ID })
	gap := notePausedWhileQuit(ctx, db, now, s.cfg.ListEvery)
	mode, held := "", ""
	if holder != nil {
		mode, held = modeLockedElsewhere, holder.Machine
	}
	// A move in progress carries on: copying or committing from here, or
	// cleaning up from its destination.
	move, moving, _ := db.MoveInProgress(ctx)
	if lock != nil && moving && filepath.Clean(move.Source) == filepath.Clean(path) {
		mode = modeMoving
	}
	info, prob := s.start(ctx, path, vf, db, lock, mode, held)
	if prob != nil {
		if lock != nil {
			lock.release()
		}
		return info, prob
	}
	if v, _ := s.vault(); v != nil {
		if gap != nil {
			v.mu.Lock()
			v.quitGap = gap
			v.mu.Unlock()
		}
		if lock != nil && moving {
			if mode == modeMoving {
				v.mu.Lock()
				v.move = &MoveProgress{Dest: move.Destination, Finishing: move.State != index.MoveCopying}
				v.mu.Unlock()
				v.startMover()
			} else if filepath.Clean(move.Destination) == filepath.Clean(path) {
				v.wg.Add(1)
				go v.finishMove(move)
			}
		}
		if fresh {
			v.wg.Add(1)
			go v.learnCopies()
			args := map[string]any{"found": found}
			if elsewhere != nil && elsewhere.Machine != "" && elsewhere.Machine != s.cfg.Machine {
				args["machine"], args["at"] = elsewhere.Machine, elsewhere.At
			}
			v.activity("vaultOpened", 0, 0, args)
		}
	}
	return info, prob
}

// openMissing opens a vault whose folder can't be reached, from this
// computer's index: the library shows, read-only, and the vault is looked
// for every few seconds.
func (s *Service) openMissing(ctx context.Context, path, id string) (VaultInfo, *domain.Problem) {
	db, err := index.Open(s.indexFor(id))
	if err != nil {
		p := domain.NewProblem(domain.CodeVaultMissing, domain.ScopeVault,
			fmt.Sprintf("StarVault can't find your vault at %s. If it's on a drive, connect it.", path), err.Error())
		p.Actions = []string{"tryAgain", "chooseAnother"}
		return VaultInfo{}, p
	}
	if _, err := db.ClearOperations(ctx); err != nil {
		db.Close()
		return VaultInfo{}, domain.Internal(err)
	}
	return s.start(ctx, path, vaultFile{ID: id}, db, nil, modeMissing, "")
}

// QuitGap is a time StarVault wasn't running, so updates were paused.
type QuitGap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// notePausedWhileQuit records in Activity that updates stopped while
// StarVault wasn't running, if it missed at least one hourly check.
func notePausedWhileQuit(ctx context.Context, db *index.DB, now time.Time, every time.Duration) *QuitGap {
	last, _ := db.Meta(ctx, "last_running_at")
	t, err := time.Parse(time.RFC3339, last)
	if err != nil || now.Sub(t) < 2*every {
		return nil
	}
	_, _ = db.AddActivity(ctx, "pausedWhileQuit", 0, 0, map[string]any{"from": t.UTC(), "to": now.UTC()}, now)
	return &QuitGap{From: t.UTC(), To: now.UTC()}
}

// start makes a vault the open one and starts its reconciler.
func (s *Service) start(ctx context.Context, path string, vf vaultFile, db *index.DB, lock *vaultLock, mode, holder string) (VaultInfo, *domain.Problem) {
	git, err := s.cfg.NewGit(path)
	if err != nil {
		db.Close()
		var p *domain.Problem
		if errors.As(err, &p) {
			return VaultInfo{}, p
		}
		return VaultInfo{}, domain.NewProblem(domain.CodeGitMissing, domain.ScopeVault, "StarVault couldn't start its git.", err.Error())
	}
	vctx, cancel := context.WithCancel(context.Background())
	now := s.cfg.Now()
	v := &openVault{s: s, path: path, id: vf.ID, file: vf, db: db, git: git, disk: s.cfg.NewDisk(path),
		ctx: vctx, cancel: cancel, wake: make(chan struct{}, 1),
		conc:     newAIMD(s.cfg.Workers, s.cfg.MaxWorkers, s.cfg.AIMDStep, now),
		listings: map[int64]*ListingState{}, listing: map[int64]bool{}, listAt: map[int64]time.Time{},
		allotted: map[int64]int{}, sourceProblems: map[int64]*domain.Problem{},
		suspectNoted: map[int64]time.Time{}, active: map[int64]*job{}, probing: map[int64]bool{}, locked: map[int64]bool{},
		requested: map[int64]bool{}, diskNeed: map[int64]int64{},
		lock: lock, mode: mode, holder: holder, modeCheck: now}
	v.applyAdvanced(vf)
	if st := s.readSettings(); now.Before(st.PausedUntil) {
		v.pausedUntil = st.PausedUntil
	}
	s.mu.Lock()
	if s.v != nil || s.closed {
		s.mu.Unlock()
		cancel()
		db.Close()
		return VaultInfo{}, domain.NewProblem(domain.CodeVaultExists, domain.ScopeVault, "A vault is already open.", "")
	}
	s.v = v
	s.mu.Unlock()

	srcs, _ := db.Sources(ctx)
	for _, src := range srcs {
		if src.Kind == domain.SourceStars && src.CompleteListings == 0 {
			v.listings[src.ID] = &ListingState{SourceID: src.ID, Login: src.Login, PagesTotal: src.Pages}
		}
	}
	s.log.Info("vault open", "mode", mode, "git", git.Version(), "sources", len(srcs))
	v.wg.Add(1)
	go v.run()
	rev, _ := db.Revision(ctx)
	s.changed(rev)
	return s.VaultInfo(ctx)
}

// VaultInfo describes the open vault.
func (s *Service) VaultInfo(ctx context.Context) (VaultInfo, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return VaultInfo{}, prob
	}
	srcs, err := v.db.Sources(ctx)
	if err != nil {
		return VaultInfo{}, domain.Internal(err)
	}
	if srcs == nil {
		srcs = []index.Source{}
	}
	used, err := v.db.VaultBytes(ctx)
	if err != nil {
		return VaultInfo{}, domain.Internal(err)
	}
	return VaultInfo{ID: v.id, Path: v.path, Name: filepath.Base(v.path), Sources: srcs, SpaceLimit: v.spaceLimit(), UsedBytes: used, Advanced: v.advanced()}, nil
}

// close stops the vault's work and closes its index.
func (v *openVault) close() error {
	v.cancel()
	v.wg.Wait()
	_ = v.db.SetMeta(context.Background(), "last_running_at", v.s.cfg.Now().UTC().Format(time.RFC3339))
	v.mu.Lock()
	lock := v.lock
	v.lock = nil
	v.mu.Unlock()
	if lock != nil {
		v.snapshot(true)
		lock.release()
	}
	return v.db.Close()
}

// sweepStaging removes downloads that were in progress when StarVault
// stopped (brief lesson 10). Nothing outside staging is touched.
func sweepStaging(vaultPath string) {
	dir := filepath.Join(vaultPath, ".starvault", "staging")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
	_ = os.MkdirAll(dir, 0o755)
}

func writeVaultFile(path string, vf vaultFile) error {
	b, err := json.MarshalIndent(vf, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(path, ".starvault", "vault.json"), b, 0o644)
}

func writeFileAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

const vaultReadme = `This folder is StarVault's own data for this vault.

- vault.json describes the vault.
- staging/ holds downloads in progress. It's emptied when StarVault starts.

Your repos are the ordinary git folders next to this one. They work with
any git tool. Please don't edit the files in this folder by hand.
`
