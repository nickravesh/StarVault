package gitengine

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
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
