package gitengine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"starvault/core/domain"
)

// Progress is a download's progress, as git reports it.
type Progress struct {
	Phase   string  `json:"phase"`   // "receiving", "resolving", "checkout"
	Percent float64 `json:"percent"` // 0–100 within the phase
	Bytes   int64   `json:"bytes"`   // received so far
}

// CloneRequest describes a first download.
type CloneRequest struct {
	FullName string
	History  domain.History
	// Dir is the staging folder to clone into. It must not exist yet.
	Dir string
	// Progress, if set, receives progress updates.
	Progress func(Progress)
	// Room, if set, is asked before checkout whether the working files
	// (treeBytes) fit. Returning an error stops the download.
	Room func(treeBytes int64) error
}

// CloneResult describes a completed download.
type CloneResult struct {
	DefaultBranch string
	Head          string // commit checked out; "" for an empty repo
	Empty         bool
	TreeBytes     int64
	Files         int
}

// Clone downloads a repo into req.Dir and checks it out. On any failure
// the caller discards req.Dir; nothing outside it is touched.
func (e *Engine) Clone(ctx context.Context, req CloneRequest) (CloneResult, error) {
	var res CloneResult
	args := []string{"clone", "--no-checkout", "--progress", "--no-recurse-submodules"}
	if req.History == domain.HistoryCurrent {
		args = append(args, "--depth", "1", "--single-branch")
	}
	args = append(args, "--", e.CloneURL(req.FullName), req.Dir)
	if err := e.runWithProgress(ctx, "", req.Progress, args...); err != nil {
		return res, classify(err)
	}
	if err := e.recordBaseline(ctx, req.Dir); err != nil {
		return res, classify(err)
	}
	branch, err := e.run(ctx, req.Dir, "symbolic-ref", "--short", "-q", "HEAD")
	if err == nil {
		res.DefaultBranch = strings.TrimSpace(string(branch))
	}
	head, err := e.run(ctx, req.Dir, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if err != nil {
		res.Empty = true // an empty repo is kept as it is (K6)
		return res, nil
	}
	res.Head = strings.TrimSpace(string(head))
	res.TreeBytes, res.Files, err = e.treeSize(ctx, req.Dir, "HEAD")
	if err != nil {
		return res, classify(err)
	}
	if req.Room != nil {
		if err := req.Room(res.TreeBytes); err != nil {
			return res, err
		}
	}
	if req.Progress != nil {
		req.Progress(Progress{Phase: "checkout"})
	}
	if _, err := e.run(ctx, req.Dir, "reset", "--hard", "-q", "HEAD"); err != nil {
		return res, classify(err)
	}
	return res, nil
}

// recordBaseline writes the authoritative refs (refs/starvault/heads/* and
// refs/starvault/tags/*) from what the clone received. Phase 2's promotion
// compares later fetches with these.
func (e *Engine) recordBaseline(ctx context.Context, dir string) error {
	out, err := e.run(ctx, dir, "for-each-ref", "--format=%(objectname) %(refname)", "refs/remotes/origin/", "refs/tags/")
	if err != nil {
		return err
	}
	var in bytes.Buffer
	in.WriteString("start\n")
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		sha, ref, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		var target string
		switch {
		case ref == "refs/remotes/origin/HEAD":
			continue
		case strings.HasPrefix(ref, "refs/remotes/origin/"):
			target = "refs/starvault/heads/" + strings.TrimPrefix(ref, "refs/remotes/origin/")
		case strings.HasPrefix(ref, "refs/tags/"):
			target = "refs/starvault/tags/" + strings.TrimPrefix(ref, "refs/tags/")
		default:
			continue
		}
		fmt.Fprintf(&in, "create %s %s\n", target, sha)
		n++
	}
	if n == 0 {
		return nil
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

// treeSize sums the sizes of the files a revision would check out.
func (e *Engine) treeSize(ctx context.Context, dir, rev string) (int64, int, error) {
	cmd := e.command(ctx, dir, "ls-tree", "-r", "-l", "-z", rev)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, 0, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return 0, 0, err
	}
	var total int64
	files := 0
	r := bufio.NewReader(out)
	for {
		entry, err := r.ReadString(0)
		if len(entry) > 0 {
			// "<mode> <type> <object> <size>\t<path>"
			meta, _, _ := strings.Cut(entry, "\t")
			f := strings.Fields(meta)
			if len(f) == 4 && f[1] == "blob" {
				if n, err := strconv.ParseInt(f[3], 10, 64); err == nil {
					total += n
				}
				files++
			}
		}
		if err != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		return 0, 0, &gitError{args: []string{"ls-tree"}, err: err, stderr: stderr.String()}
	}
	return total, files, nil
}

var (
	progressRE = regexp.MustCompile(`^(Receiving objects|Resolving deltas|Updating files):\s+(\d+)%`)
	bytesRE    = regexp.MustCompile(`,\s+([\d.]+)\s+(bytes|KiB|MiB|GiB)`)
)

// runWithProgress runs git, parsing --progress output from stderr.
func (e *Engine) runWithProgress(ctx context.Context, dir string, report func(Progress), args ...string) error {
	cmd := e.command(ctx, dir, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return &gitError{args: args, err: err}
	}
	var tail ring
	sc := bufio.NewScanner(stderr)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	sc.Split(splitCRLF)
	last := time.Time{}
	for sc.Scan() {
		line := sc.Text()
		tail.add(line)
		if report == nil {
			continue
		}
		if p, ok := parseProgress(line); ok && (time.Since(last) > 100*time.Millisecond || p.Percent == 100) {
			last = time.Now()
			report(p)
		}
	}
	_, _ = io.Copy(io.Discard, stderr)
	if err := cmd.Wait(); err != nil {
		return &gitError{args: args, err: err, stderr: tail.String()}
	}
	return nil
}

func parseProgress(line string) (Progress, bool) {
	m := progressRE.FindStringSubmatch(strings.TrimPrefix(line, "remote: "))
	if m == nil {
		return Progress{}, false
	}
	pct, _ := strconv.ParseFloat(m[2], 64)
	p := Progress{Percent: pct}
	switch m[1] {
	case "Receiving objects":
		p.Phase = "receiving"
	case "Resolving deltas":
		p.Phase = "resolving"
	default:
		p.Phase = "checkout"
	}
	if b := bytesRE.FindStringSubmatch(line); b != nil {
		f, _ := strconv.ParseFloat(b[1], 64)
		mult := map[string]float64{"bytes": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30}[b[2]]
		p.Bytes = int64(f * mult)
	}
	return p, true
}

// splitCRLF splits on \r or \n, since git redraws progress with \r.
func splitCRLF(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\r' || b == '\n' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// ring keeps the last lines of stderr for error messages.
type ring struct{ lines []string }

func (r *ring) add(s string) {
	if strings.TrimSpace(s) == "" {
		return
	}
	r.lines = append(r.lines, s)
	if len(r.lines) > 20 {
		r.lines = r.lines[1:]
	}
}

func (r *ring) String() string { return strings.Join(r.lines, "\n") }

// classify turns a git failure into a problem with a user sentence.
func classify(err error) error { return classifyAs(err, "download") }

// classifyAs is classify for a download or an update.
func classifyAs(err error, what string) error {
	var p *domain.Problem
	if errors.As(err, &p) {
		return p
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	detail := err.Error()
	low := strings.ToLower(detail)
	switch {
	case strings.Contains(low, "could not resolve host"), strings.Contains(low, "failed to connect"),
		strings.Contains(low, "network is unreachable"), strings.Contains(low, "couldn't connect to server"):
		pr := domain.NewProblem(domain.CodeOffline, domain.ScopeVault, "Offline. Downloads continue when the connection is back.", detail)
		pr.Retry = domain.Retry{Kind: "auto"}
		return pr
	case strings.Contains(low, "repository not found"), strings.Contains(low, "authentication failed"),
		strings.Contains(low, "could not read username"), strings.Contains(low, "returned error: 401"),
		strings.Contains(low, "returned error: 404"), strings.Contains(low, "does not appear to be a git repository"):
		// GitHub answers like this for repos it won't show (G8).
		return domain.NewProblem(domain.CodeGitNotFound, domain.ScopeRepo, "GitHub didn't let StarVault "+what+" this repo. It may have been deleted or made private.", detail)
	case strings.Contains(low, "returned error: 403"):
		return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "GitHub refused the "+what+". StarVault will try again.", detail)
	case strings.Contains(low, "early eof"), strings.Contains(low, "rpc failed"), strings.Contains(low, "unexpected disconnect"),
		strings.Contains(low, "transfer closed"), strings.Contains(low, "returned error: 429"), strings.Contains(low, "returned error: 5"),
		strings.Contains(low, "connection reset"):
		return domain.NewProblem(domain.CodeGitThrottled, domain.ScopeRepo, "GitHub closed the connection. StarVault will try again.", detail)
	case strings.Contains(low, "operation too slow"):
		return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "The connection to GitHub stalled. StarVault will try again.", detail)
	case strings.Contains(low, "no space left"), strings.Contains(low, "disk quota"):
		return domain.NewProblem(domain.CodeDiskMargin, domain.ScopeVault, "The disk is full. Downloads are paused.", detail)
	case strings.Contains(low, "fsck error"), strings.Contains(low, "invalid path"), strings.Contains(low, "is not a valid"):
		return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "This repo contains something unsafe, so StarVault didn't keep it.", detail)
	default:
		return domain.NewProblem(domain.CodeGitFailed, domain.ScopeRepo, "The "+what+" failed. StarVault will try again.", detail)
	}
}

