// Package vault is StarVault's core API: one typed surface for the window,
// the tray and later the CLI (system design §3.4). It owns the open vault
// and its reconciler, which keeps star lists current, downloads new repos
// smallest first, and updates kept repos without ever losing a version.
//
// Every side effect goes through an interface (GitHub, Git, Disk, Opener,
// clock), so tests run the whole flow against fakes.
package vault

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/github"
	"starvault/core/platform"
)

// GitHub is what the vault needs from GitHub's API.
type GitHub interface {
	LookupProfile(ctx context.Context, login string) (domain.Profile, *domain.Problem)
	Stars(ctx context.Context, login string, page int, etag string) (github.StarPage, *domain.Problem)
	RepositoryIf(ctx context.Context, id int64, etag string) (github.RepoLookup, *domain.Problem)
	RepositoryNamed(ctx context.Context, fullName string) (github.RepoLookup, *domain.Problem)
	RateLimit() github.RateLimit
	CheckToken(ctx context.Context, token string) (github.TokenInfo, *domain.Problem)
	SetToken(token string)
	OnTokenRejected(fn func())
}

// Git is what the vault needs from the git engine.
type Git interface {
	// Version and Path say which git this is.
	Version() string
	Path() string
	Clone(ctx context.Context, req gitengine.CloneRequest) (gitengine.CloneResult, error)
	Update(ctx context.Context, req gitengine.UpdateRequest) (gitengine.UpdateResult, error)
	SwitchToUpstream(ctx context.Context, dir, defaultBranch string) (gitengine.FolderResult, error)
	PreserveGone(ctx context.Context, dir, defaultBranch string, now time.Time) ([]gitengine.PreservedRef, error)
	Preserved(ctx context.Context, dir string) ([]gitengine.PreservedRef, error)
	Verify(ctx context.Context, dir string, full bool) (gitengine.VerifyResult, error)
	Repair(ctx context.Context, req gitengine.UpdateRequest, scratch string) (gitengine.UpdateResult, error)
	Maintain(ctx context.Context, dir string) error
	FolderFacts(ctx context.Context, dir string) (head, branch string, at time.Time, lfs bool, submodules int)
	VersionSize(ctx context.Context, dir, commit string) (int64, error)
	OpenVersion(ctx context.Context, dir, ref, commit, path string) error
	OpenedVersions(dir string) ([]gitengine.OpenedVersion, error)
	RelinkVersion(ctx context.Context, dir, path string) error
	ForgetVersion(dir, path string) error
	VersionEdited(ctx context.Context, path, commit string) (bool, error)
	Changes(ctx context.Context, dir string, limit int) (gitengine.FolderChanges, error)
	SubmoduleURLs(ctx context.Context, dir string) []string
}

// Notifier shows system notifications. Failures are logged, never fatal.
type Notifier interface {
	Notify(title, body string) error
}

// Disk guards free space on the vault's volume.
type Disk interface {
	Reserve(bytes int64) (*diskguard.Reservation, error)
	Fits(extra int64, own *diskguard.Reservation) error
	Status() (diskguard.Space, int64, int64, error)
	// SetMargin keeps this many bytes free, or the usual margin for 0.
	SetMargin(bytes int64)
}

// Opener opens folders in other apps.
type Opener interface {
	Openers() []platform.Opener
	Terminals() []platform.Opener
	Open(id, dir string) error
	// Run opens a folder with the user's own command.
	Run(c platform.Command, dir string) error
	Reveal(path string) error
	// Terminal opens a terminal from Terminals, or the usual one for "".
	Terminal(id, dir string) error
}

