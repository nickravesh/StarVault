package domain

// Policy is the history policy's decision for one repo.
type Policy struct {
	History History
	Hold    Hold
}

// ClassifyHistory applies the history policy (ADR-009) to GitHub's `size`
// estimate in KB: full history up to 1 GB, current version only up to 8 GB,
// and anything larger waits for the user's OK.
//
// A size of 0 is normal for tiny or brand-new repos and gets full history.
func ClassifyHistory(sizeKB int64) Policy {
	switch {
	case sizeKB <= FullHistoryMaxKB:
		return Policy{History: HistoryFull}
	case sizeKB <= CurrentOnlyMaxKB:
		return Policy{History: HistoryCurrent}
	default:
		return Policy{History: HistoryCurrent, Hold: HoldSize}
	}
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
func (b *SpaceBreakdown) Add(sizeKB int64) {
	b.Repos++
	p := ClassifyHistory(sizeKB)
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
