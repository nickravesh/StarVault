package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/index"
	"starvault/core/platform"
)

// Move vault (spec §3.7, system design §3.9). On the same volume it's one
// rename. Across volumes it copies repo by repo, verifying each, then
// commits: the destination's vault.json is written and read back, settings
// switch to it, the old vault.json records where the vault went, and
// StarVault reopens at the destination. Only then is the old folder
// deleted. Repos stay usable meanwhile, so one the user changes after it was
// copied is copied again before the commit, and anything that changed after
// that stays in the old folder. Every step is recorded in the index, so a move interrupted at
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
	there := s.cfg.NewDisk(existingParent(clean))
	there.SetMargin(v.advanced().DiskMargin)
	if sp, margin, _, err := there.Status(); err == nil && sp.Free-margin < need {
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
	return platform.Rename(v.path, dest)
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
	folders := make([]string, 0, len(kept))
	for _, k := range kept {
		folders = append(folders, k.Folder)
	}
	v.setMoveProgress(m.Destination, len(done), len(kept), false)
	for _, k := range kept {
		if _, ok := done[k.ID]; ok {
			continue
		}
		if v.step("repo") {
			return errStopped
		}
		if done[k.ID], err = v.copyRepo(ctx, k, m.Destination); err != nil {
			return err
		}
		v.setMoveProgress(m.Destination, len(done), len(kept), false)
	}
	if v.step("copied") {
		return errStopped
	}
	if err := v.copyChanged(ctx, kept, done, m.Destination); err != nil {
		return err
	}
	// Everything else: the Removed area, the README, anything the user
	// put in the vault. Repos, staging and this computer's lock aren't.
	skip := skipInMove(folders)
	rest, err := treeSignature(ctx, v.path, skip)
	if err != nil {
		return err
	}
	if _, err := copyTree(ctx, v.path, m.Destination, skip); err != nil {
		return err
	}
	if err := v.db.SetMoveRest(ctx, rest); err != nil {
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

// skipInMove leaves out of a move's last copy what's copied or written on
// its own: the repos, staging, and StarVault's own files.
func skipInMove(folders []string) func(rel string) bool {
	repos := map[string]bool{}
	for _, f := range folders {
		repos[strings.ToLower(f)] = true
	}
	return func(rel string) bool {
		low := strings.ToLower(rel)
		switch low {
		case ".starvault/staging", ".starvault/lock", ".starvault/vault.json", ".starvault/" + markerName,
			".starvault/" + snapshotName, ".starvault/" + snapshotName + ".tmp":
			return true
		}
		return repos[low]
	}
}

// copyChanged copies again the repos that changed since they were copied:
// the user can work in them while the vault is moving. A repo that keeps
// changing isn't waited for: what changes after its last copy stays in the
// old folder.
func (v *openVault) copyChanged(ctx context.Context, kept []index.KeptFolder, done map[int64]index.Moved, dest string) error {
	for range 3 {
		again := 0
		for _, k := range kept {
			sig, err := treeSignature(ctx, filepath.Join(v.path, filepath.FromSlash(k.Folder)), nil)
			if err != nil {
				return err
			}
			// A folder deleted meanwhile keeps the copy made of it.
			if sig == "" || sig == done[k.ID].Signature {
				continue
			}
			if done[k.ID], err = v.copyRepo(ctx, k, dest); err != nil {
				return err
			}
			again++
		}
		if again == 0 {
			break
		}
	}
	return nil
}

// copyRepo copies one repo's folder and verifies the copy: the same
// entries and bytes, and git finds every object it needs. If the original
// changes meanwhile, it starts over.
func (v *openVault) copyRepo(ctx context.Context, k index.KeptFolder, dest string) (index.Moved, error) {
	src := filepath.Join(v.path, filepath.FromSlash(k.Folder))
	dst := filepath.Join(dest, filepath.FromSlash(k.Folder))
	moved := index.Moved{Folder: k.Folder}
	for try := 1; ; try++ {
		sig, err := treeSignature(ctx, src, nil)
		if err != nil {
			return moved, err
		}
		if sig == "" {
			// Deleted by hand: the move doesn't stop for it; the folder
			// check finds it missing at the new place.
			return moved, v.db.MarkMoved(ctx, k.ID, moved, v.s.cfg.Now())
		}
		// A copy an interrupted move left half done is made again.
		if err := os.RemoveAll(dst); err != nil {
			return moved, err
		}
		copied, copyErr := copyTree(ctx, src, dst, nil)
		if ctx.Err() != nil {
			return moved, ctx.Err()
		}
		if after, err := treeSignature(ctx, src, nil); err != nil {
			return moved, err
		} else if after != sig {
			if try < 5 {
				continue
			}
			return moved, fmt.Errorf("%s kept changing while it was copied", k.FullName)
		}
		if copyErr != nil {
			return moved, copyErr
		}
		there, err := countTree(dst, nil)
		if err != nil {
			return moved, err
		}
		if there != copied {
			return moved, fmt.Errorf("%s: the copy has %d entries and %d bytes, the original %d and %d", k.FullName, there.Entries, there.Bytes, copied.Entries, copied.Bytes)
		}
		if res, err := v.git.Verify(ctx, dst, false); err != nil {
			return moved, err
		} else if res.Damaged > 0 {
			// A faithful copy of a damaged original isn't the move's
			// doing; verification reports it later.
			if orig, err := v.git.Verify(ctx, src, false); err != nil || orig.Damaged == 0 {
				return moved, fmt.Errorf("%s: the copy didn't verify: %s", k.FullName, res.Detail)
			}
		}
		moved.Signature, moved.Files, moved.Bytes = sig, copied.Entries, copied.Bytes
		return moved, v.db.MarkMoved(ctx, k.ID, moved, v.s.cfg.Now())
	}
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
		left := v.deleteOld(m)
		if v.ctx.Err() != nil {
			return // quitting: the next launch carries on
		}
		if !left.none() {
			v.activity("moveLeftovers", 0, 0, map[string]any{"from": m.Source, "names": left.changed, "rest": left.rest})
		}
	}
	_ = os.Remove(filepath.Join(m.Destination, ".starvault", markerName))
	_ = v.db.EndMove(context.Background())
	v.activity("vaultMoved", 0, 0, map[string]any{"from": m.Source, "to": m.Destination})
}

// leftovers is what a move left in the old folder.
type leftovers struct {
	changed []string // repos that changed after they were copied
	rest    bool     // something else in the folder changed
	busy    bool     // something couldn't be deleted: a file open in an app
}

func (l leftovers) none() bool { return len(l.changed) == 0 && !l.rest && !l.busy }

// deleteOld deletes a moved vault's old folder, except what changed there
// since it was copied: that exists nowhere else. If anything stays, so does
// the old vault.json, which says where the vault went.
func (v *openVault) deleteOld(m index.Move) leftovers {
	left := leftovers{changed: []string{}}
	done, err := v.db.MovedRepos(v.ctx)
	if err != nil {
		left.busy = true
		return left
	}
	repos := make([]index.Moved, 0, len(done))
	folders := make([]string, 0, len(done))
	for _, r := range done {
		repos = append(repos, r)
		folders = append(folders, r.Folder)
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Folder < repos[j].Folder })

	// Everything is set aside in staging first, in one step, so a deletion
	// that a crash interrupts isn't taken for a change of the user's.
	staging := filepath.Join(m.Source, ".starvault", "staging")
	_ = os.RemoveAll(staging) // what an earlier try had set aside
	n := 0
	del := func(p string) {
		if !exists(p) {
			return
		}
		n++
		aside := filepath.Join(staging, fmt.Sprintf("old-%d", n))
		if os.MkdirAll(staging, 0o755) != nil || platform.Rename(p, aside) != nil || os.RemoveAll(aside) != nil {
			left.busy = true
		}
	}
	for _, r := range repos {
		dir := filepath.Join(m.Source, filepath.FromSlash(r.Folder))
		sig, err := treeSignature(v.ctx, dir, nil)
		if v.ctx.Err() != nil {
			return left
		}
		switch {
		case err != nil:
			left.busy = true
		case sig == "": // gone already
		case sig != r.Signature:
			left.changed = append(left.changed, r.Folder)
		default:
			del(dir)
			_ = os.Remove(filepath.Dir(dir)) // the owner folder, if now empty
		}
	}
	rest, err := treeSignature(v.ctx, m.Source, skipInMove(folders))
	if v.ctx.Err() != nil {
		return left
	}
	left.rest = err != nil || (rest != m.RestSignature && rest != noFiles)
	if !left.none() {
		return left
	}
	del(filepath.Join(m.Source, ".starvault", "removed"))
	entries, err := os.ReadDir(m.Source)
	if err != nil {
		left.busy = true
	}
	for _, e := range entries {
		if e.Name() != ".starvault" {
			del(filepath.Join(m.Source, e.Name()))
		}
	}
	if left.none() && os.RemoveAll(m.Source) != nil {
		left.busy = true
	}
	return left
}
