package github

import (
	"fmt"
	"testing"
)

func TestParseRepoRef(t *testing.T) {
	good := map[string]string{
		"charmbracelet/bubbletea":                                    "charmbracelet/bubbletea",
		"  charmbracelet/bubbletea  ":                                "charmbracelet/bubbletea",
		"charmbracelet/bubbletea.git":                                "charmbracelet/bubbletea",
		"https://github.com/charmbracelet/bubbletea":                 "charmbracelet/bubbletea",
		"http://www.github.com/charmbracelet/bubbletea/":             "charmbracelet/bubbletea",
		"github.com/charmbracelet/bubbletea?tab=readme#install":      "charmbracelet/bubbletea",
		"https://github.com/charmbracelet/bubbletea/tree/main/docs":  "charmbracelet/bubbletea",
		"https://github.com/charmbracelet/bubbletea/issues/12#x":     "charmbracelet/bubbletea",
		"https://github.com/charmbracelet/bubbletea.git":             "charmbracelet/bubbletea",
		"git@github.com:charmbracelet/bubbletea.git":                 "charmbracelet/bubbletea",
		"ssh://git@github.com/charmbracelet/bubbletea.git":           "charmbracelet/bubbletea",
		"ssh://git@github.com:22/charmbracelet/bubbletea":            "charmbracelet/bubbletea",
		"git+https://github.com/charmbracelet/bubbletea.git":         "charmbracelet/bubbletea",
		"https://user:secret@github.com/charmbracelet/bubbletea.git": "charmbracelet/bubbletea",
		"<https://github.com/a/b.c_d-e>":                             "a/b.c_d-e",
	}
	for in, want := range good {
		if r := ParseRepoRef(in); r.FullName != want {
			t.Errorf("%q: got %q, want %q", in, r.FullName, want)
		}
	}
	for _, in := range []string{"", "bubbletea", "a/b/c", "https://github.com/charmbracelet", "https://github.com/topics/tui",
		"https://github.com/orgs/charmbracelet/repositories", "https://github.com/a/..", "../..", "a/..", "-a/b", "https://github.com.evil.example/a/b",
		"https://gitlab.com/a/b", "gitlab.com/a/b", "git@bitbucket.org:a/b.git", "file:///etc/passwd", "https://github.com/a/b%2F..%2F..%2Fc", "a/b\x00c"} {
		if r := ParseRepoRef(in); r.FullName != "" {
			t.Errorf("%q shouldn't name a repo: %q", in, r.FullName)
		}
	}
	if r := ParseRepoRef("https://gitlab.com/a/b"); r.OtherHost != "gitlab.com" {
		t.Errorf("another site is named: %+v", r)
	}
}

func TestParseRepoRefs(t *testing.T) {
	got := ParseRepoRefs("git clone https://github.com/a/one.git\r\n- [two](https://github.com/a/two) and a/three\n\nA/ONE\nnot a repo\nhttps://gitlab.com/x/y, a/four\n")
	s := ""
	for _, r := range got {
		s += fmt.Sprintf("%s|%s|%s\n", r.FullName, r.OtherHost, r.Input)
	}
	want := "a/one||https://github.com/a/one.git\na/two||https://github.com/a/two\na/three||a/three\n||not a repo\n|gitlab.com|https://gitlab.com/x/y\na/four||a/four\n"
	if s != want {
		t.Errorf("got\n%s\nwant\n%s", s, want)
	}
}
