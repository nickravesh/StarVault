package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
)

// Move vault (spec §3.7, system design §3.9). On the same volume it's one
// rename. Across volumes it copies repo by repo, verifying each, then
// commits: the destination's vault.json is written and read back, settings
// switch to it, the old vault.json records where the vault went, and
// StarVault reopens at the destination. Only then is the old folder
// deleted. Every step is recorded in the index, so a move interrupted at
// any point resumes from what's on disk.

// MoveProgress is a move in progress, for the summary line.
type MoveProgress struct {
	Dest  string `json:"dest"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	// Finishing is set once the copy is done: it can't be cancelled then.
	Finishing bool `json:"finishing"`
}

// moveMarker marks a destination as StarVault's, so cancelling deletes
// only what the move made.
type moveMarker struct {
	VaultID string `json:"vaultId"`
	From    string `json:"from"`
	// Made says the destination folder didn't exist before the move.
	Made bool `json:"made"`
}

const markerName = "moving.json"

// MoveVault moves the open vault to dest: an empty or new folder.
func (s *Service) MoveVault(ctx context.Context, dest string) *domain.Problem {
	v, prob := s.writableVault()
	if prob != nil {
		return prob
	}
	clean, prob := validateVaultPath(dest, s.cfg.DataDir)
	if prob != nil {
		return prob
	}
	from := filepath.Clean(v.path)
	inside := func(a, b string) bool {
		return a == b || strings.HasPrefix(strings.ToLower(a), strings.ToLower(b)+string(filepath.Separator))
	}
	if inside(clean, from) || inside(from, clean) {
		return domain.NewProblem(domain.CodeInvalidPath, domain.ScopeInput, "Choose a folder outside the vault.", clean)
	}
	if _, err := os.Stat(filepath.Join(clean, ".starvault", "vault.json")); err == nil {
		return domain.NewProblem(domain.CodeInvalidPath, domain.ScopeInput, "That folder already has a vault. Choose an empty folder, or a new one.", clean)
	}
	if !v.beginMoving() {
		return v.writable()
	}
	if !v.drain(30 * time.Second) {
		v.setMode("", "")
		return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeVault, "StarVault couldn't stop its downloads to move the vault. Try again in a moment.", "")
	}
	_, made := os.Stat(clean)

	// The same volume: one rename, which can't half succeed.
	if !s.cfg.MoveCopy {
		if err := v.renameTo(clean); err == nil {
			s.reopenAt(clean, from, true)
			return nil
		}
		if prob := v.retakeLock(); prob != nil {
			return prob
		}
	}

	// Another volume: copy and verify, in the background.
	need, _ := v.db.VaultBytes(ctx)
	need += 64 << 20 // .starvault: the index snapshot, the Removed area's records
	if sp, margin, _, err := s.cfg.NewDisk(existingParent(clean)).Status(); err == nil && sp.Free-margin < need {
		v.setMode("", "")
		return domain.NewProblem(domain.CodeDiskMargin, domain.ScopeInput,
			fmt.Sprintf("There isn't room for the vault there: it needs about %s, and %s is free.", humanBytes(need), humanBytes(max(sp.Free-margin, 0))), clean)
	}
	if err := os.MkdirAll(filepath.Join(clean, ".starvault"), 0o755); err != nil {
		v.setMode("", "")
		return domain.NewProblem(domain.CodeInvalidPath, domain.ScopeInput, "StarVault couldn't create that folder.", err.Error())
	}
	b, _ := json.Marshal(moveMarker{VaultID: v.id, From: from, Made: errors.Is(made, os.ErrNotExist)})
	if err := os.WriteFile(filepath.Join(clean, ".starvault", markerName), b, 0o644); err != nil {
		v.setMode("", "")
		return domain.Internal(err)
	}
	if err := v.db.StartMove(ctx, from, clean, s.cfg.Now()); err != nil {
		v.setMode("", "")
		return domain.Internal(err)
	}
	v.activity("moveStarted", 0, 0, map[string]any{"to": clean})
	v.startMover()
	return nil
}

// CancelMove stops a move that's still copying, deletes what it copied,
// and leaves the vault where it was.
func (s *Service) CancelMove(ctx context.Context) *domain.Problem {
	v, prob := s.vault()
	if prob != nil {
		return prob
	}
	m, ok, err := v.db.MoveInProgress(ctx)
	if err != nil {
		return domain.Internal(err)
	}
	if !ok {
		return nil
	}
	if m.State != index.MoveCopying {
		return domain.NewProblem(domain.CodeVaultMoving, domain.ScopeVault, "The move is finishing, so it can't be cancelled now.", "")
	}
	v.stopMover()
	v.abandonMove(m, nil)
	return nil
}

// beginMoving enters the moving mode, unless the vault is read-only.
func (v *openVault) beginMoving() bool {
	v.mu.Lock()
	if v.mode != "" {
		v.mu.Unlock()
		return false
	}
	v.mode = modeMoving
	v.move = &MoveProgress{}
	v.mu.Unlock()
	rev, _ := v.db.Revision(context.Background())
	v.s.changed(rev)
	return true
}

// drain stops every operation and probe and waits until none runs.
func (v *openVault) drain(limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		v.mu.Lock()
		for _, j := range v.active {
			j.cancel()
		}
		busy := len(v.active) + len(v.probing)
		v.mu.Unlock()
		if busy == 0 {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// renameTo moves the whole vault folder within its volume. The lock is
// let go first: Windows can't rename a folder with a file open in it.
func (v *openVault) renameTo(dest string) error {
	v.snapshot(true)
	v.mu.Lock()
	lock := v.lock
	v.lock = nil
	v.mu.Unlock()
	if lock != nil {
		lock.release()
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	// An empty folder chosen as the destination makes way; os.Remove
	// removes only an empty one.
	_ = os.Remove(dest)
	return os.Rename(v.path, dest)
}

// retakeLock takes the vault's lock again after a rename that didn't
// happen.
func (v *openVault) retakeLock() *domain.Problem {
	lock, holder, err := v.s.takeLock(v.path)
	if err != nil || holder != nil {
		v.goMissingForce()
		return domain.NewProblem(domain.CodeFolderBusy, domain.ScopeVault, "StarVault couldn't move the vault.", fmt.Sprint(err))
	}
	v.mu.Lock()
	v.lock = lock
	v.mu.Unlock()
	return nil
}

// goMissingForce leaves the moving mode for the missing one.
func (v *openVault) goMissingForce() {
	v.mu.Lock()
	v.mode = ""
	v.move = nil
	v.mu.Unlock()
	v.goMissing()
}

func existingParent(p string) string {
	for p != filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		p = filepath.Dir(p)
	}
	return p
}

// startMover runs the move in the background.
func (v *openVault) startMover() {
	ctx, cancel := context.WithCancel(v.ctx)
	done := make(chan struct{})
	v.mu.Lock()
	v.moveCancel, v.moveDone = cancel, done
	v.mu.Unlock()
	v.wg.Add(1)
	go func() {
		defer v.wg.Done()
		defer close(done)
		defer cancel()
		v.runMove(ctx)
	}()
}

// stopMover stops the background move and waits for it.
func (v *openVault) stopMover() {
	v.mu.Lock()
	cancel, done := v.moveCancel, v.moveDone
	v.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// step is a test seam: it reports whether a test stops the move here, as
// if StarVault were killed.
func (v *openVault) step(name string) bool {
	return v.s.cfg.moveStep != nil && v.s.cfg.moveStep(name)
}

// runMove copies, verifies and commits a move, from whatever state it's in.
func (v *openVault) runMove(ctx context.Context) {
	m, ok, err := v.db.MoveInProgress(ctx)
	if err != nil || !ok {
		return
	}
	if m.State == index.MoveCopying {
		if err := v.copyVault(ctx, m); err != nil {
			if ctx.Err() == nil && !errors.Is(err, errStopped) {
				v.abandonMove(m, err)
			}
			return
		}
		m.State = index.MoveCommitting
	}
	if m.State == index.MoveCommitting {
		if v.step("committing") {
			return
		}
		if err := v.s.updateSettings(func(st *settings) { st.LastVault, st.LastVaultID = m.Destination, v.id }); err != nil {
			return
		}
		if v.step("settings") {
			return
		}
		v.markMoved(m.Source, m.Destination)
		if v.step("movedTo") {
			return
		}
		if err := v.db.SetMoveState(context.Background(), index.MoveCleaning); err != nil {
			return
		}
		if v.step("cleaning") {
			return
		}
	}
	// The vault is used from its new place now. Reopening waits for this
	// goroutine, so it runs on its own.
	go v.s.reopenAt(m.Destination, m.Source, false)
}

var errStopped = errors.New("stopped by a test")

// copyVault copies every kept repo, verifying each, then the rest of the
// vault, then writes the destination's vault.json and reads it back.
func (v *openVault) copyVault(ctx context.Context, m index.Move) error {
	kept, err := v.db.KeptFolders(ctx)
	if err != nil {
		return err
	}
	done, err := v.db.MovedRepos(ctx)
	if err != nil {
		return err
	}
	folders := map[string]bool{}
	for _, k := range kept {
		folders[strings.ToLower(k.Folder)] = true
	}
	v.setMoveProgress(m.Destination, len(done), len(kept), false)
	for _, k := range kept {
		if done[k.ID] {
			continue
		}
		if v.step("repo") {
			return errStopped
		}
		if err := v.copyRepo(ctx, k, m.Destination); err != nil {
			return err
		}
		done[k.ID] = true
		v.setMoveProgress(m.Destination, len(done), len(kept), false)
	}
	if v.step("copied") {
		return errStopped
	}
	// Everything else: the Removed area, the README, anything the user
	// put in the vault. Repos, staging and this computer's lock aren't.
	skip := func(rel string) bool {
		low := strings.ToLower(rel)
		switch low {
		case ".starvault/staging", ".starvault/lock", ".starvault/vault.json", ".starvault/" + markerName,
			".starvault/" + snapshotName, ".starvault/" + snapshotName + ".tmp":
			return true
		}
		return folders[low]
	}
	if _, err := copyTree(ctx, v.path, m.Destination, skip); err != nil {
		return err
	}
	if err := v.db.Snapshot(ctx, filepath.Join(m.Destination, ".starvault", snapshotName)); err != nil {
		return err
	}
	if v.step("rest") {
		return errStopped
	}
	v.mu.Lock()
	vf := v.file
	v.mu.Unlock()
	vf.LastUsed = &lastUsed{Machine: v.s.cfg.Machine, At: v.s.cfg.Now().UTC()}
	vf.MovedTo = ""
	if err := writeVaultFile(m.Destination, vf); err != nil {
		return err
	}
	if back, prob := readVaultFile(m.Destination); prob != nil || back.ID != v.id {
		return fmt.Errorf("the new vault.json didn't read back")
	}
	if v.step("destWritten") {
		return errStopped
	}
	v.setMoveProgress(m.Destination, len(kept), len(kept), true)
	return v.db.SetMoveState(context.Background(), index.MoveCommitting)
}

// copyRepo copies one repo's folder and verifies the copy: the same
// entries and bytes, and git finds every object it needs.
func (v *openVault) copyRepo(ctx context.Context, k index.KeptFolder, dest string) error {
	src := filepath.Join(v.path, filepath.FromSlash(k.Folder))
	dst := filepath.Join(dest, filepath.FromSlash(k.Folder))
	if _, err := os.Lstat(src); errors.Is(err, os.ErrNotExist) {
		// Deleted by hand: the move doesn't stop for it; the folder check
		// finds it missing at the new place.
		return v.db.MarkMoved(ctx, k.ID, 0, 0, v.s.cfg.Now())
	}
	// A copy an interrupted move left half done is made again.
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	copied, err := copyTree(ctx, src, dst, nil)
	if err != nil {
		return err
	}
	there, err := countTree(dst, nil)
	if err != nil {
		return err
	}
	here, err := countTree(src, nil)
	if err != nil {
		return err
	}
	if there != copied || there != here {
		return fmt.Errorf("%s: the copy has %d entries and %d bytes, the original %d and %d", k.FullName, there.Entries, there.Bytes, here.Entries, here.Bytes)
	}
	if res, err := v.git.Verify(ctx, dst, false); err != nil {
		return err
	} else if res.Damaged > 0 {
		// A faithful copy of a damaged original isn't the move's doing;
		// verification reports it later.
		if orig, err := v.git.Verify(ctx, src, false); err != nil || orig.Damaged == 0 {
			return fmt.Errorf("%s: the copy didn't verify: %s", k.FullName, res.Detail)
		}
	}
	return v.db.MarkMoved(ctx, k.ID, copied.Entries, copied.Bytes, v.s.cfg.Now())
}

func (v *openVault) setMoveProgress(dest string, done, total int, finishing bool) {
	v.mu.Lock()
	v.move = &MoveProgress{Dest: dest, Done: done, Total: total, Finishing: finishing}
	v.mu.Unlock()
	rev, _ := v.db.Revision(context.Background())
	v.s.changed(rev)
}

// markMoved records in the old vault.json where the vault went, so the old
// folder, if it outlives the move, says so when opened.
func (v *openVault) markMoved(source, dest string) {
	vf, prob := readVaultFile(source)
	if prob != nil || vf.ID != v.id {
		return
	}
	vf.MovedTo = dest
	_ = writeVaultFile(source, vf)
}

// abandonMove ends a move that's still copying: it deletes what the move
// made at the destination, and only that, and the vault stays where it
// was. cause is why, if it failed.
func (v *openVault) abandonMove(m index.Move, cause error) {
	removeDestination(m.Destination, v.id)
	_ = v.db.EndMove(context.Background())
	v.mu.Lock()
	v.mode = ""
	v.move = nil
	v.moveCancel, v.moveDone = nil, nil
	v.mu.Unlock()
	if cause != nil {
		p := domain.NewProblem(domain.CodeMoveFailed, domain.ScopeVault,
			"StarVault couldn't move the vault, so it stays where it was.", cause.Error())
		v.setProblem(p)
		v.activity("moveFailed", 0, 0, map[string]any{"to": m.Destination})
	} else {
		v.activity("moveCancelled", 0, 0, map[string]any{"to": m.Destination})
	}
	rev, _ := v.db.Revision(context.Background())
	v.s.changed(rev)
	v.kick()
}

// removeDestination deletes a move's destination, only if it carries this
// vault's marker. A folder the user chose, empty, is left empty.
func removeDestination(dest, id string) {
	b, err := os.ReadFile(filepath.Join(dest, ".starvault", markerName))
	if err != nil {
		return
	}
	var mk moveMarker
	if json.Unmarshal(b, &mk) != nil || mk.VaultID != id {
		return
	}
	if mk.Made {
		_ = os.RemoveAll(dest)
		return
	}
	entries, _ := os.ReadDir(dest)
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(dest, e.Name()))
	}
}

// reopenAt closes the vault and opens it at dest, after a move. renamed
// says it was one rename, so there's nothing left to clean.
func (s *Service) reopenAt(dest, from string, renamed bool) {
	if renamed {
		_ = s.updateSettings(func(st *settings) { st.LastVault = dest })
	}
	s.closeVault()
	if _, prob := s.openAt(context.Background(), dest, nil); prob != nil {
		s.emit(Event{Change: &Change{}})
		return
	}
	if v, _ := s.vault(); v != nil && renamed {
		v.activity("vaultMoved", 0, 0, map[string]any{"from": from, "to": dest})
	}
}

// finishMove completes a move at its destination: it records where the
// vault went in the old folder if that's still to do, deletes the old
// folder, and forgets the move.
func (v *openVault) finishMove(m index.Move) {
	defer v.wg.Done()
	if m.State == index.MoveCommitting {
		v.markMoved(m.Source, m.Destination)
		if v.step("movedTo") {
			return
		}
		if err := v.db.SetMoveState(context.Background(), index.MoveCleaning); err != nil {
			return
		}
	}
	if v.step("delete") {
		return
	}
	// The old folder goes only if it's this vault and it says it moved
	// here, or it's gone already.
	if vf, prob := readVaultFile(m.Source); prob == nil {
		if vf.ID != v.id || filepath.Clean(vf.MovedTo) != filepath.Clean(m.Destination) {
			_ = v.db.EndMove(context.Background())
			return
		}
		if err := os.RemoveAll(m.Source); err != nil {
			// Something kept a file open; the rest is gone, and the
			// folder's vault.json, if left, says where the vault went.
			v.activity("moveLeftovers", 0, 0, map[string]any{"from": m.Source})
		}
	}
	_ = os.Remove(filepath.Join(m.Destination, ".starvault", markerName))
	_ = v.db.EndMove(context.Background())
	v.activity("vaultMoved", 0, 0, map[string]any{"from": m.Source, "to": m.Destination})
}
