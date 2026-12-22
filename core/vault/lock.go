package vault

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/platform"
)

// The vault lock, and the two read-only modes (system design §3.9, spec
// §4): a vault in use by StarVault on another computer, and a vault whose
// drive isn't connected. In either, the library is drawn from this
// computer's index, no work runs, and changing commands are refused.

// Modes of an open vault; "" is the normal one.
const (
	modeMissing         = "missing"
	modeLockedElsewhere = "lockedElsewhere"
	// modeMoving: Move vault is copying; repos stay readable where they are.
	modeMoving = "moving"
)

// lockInfo is what the lock file says about its holder. At is zero once
// the holder has let go.
type lockInfo struct {
	Machine  string    `json:"machine"`
	PID      int       `json:"pid"`
	Instance string    `json:"instance"`
	At       time.Time `json:"at,omitzero"`
}

// vaultLock is this Service's hold on a vault: an OS advisory lock where
// the filesystem has one, and a heartbeat in the file for those that
// don't (and for network filesystems whose locks don't reach other
// computers).
type vaultLock struct {
	fl   *platform.FileLock
	info lockInfo
}

func newInstance() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func lockPath(vaultPath string) string {
	return filepath.Join(vaultPath, ".starvault", "lock")
}

// readLock reads the holder's details; the zero value if there are none.
// A holder rewrites the file in place, so trailing bytes are ignored.
func readLock(vaultPath string) lockInfo {
	var h lockInfo
	b, err := os.ReadFile(lockPath(vaultPath))
	if err == nil {
		_ = json.NewDecoder(bytes.NewReader(b)).Decode(&h)
	}
	return h
}

// takeLock takes the vault's lock. If StarVault elsewhere holds it, it
// returns that holder and no lock.
func (s *Service) takeLock(vaultPath string) (*vaultLock, *lockInfo, error) {
	fl, err := platform.LockFile(lockPath(vaultPath))
	if errors.Is(err, platform.ErrLocked) {
		h := readLock(vaultPath)
		if h.Machine == "" {
			h.Machine = "another computer"
		}
		return nil, &h, nil
	}
	if err != nil && !errors.Is(err, platform.ErrNoLocks) {
		return nil, nil, err
	}
	// Another computer's recent heartbeat means it's in use there, even
	// with the OS lock taken: that computer's lock may not reach this one.
	// On this computer the OS lock is the truth.
	h := readLock(vaultPath)
	now := s.cfg.Now()
	fresh := !h.At.IsZero() && now.Sub(h.At) < s.cfg.LockStale && h.At.Sub(now) < 24*time.Hour
	if h.Instance != "" && h.Instance != s.instance && fresh && (!fl.Locked() || h.Machine != s.cfg.Machine) {
		fl.Close()
		return nil, &h, nil
	}
	l := &vaultLock{fl: fl, info: lockInfo{Machine: s.cfg.Machine, PID: os.Getpid(), Instance: s.instance}}
	if err := l.beat(now); err != nil {
		fl.Close()
		return nil, nil, err
	}
	return l, nil, nil
}

// beat writes the heartbeat.
func (l *vaultLock) beat(now time.Time) error {
	l.info.At = now.UTC()
	return l.write()
}

func (l *vaultLock) write() error {
	b, err := json.Marshal(l.info)
	if err != nil {
		return err
	}
	f := l.fl.File()
	if _, err := f.WriteAt(b, 0); err != nil {
		return err
	}
	return f.Truncate(int64(len(b)))
}

// release lets go: the file says nobody holds it, so another computer
// needn't wait for the heartbeat to go stale.
func (l *vaultLock) release() {
	l.info.At = time.Time{}
	_ = l.write()
	_ = l.fl.Close()
}

// mode returns the vault's mode, and who holds it elsewhere.
func (v *openVault) modeNow() (mode, holder string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode, v.holder
}

// writable refuses a changing command while the vault is read-only.
func (v *openVault) writable() *domain.Problem {
	mode, holder := v.modeNow()
	switch mode {
	case modeLockedElsewhere:
		p := domain.NewProblem(domain.CodeVaultInUse, domain.ScopeVault,
			fmt.Sprintf("This vault is in use by StarVault on %s.", holder), "")
		p.Retry = domain.Retry{Kind: "auto"}
		return p
	case modeMoving:
		return domain.NewProblem(domain.CodeVaultMoving, domain.ScopeVault,
			"StarVault is moving the vault. This can wait until it's done.", "")
	case modeMissing:
		sentence := fmt.Sprintf("StarVault can't find your vault at %s.", v.path)
		if d := vaultDrive(v.path); d != "" {
			sentence = fmt.Sprintf("%s isn't connected.", d)
		}
		p := domain.NewProblem(domain.CodeVaultMissing, domain.ScopeVault, sentence, v.path)
		p.Retry = domain.Retry{Kind: "auto"}
		return p
	}
	return nil
}

