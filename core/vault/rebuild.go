package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/index"
)

// The vault snapshot, opening a vault this computer's index doesn't know,
// and Rebuild index (system design §3.3).

// snapshotName is the index snapshot the vault carries.
const snapshotName = "index-snapshot.db"

func (v *openVault) snapshotPath() string {
	return filepath.Join(v.path, ".starvault", snapshotName)
}

// snapshot writes the vault's copy of the index if the last one is older
// than a day, or always when force is set (on quit).
func (v *openVault) snapshot(force bool) {
	if !v.present() {
		return
	}
	if st, err := os.Stat(v.snapshotPath()); err == nil && !force && v.s.cfg.Now().Sub(st.ModTime()) < domain.SnapshotEvery {
		return
	}
	_ = v.db.Snapshot(context.Background(), v.snapshotPath())
}

// machineName names this computer for lastUsed and the vault lock.
func machineName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "another computer"
	}
	return strings.TrimSuffix(h, ".local")
}

// openIndex opens the index for a vault. On a computer that doesn't know
// the vault, it starts from the vault's snapshot if there is one; fresh
// says the index is new to this computer, so the vault folder must be
// walked for copies.
func (s *Service) openIndex(vaultPath, id string) (db *index.DB, fresh bool, prob *domain.Problem) {
	idx := s.indexFor(id)
	if _, err := os.Stat(idx); errors.Is(err, fs.ErrNotExist) {
		fresh = true
		if err := index.ForgetReadmes(idx); err != nil {
			return nil, true, domain.Internal(err)
		}
		snap := filepath.Join(vaultPath, ".starvault", snapshotName)
		if _, err := os.Stat(snap); err == nil {
			if err := copyFile(snap, idx); err == nil {
				db, err := index.Open(idx)
				if err == nil {
					if err := db.AfterImport(context.Background()); err == nil {
						return db, true, nil
					}
					db.Close()
				}
				if errors.Is(err, index.ErrNewerFormat) {
					return nil, true, newerVault(err)
				}
			}
			// A snapshot that can't be used: start from the folders alone.
			// The file removed is the copy just made, never the snapshot.
			removeIndexFiles(idx)
		}
	}
	db, err := index.Open(idx)
	switch {
	case errors.Is(err, index.ErrNewerFormat):
		return nil, fresh, newerVault(err)
	case errors.Is(err, index.ErrCorrupt):
		p := domain.NewProblem(domain.CodeIndexCorrupt, domain.ScopeVault,
			"StarVault's index of this vault is damaged. Rebuilding it from the vault folder keeps every repo; nothing in the vault changes.", err.Error())
		p.Actions = []string{"rebuildIndex"}
		return nil, fresh, p
	case err != nil:
		return nil, fresh, domain.Internal(err)
	}
	return db, fresh, nil
}

func newerVault(err error) *domain.Problem {
	return domain.NewProblem(domain.CodeVaultNewer, domain.ScopeVault, "This vault was used by a newer StarVault. Update the app to open it.", err.Error())
}

func copyFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// removeIndexFiles removes an index this run just created, with SQLite's
// side files.
func removeIndexFiles(idx string) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(idx + suffix)
	}
}

// adoptFolders walks the vault for copies the index doesn't know, or knows
// less recently than their sidecars (system design §3.3): repos in owner
// folders up to three levels deep, and repos in the Removed area. It reads
// sidecars only; learnCopies measures sizes and reads preserved versions
// afterwards. It returns how many repos were new to the index.
func adoptFolders(ctx context.Context, db *index.DB, vaultPath string, now time.Time) int {
	n := 0
	adopt := func(dir, folder string, removed bool, removedAt time.Time) {
		sc, err := gitengine.ReadSidecar(dir)
		if err != nil || sc.GitHubID == 0 {
			return
		}
		f := index.FoundCopy{GitHubID: sc.GitHubID, FullName: sc.FullName, History: sc.History, Folder: folder,
			Head: sc.Head, Branch: sc.Branch, KeptAt: sc.KeptAt, UpdatedAt: sc.UpdatedAt, Stars: sc.Stars,
			Removed: removed, RemovedAt: removedAt}
		if f.FullName == "" {
			f.FullName = folder
		}
		if added, _, err := db.Adopt(ctx, f, now); err == nil && added {
			n++
		}
	}
	seen := 0
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || name == ".git" || (depth == 0 && name == ".starvault") || ctx.Err() != nil {
				continue
			}
			if seen++; seen > 50000 {
				return
			}
			p, r := filepath.Join(dir, name), path.Join(rel, name)
			if _, err := os.Lstat(filepath.Join(p, ".git", "starvault", "meta.json")); err == nil {
				adopt(p, r, false, time.Time{})
				continue
			}
			if depth < 2 {
				walk(p, r, depth+1)
			}
		}
	}
	walk(vaultPath, "", 0)

	removedRoot := filepath.Join(vaultPath, ".starvault", "removed")
	ids, _ := os.ReadDir(removedRoot)
	for _, idDir := range ids {
		if _, err := strconv.ParseInt(idDir.Name(), 10, 64); err != nil || !idDir.IsDir() {
			continue
		}
		dir := filepath.Join(removedRoot, idDir.Name())
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p := filepath.Join(dir, e.Name())
			sc, err := gitengine.ReadSidecar(p)
			if err != nil {
				continue
			}
			at := now
			if st, err := os.Stat(dir); err == nil {
				at = st.ModTime()
			}
			owner, _, _ := strings.Cut(sc.FullName, "/")
			adopt(p, path.Join(safeComponent(owner), e.Name()), true, at)
		}
	}
	return n
}

