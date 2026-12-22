// Package gitengine runs StarVault's own git, hardened (ADR-003, system
// design §3.6). Every invocation gets an allowlisted environment, StarVault's
// own global config, and command-line overrides for every key that could run
// a command. URLs are built from GitHub's answer, never from user input, and
// arguments go to git as argv, never through a shell.
package gitengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"starvault/core/domain"
)

// MinVersion is the oldest git StarVault accepts. The bundled git is always
// newer; this guards the developer and packager overrides (K2).
var MinVersion = [3]int{2, 40, 0}

// Options configure an Engine.
type Options struct {
	// AppDir is StarVault's own data folder. The engine keeps its git config
	// and an empty hooks folder there.
	AppDir string
	// GitPath overrides which git to run. Hidden; for packagers (ADR-003).
	GitPath string
	// SafeDirs are vault folders git should trust even when another user
	// seems to own them, as on some external drives (K8).
	SafeDirs []string

	// baseURL replaces https://github.com/ in development and tests only
	// (see dev.go). allowFile permits file:// fixtures.
	baseURL   string
	allowFile bool
}

// Engine runs git.
type Engine struct {
	git       string
	version   [3]int
	env       []string
	overrides []string
	baseURL   string
}

// New finds git, checks its version and writes StarVault's git config.
func New(o Options) (*Engine, error) {
	path, err := resolveGit(o.GitPath)
	if err != nil {
		return nil, err
	}
	gitDir := filepath.Join(o.AppDir, "git")
	hooks := filepath.Join(gitDir, "no-hooks")
	if err := os.MkdirAll(hooks, 0o700); err != nil {
		return nil, err
	}
	global := filepath.Join(gitDir, "config")
	var cfg strings.Builder
	cfg.WriteString("# Written by StarVault. Git runs with this file as its global config.\n[safe]\n")
	for _, d := range o.SafeDirs {
		fmt.Fprintf(&cfg, "\tdirectory = %s\n", gitConfigQuote(filepath.ToSlash(d)+"/*"))
	}
	if err := os.WriteFile(global, []byte(cfg.String()), 0o600); err != nil {
		return nil, err
	}
	e := &Engine{git: path, baseURL: "https://github.com/"}
	if o.baseURL != "" {
		e.baseURL = strings.TrimRight(o.baseURL, "/") + "/"
	}
	e.env = buildEnv(global)
	e.overrides = hardening(hooks, o.allowFile)
	e.overrides = append(e.overrides, userTransportSettings(path)...)
	v, err := e.readVersion()
	if err != nil {
		return nil, err
	}
	e.version = v
	if less(v, MinVersion) {
		return nil, domain.NewProblem(domain.CodeGitMissing, domain.ScopeVault,
			"StarVault's git is too old to keep repos safely.",
			fmt.Sprintf("%s is version %d.%d.%d; at least %d.%d.%d is needed", path, v[0], v[1], v[2], MinVersion[0], MinVersion[1], MinVersion[2]))
	}
	return e, nil
}

// Path is the git binary in use.
func (e *Engine) Path() string { return e.git }

// Version is git's version.
func (e *Engine) Version() string {
	return fmt.Sprintf("%d.%d.%d", e.version[0], e.version[1], e.version[2])
}

// CloneURL is where a repo is downloaded from. It's always built from the
// API's full name, never from user input.
func (e *Engine) CloneURL(fullName string) string {
	return e.baseURL + fullName + ".git"
}

// hardening returns the -c overrides every invocation carries.
func hardening(hooksDir string, allowFile bool) []string {
	kv := []string{
		// Keys a hostile or restored .git/config could use to run commands.
		"core.fsmonitor=false",
		"core.hooksPath=" + hooksDir,
		"core.sshCommand=",
		"core.askPass=",
		"credential.helper=",
		"diff.external=",
		"core.pager=cat",
		"filter.lfs.smudge=",
		"filter.lfs.process=",
		"filter.lfs.clean=",
		"filter.lfs.required=false",
		// Transport.
		"protocol.allow=never",
		"protocol.https.allow=always",
		"http.followRedirects=initial",
		"http.sslVerify=true",
		"http.lowSpeedLimit=1000",
		"http.lowSpeedTime=60",
		// Checkouts.
		"core.protectNTFS=true",
		"core.protectHFS=true",
		"core.autocrlf=false",
		"core.symlinks=" + strconv.FormatBool(runtime.GOOS != "windows"),
		"submodule.recurse=false",
		// Objects: security checks stay fatal; old repos' harmless quirks don't (K7).
		"transfer.fsckObjects=true",
		"fetch.fsck.badTimezone=ignore",
		"fetch.fsck.missingSpaceBeforeDate=ignore",
		"fetch.fsck.zeroPaddedFilemode=ignore",
		"fetch.fsck.badDate=ignore",
		"fetch.fsck.missingEmail=ignore",
		"fetch.fsck.missingNameBeforeEmail=ignore",
		"fetch.fsck.badEmail=ignore",
		// Fetches touch only the refspecs StarVault gives (ADR-005, K3).
		"fetch.prune=false",
		"fetch.pruneTags=false",
		"fetch.recurseSubmodules=false",
		"fetch.writeCommitGraph=false",
		"remote.origin.prune=false",
		"remote.origin.pruneTags=false",
		// Never discard anything (K9).
		"gc.auto=0",
		"maintenance.auto=false",
		"gc.reflogExpire=never",
		"gc.reflogExpireUnreachable=never",
		"gc.pruneExpire=never",
		// Quieter output.
		"advice.detachedHead=false",
		"init.defaultBranch=main",
	}
	switch runtime.GOOS {
	case "windows":
		kv = append(kv, "core.longpaths=true")
	case "darwin":
		kv = append(kv, "core.precomposeunicode=true")
	}
	if allowFile {
		kv = append(kv, "protocol.file.allow=always")
	}
	out := make([]string, 0, 2*len(kv))
	for _, s := range kv {
		out = append(out, "-c", s)
	}
	return out
}

