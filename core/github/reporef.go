package github

import (
	"net/url"
	"regexp"
	"strings"
)

// RepoRef is one repo a person named, as text.
type RepoRef struct {
	Input    string // what they typed, for messages
	FullName string // "owner/repo"; empty if Input doesn't name a GitHub repo
	// OtherHost is set for a URL of another site, e.g. "gitlab.com".
	OtherHost string
}

// notOwners are github.com paths that look like owner/repo and aren't.
var notOwners = map[string]bool{
	"about": true, "apps": true, "blog": true, "codespaces": true, "collections": true, "contact": true, "customer-stories": true,
	"dashboard": true, "enterprise": true, "events": true, "explore": true, "features": true, "gist": true, "issues": true,
	"login": true, "logout": true, "marketplace": true, "new": true, "notifications": true, "organizations": true, "orgs": true,
	"pricing": true, "pulls": true, "readme": true, "resources": true, "search": true, "security": true, "sessions": true,
	"settings": true, "site": true, "solutions": true, "sponsors": true, "stars": true, "team": true, "topics": true,
	"trending": true, "users": true, "watching": true,
}

var scpRE = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+@)([A-Za-z0-9.-]+):(.+)$`)

// ParseRepoRef reads one repo from text: "owner/repo", a github.com URL
// (with or without a scheme, and whatever page of the repo it leads to), or
// a git address (https, ssh or git@github.com:owner/repo.git). Only
// well-formed names are returned, so nothing malformed reaches GitHub or a
// folder name.
func ParseRepoRef(text string) RepoRef {
	ref := RepoRef{Input: strings.TrimSpace(text)}
	s := strings.Trim(ref.Input, "<>()[]\"'`,;")
	s = strings.TrimPrefix(s, "git+")
	host, path := "", s
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return ref
		}
		switch strings.ToLower(u.Scheme) {
		case "https", "http", "ssh", "git":
		default:
			return ref
		}
		// Undecoded, so an escaped slash can't make another path.
		host, path = u.Hostname(), u.EscapedPath()
	case scpRE.MatchString(s):
		m := scpRE.FindStringSubmatch(s)
		host, path = m[1], m[2]
	default:
		// "github.com/owner/repo", or another site's address: a first part
		// with a dot is a host, because GitHub owners never have one.
		first, rest, ok := strings.Cut(s, "/")
		if ok && strings.Contains(first, ".") {
			host, path = first, rest
		}
		path, _, _ = strings.Cut(path, "?")
		path, _, _ = strings.Cut(path, "#")
	}
	if host != "" {
		h := strings.TrimPrefix(strings.ToLower(host), "www.")
		if h != "github.com" {
			ref.OtherHost = h
			return ref
		}
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 || (host == "" && len(parts) != 2) {
		return ref
	}
	name := strings.TrimSuffix(parts[1], ".git")
	full := parts[0] + "/" + name
	if notOwners[strings.ToLower(parts[0])] || !ValidFullName(full) {
		return ref
	}
	ref.FullName = full
	return ref
}

// ParseRepoRefs reads every repo named in pasted text, one or more a line,
// in order and without repeats. Words around them ("git clone …", a list's
// bullets) are ignored; a line that names no repo comes back as one ref
// with no FullName.
func ParseRepoRefs(text string) []RepoRef {
	var out []RepoRef
	seen := map[string]bool{}
	add := func(r RepoRef) {
		key := strings.ToLower(r.FullName)
		if key == "" {
			key = "?" + r.Input
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, r)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var refs []RepoRef
		// A Markdown link's address is between brackets.
		for _, word := range strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune(" \t,;()<>[]|\r", r) }) {
			if strings.Contains(word, "/") {
				refs = append(refs, ParseRepoRef(word))
			}
		}
		if len(refs) == 0 {
			add(RepoRef{Input: line})
			continue
		}
		for _, r := range refs {
			add(r)
		}
	}
	return out
}
