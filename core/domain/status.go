package domain

import "time"

// Status is the one word the UI shows for a repo. It's derived from facts by
// DeriveStatus and never stored (ADR-010).
type Status string

const (
	StatusGone       Status = "gone"       // "Gone from GitHub"
	StatusCantUpdate Status = "cantUpdate" // "Can't update"
	StatusNeedsOK    Status = "needsOK"    // "Needs your OK"
	StatusUpdating   Status = "updating"   // "Updating"
	StatusSafe       Status = "safe"       // "Safe"
)

// AllStatuses lists every status in the order DeriveStatus checks them.
var AllStatuses = []Status{StatusGone, StatusCantUpdate, StatusNeedsOK, StatusUpdating, StatusSafe}

// StatusFacts are the stored facts a status is derived from.
type StatusFacts struct {
	Upstream Upstream
	// ProblemCode is the repo's current problem, or "" if it has none.
	ProblemCode string
	// ProblemSince is when the current problem began. Zero if none.
	ProblemSince time.Time
	Hold         Hold
	// Allowed is set when the user has allowed a held repo, with the
	// history they chose. Empty if not allowed.
	Allowed History
	// HasCopy reports whether a copy exists in the vault.
	HasCopy bool
	// Busy reports whether an operation for the repo is running or queued.
	Busy bool
	// Damaged reports whether the copy has damaged objects GitHub couldn't
	// replace.
	Damaged bool
}

// Held reports whether the repo is waiting for the user's OK. An allowable
// hold (size, oversized, runaway, the space limit) ends when the user allows
// the repo; a disk hold ends only when there's room again.
func (f StatusFacts) Held() bool {
	switch {
	case f.Hold == HoldNone:
		return false
	case f.Hold.Allowable():
		return f.Allowed == ""
	default:
		return true
	}
}

// DeriveStatus computes a repo's status from its facts. The first matching
// rule wins (system design §2, "Status words"). index.StatusSQL mirrors this
// function, and both are tested against the same table.
func DeriveStatus(f StatusFacts, now time.Time) Status {
	switch {
	case f.Upstream == UpstreamGone || f.Upstream == UpstreamBlocked:
		return StatusGone
	case f.Damaged:
		// Never Safe: it needs a person, like any repo that can't update.
		return StatusCantUpdate
	case f.ProblemCode != "" && !f.ProblemSince.IsZero() && now.Sub(f.ProblemSince) > CantUpdateAfter:
		return StatusCantUpdate
	case f.Held():
		return StatusNeedsOK
	case f.Busy || !f.HasCopy:
		return StatusUpdating
	default:
		return StatusSafe
	}
}