// envAllow lists the environment variables git may see.
var envAllow = []string{"PATH", "HOME", "USERPROFILE", "SYSTEMROOT", "TEMP", "TMP", "TMPDIR", "APPDATA", "LOCALAPPDATA",
	"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR"}

func buildEnv(global string) []string {
	var env []string
	for _, k := range envAllow {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env,
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+global,
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_LFS_SKIP_SMUDGE=1",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_OPTIONAL_LOCKS=0",
	)
}

// userTransportSettings carries over the few keys from the user's own git
// config that StarVault honours: proxy and certificate settings.
func userTransportSettings(git string) []string {
	var out []string
	for _, key := range []string{"http.proxy", "http.sslCAInfo", "http.sslCAPath", "http.sslBackend"} {
		cmd := exec.Command(git, "config", "--global", "--get", key)
		cmd.Env = os.Environ()
		b, err := cmd.Output()
		if v := strings.TrimSpace(string(b)); err == nil && v != "" && !strings.ContainsAny(v, "\n\x00") {
			out = append(out, "-c", key+"="+v)
		}
	}
	return out
}

// run runs git in dir with the hardened setup. Stdout is returned; stderr
// goes to the error, cleaned.
func (e *Engine) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := e.command(ctx, dir, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), &gitError{args: args, err: err, stderr: stderr.String()}
	}
	return stdout.Bytes(), nil
}

func (e *Engine) command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	full := append(append([]string{}, e.overrides...), args...)
	cmd := exec.CommandContext(ctx, e.git, full...)
	cmd.Dir = dir
	cmd.Env = e.env
	cmd.Stdin = nil
	setProcessGroup(cmd)
	// A child of git's that outlives it and holds its output open must not
	// keep a cancelled operation waiting.
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

type gitError struct {
	args   []string
	err    error
	stderr string
}

func (g *gitError) Error() string {
	return fmt.Sprintf("git %s: %v: %s", firstArg(g.args), g.err, domain.CleanDetail(g.stderr))
}

func (g *gitError) Unwrap() error { return g.err }

func firstArg(a []string) string {
	if len(a) == 0 {
		return ""
	}
	return a[0]
}

var versionRE = regexp.MustCompile(`git version (\d+)\.(\d+)(?:\.(\d+))?`)

func (e *Engine) readVersion() ([3]int, error) {
	out, err := e.run(context.Background(), "", "version")
	if err != nil {
		return [3]int{}, domain.NewProblem(domain.CodeGitMissing, domain.ScopeVault,
			"StarVault couldn't start its git.", err.Error())
	}
	m := versionRE.FindStringSubmatch(string(out))
	if m == nil {
		return [3]int{}, fmt.Errorf("unrecognised git version %q", out)
	}
	var v [3]int
	for i := 0; i < 3; i++ {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, nil
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// gitConfigQuote quotes a value for a git config file.
func gitConfigQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// ErrNoGit means no usable git was found.
var ErrNoGit = errors.New("no git found")

// bundledCandidates are where an installed StarVault keeps its own git,
// relative to the executable (phase 5 puts it there).
func bundledCandidates(exe string) []string {
	dir := filepath.Dir(exe)
	switch runtime.GOOS {
	case "darwin":
		return []string{filepath.Join(dir, "..", "Resources", "git", "bin", "git"), filepath.Join(dir, "git", "bin", "git")}
	case "windows":
		return []string{filepath.Join(dir, "git", "cmd", "git.exe"), filepath.Join(dir, "git", "bin", "git.exe")}
	default:
		return []string{filepath.Join(dir, "git", "bin", "git"), filepath.Join(dir, "..", "lib", "starvault", "git", "bin", "git")}
	}
}

func resolveGit(override string) (string, error) {
	if override == "" {
		override = os.Getenv("STARVAULT_GIT")
	}
	if override != "" {
		if st, err := os.Stat(override); err == nil && !st.IsDir() {
			return override, nil
		}
		return "", fmt.Errorf("%w: %s doesn't exist", ErrNoGit, override)
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		for _, c := range bundledCandidates(exe) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, nil
			}
		}
	}
	if allowSystemGit {
		if p, err := exec.LookPath("git"); err == nil {
			fmt.Fprintln(os.Stderr, "starvault: development build using the system git at", p, "(release builds use their own git)")
			return p, nil
		}
	}
	return "", ErrNoGit
}

var _ io.Writer = (*bytes.Buffer)(nil)
