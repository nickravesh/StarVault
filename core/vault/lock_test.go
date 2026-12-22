//go:build !production

package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"starvault/core/domain"
)

func quickModes(c *Config) {
	c.MissingPoll = 30 * time.Millisecond
	c.LockRetry = 60 * time.Millisecond
}

func summaryOf(t *testing.T, s *Service) Summary {
	t.Helper()
	sum, prob := s.Summary(ctx)
	if prob != nil {
		t.Fatal(prob)
	}
	return sum
}

func lastUsedOf(t *testing.T, vaultDir string) string {
	t.Helper()
	vf, prob := readVaultFile(vaultDir)
	if prob != nil || vf.LastUsed == nil {
		t.Fatalf("vault.json: %+v %v", vf, prob)
	}
	return vf.LastUsed.Machine
}

// A vault open on one computer opens read-only on another: the library
// shows, changing commands are refused, nothing in the vault is written,
// and it becomes writable when the first computer lets go (§3.9).
func TestVaultInUseElsewhere(t *testing.T) {
	w := newWorld(t, 2, nil)
	s1, _ := w.living(t, func(c *Config) { quickModes(c); c.Machine = "maya-imac" })
	w.keepAll(t, s1, 2)
	waitFor(t, "the first snapshot", 5*time.Second, func() bool {
		return exists(filepath.Join(w.vaultDir, ".starvault", snapshotName))
	})

	w.dataDir = t.TempDir() // the second computer
	s2, _ := w.living(t, func(c *Config) { quickModes(c); c.Machine = "maya-laptop" })
	if _, prob := s2.OpenVault(ctx, w.vaultDir); prob != nil {
		t.Fatal(prob)
	}
	sum := summaryOf(t, s2)
	if sum.Mode != modeLockedElsewhere || sum.Holder != "maya-imac" {
		t.Fatalf("mode %q holder %q", sum.Mode, sum.Holder)
	}
	if sum.Counts.Total != 2 {
		t.Errorf("the library shows while in use elsewhere: %+v", sum.Counts)
	}
	if prob := s2.UpdateNow(ctx, nil); prob == nil || prob.Code != domain.CodeVaultInUse || prob.Sentence != "This vault is in use by StarVault on maya-imac." {
		t.Errorf("a changing command: %+v", prob)
	}
	if _, prob := s2.Remove(ctx, []int64{repoNamed(t, s2, "owner0/repo0").ID}, true); prob == nil {
		t.Error("Remove while in use elsewhere")
	}
	time.Sleep(200 * time.Millisecond) // a few retries
	if got := lastUsedOf(t, w.vaultDir); got != "maya-imac" {
		t.Errorf("the vault was written while in use elsewhere: last used on %q", got)
	}

	s1.Close()
	waitFor(t, "writable", 5*time.Second, func() bool { return summaryOf(t, s2).Mode == "" })
	if got := lastUsedOf(t, w.vaultDir); got != "maya-laptop" {
		t.Errorf("last used on %q", got)
	}
	if prob := s2.UpdateNow(ctx, nil); prob != nil {
		t.Errorf("after the first computer let go: %+v", prob)
	}
}

// Without an OS lock (some network filesystems), another computer's recent
// heartbeat means in use; a stale one is ignored.
func TestStaleLockIsIgnored(t *testing.T) {
	w := newWorld(t, 1, nil)
	s, _ := w.living(t, quickModes)
	w.keepAll(t, s, 1)
	s.Close()
	// Another computer's heartbeat, its OS lock not reaching this one.
	beat := lockInfo{Machine: "maya-mini", PID: 1, Instance: "elsewhere", At: time.Now().UTC()}
	writeLock(t, w.vaultDir, beat)

	s2, _ := w.living(t, func(c *Config) { quickModes(c); c.LockStale = 300 * time.Millisecond })
	if _, prob := s2.OpenLastVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	if sum := summaryOf(t, s2); sum.Mode != modeLockedElsewhere || sum.Holder != "maya-mini" {
		t.Fatalf("a fresh heartbeat: %q %q", sum.Mode, sum.Holder)
	}
	waitFor(t, "the stale heartbeat ignored", 5*time.Second, func() bool { return summaryOf(t, s2).Mode == "" })
}

