package applog

import (
	"regexp"
	"slices"
	"strings"
)

var secrets = []struct {
	re   *regexp.Regexp
	with string
}{
	// GitHub's tokens, classic and fine-grained.
	{regexp.MustCompile(`\b(gh[a-z]_|github_pat_)[A-Za-z0-9_]{8,}`), "${1}***"},
	// A user name and password in an address: a proxy's, usually. The
	// password may contain "@" or "/", so this runs up to the last "@"
	// before a space or a quote.
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^\s"'<>]*@`), "${1}***@"},
	{regexp.MustCompile(`(?i)\b((?:proxy-)?authorization["']?\s*[:=]\s*["']?)(?:(?:basic|bearer|token|digest|negotiate)\s+)?[^\s"',;]+`), "${1}***"},
	{regexp.MustCompile(`(?i)\b((?:password|passwd|passphrase|secret|access_token|api_key)["']?\s*[:=]\s*["']?)[^\s"',;&]+`), "${1}***"},
}

// Secrets replaces anything that looks like a token or a password.
func Secrets(s string) string {
	for _, r := range secrets {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}

// Scrubber hides who and where from text that's about to leave the
// computer: the home and vault folders, and with Names set, repos and
// profiles too.
type Scrubber struct {
	Home, Vault string
	// Names are repos as "owner/name", as GitHub calls them or as their
	// folders are called, and Logins profiles; both are hidden if set.
	Names, Logins []string
	// HideNames also hides every repo address, known or not.
	HideNames bool

	ready  bool
	known  map[string]bool
	logins *regexp.Regexp
}

const (
	hiddenRepo    = "<repo>"
	hiddenProfile = "<profile>"
)

var (
	// A repo's address, and its folder inside the vault or among the
	// vault's own folders. The separator may be escaped, as in JSON.
	repoURL   = regexp.MustCompile(`(?i)(github\.com[/:](?:repos/|users/)?)[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)?`)
	repoPath  = regexp.MustCompile(`(<vault>(?:/|\\{1,2}))([^\s/\\"'<>]+)((?:/|\\{1,2})[^\s/\\"'<>:]+)?`)
	innerPath = regexp.MustCompile(`((?:opened|removed|staging)(?:/|\\{1,2}))[^\s/\\"'<>]+`)
	word      = regexp.MustCompile(`[A-Za-z0-9._-]+`)
)

func (c *Scrubber) prepare() {
	c.ready = true
	c.known = make(map[string]bool, len(c.Names))
	for _, n := range c.Names {
		c.known[strings.ToLower(n)] = true
	}
	owners := slices.Clone(c.Logins)
	if len(owners) > 0 {
		for i, o := range owners {
			owners[i] = regexp.QuoteMeta(o)
		}
		// Longest first, so one that starts with another is hidden whole.
		slices.SortFunc(owners, func(a, b string) int { return len(b) - len(a) })
		c.logins = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9-])(?:` + strings.Join(owners, "|") + `)($|[^A-Za-z0-9-])`)
	}
}

// Clean returns the text without what it hides.
func (c *Scrubber) Clean(s string) string {
	if !c.ready {
		c.prepare()
	}
	s = Secrets(s)
	s = replacePath(s, c.Vault, "<vault>")
	s = replacePath(s, c.Home, "~")
	if !c.HideNames {
		return s
	}
	s = repoURL.ReplaceAllString(s, "${1}"+hiddenRepo)
	s = innerPath.ReplaceAllString(s, "${1}"+hiddenRepo)
	s = repoPath.ReplaceAllStringFunc(s, func(m string) string {
		p := repoPath.FindStringSubmatch(m)
		if strings.HasPrefix(p[2], ".") || p[3] == "" { // .starvault, or one level only
			if p[3] == "" && !strings.HasPrefix(p[2], ".") {
				return p[1] + hiddenRepo
			}
			return m
		}
		return p[1] + hiddenRepo
	})
	s = c.hideKnown(s)
	if c.logins != nil {
		// Twice: neighbours share the character between them.
		for range 2 {
			s = c.logins.ReplaceAllString(s, "${1}"+hiddenProfile+"${2}")
		}
	}
	return s
}

// hideKnown replaces "owner/name" pairs that are repos of this vault.
func (c *Scrubber) hideKnown(s string) string {
	if len(c.known) == 0 {
		return s
	}
	at := word.FindAllStringIndex(s, -1)
	var b strings.Builder
	last := 0
	for i := 0; i+1 < len(at); i++ {
		sep := s[at[i][1]:at[i+1][0]]
		if sep != "/" && sep != `\` && sep != `\\` {
			continue
		}
		name := strings.TrimRight(s[at[i+1][0]:at[i+1][1]], ".")
		pair := strings.ToLower(s[at[i][0]:at[i][1]] + "/" + name)
		if !c.known[pair] && !c.known[strings.TrimSuffix(pair, ".git")] {
			continue
		}
		b.WriteString(s[last:at[i][0]])
		b.WriteString(hiddenRepo)
		last = at[i+1][0] + len(name)
		i++
	}
	b.WriteString(s[last:])
	return b.String()
}

// replacePath replaces a folder's path, however its separators are written:
// plain, escaped as in JSON, or with slashes on Windows.
func replacePath(s, path, with string) string {
	path = strings.TrimRight(path, `/\`)
	if len(path) < 2 {
		return s
	}
	forms := []string{path, strings.ReplaceAll(path, `\`, `\\`), strings.ReplaceAll(path, `\`, "/")}
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	for _, f := range slices.Compact(forms) {
		// Windows and macOS don't care about case, so neither does this.
		re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(f) + `($|[^A-Za-z0-9._-])`)
		s = re.ReplaceAllString(s, strings.ReplaceAll(with, "$", "$$")+"${1}")
	}
	return s
}
