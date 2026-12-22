package cli

import (
	"time"

	"starvault/core/domain"
	"starvault/core/localapi"
	"starvault/core/vault"
)

// The shapes --json prints. They're a promise to scripts: fields are only
// added, and don't follow the window's own types.

type repoJSON struct {
	Name        string         `json:"name"`
	Status      domain.Status  `json:"status"` // safe, updating, needsOK, cantUpdate, gone
	Path        string         `json:"path"`   // "" until it's downloaded
	URL         string         `json:"url"`
	Description string         `json:"description"`
	Language    string         `json:"language"`
	History     domain.History `json:"history"` // full or current
	SizeBytes   int64          `json:"sizeBytes"`
	// SizeIsEstimate is set until the repo is downloaded and measured.
	SizeIsEstimate bool      `json:"sizeIsEstimate"`
	Stars          int       `json:"stars"`
	Archived       bool      `json:"archived"`
	UpdatedAt      time.Time `json:"updatedAt,omitzero"`
	StarredAt      time.Time `json:"starredAt,omitzero"`
	PushedAt       time.Time `json:"pushedAt,omitzero"`
	// From says where it comes from: "stars:maya-dev", "added", or
	// "stopped:sam-ops" for a profile no longer followed.
	From []string `json:"from"`
	// Problem is a code such as "net.offline" while something is wrong.
	Problem string `json:"problem,omitempty"`
}

func repoOf(r vault.ReaderRepo) repoJSON {
	from := r.Sources
	if from == nil {
		from = []string{}
	}
	return repoJSON{Name: r.FullName, Status: r.Status, Path: r.Path, URL: "https://github.com/" + r.FullName, Description: r.Description,
		Language: r.Language, History: r.History, SizeBytes: r.SizeBytes, SizeIsEstimate: r.SizeIsEstimate, Stars: r.Stars, Archived: r.Archived,
		UpdatedAt: r.UpdatedAt, StarredAt: r.StarredAt, PushedAt: r.PushedAt, From: from, Problem: r.ProblemCode}
}

type problemJSON struct {
	Code     string `json:"code"`
	Sentence string `json:"sentence"`
}

func problemOf(p *domain.Problem) problemJSON {
	if p == nil {
		return problemJSON{Code: domain.CodeInternal, Sentence: "That didn't work."}
	}
	return problemJSON{Code: p.Code, Sentence: p.Sentence}
}

type statusJSON struct {
	Vault       string                `json:"vault"`
	Connected   bool                  `json:"connected"` // the vault's folder is there
	Profiles    []string              `json:"profiles"`
	Repos       int                   `json:"repos"`
	ByStatus    map[domain.Status]int `json:"byStatus"`
	Bytes       int64                 `json:"bytes"`
	CheckedAt   time.Time             `json:"checkedAt,omitzero"`
	PausedUntil time.Time             `json:"pausedUntil,omitzero"`
	Running     bool                  `json:"running"` // StarVault is
	Offline     bool                  `json:"offline"`
	Working     int                   `json:"working"` // repos being downloaded or updated
	Problem     *problemJSON          `json:"problem,omitempty"`
}

func statusOf(st vault.ReaderStatus, live *localapi.Status, problem *domain.Problem) statusJSON {
	out := statusJSON{Vault: st.Vault, Connected: st.Missing == nil, Profiles: []string{}, Repos: st.Counts.Total, ByStatus: st.Counts.ByStatus,
		Bytes: st.Counts.KeptBytes, CheckedAt: st.Counts.LastCheckedAt, PausedUntil: st.PausedUntil, Running: live != nil}
	for _, s := range st.Sources {
		if s.Kind == domain.SourceStars {
			out.Profiles = append(out.Profiles, s.Login)
		}
	}
	if live != nil {
		out.Offline, out.Working = live.Offline, live.Running
	}
	if problem != nil {
		p := problemOf(problem)
		out.Problem = &p
	}
	return out
}

type addJSON struct {
	Added    []string       `json:"added"`
	Restored []string       `json:"restored"`
	InVault  []string       `json:"inVault"`
	Problems []notAddedJSON `json:"problems"`
}

type notAddedJSON struct {
	Repo string `json:"repo"`
	problemJSON
}

type updateJSON struct {
	All   bool     `json:"all"`
	Repos []string `json:"repos"`
}
