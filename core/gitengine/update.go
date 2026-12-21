package gitengine

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"starvault/core/domain"
)

// Ref namespaces (system design §3.6, ADR-005).
const (
	refIncoming  = "refs/starvault/incoming/"
	refHeads     = "refs/starvault/heads/"
	refTags      = "refs/starvault/tags/"
	refPreserved = "refs/starvault/preserved/"
)

// Preservation kinds.
const (
	KindRewritten  = "rewritten"
	KindDeletedRef = "deletedRef"
	KindMovedTag   = "movedTag"
	KindRepoGone   = "repoGone"
)

// Folder states: why a working folder doesn't show GitHub's version.
// The empty string means it does.
const (
	FolderCurrent     = ""
	FolderRewritten   = "rewritten"
	FolderYourChanges = "yourChanges"
	FolderOtherBranch = "otherBranch"
	FolderUpdatesOff  = "updatesOff"
)

// UpdateRequest describes an update of a kept repo.
type UpdateRequest struct {
	Dir      string
	FullName string
	History  domain.History
	// DefaultBranch is GitHub's default branch now.
	DefaultBranch string
	// FolderHead is the commit StarVault last put in the working folder, and
	// FolderBranch the branch it put there. Empty means unknown: whatever
	// the folder shows is taken as StarVault's if it's on the default branch.
	FolderHead   string
	FolderBranch string
	// KeepFolder leaves the working folder alone ("Update working folders:
	// never").
	KeepFolder bool
	Progress   func(Progress)
	Now        time.Time
}

// RefChange is one ref that changed upstream.
type RefChange struct {
	Ref  string `json:"ref"` // refs/heads/main, refs/tags/v1
	Old  string `json:"old"`
	New  string `json:"new"`
	Kind string `json:"kind"` // added, updated, rewritten, deleted, movedTag
}

// PreservedRef is a version StarVault kept because upstream no longer has it.
type PreservedRef struct {
	Kind         string `json:"kind"`
	OriginalRef  string `json:"originalRef"`
	PreservedRef string `json:"preservedRef"`
	Commit       string `json:"commit"`
	// At is when it was preserved, read back from the ref's name.
	At time.Time `json:"at,omitzero"`
}

// FolderResult says what the working folder shows after an update.
type FolderResult struct {
	State  string    `json:"state"`
	Head   string    `json:"head"`   // the commit StarVault last put there
	Branch string    `json:"branch"` // the branch StarVault uses there
	At     time.Time `json:"at"`     // commit time of Head
	Moved  bool      `json:"moved"`
}

// UpdateResult describes a completed update.
type UpdateResult struct {
	Changes   []RefChange
	Preserved []PreservedRef
	Folder    FolderResult
	// Empty reports that upstream has no commits on its default branch.
	Empty      bool
	LFS        bool
	Submodules int
	// GitBytes is the history's size on disk afterwards; Growth how much it
	// grew during the update.
	GitBytes int64
	Growth   int64
}

// Changed reports whether any ref changed.
func (r UpdateResult) Changed() bool { return len(r.Changes) > 0 }

// RewroteFolderBranch reports whether the branch the folder follows was
// rewritten upstream.
func (r UpdateResult) RewroteFolderBranch(branch string) bool {
	for _, c := range r.Changes {
		if c.Kind == KindRewritten && c.Ref == "refs/heads/"+branch {
			return true
		}
	}
	return false
}

// crashAt lets tests stop an update after a step, as if StarVault were
// killed there. Steps: fetched, preserved, created, remotes, folder.
var crashAt func(step string) error

func step(name string) error {
	if crashAt != nil {
		return crashAt(name)
	}
	return nil
}