// writableVault is s.vault for a command that changes the vault.
func (s *Service) writableVault() (*openVault, *domain.Problem) {
	v, prob := s.vault()
	if prob != nil {
		return nil, prob
	}
	if prob := v.writable(); prob != nil {
		return nil, prob
	}
	return v, nil
}

// vaultDrive names the drive the vault is on, for "Archive SSD isn't
// connected"; "" for a vault on the computer's own disk.
func vaultDrive(path string) string {
	clean := filepath.Clean(path)
	parts := strings.Split(filepath.ToSlash(clean), "/")
	switch runtime.GOOS {
	case "darwin":
		if len(parts) > 2 && parts[1] == "Volumes" {
			return parts[2]
		}
	case "windows":
		if v := filepath.VolumeName(clean); v != "" && !strings.HasPrefix(v, `\\`) {
			return "Drive " + strings.ToUpper(v)
		}
	default:
		// /media/<user>/<name>, /run/media/<user>/<name>, /mnt/<name>
		for i, p := range parts {
			if (p == "media" && i+2 < len(parts) && i <= 2) || (p == "mnt" && i == 1 && len(parts) > 2) {
				if p == "mnt" {
					return parts[2]
				}
				return parts[i+2]
			}
		}
	}
	return ""
}

// checkMode runs at the start of every pass. In the normal mode it checks
// that the vault is still there; in a read-only mode it looks for the way
// back. It reports whether the pass must stop here.
func (v *openVault) checkMode(now time.Time, slow bool) bool {
	v.mu.Lock()
	mode, last := v.mode, v.modeCheck
	v.mu.Unlock()
	switch mode {
	case modeMoving:
		return true // the move runs on its own
	case "":
		if !v.present() {
			v.goMissing()
			return true
		}
		if slow && v.lock != nil {
			if err := v.lock.beat(now); err != nil && !v.present() {
				v.goMissing()
				return true
			}
		}
		return false
	case modeMissing:
		if now.Sub(last) < v.s.cfg.MissingPoll {
			return true
		}
	case modeLockedElsewhere:
		if now.Sub(last) < v.s.cfg.LockRetry {
			return true
		}
	}
	v.mu.Lock()
	v.modeCheck = now
	v.mu.Unlock()
	if !v.present() {
		v.setMode(modeMissing, "")
		return true
	}
	lock, holder, err := v.s.takeLock(v.path)
	switch {
	case holder != nil:
		v.setMode(modeLockedElsewhere, holder.Machine)
		return true
	case err != nil:
		return true
	}
	v.claimVault(lock)
	return false
}

// setMode changes the mode and tells the window.
func (v *openVault) setMode(mode, holder string) {
	v.mu.Lock()
	changed := v.mode != mode || v.holder != holder
	v.mode, v.holder = mode, holder
	v.mu.Unlock()
	if changed {
		v.s.log.Info("vault mode", "mode", mode)
		rev, _ := v.db.Revision(context.Background())
		v.s.changed(rev)
	}
}

// goMissing stops all work when the vault disappears: operations are
// cancelled without counting as failures of their repos, and the lock is
// let go.
func (v *openVault) goMissing() {
	v.mu.Lock()
	if v.mode == modeMoving {
		// A same-volume move renames the folder away on purpose; a copy
		// that fails stops the move itself.
		v.mu.Unlock()
		return
	}
	cancels := make([]context.CancelFunc, 0, len(v.active))
	for _, j := range v.active {
		cancels = append(cancels, j.cancel)
	}
	lock := v.lock
	v.lock = nil
	v.modeCheck = v.s.cfg.Now()
	v.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	if lock != nil {
		_ = lock.fl.Close() // the file is likely gone with the drive
	}
	v.setMode(modeMissing, "")
}

// claimVault makes the vault writable again with the lock just taken: it reads
// vault.json afresh (another computer may have changed it), sweeps
// staging and records this computer as the last to use it.
func (v *openVault) claimVault(lock *vaultLock) {
	vf, prob := readVaultFile(v.path)
	if prob != nil || vf.ID != v.id {
		lock.release()
		return
	}
	sweepStaging(v.path)
	vf.LastUsed = &lastUsed{Machine: v.s.cfg.Machine, At: v.s.cfg.Now().UTC()}
	_ = writeVaultFile(v.path, vf)
	v.mu.Lock()
	v.file = vf
	v.lock = lock
	v.mu.Unlock()
	// Disk holds are retried, as at launch.
	_, _, _ = v.db.ReleaseHolds(context.Background(), domain.HoldDisk)
	v.setMode("", "")
	v.kick()
}
