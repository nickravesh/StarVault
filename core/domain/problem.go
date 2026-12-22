package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Problem codes. They're stable: the UI, the CLI and the index store them.
const (
	CodeOffline      = "net.offline"
	CodeRateLimited  = "github.rateLimited"
	CodeUserNotFound = "github.userNotFound"
	// CodeAlreadyFollowed means the vault already keeps that profile's stars.
	CodeAlreadyFollowed = "source.alreadyFollowed"
	CodeGitHubFailed    = "github.failed"
	CodeInvalidLogin    = "input.login"
	CodeInvalidPath     = "input.path"
	CodeInvalidSetting  = "input.setting"
	CodeGitFailed       = "git.failed"
	// CodeGitNotFound means GitHub refused the transfer as it does for repos
	// it won't show (G8). It triggers the disappearance check.
	CodeGitNotFound = "git.notFound"
	// CodeGitThrottled means GitHub closed or refused the transfer the way it
	// does under load (G10). Adaptive concurrency backs off on it.
	CodeGitThrottled  = "git.throttled"
	CodeFolderMissing = "repo.folderMissing"
	CodeFolderBusy    = "repo.folderBusy"
	// CodeIrreplaceable asks before removing a repo that may be the only
	// copy that exists (spec §3.6).
	CodeIrreplaceable = "repo.irreplaceable"
	// CodeVersionEdited: an opened preserved version has the user's changes.
	CodeVersionEdited = "version.edited"
	CodeGitMissing    = "git.missing"
	CodeDiskMargin    = "disk.margin"
	CodeSpaceLimit    = "vault.spaceLimit"
	CodeVaultExists   = "vault.exists"
	CodeVaultMissing  = "vault.missing"
	CodeVaultNewer    = "vault.newerFormat"
	// CodeIndexCorrupt means this computer's index of the vault is damaged;
	// Rebuild index makes a new one from the vault folder.
	CodeIndexCorrupt = "index.corrupt"
	// CodeIndexOlder means an older StarVault last had the index open, and
	// only the app brings it up to date.
	CodeIndexOlder = "index.older"
	// CodeVaultInUse means StarVault on another computer has the vault open;
	// this one shows the library read-only until it's free.
	CodeVaultInUse = "vault.inUse"
	// CodeVaultMoving refuses a change while Move vault copies.
	CodeVaultMoving = "vault.moving"
	// CodeVaultMoved means the folder opened is a vault that moved; Detail
	// is where it is now.
	CodeVaultMoved = "vault.moved"
	// CodeMoveFailed means Move vault stopped; the vault stays where it was.
	CodeMoveFailed   = "vault.moveFailed"
	CodeNoVault      = "vault.none"
	CodeRepoNotFound = "repo.notFound"
	// CodeAmbiguousRepo means several repos have the name somebody gave.
	CodeAmbiguousRepo = "repo.ambiguous"
	// CodeInvalidToken means some text isn't a GitHub token that works.
	CodeInvalidToken = "input.token"
	// CodeNotARepo means some text doesn't name a GitHub repo.
	CodeNotARepo   = "input.repo"
	CodeOpenFailed = "open.failed"
	CodeInternal   = "internal"
)

// Scope says what a problem is about.
type Scope string

const (
	ScopeVault  Scope = "vault"
	ScopeSource Scope = "source"
	ScopeRepo   Scope = "repo"
	ScopeInput  Scope = "input"
)

// Retry says how a problem may clear.
type Retry struct {
	// Kind is "never", "auto" or "user".
	Kind string `json:"kind"`
	// At is when an automatic retry happens, if known.
	At time.Time `json:"at,omitzero"`
}

// Problem is a typed reason that something can't progress (system design §4).
// It's a value, returned instead of a bare error string.
type Problem struct {
	Code     string   `json:"code"`
	Scope    Scope    `json:"scope"`
	Sentence string   `json:"sentence"` // user-facing, in the voice of spec §9
	Detail   string   `json:"detail"`   // technical, redacted
	Retry    Retry    `json:"retry"`
	Actions  []string `json:"actions"`
}

// Error lets a Problem travel as a Go error.
func (p *Problem) Error() string {
	if p.Detail != "" {
		return p.Code + ": " + p.Detail
	}
	return p.Code + ": " + p.Sentence
}

// NewProblem builds a problem with a user sentence and technical detail.
func NewProblem(code string, scope Scope, sentence, detail string) *Problem {
	return &Problem{Code: code, Scope: scope, Sentence: sentence, Detail: CleanDetail(detail), Retry: Retry{Kind: "user"}, Actions: []string{}}
}

// Internal wraps an unexpected error as a problem.
func Internal(err error) *Problem {
	return NewProblem(CodeInternal, ScopeVault, "Something went wrong inside StarVault.", err.Error())
}

// Internalf is Internal with formatting.
func Internalf(format string, args ...any) *Problem {
	return Internal(fmt.Errorf(format, args...))
}

// CleanDetail strips control characters (terminal escapes in git's stderr,
// for example) and trims technical detail to a sensible length.
func CleanDetail(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	const max = 2000
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}