// Config wires a Service.
type Config struct {
	DataDir string // StarVault's own data folder
	GitHub  GitHub
	// Git is created lazily, because it needs the vault path for safe.directory.
	NewGit  func(vaultPath string) (Git, error)
	NewDisk func(vaultPath string) Disk
	Opener  Opener
	// Notifier is optional; without one, notifications are only logged.
	Notifier Notifier
	// Secrets keeps the GitHub token; in memory unless set, so tests and
	// development builds never touch the system's store.
	Secrets platform.SecretStore
	Now     func() time.Time
	// Workers is how many operations run at once to begin with, and
	// MaxWorkers how many at most; AIMDStep is how often one more is added
	// while nothing is throttled (system design §3.8).
	Workers    int
	MaxWorkers int
	AIMDStep   time.Duration
	// Recheck is how often the reconciler runs a pass even if nothing asks,
	// so a paused queue looks again (disk space, network).
	Recheck time.Duration
	// Coalesce is the longest a change event waits to be batched.
	Coalesce time.Duration
	// The schedules, from domain/tuning.go unless set (tests and the dev
	// timescale shorten them).
	ListEvery    time.Duration
	CheckEvery   time.Duration
	CheckJitter  time.Duration
	ConfirmAfter time.Duration
	ProbeEvery   time.Duration
	// Maintenance: how often each copy is checked, checked fully, and
	// repacked (system design §3.6).
	VerifyEvery     time.Duration
	VerifyFullEvery time.Duration
	RepackEvery     time.Duration
	// RunawayMinBytes is the runaway guard's floor.
	RunawayMinBytes int64
	// OversizeMinBytes is the oversize check's floor: smaller working trees
	// never wait for an OK, whatever the estimate.
	OversizeMinBytes int64
	// DiskWatchEvery is how often free space is checked during an operation.
	DiskWatchEvery time.Duration
	// MoveCopy makes Move vault copy and verify even on the same volume,
	// so tests and the self-test cover the copy (development only).
	MoveCopy bool
	// moveStep, in tests, stops a move at a named step as if StarVault
	// were killed there.
	moveStep func(step string) bool
	// Machine names this computer in the vault lock and in "Opened a vault
	// last used on …"; tests give two Services different names.
	Machine string
	// MissingPoll is how often a missing vault is looked for, LockRetry how
	// often a vault in use elsewhere is tried again, and LockStale how old
	// another computer's heartbeat must be before its lock is ignored.
	MissingPoll time.Duration
	LockRetry   time.Duration
	LockStale   time.Duration
	// RemovedKeep is how long ordinary removed repos stay in Removed before
	// they go to the Trash, which Trash does (platform.Trash unless set).
	RemovedKeep time.Duration
	Trash       func(path string) error
	// NotifyDelay is how long notifications wait to be combined.
	NotifyDelay time.Duration
	// Log gets StarVault's log lines (core/applog); none are written unless
	// it's set. LogTail returns its last lines, for the diagnostics.
	Log     *slog.Logger
	LogTail func(lines int) []string
	// Version is StarVault's own, for the diagnostics.
	Version string
}

// Service is the Vault API. Its methods are safe for concurrent use.
type Service struct {
	cfg Config
	log *slog.Logger

	settingsMu sync.Mutex

	mu     sync.Mutex
	v      *openVault // nil until a vault is created or opened
	subs   []func(Event)
	ests   map[string]*estimate
	looked map[string]lookedUp // by lower-case full name
	closed bool
	// token is what's known about the GitHub token; nil without one.
	// tokenLoaded is closed once the stored one was read (LoadToken).
	token       *tokenRecord
	tokenLoaded chan struct{}
	tokenSince  time.Time

	events  chan Event
	notices chan notice
	done    chan struct{}
	// instance tells this Service's vault lock from any other's, even in
	// the same process.
	instance string
}

// New returns a Service with no vault open.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Workers <= 0 {
		cfg.Workers = domain.StartWorkers
	}
	if cfg.MaxWorkers <= 0 {
		cfg.MaxWorkers = max(cfg.Workers, domain.MaxWorkers)
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&cfg.AIMDStep, domain.AIMDStep)
	def(&cfg.Recheck, 30*time.Second)
	def(&cfg.Coalesce, 100*time.Millisecond)
	def(&cfg.ListEvery, domain.ListEvery)
	def(&cfg.CheckEvery, domain.CheckEvery)
	def(&cfg.CheckJitter, domain.CheckJitter)
	def(&cfg.ConfirmAfter, domain.GoneConfirmAfter)
	def(&cfg.ProbeEvery, domain.GoneProbeEvery)
	def(&cfg.VerifyEvery, domain.VerifyEvery)
	def(&cfg.VerifyFullEvery, domain.VerifyFullEvery)
	def(&cfg.RepackEvery, domain.RepackEvery)
	def(&cfg.NotifyDelay, 2*time.Second)
	def(&cfg.DiskWatchEvery, domain.DiskWatchEvery)
	def(&cfg.RemovedKeep, domain.RemovedKeep)
	def(&cfg.MissingPoll, domain.MissingPoll)
	def(&cfg.LockRetry, domain.LockRetry)
	def(&cfg.LockStale, domain.LockStaleAfter)
	if cfg.Machine == "" {
		cfg.Machine = machineName()
	}
	if cfg.Secrets == nil {
		cfg.Secrets = &platform.MemorySecret{}
	}
	if cfg.Trash == nil {
		cfg.Trash = platform.Trash
	}
	if cfg.RunawayMinBytes <= 0 {
		cfg.RunawayMinBytes = domain.RunawayMinBytes
	}
	if cfg.OversizeMinBytes <= 0 {
		cfg.OversizeMinBytes = domain.OversizeMinBytes
	}
	if cfg.NewDisk == nil {
		cfg.NewDisk = func(p string) Disk { return diskguard.New(p) }
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	s := &Service{cfg: cfg, log: cfg.Log, ests: map[string]*estimate{}, looked: map[string]lookedUp{}, events: make(chan Event, 256), done: make(chan struct{}),
		notices: make(chan notice, 64), instance: newInstance()}
	go s.dispatch()
	go s.notifier()
	return s
}