// Update fetches a kept repo into the scratch namespace, promotes the
// changes into the authoritative refs while preserving everything upstream
// dropped, refreshes the plain-git copies, and moves the working folder
// forward only when that can't touch the user's work (system design §3.6).
//
// Until promotion commits, the authoritative refs still point at the old
// tips, so a crash or a failed fetch loses nothing: the next update promotes
// again. Promotion happens only after a fetch that succeeded, so a scratch
// namespace that was never filled can't look like every branch was deleted.
func (e *Engine) Update(ctx context.Context, req UpdateRequest) (UpdateResult, error) {
	var res UpdateResult
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	if st, err := os.Lstat(filepath.Join(req.Dir, ".git")); err != nil || !st.IsDir() {
		return res, domain.NewProblem(domain.CodeFolderMissing, domain.ScopeRepo, "StarVault can't find this repo's folder.", fmt.Sprint(err))
	}
	before, _ := e.gitBytes(ctx, req.Dir)
	if err := e.fetch(ctx, req); err != nil {
		return res, err
	}
	if err := step("fetched"); err != nil {
		return res, err
	}
	var err error
	if req.History == domain.HistoryCurrent {
		res.Changes, err = e.promoteCurrent(ctx, req.Dir, req.DefaultBranch)
	} else {
		res.Changes, res.Preserved, err = e.promote(ctx, req.Dir, req.Now)
	}
	if err != nil {
		return res, err
	}
	if err := e.syncPlainRefs(ctx, req.Dir, req.DefaultBranch, res.Changes); err != nil {
		return res, classifyAs(err, "update")
	}
	if err := step("remotes"); err != nil {
		return res, err
	}
	target := e.revParse(ctx, req.Dir, refHeads+req.DefaultBranch)
	res.Empty = target == ""
	res.Folder, err = e.advanceFolder(ctx, req, target)
	if err != nil {
		return res, err
	}
	if err := step("folder"); err != nil {
		return res, err
	}
	if target != "" {
		res.LFS, res.Submodules = e.treeFacts(ctx, req.Dir, target)
	}
	res.GitBytes, _ = e.gitBytes(ctx, req.Dir)
	if res.GitBytes > before {
		res.Growth = res.GitBytes - before
	}
	return res, nil
}

// fetch mirrors upstream into refs/starvault/incoming/. It fetches by URL
// with explicit refspecs, so the repo's own remote, refspec and prune
// settings are never used. Forced refspecs mean rewrites and moved tags are
// observed rather than rejected; --prune touches only the scratch namespace
// (K3).
func (e *Engine) fetch(ctx context.Context, req UpdateRequest) error {
	url := e.CloneURL(req.FullName)
	args := []string{"fetch", "--prune", "--no-tags", "--no-write-fetch-head", "--progress", "--no-recurse-submodules"}
	if req.History == domain.HistoryCurrent {
		if req.DefaultBranch == "" {
			return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "GitHub didn't say which branch to keep.", "no default branch")
		}
		args = append(args, "--depth", "1", "--", url,
			"+refs/heads/"+req.DefaultBranch+":"+refIncoming+"heads/"+req.DefaultBranch)
	} else {
		// A current-only copy getting full history (spec §3.9): the
		// earlier commits come with --unshallow.
		if shallow(req.Dir) {
			args = append(args, "--unshallow")
		}
		args = append(args, "--", url,
			"+refs/heads/*:"+refIncoming+"heads/*",
			"+refs/tags/*:"+refIncoming+"tags/*")
	}
	wasShallow := req.History == domain.HistoryFull && shallow(req.Dir)
	err := e.runWithProgress(ctx, req.Dir, req.Progress, args...)
	if err != nil && req.History == domain.HistoryCurrent && strings.Contains(strings.ToLower(err.Error()), "couldn't find remote ref") {
		// The default branch is gone or the repo is empty: nothing to keep
		// up with. The last version stays.
		_, derr := e.run(ctx, req.Dir, "update-ref", "-d", refIncoming+"heads/"+req.DefaultBranch)
		return derr
	}
	if err != nil {
		return classifyAs(err, "update")
	}
	if wasShallow {
		// The folder's own git now fetches every branch, as a full clone's
		// does; a current-only clone fetched only the default branch.
		if _, err := e.run(ctx, req.Dir, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*"); err != nil {
			return classifyAs(err, "update")
		}
	}
	return nil
}

// shallow reports whether a copy has only part of its history.
func shallow(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git", "shallow"))
	return err == nil
}

type refEntry struct {
	sha  string
	kind string // commit, tag
}

// refsUnder lists refs under the prefixes, keyed by full name.
func (e *Engine) refsUnder(ctx context.Context, dir string, prefixes ...string) (map[string]refEntry, error) {
	args := append([]string{"for-each-ref", "--format=%(objectname) %(objecttype) %(refname)"}, prefixes...)
	out, err := e.run(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	m := map[string]refEntry{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), " ", 3)
		if len(f) == 3 {
			m[f[2]] = refEntry{sha: f[0], kind: f[1]}
		}
	}
	return m, sc.Err()
}

