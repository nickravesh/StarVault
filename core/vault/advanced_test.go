//go:build !production

package vault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/platform"
)

// Raising the size to ask above lets a waiting repo download, with the
// history the new limits give; copies keep theirs (spec §2, Advanced).
func TestLimitsApplyToWaitingRepos(t *testing.T) {
	w := newWorld(t, 4, map[int]int64{2: 2 << 20, 3: 20 << 20}) // #2: 2 GB → current only; #3: 20 GB → held
	s := w.service(t)
	w.keepAll(t, s, 3)
	info, _ := s.VaultInfo(ctx)
	if want := (Advanced{Limits: domain.DefaultHistoryLimits()}); info.Advanced != want {
		t.Errorf("a new vault's settings: %+v", info.Advanced)
	}

	full, ask, yes := int64(4<<20), int64(3<<20), true
	if _, prob := s.SetAdvanced(ctx, AdvancedPatch{FullMaxKB: &full, AskAboveKB: &ask}); prob == nil || prob.Code != domain.CodeInvalidSetting {
		t.Errorf("limits that contradict each other: %v", prob)
	}
	zero := int64(0)
	if _, prob := s.SetAdvanced(ctx, AdvancedPatch{AskAboveKB: &zero}); prob == nil {
		t.Error("a limit of 0 was accepted")
	}
	if got := repoNamed(t, s, "owner0/repo3"); got.Status != domain.StatusNeedsOK {
		t.Fatalf("a refused change did something: %s", got.Status)
	}

	ask = 30 << 20
	a, prob := s.SetAdvanced(ctx, AdvancedPatch{AskAboveKB: &ask, AlwaysFull: &yes})
	if prob != nil || a.Limits.AskAboveKB != ask || !a.Limits.AlwaysFull || a.Limits.FullMaxKB != domain.FullHistoryMaxKB {
		t.Fatalf("%+v %v", a, prob)
	}
	waitFor(t, "the waiting repo safe", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 4 })
	if rv := repoNamed(t, s, "owner0/repo3"); rv.History != domain.HistoryFull || rv.Hold != "" {
		t.Errorf("downloaded with %s history, hold %q", rv.History, rv.Hold)
	}
	if rv := repoNamed(t, s, "owner2/repo2"); rv.History != domain.HistoryCurrent {
		t.Errorf("a copy's history changed to %s", rv.History)
	}

	// The settings go with the vault.
	s.Close()
	s = w.service(t)
	if info, prob := s.OpenLastVault(ctx); prob != nil || info.Advanced != a {
		t.Errorf("reopened with %+v, %v", info.Advanced, prob)
	}
}

func TestDiskMarginSetting(t *testing.T) {
	w := newWorld(t, 3, nil)
	w.free.Store(20 * gb) // under the usual margin of 50 GB
	s := w.service(t)
	s.LookupProfile(ctx, "maya-dev")
	if _, prob := s.CreateVault(ctx, w.vaultDir, "maya-dev"); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "paused by the margin", 10*time.Second, func() bool {
		sum, _ := s.Summary(ctx)
		return sum.Problem != nil && sum.Problem.Code == domain.CodeDiskMargin
	})
	for _, n := range []int64{-1, 1, 60 * gb} {
		if _, prob := s.SetAdvanced(ctx, AdvancedPatch{DiskMargin: &n}); prob == nil {
			t.Errorf("a margin of %d was accepted", n)
		}
	}
	n := 5 * gb
	if a, prob := s.SetAdvanced(ctx, AdvancedPatch{DiskMargin: &n}); prob != nil || a.DiskMargin != n {
		t.Fatalf("%+v %v", a, prob)
	}
	waitFor(t, "all safe with a smaller margin", 20*time.Second, func() bool { return counts(t, s).ByStatus[domain.StatusSafe] == 3 })
	if sum, _ := s.Summary(ctx); sum.Problem != nil {
		t.Errorf("still says %v", sum.Problem)
	}
	n = 0
	s.SetAdvanced(ctx, AdvancedPatch{DiskMargin: &n})
	v, _ := s.vault()
	if _, margin, _, _ := v.disk.Status(); margin != 50*gb {
		t.Errorf("back to the usual margin: %d", margin)
	}
}