// Event is pushed to subscribers. Exactly one field is set.
type Event struct {
	Change   *Change   `json:"change,omitempty"`
	Progress *Progress `json:"progress,omitempty"`
}

// Change says the index moved to a new revision. The UI re-queries the
// visible rows and the selected repo (system design §3.4).
type Change struct {
	Revision int64   `json:"revision"`
	RepoIDs  []int64 `json:"repoIds"`
	// Estimate is set when a welcome-screen estimate changed.
	Estimate string `json:"estimate,omitempty"`
}

// Progress is one download's progress. It's ephemeral: never stored.
type Progress struct {
	RepoID  int64   `json:"repoId"`
	Phase   string  `json:"phase"`
	Percent float64 `json:"percent"`
	Bytes   int64   `json:"bytes"`
}

// Subscribe registers fn for events. fn runs on one dispatcher goroutine
// and must not block for long.
func (s *Service) Subscribe(fn func(Event)) {
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
}

func (s *Service) emit(e Event) {
	if e.Progress != nil {
		// Progress is ephemeral: drop it rather than wait if the UI is behind.
		select {
		case s.events <- e:
		default:
		}
		return
	}
	select {
	case s.events <- e:
	case <-s.done:
	}
}

// dispatch delivers events, batching changes into at most one per
// Coalesce interval.
func (s *Service) dispatch() {
	t := time.NewTicker(s.cfg.Coalesce)
	defer t.Stop()
	var pending *Change
	ids := map[int64]bool{}
	send := func(e Event) {
		s.mu.Lock()
		subs := append([]func(Event){}, s.subs...)
		s.mu.Unlock()
		for _, fn := range subs {
			fn(e)
		}
	}
	for {
		select {
		case <-s.done:
			return
		case e := <-s.events:
			if e.Change != nil {
				if pending == nil {
					pending = &Change{}
				}
				if e.Change.Revision > pending.Revision {
					pending.Revision = e.Change.Revision
				}
				if e.Change.Estimate != "" {
					pending.Estimate = e.Change.Estimate
				}
				for _, id := range e.Change.RepoIDs {
					ids[id] = true
				}
				continue
			}
			send(e)
		case <-t.C:
			if pending == nil {
				continue
			}
			pending.RepoIDs = make([]int64, 0, len(ids))
			for id := range ids {
				pending.RepoIDs = append(pending.RepoIDs, id)
			}
			send(Event{Change: pending})
			pending, ids = nil, map[int64]bool{}
		}
	}
}

// changed reports a new revision.
func (s *Service) changed(rev int64, ids ...int64) {
	s.emit(Event{Change: &Change{Revision: rev, RepoIDs: ids}})
}

// Close stops all work and closes the vault. Downloads in flight are
// abandoned cleanly; their staging folders are swept at next launch.
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	v := s.v
	s.v = nil
	for _, e := range s.ests {
		e.cancel()
	}
	s.mu.Unlock()
	var err error
	if v != nil {
		err = v.close()
	}
	s.log.Info("closed")
	close(s.done)
	return err
}

// vault returns the open vault, or a problem if there's none.
func (s *Service) vault() (*openVault, *domain.Problem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.v == nil {
		return nil, domain.NewProblem(domain.CodeNoVault, domain.ScopeVault, "No vault is open yet.", "")
	}
	return s.v, nil
}

// HasVault reports whether a vault is open.
func (s *Service) HasVault() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.v != nil
}

// indexFor is where a vault's index lives: on the local disk, keyed by
// vault id, even when the vault is on an external drive (ADR-004).
func (s *Service) indexFor(id string) string {
	return filepath.Join(s.cfg.DataDir, "vaults", id, "index.db")
}
