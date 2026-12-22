// Package readme finds, renders and serves a kept repo's README (system
// design §5.2). A README is written by strangers, so it's read only from
// inside the repo's folder, sanitised with a fixed allowlist, and shown in a
// frame that runs no scripts and can't reach the app.
package readme

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	// maxSource is how much of a README is rendered.
	maxSource = 512 << 10
	// maxDepth is how deeply quotes and lists may nest. Deeper is an attack
	// on the renderer, so the file is shown as plain text.
	maxDepth = 40
)

// ErrNone means the repo has no README.
var ErrNone = errors.New("no README")

// source is a README as it's in the folder.
type source struct {
	path      string // inside the repo, with slashes: "docs/README.md"
	text      string
	truncated bool
	markdown  bool
}

// read finds the README the way GitHub does: in .github, then the root,
// then docs. Nothing outside root is read: links that lead out of it fail.
func read(root *os.Root) (source, error) {
	for _, dir := range []string{".github", ".", "docs"} {
		d, err := root.Open(dir)
		if err != nil {
			continue
		}
		entries, _ := d.ReadDir(-1)
		d.Close()
		best, rank := "", 0
		for _, e := range entries {
			if r := rankName(e.Name()); r > rank || (r == rank && r > 0 && e.Name() < best) {
				best, rank = e.Name(), r
			}
		}
		if rank == 0 {
			continue
		}
		src := source{path: path.Join(dir, best), markdown: rank >= 4}
		b, truncated, err := readFile(root, src.path, maxSource)
		if err != nil {
			continue
		}
		src.truncated = truncated
		src.text = strings.ToValidUTF8(strings.TrimPrefix(string(b), "\ufeff"), "\ufffd")
		if src.markdown && tooDeep(src.text) {
			src.markdown = false
		}
		return src, nil
	}
	return source{}, ErrNone
}

// rankName says how good a file name is for the README; 0 isn't one.
func rankName(name string) int {
	lower := strings.ToLower(name)
	base, ext, _ := strings.Cut(lower, ".")
	if base != "readme" {
		return 0
	}
	switch ext {
	case "md":
		return 5
	case "markdown", "mdown", "mkdn", "mkd":
		return 4
	case "":
		return 3
	case "rst", "txt", "adoc", "asciidoc", "org", "rdoc", "textile":
		return 2
	default:
		return 0 // README.zh.md and the like are translations
	}
}

// readFile reads up to limit bytes of a regular file inside root.
func readFile(root *os.Root, name string, limit int64) (b []byte, truncated bool, err error) {
	// Stat first: opening a pipe someone put in the folder would wait.
	st, err := root.Stat(name)
	if err != nil {
		return nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, false, fs.ErrInvalid
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	b, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(b)) <= limit {
		return b, false, nil
	}
	b = b[:limit]
	// Don't end in the middle of a character.
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				b = b[:i]
			}
			break
		}
	}
	return b, true, nil
}

// tooDeep reports whether a line opens more quotes and lists than any
// README needs.
func tooDeep(text string) bool {
	for line := range strings.Lines(text) {
		depth := 0
	markers:
		for i := 0; i < len(line); i++ {
			switch c := line[i]; {
			case c == ' ' || c == '\t':
				continue
			case c == '>':
				depth++
				continue
			case (c == '-' || c == '*' || c == '+') && i+1 < len(line) && (line[i+1] == ' ' || line[i+1] == '\t'):
				depth++
				continue
			}
			break markers
		}
		if depth > maxDepth {
			return true
		}
	}
	return false
}