func writeLock(t *testing.T, vaultDir string, h lockInfo) {
	t.Helper()
	b, _ := json.Marshal(h)
	if err := os.WriteFile(lockPath(vaultDir), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// unplug makes the vault unreachable as a disconnected drive would, and
// returns plugging it back in. (Renaming the whole vault folder isn't
// possible on Windows while its lock file is open.)
func unplug(t *testing.T, vaultDir string) func() {
	t.Helper()
	entries, err := os.ReadDir(vaultDir)
	if err != nil {
		t.Fatal(err)
	}
	var moved []string
	for _, e := range entries {
		if e.Name() == ".starvault" {
			continue
		}
		p := filepath.Join(vaultDir, e.Name())
		if err := os.Rename(p, p+".away"); err != nil {
			t.Fatal(err)
		}
		moved = append(moved, p)
	}
	vj := filepath.Join(vaultDir, ".starvault", "vault.json")
	if err := os.Rename(vj, vj+".away"); err != nil {
		t.Fatal(err)
	}
	moved = append(moved, vj)
	return func() {
		for _, p := range moved {
			if err := os.Rename(p+".away", p); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A vault whose drive goes away while StarVault runs turns read-only: no
// repo is taken for deleted, nothing counts as failed, and work resumes
// when it's back (spec §4).
func TestVaultGoesMissing(t *testing.T) {
	w := newWorld(t, 3, nil)
	s, _ := w.living(t, quickModes)
	w.keepAll(t, s, 3)
	plugIn := unplug(t, w.vaultDir)
	waitFor(t, "missing", 5*time.Second, func() bool { return summaryOf(t, s).Mode == modeMissing })
	sum := summaryOf(t, s)
	if sum.Counts.Total != 3 {
		t.Errorf("drive %q counts %+v", sum.Drive, sum.Counts)
	}
	if prob := s.UpdateNow(ctx, nil); prob == nil || prob.Code != domain.CodeVaultMissing {
		t.Errorf("a changing command while missing: %+v", prob)
	}
	if prob := s.Reveal(ctx, repoNamed(t, s, "owner0/repo0").ID); prob == nil {
		t.Error("showing a folder that isn't there")
	}
	time.Sleep(300 * time.Millisecond) // several passes
	if c := counts(t, s); c.Removed != 0 || c.ByStatus[domain.StatusSafe] != 3 {
		t.Errorf("repos changed while the vault was missing: %+v", c)
	}

	plugIn()
	waitFor(t, "back", 5*time.Second, func() bool { return summaryOf(t, s).Mode == "" })
	if prob := s.UpdateNow(ctx, nil); prob != nil {
		t.Errorf("after the drive is back: %+v", prob)
	}
	if c := counts(t, s); c.Removed != 0 || c.Total != 3 {
		t.Errorf("after: %+v", c)
	}
}

// At launch, a missing vault opens read-only from this computer's index,
// and opens fully when it appears.
func TestVaultMissingAtLaunch(t *testing.T) {
	w := newWorld(t, 2, nil)
	s, _ := w.living(t, quickModes)
	w.keepAll(t, s, 2)
	s.Close()
	plugIn := unplug(t, w.vaultDir)

	s2, _ := w.living(t, quickModes)
	if _, prob := s2.OpenLastVault(ctx); prob != nil {
		t.Fatal(prob)
	}
	if sum := summaryOf(t, s2); sum.Mode != modeMissing || sum.Counts.Total != 2 {
		t.Fatalf("mode %q counts %+v", sum.Mode, sum.Counts)
	}
	plugIn()
	waitFor(t, "opened", 5*time.Second, func() bool { return summaryOf(t, s2).Mode == "" })
	info, _ := s2.VaultInfo(ctx)
	if len(info.Sources) != 1 {
		t.Errorf("sources: %+v", info.Sources)
	}
}

func TestVaultDrive(t *testing.T) {
	cases := map[string]string{}
	switch runtime.GOOS {
	case "darwin":
		cases = map[string]string{"/Volumes/Archive SSD/StarVault": "Archive SSD", "/Users/maya/StarVault": ""}
	case "windows":
		cases = map[string]string{`E:\StarVault`: "Drive E:", `\\nas\share\StarVault`: ""}
	default:
		cases = map[string]string{"/media/maya/Archive/StarVault": "Archive", "/run/media/maya/Archive/StarVault": "Archive", "/mnt/backup/StarVault": "backup", "/home/maya/StarVault": ""}
	}
	for p, want := range cases {
		if got := vaultDrive(p); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
}