// "Update working folders: never" keeps updates without touching the files,
// and turning it off again brings the folders up to date.
func TestKeepFolders(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, nil)
	w.keepAll(t, s, 2)
	yes, no := true, false
	if _, prob := s.SetAdvanced(ctx, AdvancedPatch{KeepFolders: &yes}); prob != nil {
		t.Fatal(prob)
	}
	rv := repoNamed(t, s, "owner0/repo0")
	old := gitAt(t, rv.Path, "rev-parse", "HEAD")
	tip, _ := w.fx.Push("owner0/repo0", "main")
	w.gh.Touch(100, time.Now())
	waitFor(t, "the update kept beside the folder", 20*time.Second, func() bool {
		return repoNamed(t, s, "owner0/repo0").FolderState == gitengine.FolderUpdatesOff
	})
	if got := gitAt(t, rv.Path, "rev-parse", "refs/starvault/heads/main"); got != tip {
		t.Errorf("the update isn't kept: %s, want %s", got, tip)
	}
	if got := gitAt(t, rv.Path, "rev-parse", "HEAD"); got != old {
		t.Errorf("the folder moved to %s", got)
	}
	if _, prob := s.SetAdvanced(ctx, AdvancedPatch{KeepFolders: &no}); prob != nil {
		t.Fatal(prob)
	}
	waitFor(t, "the folder brought up to date", 20*time.Second, func() bool {
		return repoNamed(t, s, "owner0/repo0").FolderState == gitengine.FolderCurrent && gitAt(t, rv.Path, "rev-parse", "HEAD") == tip
	})
}

func TestChosenApps(t *testing.T) {
	w := newWorld(t, 1, nil)
	s := w.service(t)
	w.keepAll(t, s, 1)
	rv := repoNamed(t, s, "owner0/repo0")
	self, _ := os.Executable()
	last := func() string {
		w.opener.mu.Lock()
		defer w.opener.mu.Unlock()
		return w.opener.opened[len(w.opener.opened)-1]
	}
	set := func(p SettingsPatch) *domain.Problem { _, prob := s.UpdateSettings(p); return prob }
	str := func(v string) *string { return &v }

	for name, p := range map[string]SettingsPatch{
		"an app that isn't there":      {Opener: str("nope")},
		"a terminal that isn't there":  {Terminal: str("nope")},
		"a command with an open quote": {OpenCommand: str(`"` + self)},
		"a program from the repo":      {OpenCommand: str("{path}/x")},
		"the command, without one":     {Opener: str(platform.CustomOpener)},
	} {
		if prob := set(p); prob == nil || prob.Code != domain.CodeInvalidSetting {
			t.Errorf("%s was accepted: %v", name, prob)
		}
	}
	if st := s.Settings(); st.Opener != "" || st.Terminal != "" || st.OpenCommand != "" {
		t.Errorf("a refused change was saved: %+v", st)
	}

	if prob := set(SettingsPatch{Terminal: str("other")}); prob != nil {
		t.Fatal(prob)
	}
	if prob := s.OpenTerminal(ctx, rv.ID); prob != nil || last() != "terminal:other:"+rv.Path {
		t.Errorf("%v, %s", prob, last())
	}
	if prob := set(SettingsPatch{Opener: str(platform.CustomOpener), OpenCommand: str(` "` + self + `" --at {path} `)}); prob != nil {
		t.Fatal(prob)
	}
	first := s.Openers()[0]
	if first.ID != platform.CustomOpener || !strings.HasPrefix(filepath.Base(self), first.Name) {
		t.Errorf("first is %+v", first)
	}
	if prob := s.Open(ctx, rv.ID, first.ID); prob != nil || last() != self+" --at {path}:"+rv.Path {
		t.Errorf("%v, %s", prob, last())
	}
	// Without the command there's nothing to choose: back to the first app.
	if prob := set(SettingsPatch{OpenCommand: str("")}); prob != nil {
		t.Fatal(prob)
	}
	if st := s.Settings(); st.Opener != "" || s.Openers()[0] != platform.SystemOpener {
		t.Errorf("%+v, %+v", st, s.Openers())
	}
}