// refreshStars rewrites the stars in a kept copy's sidecar after they
// changed, so a rebuilt index knows the repo was unstarred.
func (v *openVault) refreshStars(repoID int64) {
	folder, ok, err := v.db.KeptFolderOf(v.ctx, repoID)
	if err != nil || !ok {
		return
	}
	dir := filepath.Join(v.path, filepath.FromSlash(folder))
	sc, err := gitengine.ReadSidecar(dir)
	if err != nil {
		return
	}
	stars, err := v.db.StarsOf(v.ctx, repoID)
	if err != nil {
		return
	}
	sc.Stars = stars
	_ = gitengine.WriteSidecar(dir, sc)
}

// learnCopies completes what a new index knows about the copies in the
// vault folder, in the background so opening a large vault isn't slowed:
// their size on disk, and the preserved versions their refs hold.
func (v *openVault) learnCopies() {
	defer v.wg.Done()
	sizes, err := v.db.Unmeasured(v.ctx)
	if err != nil {
		return
	}
	kept, err := v.db.KeptFolders(v.ctx)
	if err != nil {
		return
	}
	for _, k := range kept {
		if v.ctx.Err() != nil {
			return
		}
		dir := filepath.Join(v.path, filepath.FromSlash(k.Folder))
		if _, ok := sizes[k.ID]; ok {
			if n, err := gitengine.DiskUsage(dir); err == nil && n > 0 {
				if rev, err := v.db.SetDiskBytes(v.ctx, k.ID, n); err == nil {
					v.s.changed(rev, k.ID)
				}
			}
		}
		refs, err := v.git.Preserved(v.ctx, dir)
		if err != nil || len(refs) == 0 {
			continue
		}
		pv := make([]index.PreservedVersion, 0, len(refs))
		for _, r := range refs {
			pv = append(pv, index.PreservedVersion{Kind: r.Kind, OriginalRef: r.OriginalRef, PreservedRef: r.PreservedRef, Commit: r.Commit, PreservedAt: r.At})
		}
		if rev, err := v.db.AddPreserved(v.ctx, k.ID, pv, v.s.cfg.Now()); err == nil {
			v.s.changed(rev, k.ID)
		}
		v.findOpened(k.ID, dir)
	}
}

// RebuildIndex builds this vault's index again from the vault folder:
// its snapshot, then every copy's sidecar (Help → Rebuild Index, or after
// the index was found damaged). The old index is moved aside, never
// deleted, and nothing in the vault changes.
func (s *Service) RebuildIndex(ctx context.Context) (VaultInfo, *domain.Problem) {
	vaultPath := ""
	if v, _ := s.vault(); v != nil {
		if mode, _ := v.modeNow(); mode == modeMissing {
			return VaultInfo{}, v.writable()
		}
		vaultPath = v.path
		s.closeVault()
	} else {
		vaultPath = s.readSettings().LastVault
	}
	if vaultPath == "" {
		return VaultInfo{}, domain.NewProblem(domain.CodeNoVault, domain.ScopeVault, "No vault yet.", "")
	}
	vf, prob := readVaultFile(vaultPath)
	if prob != nil {
		return VaultInfo{}, prob
	}
	idx := s.indexFor(vf.ID)
	stamp := s.cfg.Now().UTC().Format("20060102-150405")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if _, err := os.Stat(idx + suffix); err == nil {
			if err := os.Rename(idx+suffix, fmt.Sprintf("%s.old-%s%s", idx, stamp, suffix)); err != nil {
				return VaultInfo{}, domain.Internal(err)
			}
		}
	}
	info, prob := s.openAt(ctx, vaultPath, nil)
	if prob == nil {
		if v, _ := s.vault(); v != nil {
			v.activity("indexRebuilt", 0, 0, nil)
		}
	}
	return info, prob
}

// UseVault closes the open vault and opens another existing one (Settings
// → Vault → Use existing vault folder…). If the other can't be opened, the
// first is opened again.
func (s *Service) UseVault(ctx context.Context, folder string) (VaultInfo, *domain.Problem) {
	clean, prob := validateVaultPath(folder, s.cfg.DataDir)
	if prob != nil {
		return VaultInfo{}, prob
	}
	if _, err := os.Stat(filepath.Join(clean, ".starvault", "vault.json")); err != nil {
		return VaultInfo{}, domain.NewProblem(domain.CodeInvalidPath, domain.ScopeInput, "That folder isn't a StarVault vault. Choose the folder that has your repos in it.", clean)
	}
	old := ""
	if v, _ := s.vault(); v != nil {
		if filepath.Clean(v.path) == clean {
			return s.VaultInfo(ctx)
		}
		old = v.path
		s.closeVault()
	}
	info, prob := s.openAt(ctx, clean, nil)
	if prob != nil && old != "" {
		_, _ = s.openAt(ctx, old, nil)
	}
	return info, prob
}

// closeVault closes the open vault and keeps the service running.
func (s *Service) closeVault() {
	s.mu.Lock()
	v := s.v
	s.v = nil
	s.mu.Unlock()
	if v != nil {
		_ = v.close()
	}
}

func readVaultFile(vaultPath string) (vaultFile, *domain.Problem) {
	var vf vaultFile
	b, err := os.ReadFile(filepath.Join(vaultPath, ".starvault", "vault.json"))
	if err != nil {
		p := domain.NewProblem(domain.CodeVaultMissing, domain.ScopeVault,
			fmt.Sprintf("StarVault can't find your vault at %s. If it's on a drive, connect it.", vaultPath), err.Error())
		p.Actions = []string{"tryAgain", "chooseAnother"}
		return vf, p
	}
	if err := json.Unmarshal(b, &vf); err != nil || vf.ID == "" {
		return vf, domain.NewProblem(domain.CodeVaultMissing, domain.ScopeVault, "The vault's settings file is damaged.", fmt.Sprint(err))
	}
	return vf, nil
}
