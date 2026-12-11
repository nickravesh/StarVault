package github

import (
	"net/url"
	"regexp"
	"strings"

	"starvault/core/domain"
)

// loginRE is GitHub's rule for usernames: 1–39 letters, digits or hyphens,
// not starting or ending with a hyphen.
var loginRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)

// NormalizeLogin turns what a person types into a GitHub login. It accepts
// "maya-dev", "@maya-dev", " maya-dev ", "github.com/maya-dev" and full
// profile URLs (including ?tab=stars). Only well-formed logins are returned,
// so nothing malformed is ever sent to GitHub.
func NormalizeLogin(input string) (string, *domain.Problem) {
	s := strings.TrimSpace(input)
	s = strings.TrimPrefix(s, "@")
	if strings.Contains(s, "github.com") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), "github.com") {
			return "", invalidLogin(input)
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) != 1 || parts[0] == "" {
			return "", invalidLogin(input)
		}
		s = parts[0]
	}
	if !loginRE.MatchString(s) {
		return "", invalidLogin(input)
	}
	return s, nil
}

func invalidLogin(input string) *domain.Problem {
	return domain.NewProblem(domain.CodeInvalidLogin, domain.ScopeInput,
		"That doesn't look like a GitHub username.", "input: "+strings.TrimSpace(input))
}

// fullNameRE is what a repo's owner/name must look like before StarVault
// uses it in a URL or a folder name.
var fullNameRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)

// ValidFullName reports whether s is a plausible GitHub "owner/repo".
func ValidFullName(s string) bool {
	if !fullNameRE.MatchString(s) {
		return false
	}
	name := s[strings.IndexByte(s, '/')+1:]
	return name != "." && name != ".." && !strings.HasSuffix(strings.ToLower(name), ".git")
}
