package domain

import "time"

// Every number that depends on an untested assumption lives in this file, so
// that verifying an assumption later changes a constant, not the design. The
// assumption ids refer to docs/redesign/assumptions.md.

const (
	// FullHistoryMaxKB is the largest GitHub `size` that gets full history
	// automatically (ADR-009, assumption S1).
	FullHistoryMaxKB int64 = 1 << 20 // 1 GB in KB

	// CurrentOnlyMaxKB is the largest GitHub `size` that gets "current version
	// only" automatically. Anything larger waits for the user's OK (ADR-009, S1).
	CurrentOnlyMaxKB int64 = 8 << 20 // 8 GB in KB

	// FullDiskFactor and CurrentDiskFactor turn GitHub's `size` into an
	// on-disk estimate: history plus checked-out files (S3, S4).
	FullDiskFactor    = 2.0
	CurrentDiskFactor = 0.6

	// ReserveFactor is how much of an estimate is reserved against the disk
	// margin before a download starts (system design §3.7, S3).
	ReserveFactor = 1.5

	// Disk margin: keep max(MarginMinBytes, MarginFraction of the volume)
	// free, capped at MarginMaxBytes (system design §3.7).
	MarginMinBytes int64 = 10 << 30
	MarginMaxBytes int64 = 50 << 30
	MarginFraction       = 0.05

	// CantUpdateAfter is how long a repo's problem must last before its
	// status becomes "Can't update" (ADR-010).
	CantUpdateAfter = 24 * time.Hour

	// StartWorkers and MaxWorkers bound adaptive concurrency: start at 4,
	// add one every AIMDStep without a throttle signal, halve on one
	// (system design §3.8, G10).
	StartWorkers = 4
	MaxWorkers   = 8
	AIMDStep     = 5 * time.Minute

	// UpdateReserveFraction is how much of a repo's size an update reserves
	// against the disk margin: updates bring only what changed.
	UpdateReserveFraction = 0.1

	// ListEvery is how often each star list is checked (system design §3.2).
	ListEvery = time.Hour

	// CheckEvery is how often every kept repo is checked even if its star
	// list shows no push; CheckJitter spreads the checks (±). Archived repos
	// are checked weekly (G12).
	CheckEvery  = 24 * time.Hour
	CheckJitter = 2 * time.Hour

	// GoneConfirmAfter is how long after a first 404 a second one confirms
	// a repo is gone; GoneProbeEvery is how often a gone repo is looked up
	// again in case it comes back (system design §3.2).
	GoneConfirmAfter = time.Hour
	GoneProbeEvery   = 24 * time.Hour

	// The listing circuit breaker: if at least BreakerMinAbsent repos vanish
	// from one complete listing and they're more than BreakerPercent of the
	// list or more than BreakerMaxAbsent, the listing is suspect and changes
	// nothing (system design §3.2, rule 3).
	BreakerMinAbsent = 5
	BreakerPercent   = 5
	BreakerMaxAbsent = 50

	// ListingReserve is how many API requests a listing leaves unspent each
	// hour, for lookups by id.
	ListingReserve = 5

	// RunawayMinBytes and RunawayWindow: a repo whose preserved versions grow
	// by more than max(RunawayMinBytes, its size) within RunawayWindow is
	// held (system design §3.7).
	RunawayMinBytes int64 = 1 << 30
	RunawayWindow         = 24 * time.Hour

	// StarsPerPage is GitHub's maximum page size for star lists (G2).
	StarsPerPage = 100

	// TokenOfferStars is the star count above which the optional GitHub token
	// is offered (ADR-008, G5).
	TokenOfferStars = 1500
	// TokenExpiresSoon is how long before its expiry a token is mentioned.
	TokenExpiresSoon = 7 * 24 * time.Hour

	// OversizeFactor: a download whose files turn out more than this many
	// times its estimate stops and waits for the user's OK (system design
	// §3.7, S3). Working trees under OversizeMinBytes never wait.
	OversizeFactor         = 4.0
	OversizeMinBytes int64 = 1 << 30

	// SpaceLimitOfferFraction: the welcome screen offers a space limit when
	// the estimate is more than this share of free space (spec §3.1).
	SpaceLimitOfferFraction = 0.25

	// DiskWatchEvery is how often free space is checked while an operation
	// runs (system design §3.7).
	DiskWatchEvery = 2 * time.Second

	// SnapshotEvery is how often the vault's copy of the index is written
	// (and always on quit), so another computer can rebuild it.
	SnapshotEvery = 24 * time.Hour
	// RemovedKeep is how long a removed repo stays in the vault's Removed
	// area before it goes to the system Trash (system design §3.9).
	RemovedKeep = 30 * 24 * time.Hour

	// VerifyEvery is how often each copy's connectivity is checked; every
	// VerifyFullEvery the check is a full one. RepackEvery is how often a
	// copy is repacked (system design §3.6). Each varies by a tenth.
	VerifyEvery     = 30 * 24 * time.Hour
	VerifyFullEvery = 90 * 24 * time.Hour
	RepackEvery     = 7 * 24 * time.Hour

	// LockStaleAfter: the vault lock's heartbeat is written every slow pass.
	// Where the filesystem has no OS lock, or the holder is another
	// computer, one older than this counts as abandoned (system design §3.9).
	LockStaleAfter = 5 * time.Minute

	// MissingPoll is how often a missing vault is looked for (spec §4).
	MissingPoll = 5 * time.Second
	// LockRetry is how often a vault in use by another computer is tried
	// again (system design §3.9).
	LockRetry = time.Minute
)

// RetryBackoff is how long a failed repo waits before its next attempt:
// 1 minute doubling-ish to 6 hours (system design §3.8). Past
// CantUpdateAfter, it's retried once a day.
var RetryBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour}

// BreakerTrips reports whether absent repos out of members make a listing
// suspect.
func BreakerTrips(absent, members int) bool {
	return absent >= BreakerMinAbsent && (absent*100 > members*BreakerPercent || absent > BreakerMaxAbsent)
}
