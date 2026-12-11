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

	// DownloadWorkers is the fixed number of concurrent downloads in phase 1.
	// Adaptive concurrency (4 to 8) arrives in phase 2 (system design §3.8, G10).
	DownloadWorkers = 4

	// StarsPerPage is GitHub's maximum page size for star lists (G2).
	StarsPerPage = 100

	// TokenOfferStars is the star count above which the optional GitHub token
	// is offered (ADR-008, G5).
	TokenOfferStars = 1500
)
