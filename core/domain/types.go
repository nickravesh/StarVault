package domain

import "time"

// History is how much of a repo the vault keeps.
type History string

const (
	// HistoryFull keeps every commit and ref.
	HistoryFull History = "full"
	// HistoryCurrent keeps the latest version only ("current version only").
	// It's kept if deleted from GitHub, but not if its history is rewritten.
	HistoryCurrent History = "current"
)

// Valid reports whether h is a known history kind.
func (h History) Valid() bool { return h == HistoryFull || h == HistoryCurrent }

// Hold is why a repo is waiting for the user's OK. The zero value means none.
type Hold string

const (
	HoldNone       Hold = ""
	HoldSize       Hold = "size"       // larger than CurrentOnlyMaxKB
	HoldSpaceLimit Hold = "spaceLimit" // the vault reached its space limit
	HoldDisk       Hold = "disk"       // it would cut into the disk margin
	HoldRunaway    Hold = "runaway"    // rewrites too much, too often (phase 2)
	HoldOversized  Hold = "oversized"  // far larger than GitHub said (phase 3)
)

// AllHolds lists every hold, for tests that must cover each one.
var AllHolds = []Hold{HoldNone, HoldSize, HoldSpaceLimit, HoldDisk, HoldRunaway, HoldOversized}

// Allowable reports whether the user can let a repo past this hold (spec
// §3.3). A disk hold can't be allowed: it ends only when there's room.
func (h Hold) Allowable() bool {
	return h == HoldSize || h == HoldOversized || h == HoldRunaway || h == HoldSpaceLimit
}

// Upstream is what StarVault last confirmed about the repo on GitHub.
type Upstream string

const (
	UpstreamPresent Upstream = "present"
	UpstreamGone    Upstream = "gone"
	UpstreamBlocked Upstream = "blocked"
	UpstreamUnknown Upstream = "unknown"
)

// SourceKind says where a repo came from.
type SourceKind string

const (
	SourceStars SourceKind = "stars" // "Stars from @login"
	SourceAdded SourceKind = "added" // "Added by you"
)

// Profile is a GitHub user, as shown on the welcome screen.
type Profile struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl"`
	// Stars is the number of public repos the user has starred, or -1 if
	// GitHub didn't say.
	Stars int `json:"stars"`
}

// UpstreamRepo is a repo as GitHub describes it in a star list.
type UpstreamRepo struct {
	ID            int64     `json:"id"`
	FullName      string    `json:"fullName"`
	Description   string    `json:"description"`
	Topics        []string  `json:"topics"`
	Language      string    `json:"language"`
	DefaultBranch string    `json:"defaultBranch"`
	SizeKB        int64     `json:"sizeKb"`
	PushedAt      time.Time `json:"pushedAt"`
	Archived      bool      `json:"archived"`
	Fork          bool      `json:"fork"`
	Stars         int       `json:"stars"`
	HTMLURL       string    `json:"htmlUrl"`
	// StarredAt is when the source's user starred it (star+json).
	StarredAt time.Time `json:"starredAt"`
}

// Star is one source's star on a repo, as a copy's sidecar records it, so
// a rebuilt index knows who starred what (system design §3.3).
type Star struct {
	Login string `json:"login"`
	// Added is set, with no login, for a repo the user added by hand;
	// StarredAt is when.
	Added     bool      `json:"added,omitempty"`
	StarredAt time.Time `json:"starredAt,omitzero"`
	// LeftAt is set once the repo is no longer starred there.
	LeftAt time.Time `json:"leftAt,omitzero"`
}
