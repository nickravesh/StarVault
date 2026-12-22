package index

import (
	"time"

	"starvault/core/domain"
)

// heldSQL mirrors domain.StatusFacts.Held for the repos table aliased as r:
// the allowable holds are those domain.Hold.Allowable names.
const heldSQL = `(r.hold <> '' AND (r.hold NOT IN ('size', 'oversized', 'runaway', 'spaceLimit') OR r.allowed = ''))`

// statusSQL is the SQL mirror of domain.DeriveStatus, for the repos table
// aliased as r. Its one parameter is the "Can't update" cutoff time
// (now - domain.CantUpdateAfter). TestStatusSQLMatchesDerive checks the two
// agree on every combination of facts.
const statusSQL = `(CASE
  WHEN r.upstream IN ('gone', 'blocked') THEN 'gone'
  WHEN r.damaged > 0 THEN 'cantUpdate'
  WHEN r.problem_code <> '' AND r.problem_since IS NOT NULL AND r.problem_since < ? THEN 'cantUpdate'
  WHEN ` + heldSQL + ` THEN 'needsOK'
  WHEN r.last_updated_at IS NULL OR EXISTS (SELECT 1 FROM operations o WHERE o.repo_id = r.id) THEN 'updating'
  ELSE 'safe'
END)`

func cantUpdateCutoff(now time.Time) any {
	return ts(now.Add(-domain.CantUpdateAfter))
}

// statusRank orders statuses for sorting: things needing attention first.
const statusRankSQL = `(CASE %s
  WHEN 'needsOK' THEN 0 WHEN 'cantUpdate' THEN 1 WHEN 'gone' THEN 2 WHEN 'updating' THEN 3 ELSE 4 END)`
