package gitengine

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"starvault/core/domain"
)

// VerifyResult says whether a copy's objects are intact.
type VerifyResult struct {
	// Damaged counts the objects git fsck reports as missing, broken or
	// unreadable; 0 means intact.
	Damaged int `json:"damaged"`
	// Detail is the start of fsck's report, for the curious.
	Detail string `json:"detail,omitempty"`
}

// fsckIgnores are the quirks of old repos that fetches accept (K7), so a
// copy StarVault fetched without complaint isn't called damaged for them.
var fsckIgnores = []string{
	"fsck.badTimezone=ignore",
	"fsck.missingSpaceBeforeDate=ignore",
	"fsck.zeroPaddedFilemode=ignore",
	"fsck.badDate=ignore",
	"fsck.missingEmail=ignore",
	"fsck.missingNameBeforeEmail=ignore",
	"fsck.badEmail=ignore",
}

// Verify checks a copy's objects with git fsck: with full unset, only that
// every ref's history is present and readable (--connectivity-only, fast);
// with full set, every object's contents too (system design §3.6).
func (e *Engine) Verify(ctx context.Context, dir string, full bool) (VerifyResult, error) {
	args := []string{}
	for _, kv := range fsckIgnores {
		args = append(args, "-c", kv)
	}
	args = append(args, "fsck", "--no-dangling", "--no-progress")
	if !full {
		args = append(args, "--connectivity-only")
	}
	// fsck names damaged objects on both outputs.
	var outBuf bytes.Buffer
	cmd := e.command(ctx, dir, args...)
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	err := cmd.Run()
	out := outBuf.Bytes()
	var ee *exec.ExitError
	if err != nil && (ctx.Err() != nil || !errors.As(err, &ee)) {
		return VerifyResult{}, classifyAs(&gitError{args: args, err: err, stderr: string(out)}, "verify")
	}
	res := VerifyResult{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	var lines []string
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if damagedLine(l) {
			res.Damaged++
			if len(lines) < 20 {
				lines = append(lines, l)
			}
		}
	}
	if err != nil && res.Damaged == 0 {
		// fsck failed without naming an object: the repository itself is
		// unreadable.
		res.Damaged = 1
		lines = append(lines, strings.TrimSpace(string(out)))
	}
	res.Detail = strings.Join(lines, "\n")
	return res, nil
}

// damagedLine reports whether an fsck line names a damaged or missing
// object. Warnings about quirks don't count.
func damagedLine(l string) bool {
	low := strings.ToLower(l)
	switch {
	case strings.HasPrefix(low, "missing "),
		strings.HasPrefix(low, "broken link"),
		strings.HasPrefix(low, "error:"),
		strings.HasPrefix(low, "fatal:"),
		strings.Contains(low, "corrupt"),
		strings.Contains(low, "hash mismatch"),
		strings.Contains(low, "invalid sha1 pointer"),
		strings.Contains(low, "is not a valid"):
		return !strings.HasPrefix(low, "warning")
	}
	return false
}

// Repair replaces a copy's damaged objects with good ones from GitHub
// (system design §3.6). It fetches every object again into a clean
// repository at scratch (git won't refetch over a damaged object it
// holds), moves that pack into the copy, then promotes as an update would.
// A repack then drops the damaged packs, but only once every object they
// hold is readable elsewhere: nothing GitHub no longer has is lost (K9),
// and history only a preserved version held stays damaged, for Verify to
// report. scratch is deleted afterwards.
func (e *Engine) Repair(ctx context.Context, req UpdateRequest, scratch string) (UpdateResult, error) {
	if err := e.refetchInto(ctx, req, scratch); err != nil {
		return UpdateResult{}, err
	}
	res, err := e.Update(ctx, req)
	if err != nil {
		return res, err
	}
	// Reading an object, git falls back to another copy when one is
	// damaged; -F rereads every object rather than copying packed bytes.
	// It fails, deleting nothing, if any object has no good copy.
	_, _ = e.run(ctx, req.Dir, "repack", "-a", "-d", "-F", "--keep-unreachable", "-q")
	// Loose objects that also have a packed copy, damaged ones among them,
	// can go.
	if _, err := e.run(ctx, req.Dir, "prune-packed", "-q"); err != nil {
		return res, classifyAs(err, "repair")
	}
	return res, nil
}

// refetchInto fetches what the copy keeps from GitHub into a new bare
// repository at scratch, and moves the pack it gets into the copy.
func (e *Engine) refetchInto(ctx context.Context, req UpdateRequest, scratch string) error {
	_ = os.RemoveAll(scratch)
	defer os.RemoveAll(scratch)
	format, err := e.run(ctx, req.Dir, "rev-parse", "--show-object-format")
	if err != nil {
		return classifyAs(err, "repair")
	}
	if _, err := e.run(ctx, "", "init", "--bare", "-q", "--object-format="+strings.TrimSpace(string(format)), scratch); err != nil {
		return classifyAs(err, "repair")
	}
	// unpackLimit 1 keeps even a small fetch as a pack, so one rename
	// moves it.
	args := []string{"-c", "fetch.unpackLimit=1", "fetch", "--no-tags", "--no-write-fetch-head", "--progress", "--no-recurse-submodules"}
	url := e.CloneURL(req.FullName)
	if req.History == domain.HistoryCurrent {
		if req.DefaultBranch == "" {
			return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "GitHub didn't say which branch to keep.", "no default branch")
		}
		args = append(args, "--depth", "1", "--", url, "+refs/heads/"+req.DefaultBranch+":refs/heads/"+req.DefaultBranch)
	} else {
		args = append(args, "--", url, "+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*")
	}
	if err := e.runWithProgress(ctx, scratch, req.Progress, args...); err != nil {
		return classifyAs(err, "repair")
	}
	packs, _ := filepath.Glob(filepath.Join(scratch, "objects", "pack", "pack-*.pack"))
	into := filepath.Join(req.Dir, ".git", "objects", "pack")
	for _, p := range packs {
		base := strings.TrimSuffix(p, ".pack")
		// The .idx goes last: git finds a pack by its index.
		for _, ext := range []string{".pack", ".rev", ".idx"} {
			if _, err := os.Stat(base + ext); err != nil {
				continue
			}
			to := filepath.Join(into, filepath.Base(base)+ext)
			// GitHub may send the very pack the copy has, under the same
			// name. git makes packs read-only, and Windows won't rename
			// over a read-only file.
			if err := os.Chmod(to, 0o644); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return domain.Internal(fmt.Errorf("repair: %w", err))
			}
			if err := os.Rename(base+ext, to); err != nil {
				return domain.Internal(fmt.Errorf("repair: %w", err))
			}
		}
	}
	return nil
}

// Maintain is the weekly housekeeping of a copy (system design §3.6): it
// rolls small packs into larger ones and packs loose refs. It deletes only
// packs whose every object is in a new one, and never prunes (K9).
func (e *Engine) Maintain(ctx context.Context, dir string) error {
	if _, err := e.run(ctx, dir, "repack", "-d", "-l", "--geometric=2", "-q"); err != nil {
		return classifyAs(err, "maintain")
	}
	if _, err := e.run(ctx, dir, "pack-refs", "--all"); err != nil {
		return classifyAs(err, "maintain")
	}
	return nil
}
