package domain

import (
	"testing"
	"time"
)

func TestDeriveStatus(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-2 * time.Hour)
	old := now.Add(-25 * time.Hour)

	cases := []struct {
		name string
		f    StatusFacts
		want Status
	}{
		{"new repo, nothing yet", StatusFacts{Upstream: UpstreamPresent}, StatusUpdating},
		{"copy, idle", StatusFacts{Upstream: UpstreamPresent, HasCopy: true}, StatusSafe},
		{"copy, updating", StatusFacts{Upstream: UpstreamPresent, HasCopy: true, Busy: true}, StatusUpdating},
		{"unknown upstream with copy is still safe", StatusFacts{Upstream: UpstreamUnknown, HasCopy: true}, StatusSafe},
		{"gone beats everything", StatusFacts{Upstream: UpstreamGone, HasCopy: true, Busy: true, Hold: HoldSize, ProblemCode: CodeGitFailed, ProblemSince: old}, StatusGone},
		{"blocked is gone", StatusFacts{Upstream: UpstreamBlocked, HasCopy: true}, StatusGone},
		{"gone without a copy", StatusFacts{Upstream: UpstreamGone}, StatusGone},
		{"recent problem doesn't show", StatusFacts{Upstream: UpstreamPresent, HasCopy: true, ProblemCode: CodeGitFailed, ProblemSince: recent}, StatusSafe},
		{"recent problem, no copy yet", StatusFacts{Upstream: UpstreamPresent, ProblemCode: CodeGitFailed, ProblemSince: recent}, StatusUpdating},
		{"problem over 24h", StatusFacts{Upstream: UpstreamPresent, HasCopy: true, ProblemCode: CodeGitFailed, ProblemSince: old}, StatusCantUpdate},
		{"problem exactly 24h is not yet", StatusFacts{Upstream: UpstreamPresent, HasCopy: true, ProblemCode: CodeGitFailed, ProblemSince: now.Add(-24 * time.Hour)}, StatusSafe},
		{"problem code without a start time is ignored", StatusFacts{Upstream: UpstreamPresent, HasCopy: true, ProblemCode: CodeGitFailed}, StatusSafe},
		{"can't update beats held", StatusFacts{Upstream: UpstreamPresent, Hold: HoldSize, ProblemCode: CodeGitFailed, ProblemSince: old}, StatusCantUpdate},
		{"held for size", StatusFacts{Upstream: UpstreamPresent, Hold: HoldSize}, StatusNeedsOK},
		{"held for size, allowed", StatusFacts{Upstream: UpstreamPresent, Hold: HoldSize, Allowed: HistoryCurrent}, StatusUpdating},
		{"held for size, allowed, copied", StatusFacts{Upstream: UpstreamPresent, Hold: HoldSize, Allowed: HistoryFull, HasCopy: true}, StatusSafe},
		{"runaway, allowed", StatusFacts{Upstream: UpstreamPresent, Hold: HoldRunaway, Allowed: HistoryFull, HasCopy: true}, StatusSafe},
		{"disk hold can't be allowed away", StatusFacts{Upstream: UpstreamPresent, Hold: HoldDisk, Allowed: HistoryFull}, StatusNeedsOK},
		{"space limit hold", StatusFacts{Upstream: UpstreamPresent, Hold: HoldSpaceLimit}, StatusNeedsOK},
		{"held beats busy", StatusFacts{Upstream: UpstreamPresent, Hold: HoldDisk, Busy: true}, StatusNeedsOK},
	}
	for _, c := range cases {
		if got := DeriveStatus(c.f, now); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestClassify(t *testing.T) {
	def, always := HistoryLimits{}, HistoryLimits{AlwaysFull: true}
	small := HistoryLimits{FullMaxKB: 100, AskAboveKB: 200}
	cases := []struct {
		l    HistoryLimits
		kb   int64
		want Policy
	}{
		{def, 0, Policy{HistoryFull, HoldNone}},
		{def, 12_000, Policy{HistoryFull, HoldNone}},
		{def, FullHistoryMaxKB, Policy{HistoryFull, HoldNone}},
		{def, FullHistoryMaxKB + 1, Policy{HistoryCurrent, HoldNone}},
		{def, CurrentOnlyMaxKB, Policy{HistoryCurrent, HoldNone}},
		{def, CurrentOnlyMaxKB + 1, Policy{HistoryCurrent, HoldSize}},
		{DefaultHistoryLimits(), CurrentOnlyMaxKB + 1, Policy{HistoryCurrent, HoldSize}},
		{always, CurrentOnlyMaxKB, Policy{HistoryFull, HoldNone}},
		{always, CurrentOnlyMaxKB + 1, Policy{HistoryFull, HoldSize}},
		{small, 100, Policy{HistoryFull, HoldNone}},
		{small, 101, Policy{HistoryCurrent, HoldNone}},
		{small, 201, Policy{HistoryCurrent, HoldSize}},
		// Only one set: the other never contradicts it.
		{HistoryLimits{AskAboveKB: 50}, 51, Policy{HistoryCurrent, HoldSize}},
	}
	for _, c := range cases {
		if got := c.l.Classify(c.kb); got != c.want {
			t.Errorf("%+v.Classify(%d) = %+v, want %+v", c.l, c.kb, got, c.want)
		}
	}
}

func TestSpaceBreakdown(t *testing.T) {
	var b SpaceBreakdown
	b.Add(1000, HistoryLimits{})               // full: 2 MB
	b.Add(2<<20, HistoryLimits{})              // 2 GB current: 1.2 GB kept, 2.8 GB saved
	b.Add(CurrentOnlyMaxKB*2, HistoryLimits{}) // held
	if b.Repos != 3 || b.FullCount != 1 || b.CurrentCount != 1 || b.HeldCount != 1 {
		t.Fatalf("counts wrong: %+v", b)
	}
	wantTotal := EstimateDiskBytes(1000, HistoryFull) + EstimateDiskBytes(2<<20, HistoryCurrent)
	if b.TotalBytes != wantTotal {
		t.Errorf("total = %d, want %d", b.TotalBytes, wantTotal)
	}
	if b.SavedBytes <= 0 || b.HeldBytes <= 0 {
		t.Errorf("saved and held must be positive: %+v", b)
	}
}

func TestCleanDetail(t *testing.T) {
	got := CleanDetail("  fatal: \x1b[31mbad\x1b[0m thing\r\nnext\x07 ")
	if got != "fatal: [31mbad[0m thing\nnext" {
		t.Errorf("got %q", got)
	}
}
