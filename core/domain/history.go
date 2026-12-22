package domain

// Policy is the history policy's decision for one repo.
type Policy struct {
	History History
	Hold    Hold
}

// HistoryLimits are the sizes at which the history policy changes its
// answer, in GitHub's KB. The zero value means the defaults (ADR-009).
type HistoryLimits struct {
	// FullMaxKB is the largest repo that gets full history, and AskAboveKB
	// the largest that downloads without asking.
	FullMaxKB  int64 `json:"fullHistoryMaxKb"`
	AskAboveKB int64 `json:"currentOnlyMaxKb"`
	// AlwaysFull never settles for the current version only: anything up to
	// AskAboveKB gets full history.
	AlwaysFull bool `json:"alwaysFull,omitempty"`
}

// DefaultHistoryLimits are the limits of a new vault.
func DefaultHistoryLimits() HistoryLimits {
	return HistoryLimits{FullMaxKB: FullHistoryMaxKB, AskAboveKB: CurrentOnlyMaxKB}
}

// OrDefault fills in what isn't set.
func (l HistoryLimits) OrDefault() HistoryLimits {
	if l.AskAboveKB <= 0 {
		l.AskAboveKB = CurrentOnlyMaxKB
	}
	if l.FullMaxKB <= 0 {
		l.FullMaxKB = min(FullHistoryMaxKB, l.AskAboveKB)
	}
	return l
}

// Classify applies the history policy (ADR-009) to GitHub's `size` estimate
// in KB: full history up to FullMaxKB, current version only up to
// AskAboveKB, and anything larger waits for the user's OK. index.Repolicy
// says the same in SQL.
//
// A size of 0 is normal for tiny or brand-new repos and gets full history.
func (l HistoryLimits) Classify(sizeKB int64) Policy {
	l = l.OrDefault()
	p := Policy{History: HistoryCurrent}
	if l.AlwaysFull || sizeKB <= l.FullMaxKB {
		p.History = HistoryFull
	}
	if sizeKB > l.AskAboveKB {
		p.Hold = HoldSize
	}
	return p
}

// EstimateDiskBytes estimates the space a repo will use on disk once kept
// with the given history (assumption S4).
func EstimateDiskBytes(sizeKB int64, h History) int64 {
	if sizeKB < 0 {
		sizeKB = 0
	}
	f := FullDiskFactor
	if h == HistoryCurrent {
		f = CurrentDiskFactor
	}
	return int64(float64(sizeKB*1024) * f)
}

// SpaceBreakdown is the first-run estimate shown before anything downloads
// (spec §3.1).
type SpaceBreakdown struct {
	Repos        int   `json:"repos"`
	FullCount    int   `json:"fullCount"`
	CurrentCount int   `json:"currentCount"`
	HeldCount    int   `json:"heldCount"`
	TotalBytes   int64 `json:"totalBytes"` // what will download without asking
	SavedBytes   int64 `json:"savedBytes"` // saved by keeping current version only
	HeldBytes    int64 `json:"heldBytes"`  // what the held repos would need
}

// Add counts one repo of the given GitHub size into the breakdown.
func (b *SpaceBreakdown) Add(sizeKB int64, l HistoryLimits) {
	b.Repos++
	p := l.Classify(sizeKB)
	switch {
	case p.Hold != HoldNone:
		b.HeldCount++
		b.HeldBytes += EstimateDiskBytes(sizeKB, HistoryFull)
	case p.History == HistoryCurrent:
		b.CurrentCount++
		cur := EstimateDiskBytes(sizeKB, HistoryCurrent)
		b.TotalBytes += cur
		b.SavedBytes += EstimateDiskBytes(sizeKB, HistoryFull) - cur
	default:
		b.FullCount++
		b.TotalBytes += EstimateDiskBytes(sizeKB, HistoryFull)
	}
}