// isAncestor reports whether a is an ancestor of (or equal to) b.
func (e *Engine) isAncestor(ctx context.Context, dir, a, b string) (bool, error) {
	_, err := e.run(ctx, dir, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func (e *Engine) revParse(ctx context.Context, dir, rev string) string {
	out, err := e.run(ctx, dir, "rev-parse", "-q", "--verify", rev+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// preservedName is where a preserved version lives: unique by construction,
// because it carries the time and the commit (system design §3.6).
func preservedName(kind string, now time.Time, sha, ref string) string {
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	return refPreserved + kind + "/" + now.UTC().Format("20060102T150405Z") + "-" + short + "/" + strings.TrimPrefix(ref, "refs/")
}

// Preserved lists the preserved versions a copy holds, from its refs, so a
// rebuilt index knows them (system design §3.3). A ref whose name doesn't
// follow preservedName is skipped.
func (e *Engine) Preserved(ctx context.Context, dir string) ([]PreservedRef, error) {
	refs, err := e.refsUnder(ctx, dir, refPreserved)
	if err != nil {
		return nil, classifyAs(err, "update")
	}
	var out []PreservedRef
	for name, r := range refs {
		if p, ok := parsePreserved(name, r.sha); ok {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PreservedRef < out[j].PreservedRef })
	return out, nil
}

// parsePreserved reads a name made by preservedName.
func parsePreserved(name, sha string) (PreservedRef, bool) {
	rest, ok := strings.CutPrefix(name, refPreserved)
	if !ok {
		return PreservedRef{}, false
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 {
		return PreservedRef{}, false
	}
	stamp, _, _ := strings.Cut(parts[1], "-")
	at, err := time.Parse("20060102T150405Z", stamp)
	if err != nil {
		return PreservedRef{}, false
	}
	return PreservedRef{Kind: parts[0], OriginalRef: "refs/" + parts[2], PreservedRef: name, Commit: sha, At: at}, true
}

// promote compares the scratch namespace with the authoritative refs and
// applies the difference in two ordered transactions (K4). The first
// creates the preserved refs and applies updates and deletions; the second
// creates refs that are new upstream. If preserving fails, nothing advances.
func (e *Engine) promote(ctx context.Context, dir string, now time.Time) ([]RefChange, []PreservedRef, error) {
	refs, err := e.refsUnder(ctx, dir, refIncoming, refHeads, refTags)
	if err != nil {
		return nil, nil, classifyAs(err, "update")
	}
	incoming := map[string]refEntry{}
	authoritative := map[string]refEntry{}
	for name, r := range refs {
		switch {
		case strings.HasPrefix(name, refIncoming):
			incoming["refs/"+strings.TrimPrefix(name, refIncoming)] = r
		case strings.HasPrefix(name, refHeads):
			authoritative["refs/heads/"+strings.TrimPrefix(name, refHeads)] = r
		case strings.HasPrefix(name, refTags):
			authoritative["refs/tags/"+strings.TrimPrefix(name, refTags)] = r
		}
	}
	var changes []RefChange
	var preserved []PreservedRef
	var first, second []string
	names := make([]string, 0, len(authoritative))
	for name := range authoritative {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		old := authoritative[name]
		auth := authRef(name)
		in, ok := incoming[name]
		switch {
		case !ok:
			p := PreservedRef{Kind: KindDeletedRef, OriginalRef: name, PreservedRef: preservedName(KindDeletedRef, now, old.sha, name), Commit: old.sha}
			preserved = append(preserved, p)
			changes = append(changes, RefChange{Ref: name, Old: old.sha, Kind: "deleted"})
			first = append(first, "create "+p.PreservedRef+" "+old.sha, "delete "+auth+" "+old.sha)
		case in.sha == old.sha:
			// unchanged
		case strings.HasPrefix(name, "refs/tags/"):
			p := PreservedRef{Kind: KindMovedTag, OriginalRef: name, PreservedRef: preservedName(KindMovedTag, now, old.sha, name), Commit: old.sha}
			preserved = append(preserved, p)
			changes = append(changes, RefChange{Ref: name, Old: old.sha, New: in.sha, Kind: KindMovedTag})
			first = append(first, "create "+p.PreservedRef+" "+old.sha, "update "+auth+" "+in.sha+" "+old.sha)
		default:
			ff, err := e.isAncestor(ctx, dir, old.sha, in.sha)
			if err != nil {
				return nil, nil, classifyAs(err, "update")
			}
			if ff {
				changes = append(changes, RefChange{Ref: name, Old: old.sha, New: in.sha, Kind: "updated"})
				first = append(first, "update "+auth+" "+in.sha+" "+old.sha)
				continue
			}
			p := PreservedRef{Kind: KindRewritten, OriginalRef: name, PreservedRef: preservedName(KindRewritten, now, old.sha, name), Commit: old.sha}
			preserved = append(preserved, p)
			changes = append(changes, RefChange{Ref: name, Old: old.sha, New: in.sha, Kind: KindRewritten})
			first = append(first, "create "+p.PreservedRef+" "+old.sha, "update "+auth+" "+in.sha+" "+old.sha)
		}
	}
	added := make([]string, 0)
	for name := range incoming {
		if _, ok := authoritative[name]; !ok {
			added = append(added, name)
		}
	}
	sort.Strings(added)
	for _, name := range added {
		in := incoming[name]
		changes = append(changes, RefChange{Ref: name, New: in.sha, Kind: "added"})
		second = append(second, "create "+authRef(name)+" "+in.sha)
	}
	if err := e.updateRefs(ctx, dir, first); err != nil {
		return nil, nil, domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo,
			"StarVault couldn't keep the previous version safely, so it didn't update this repo.", err.Error())
	}
	if err := step("preserved"); err != nil {
		return nil, nil, err
	}
	if err := e.updateRefs(ctx, dir, second); err != nil {
		return nil, nil, classifyAs(err, "update")
	}
	if err := step("created"); err != nil {
		return nil, nil, err
	}
	return changes, preserved, nil
}

// promoteCurrent makes the default branch's latest version the only kept
// one: "current version only" keeps no earlier versions, so nothing is
// preserved (system design §3.6). If upstream has no default branch any
// more, the last version stays.
func (e *Engine) promoteCurrent(ctx context.Context, dir, branch string) ([]RefChange, error) {
	refs, err := e.refsUnder(ctx, dir, refIncoming, refHeads, refTags)
	if err != nil {
		return nil, classifyAs(err, "update")
	}
	in, ok := refs[refIncoming+"heads/"+branch]
	if !ok {
		return nil, nil
	}
	var changes []RefChange
	var lines []string
	auth := refHeads + branch
	if old, ok := refs[auth]; !ok {
		changes = append(changes, RefChange{Ref: "refs/heads/" + branch, New: in.sha, Kind: "added"})
		lines = append(lines, "create "+auth+" "+in.sha)
	} else if old.sha != in.sha {
		changes = append(changes, RefChange{Ref: "refs/heads/" + branch, Old: old.sha, New: in.sha, Kind: "updated"})
		lines = append(lines, "update "+auth+" "+in.sha+" "+old.sha)
	}
	for name, r := range refs {
		if name == auth || name == refIncoming+"heads/"+branch {
			continue
		}
		if strings.HasPrefix(name, refHeads) || strings.HasPrefix(name, refTags) || strings.HasPrefix(name, refIncoming) {
			lines = append(lines, "delete "+name+" "+r.sha)
			if !strings.HasPrefix(name, refIncoming) {
				changes = append(changes, RefChange{Ref: publicRef(name), Old: r.sha, Kind: "deleted"})
			}
		}
	}
	if err := e.updateRefs(ctx, dir, lines); err != nil {
		return nil, classifyAs(err, "update")
	}
	return changes, nil
}

func authRef(name string) string {
	if strings.HasPrefix(name, "refs/tags/") {
		return refTags + strings.TrimPrefix(name, "refs/tags/")
	}
	return refHeads + strings.TrimPrefix(name, "refs/heads/")
}

func publicRef(name string) string {
	switch {
	case strings.HasPrefix(name, refHeads):
		return "refs/heads/" + strings.TrimPrefix(name, refHeads)
	case strings.HasPrefix(name, refTags):
		return "refs/tags/" + strings.TrimPrefix(name, refTags)
	}
	return name
}

// updateRefs applies ref changes in one transaction.
func (e *Engine) updateRefs(ctx context.Context, dir string, lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	var in bytes.Buffer
	in.WriteString("start\n")
	for _, l := range lines {
		in.WriteString(l)
		in.WriteByte('\n')
	}
	in.WriteString("prepare\ncommit\n")
	cmd := e.command(ctx, dir, "update-ref", "--stdin")
	cmd.Stdin = &in
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return &gitError{args: []string{"update-ref"}, err: err, stderr: stderr.String()}
	}
	return nil
}

// syncPlainRefs refreshes the convenience copies for people using plain
// git: refs/remotes/origin/* mirror the authoritative branches, and
// refs/tags/* follow upstream's tags. A tag is removed only if it still
// points where upstream's did, so a tag of the user's own is never lost.
func (e *Engine) syncPlainRefs(ctx context.Context, dir, defaultBranch string, changes []RefChange) error {
	refs, err := e.refsUnder(ctx, dir, refHeads, refTags, "refs/remotes/origin/", "refs/tags/")
	if err != nil {
		return err
	}
	var lines []string
	for name, r := range refs {
		switch {
		case strings.HasPrefix(name, refHeads):
			remote := "refs/remotes/origin/" + strings.TrimPrefix(name, refHeads)
			if cur, ok := refs[remote]; !ok || cur.sha != r.sha {
				lines = append(lines, "update "+remote+" "+r.sha)
			}
		case strings.HasPrefix(name, refTags):
			tag := "refs/tags/" + strings.TrimPrefix(name, refTags)
			if cur, ok := refs[tag]; !ok || cur.sha != r.sha {
				lines = append(lines, "update "+tag+" "+r.sha)
			}
		case strings.HasPrefix(name, "refs/remotes/origin/") && name != "refs/remotes/origin/HEAD":
			if _, ok := refs[refHeads+strings.TrimPrefix(name, "refs/remotes/origin/")]; !ok {
				lines = append(lines, "delete "+name+" "+r.sha)
			}
		}
	}
	for _, c := range changes {
		if c.Kind == "deleted" && strings.HasPrefix(c.Ref, "refs/tags/") {
			if cur, ok := refs[c.Ref]; ok && cur.sha == c.Old {
				lines = append(lines, "delete "+c.Ref+" "+c.Old)
			}
		}
	}
	// Deletions first, in their own transaction, so foo can give way to
	// foo/bar (K4).
	var deletes, updates []string
	for _, l := range lines {
		if strings.HasPrefix(l, "delete ") {
			deletes = append(deletes, l)
		} else {
			updates = append(updates, l)
		}
	}
	sort.Strings(deletes)
	sort.Strings(updates)
	if err := e.updateRefs(ctx, dir, deletes); err != nil {
		return err
	}
	if err := e.updateRefs(ctx, dir, updates); err != nil {
		return err
	}
	if defaultBranch != "" {
		if _, ok := refs[refHeads+defaultBranch]; ok {
			_, _ = e.run(ctx, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+defaultBranch)
		}
	}
	return nil
}

// advanceFolder moves the working folder to target only if all of these
// hold: HEAD is the branch StarVault put there, it has no commits of the
// user's, the folder has no changes (untracked files included), there's no
// index.lock, and the move is a fast-forward. Otherwise it reports why the
// folder stays where it is (system design §3.6).
func (e *Engine) advanceFolder(ctx context.Context, req UpdateRequest, target string) (fr FolderResult, err error) {
	fr = FolderResult{Head: req.FolderHead, Branch: req.FolderBranch}
	dir := req.Dir
	headRef, _ := e.run(ctx, dir, "symbolic-ref", "-q", "HEAD")
	branch := strings.TrimPrefix(strings.TrimSpace(string(headRef)), "refs/heads/")
	head := e.revParse(ctx, dir, "HEAD")
	if fr.Branch == "" && branch != "" {
		fr.Branch = branch // a phase 1 copy: the branch the clone checked out
	}
	if fr.Head == "" {
		fr.Head = head
	}
	defer func() { fr.At = e.commitTime(ctx, dir, fr.Head) }()
	if target == "" {
		return fr, nil // nothing upstream to show
	}
	if branch == "" || branch != fr.Branch {
		fr.State = FolderOtherBranch
		return fr, nil
	}
	if head == target && branch == req.DefaultBranch {
		fr.Head, fr.State = head, FolderCurrent
		return fr, nil
	}
	if req.KeepFolder {
		fr.State = FolderUpdatesOff
		return fr, nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "index.lock")); err == nil {
		fr.State = FolderYourChanges
		return fr, nil
	}
	dirty, err := e.dirty(ctx, dir)
	if err != nil {
		return fr, classifyAs(err, "update")
	}
	if dirty {
		fr.State = FolderYourChanges
		return fr, nil
	}
	ours := head == fr.Head || head == ""
	if req.History == domain.HistoryCurrent {
		// Shallow history can't prove a fast-forward. The folder moves when
		// it shows exactly what StarVault put there.
		if !ours {
			fr.State = FolderYourChanges
			return fr, nil
		}
	} else if head != "" {
		ff, err := e.isAncestor(ctx, dir, head, target)
		if err != nil {
			return fr, classifyAs(err, "update")
		}
		switch {
		case !ff && ours:
			// Upstream rewrote the history the folder shows. Never move it
			// silently; the user chooses "Switch to GitHub's version".
			fr.State = FolderRewritten
			return fr, nil
		case !ff:
			fr.State = FolderYourChanges
			return fr, nil
		}
	}
	if err := e.moveFolder(ctx, dir, branch, head, req.DefaultBranch, target); err != nil {
		return fr, err
	}
	fr.Head, fr.Branch, fr.State, fr.Moved = target, req.DefaultBranch, FolderCurrent, true
	return fr, nil
}

// moveFolder checks out target. On the same branch it's a reset that keeps
// local changes (there are none, by now); if upstream renamed its default
// branch, the folder follows it to the new name.
func (e *Engine) moveFolder(ctx context.Context, dir, branch, head, defaultBranch, target string) error {
	var err error
	if branch == defaultBranch && head != "" {
		_, err = e.run(ctx, dir, "reset", "-q", "--keep", target)
	} else {
		_, err = e.run(ctx, dir, "checkout", "-q", "-B", defaultBranch, target)
		if err == nil {
			_, _ = e.run(ctx, dir, "config", "branch."+defaultBranch+".remote", "origin")
			_, _ = e.run(ctx, dir, "config", "branch."+defaultBranch+".merge", "refs/heads/"+defaultBranch)
		}
	}
	if err != nil {
		return classifyAs(err, "update")
	}
	return nil
}

// dirty reports whether the folder has changes, untracked files included.
func (e *Engine) dirty(ctx context.Context, dir string) (bool, error) {
	out, err := e.run(ctx, dir, "status", "--porcelain=v1", "--untracked-files=normal", "--ignore-submodules=all")
	if err != nil {
		return false, err
	}
	return len(bytes.TrimSpace(out)) > 0, nil
}

func (e *Engine) commitTime(ctx context.Context, dir, rev string) time.Time {
	if rev == "" {
		return time.Time{}
	}
	out, err := e.run(ctx, dir, "show", "-s", "--format=%ct", rev)
	if err != nil {
		return time.Time{}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

// treeFacts reads facts the status sentence mentions from a commit's tree:
// Git LFS pointers and submodules (system design §2).
func (e *Engine) treeFacts(ctx context.Context, dir, rev string) (lfs bool, submodules int) {
	if out, err := e.run(ctx, dir, "cat-file", "-p", rev+":.gitattributes"); err == nil {
		lfs = bytes.Contains(out, []byte("filter=lfs"))
	}
	if out, err := e.run(ctx, dir, "config", "--blob", rev+":.gitmodules", "--get-regexp", `^submodule\..*\.path$`); err == nil {
		submodules = len(bytes.Split(bytes.TrimSpace(out), []byte("\n")))
	}
	return lfs, submodules
}

// gitBytes is the size of a repo's object store (git count-objects).
func (e *Engine) gitBytes(ctx context.Context, dir string) (int64, error) {
	out, err := e.run(ctx, dir, "count-objects", "-v")
	if err != nil {
		return 0, err
	}
	var kb int64
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		if k == "size" || k == "size-pack" {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			kb += n
		}
	}
	return kb * 1024, nil
}

// SwitchToUpstream moves the working folder to GitHub's version of the
// default branch, for a folder that stayed behind (for example after a
// rewrite). It refuses if the folder has changes, or commits that nothing
// in the vault keeps, so it can never lose the user's work.
func (e *Engine) SwitchToUpstream(ctx context.Context, dir, defaultBranch string) (FolderResult, error) {
	var fr FolderResult
	target := e.revParse(ctx, dir, refHeads+defaultBranch)
	if target == "" {
		return fr, domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "GitHub has no version of this repo to switch to.", "no "+refHeads+defaultBranch)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "index.lock")); err == nil {
		return fr, domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo, "Another git program is working in this folder. Try again when it's done.", "index.lock exists")
	}
	dirty, err := e.dirty(ctx, dir)
	if err != nil {
		return fr, classifyAs(err, "update")
	}
	if dirty {
		return fr, domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo, "This folder has changes of yours, so StarVault didn't switch it.", "working tree not clean")
	}
	if head := e.revParse(ctx, dir, "HEAD"); head != "" && head != target {
		out, err := e.run(ctx, dir, "for-each-ref", "--count=1", "--contains", head, "--format=%(refname)", "refs/starvault/")
		if err != nil {
			return fr, classifyAs(err, "update")
		}
		if len(bytes.TrimSpace(out)) == 0 {
			return fr, domain.NewProblem(domain.CodeFolderBusy, domain.ScopeRepo, "This folder has commits of yours that aren't kept anywhere else, so StarVault didn't switch it.", "HEAD not contained in refs/starvault/")
		}
	}
	headRef, _ := e.run(ctx, dir, "symbolic-ref", "-q", "HEAD")
	branch := strings.TrimPrefix(strings.TrimSpace(string(headRef)), "refs/heads/")
	if branch == defaultBranch {
		_, err = e.run(ctx, dir, "reset", "-q", "--keep", target)
	} else {
		_, err = e.run(ctx, dir, "checkout", "-q", "-B", defaultBranch, target)
	}
	if err != nil {
		return fr, classifyAs(err, "update")
	}
	return FolderResult{Head: target, Branch: defaultBranch, At: e.commitTime(ctx, dir, target), Moved: true}, nil
}