// Sidecar is the per-repo metadata StarVault keeps inside .git, so a vault
// can be understood without its index (system design §3.3).
type Sidecar struct {
	Format   int            `json:"format"`
	GitHubID int64          `json:"githubId"`
	FullName string         `json:"fullName"`
	History  domain.History `json:"history"`
	KeptAt   time.Time      `json:"keptAt"`
	Head     string         `json:"head,omitempty"`
	Branch   string         `json:"defaultBranch,omitempty"`
	// UpdatedAt is when StarVault last changed the copy; when two records
	// of a repo disagree, the newer one wins.
	UpdatedAt time.Time     `json:"updatedAt,omitzero"`
	Stars     []domain.Star `json:"stars,omitempty"`
}

// WriteSidecar writes .git/starvault/meta.json in a repo folder.
func WriteSidecar(dir string, s Sidecar) error {
	s.Format = 1
	p := filepath.Join(dir, ".git", "starvault")
	if err := os.MkdirAll(p, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	// A temporary file of its own, so two writers never mix their bytes;
	// the last rename wins whole.
	f, err := os.CreateTemp(p, "meta-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, filepath.Join(p, "meta.json")); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// ReadSidecar reads a repo folder's .git/starvault/meta.json. A folder that
// is a symlink, or whose .git is not a plain directory, has no sidecar.
func ReadSidecar(dir string) (Sidecar, error) {
	var s Sidecar
	for _, p := range []string{dir, filepath.Join(dir, ".git")} {
		st, err := os.Lstat(p)
		if err != nil {
			return s, err
		}
		if !st.IsDir() {
			return s, fmt.Errorf("%s is not a plain folder", p)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, ".git", "starvault", "meta.json"))
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.GitHubID == 0 || (s.History != domain.HistoryFull && s.History != domain.HistoryCurrent) {
		return s, fmt.Errorf("sidecar in %s is incomplete", dir)
	}
	return s, nil
}

// DiskUsage measures a folder's size in bytes (files only, symlinks not
// followed).
func DiskUsage(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped, not fatal
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total, err
}
