package vault

import (
	"context"
	"log/slog"
	"time"

	"starvault/core/domain"
)

// What the log says about work (system design §6): repos and sources by
// id, never by name, and one line for each piece of work once it's over.

// How a piece of work ended.
const (
	outcomeDone      = "done"
	outcomeFailed    = "failed"
	outcomeCancelled = "cancelled" // by the user, or StarVault is quitting
	outcomePostponed = "postponed" // offline, no room, or the vault went away
	outcomeHeld      = "held"      // now waits for the user's OK, or for room
)

// logOp writes the line for one piece of work.
func (v *openVault) logOp(kind string, repoID int64, j *job, since time.Time) {
	v.mu.Lock()
	outcome, prob := j.outcome, j.problem
	v.mu.Unlock()
	if outcome == "" {
		outcome = outcomeDone
	}
	attrs := []slog.Attr{
		slog.String("kind", kind), slog.Int64("repo", repoID), slog.String("outcome", outcome),
		slog.Int64("ms", time.Since(since).Milliseconds()), slog.Int64("bytes", j.bytes.Load()),
	}
	level := slog.LevelInfo
	if prob != nil {
		attrs = append(attrs, problemAttrs(prob)...)
		if outcome == outcomeFailed {
			level = slog.LevelWarn
		}
	}
	v.s.log.LogAttrs(context.Background(), level, "operation", attrs...)
}

func problemAttrs(p *domain.Problem) []slog.Attr {
	attrs := []slog.Attr{slog.String("problem", p.Code)}
	if p.Detail != "" {
		attrs = append(attrs, slog.String("detail", p.Detail))
	}
	return attrs
}

// ended records how a repo's running work turned out, for its log line.
func (v *openVault) ended(repoID int64, outcome string, p *domain.Problem) {
	v.mu.Lock()
	if j, ok := v.active[repoID]; ok {
		j.outcome, j.problem = outcome, p
	}
	v.mu.Unlock()
}

// logProblem writes a problem that isn't one operation's.
func (s *Service) logProblem(msg string, p *domain.Problem, more ...slog.Attr) {
	s.log.LogAttrs(context.Background(), slog.LevelWarn, msg, append(problemAttrs(p), more...)...)
}

// received says how much a download brought when git was too quick to say:
// what it takes on disk.
func (v *openVault) received(repoID, size int64) {
	v.mu.Lock()
	j := v.active[repoID]
	v.mu.Unlock()
	if j != nil {
		j.bytes.CompareAndSwap(0, size)
	}
}