// PreserveGone records a repoGone preserved version for every branch of a
// repo that's gone from GitHub (system design §3.6). The authoritative refs
// already keep everything; these mark what GitHub had when it went away.
func (e *Engine) PreserveGone(ctx context.Context, dir, defaultBranch string, now time.Time) ([]PreservedRef, error) {
	refs, err := e.refsUnder(ctx, dir, refHeads)
	if err != nil {
		return nil, classifyAs(err, "update")
	}
	names := make([]string, 0, len(refs))
	for name := range refs {
		names = append(names, name)
	}
	sort.Strings(names)
	if d := refHeads + defaultBranch; refs[d].sha != "" {
		// The default branch first: it's the version people mean.
		names = append([]string{d}, deleteString(names, d)...)
	}
	var out []PreservedRef
	var lines []string
	for _, name := range names {
		ref := publicRef(name)
		p := PreservedRef{Kind: KindRepoGone, OriginalRef: ref, PreservedRef: preservedName(KindRepoGone, now, refs[name].sha, ref), Commit: refs[name].sha}
		out = append(out, p)
		lines = append(lines, "create "+p.PreservedRef+" "+p.Commit)
	}
	if err := e.updateRefs(ctx, dir, lines); err != nil {
		return nil, classifyAs(err, "update")
	}
	return out, nil
}

func deleteString(list []string, s string) []string {
	out := list[:0:0]
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}

// FolderFacts reads what a freshly cloned folder shows, for the index.
func (e *Engine) FolderFacts(ctx context.Context, dir string) (head, branch string, at time.Time, lfs bool, submodules int) {
	headRef, _ := e.run(ctx, dir, "symbolic-ref", "-q", "HEAD")
	branch = strings.TrimPrefix(strings.TrimSpace(string(headRef)), "refs/heads/")
	head = e.revParse(ctx, dir, "HEAD")
	if head != "" {
		at = e.commitTime(ctx, dir, head)
		lfs, submodules = e.treeFacts(ctx, dir, head)
	}
	return head, branch, at, lfs, submodules
}
