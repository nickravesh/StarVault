package readme

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	nethtml "golang.org/x/net/html"
)

// repoWith makes a repo folder with the given files.
func repoWith(t testing.TB, files map[string]string) Repo {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Repo{Dir: dir, FullName: "o/r", Branch: "main"}
}

func render(t testing.TB, repo Repo, images bool) Doc {
	t.Helper()
	d, err := Render(repo, "/readme/key", images)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const png = "\x89PNG\r\n\x1a\n0000"

var (
	safeTags = strings.Fields(`html head body h1 h2 h3 h4 h5 h6 p br hr div span center section strong b em i u s del ins mark small sub sup q
		cite abbr code pre kbd samp var tt blockquote ul ol li dl dt dd details summary table caption thead tbody tfoot tr th td a img`)
	safeAttrs = strings.Fields(`id name title align start colspan rowspan open width height alt href src target loading class`)
)

// unsafe says what's wrong with a rendered README, read the way a browser
// reads it, or "".
func unsafe(d Doc, images bool) string {
	doc, err := nethtml.Parse(strings.NewReader(d.Body))
	if err != nil {
		return err.Error()
	}
	for n := range doc.Descendants() {
		if n.Type == nethtml.CommentNode {
			return "a comment got through: " + n.Data
		}
		if n.Type != nethtml.ElementNode {
			continue
		}
		if !slices.Contains(safeTags, n.Data) || n.Namespace != "" {
			return "<" + n.Data + "> got through"
		}
		for _, a := range n.Attr {
			if !slices.Contains(safeAttrs, a.Key) {
				return fmt.Sprintf("<%s %s=%q> got through", n.Data, a.Key, a.Val)
			}
			switch a.Key {
			case "href":
				var i int
				if _, err := fmt.Sscanf(a.Val, "/readme/key/%d", &i); !strings.HasPrefix(a.Val, "#") && (err != nil || i >= len(d.Links)) {
					return "a link leads to " + a.Val
				}
			case "src":
				if !strings.HasPrefix(a.Val, "data:image/") && !(images && strings.HasPrefix(a.Val, "https://")) {
					return "an image is loaded from " + a.Val
				}
			case "target":
				if a.Val != "links" {
					return "a link opens in " + a.Val
				}
			case "class":
				if a.Val != "picture" {
					return "the class " + a.Val + " got through"
				}
			}
		}
	}
	for _, l := range d.Links {
		u, err := url.Parse(l)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "mailto") {
			return "a link opens " + l
		}
		if strings.ContainsAny(l, " \"<>\n\r\t`") {
			return fmt.Sprintf("a link isn't escaped: %q", l)
		}
	}
	return ""
}

// Nothing in the corpus of attacks survives, with images on or off.
func TestAttacks(t *testing.T) {
	corpus, err := os.ReadFile("testdata/attacks.md")
	if err != nil {
		t.Fatal(err)
	}
	attacks := strings.Split(strings.ReplaceAll(string(corpus), "\r\n", "\n"), "%%%\n")
	if len(attacks) < 80 {
		t.Fatalf("only %d attacks in the corpus", len(attacks))
	}
	// All at once too: one may break out of what another opened.
	attacks = append(attacks, strings.Join(attacks, "\n\n"), strings.Join(attacks, " "))
	for _, a := range attacks {
		for _, images := range []bool{false, true} {
			d := render(t, repoWith(t, map[string]string{"README.md": a, "a.png": png, "x.png": png}), images)
			if bad := unsafe(d, images); bad != "" {
				t.Errorf("%s\nin:  %.300s\nout: %.300s", bad, a, d.Body)
			}
		}
	}
}

func FuzzRender(f *testing.F) {
	corpus, _ := os.ReadFile("testdata/attacks.md")
	for _, a := range strings.Split(string(corpus), "%%%\n") {
		f.Add(a)
	}
	repo := repoWith(f, map[string]string{"README.md": "x", "x.png": png})
	f.Fuzz(func(t *testing.T, text string) {
		if err := os.WriteFile(filepath.Join(repo.Dir, "README.md"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		d := render(t, repo, true)
		if took := time.Since(start); took > 3*renderTime {
			t.Errorf("%d bytes took %s", len(text), took)
		}
		if bad := unsafe(d, true); bad != "" {
			t.Errorf("%s\nin:  %q\nout: %q", bad, text, d.Body)
		}
	})
}

// A README reads like it does on GitHub.
func TestRender(t *testing.T) {
	repo := repoWith(t, map[string]string{
		"docs/README.md": "not this one",
		"README.zh.md":   "nor this translation",
		"img/logo.png":   png,
		"img/logo.svg":   `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
		"README.md": `# Tiny *JSON* parser!

<p align="center"><img src="img/logo.png" width="120" alt="Logo"> <img src="/img/logo.svg" alt="Vector"></p>

![build](https://ci.example/badge.svg) ![ours](https://raw.githubusercontent.com/O/R/main/img/logo.png)
![missing](img/none.png)

- [x] done
- [ ] not yet

| a | b |
|---|:-:|
| 1 | ~~2~~ |

[Usage](#usage), [guide](docs/guide.md#start), [root](/LICENSE), [issues](../../issues), <https://ok.example/a?b=1&c=2>,
[mail](mailto:hi@example.com), [bad](javascript:alert(1))

## Usage
## Usage
## Größe & 文档
`,
	})
	d := render(t, repo, false)
	for _, want := range []string{
		`<h1><span id="tiny-json-parser"></span>Tiny <em>JSON</em> parser!</h1>`,
		`<p align="center"><img src="data:image/png;base64,`, `alt="Logo" width="120">`,
		`<img src="data:image/svg+xml;base64,`,
		`<span class="picture">build</span>`, `<span class="picture">missing</span>`, `alt="ours">`,
		`☑ done`, `☐ not yet`, `<del>2</del>`, `<a href="#usage">Usage</a>`,
		`<span id="usage"></span>`, `<span id="usage-1"></span>`, `<span id="größe--文档"></span>`,
		`, bad</p>`, `<th align="center">b</th>`,
	} {
		if !strings.Contains(d.Body, want) {
			t.Errorf("missing %s in:\n%s", want, d.Body)
		}
	}
	links := []string{
		"https://github.com/o/r/blob/HEAD/docs/guide.md#start", "https://github.com/o/r/blob/HEAD/LICENSE",
		"https://github.com/o/r/issues", "https://ok.example/a?b=1&c=2", "mailto:hi@example.com",
	}
	if !slices.Equal(d.Links, links) {
		t.Errorf("links: %q", d.Links)
	}
	if d.Name != "README.md" || d.RemoteImages != 1 || d.Truncated {
		t.Errorf("doc: %s, %d remote images, truncated %v", d.Name, d.RemoteImages, d.Truncated)
	}
	if d := render(t, repo, true); !strings.Contains(d.Body, `<img src="https://ci.example/badge.svg" alt="build"`) || d.RemoteImages != 1 {
		t.Errorf("with images: %s", d.Body)
	}
}

func TestWhichFile(t *testing.T) {
	for _, c := range []struct {
		files []string
		want  string
	}{
		{[]string{"README", "readme.md", "readme.txt"}, "readme.md"},
		{[]string{"README.rst", "docs/README.md"}, "README.rst"},
		{[]string{"docs/Readme.markdown"}, "docs/Readme.markdown"},
		{[]string{".github/README.md", "README.md"}, ".github/README.md"},
		{[]string{"README.zh.md", "READMEFIRST", "main.go"}, ""},
	} {
		files := map[string]string{}
		for _, f := range c.files {
			files[f] = "<b>" + f + "</b>"
		}
		d, err := Render(repoWith(t, files), "/readme/key", false)
		if c.want == "" {
			if err != ErrNone {
				t.Errorf("%v: %v", c.files, err)
			}
			continue
		}
		if err != nil || d.Name != c.want {
			t.Errorf("%v: %q %v, want %s", c.files, d.Name, err, c.want)
		}
		if plain := !strings.HasSuffix(c.want, "md") && !strings.HasSuffix(c.want, "markdown"); plain != strings.Contains(d.Body, "&lt;b&gt;") {
			t.Errorf("%s was read the wrong way: %s", c.want, d.Body)
		}
	}
}

// Nothing outside the repo is read, whatever a README or a link in the
// folder says.
func TestStaysInside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making symlinks needs a privilege on Windows")
	}
	const secret = "top-secret"
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.png"), []byte(png+secret), 0o600)
	os.WriteFile(filepath.Join(outside, "README.md"), []byte(secret), 0o600)

	repo := repoWith(t, map[string]string{"README.md": "![a](link.png) ![b](dir/secret.png) ![c](../" + filepath.Base(outside) + "/secret.png) ![d](/../../secret.png) ![e](" + outside + "/secret.png)"})
	os.Symlink(filepath.Join(outside, "secret.png"), filepath.Join(repo.Dir, "link.png"))
	os.Symlink(outside, filepath.Join(repo.Dir, "dir"))
	if d := render(t, repo, false); strings.Contains(d.Body, "data:") {
		t.Errorf("an image outside the repo was read: %s", d.Body)
	}

	link := repoWith(t, map[string]string{"main.go": "x"})
	os.Symlink(filepath.Join(outside, "README.md"), filepath.Join(link.Dir, "README.md"))
	if d, err := Render(link, "/readme/key", false); err != ErrNone {
		t.Errorf("a README outside the repo was read: %+v %v", d, err)
	}
	if text, _ := Text(link.Dir); strings.Contains(text, secret) {
		t.Error("Find's text came from outside the repo")
	}
	// One that stays inside is fine.
	os.Remove(filepath.Join(link.Dir, "README.md"))
	os.WriteFile(filepath.Join(link.Dir, "real.md"), []byte("inside"), 0o644)
	os.Symlink("real.md", filepath.Join(link.Dir, "README.md"))
	if d := render(t, link, false); !strings.Contains(d.Body, "inside") {
		t.Errorf("a link inside the repo: %s", d.Body)
	}
}

// slower is how much longer things may take under the race detector.
var slower time.Duration = 1

// READMEs made to be slow or huge are still shown quickly.
func TestHostileSizes(t *testing.T) {
	n := maxSource
	for name, text := range map[string]string{
		"quotes":     strings.Repeat(">", n),
		"lists":      strings.Repeat("- ", n/2),
		"brackets":   strings.Repeat("[", n),
		"images":     strings.Repeat("![", n/2),
		"links":      strings.Repeat("[a](", n/4),
		"emphasis":   strings.Repeat("*a **b ", n/7),
		"divs":       strings.Repeat("<div>", n/5),
		"tags":       strings.Repeat("<a ", n/3),
		"backticks":  strings.Repeat("`a``b", n/5),
		"entities":   strings.Repeat("&#", n/2),
		"footnotes":  strings.Repeat("[^1]", n/4) + "\n\n[^1]: x",
		"table":      strings.Repeat("|a", n/8) + "\n" + strings.Repeat("|-", n/8) + "\n" + strings.Repeat("|b", n/8),
		"nested":     strings.Repeat("> - ", 20) + strings.Repeat("x\n"+strings.Repeat("> - ", 20), n/82),
		"parens":     strings.Repeat("[a](", n/8) + strings.Repeat(")", n/8),
		"autolinks":  strings.Repeat("http://a.b(", n/11),
		"underlines": strings.Repeat("_", n),
		"comments":   strings.Repeat("<!--", n/4),
		"references": strings.Repeat("[a]: x\n", n/14) + strings.Repeat("[a] ", n/8),
	} {
		d, took := Doc{}, time.Duration(0)
		start := time.Now()
		d = render(t, repoWith(t, map[string]string{"README.md": text + "tail that's cut off"}), false)
		took = time.Since(start)
		if took > 3*renderTime*slower {
			t.Errorf("%s took %s", name, took)
		}
		t.Logf("%-10s %6d ms, %d KB", name, took.Milliseconds(), len(d.Body)>>10)
	}
	d := render(t, repoWith(t, map[string]string{"README.md": strings.Repeat("é", n)}), false)
	if !d.Truncated || strings.Contains(d.Body, "\ufffd") {
		t.Errorf("a long README: truncated %v", d.Truncated)
	}
	big := map[string]string{"README.md": strings.Repeat("![x](big.png)\n", 10), "big.png": png + strings.Repeat("0", maxImage-100)}
	if d := render(t, repoWith(t, big), false); len(d.Body) > maxImagesTotal*3/2 || strings.Count(d.Body, "data:") != 4 {
		t.Errorf("images: %d MB, %d embedded", len(d.Body)>>20, strings.Count(d.Body, "data:"))
	}
}

func TestText(t *testing.T) {
	repo := repoWith(t, map[string]string{"README.md": "# Bubble *tea*\n\n<script>var hidden</script>\n\nFor &amp; from [Go](https://x.example)\n\n```\ncode here\n```"})
	got, err := Text(repo.Dir)
	if err != nil || got != "Bubble tea For & from Go code here" {
		t.Errorf("%q %v", got, err)
	}
	if got, err := Text(repoWith(t, map[string]string{"main.go": "x"}).Dir); got != "" || err != nil {
		t.Errorf("no README: %q %v", got, err)
	}
	long := repoWith(t, map[string]string{"README.md": strings.Repeat("wörd ", 20000)})
	if got, _ := Text(long.Dir); len(got) > maxText || len(got) < maxText-10 {
		t.Errorf("%d bytes of text", len(got))
	}
}

func TestServer(t *testing.T) {
	var opened []string
	s := NewServer(func(u string) error { opened = append(opened, u); return nil })
	h := s.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "the app") }))
	get := func(method, p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, p, nil))
		return w
	}
	repo := repoWith(t, map[string]string{"README.md": "[a](https://a.example) ![b](https://b.example/x.png)"})
	v, err := s.Show(repo, false)
	if err != nil {
		t.Fatal(err)
	}
	w := get("GET", v.Address)
	csp := w.Header().Get("Content-Security-Policy")
	if w.Code != 200 || !strings.Contains(w.Body.String(), ">a</a>") || !strings.Contains(csp, "default-src 'none'") ||
		strings.Contains(csp, "script-src") || strings.Contains(csp, "https:") || !bytes.Contains(w.Body.Bytes(), []byte(csp)) {
		t.Errorf("page: %d %s\n%s", w.Code, csp, w.Body)
	}
	if w := get("GET", v.Address+"/0"); w.Code != http.StatusNoContent || !slices.Equal(opened, []string{"https://a.example"}) {
		t.Errorf("a click: %d %v", w.Code, opened)
	}
	for _, p := range []string{v.Address + "/1", v.Address + "/-1", v.Address + "/x", v.Address + "/", "/readme/", "/readme/guess", "/readme/guess/0"} {
		if w := get("GET", p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if w := get("POST", v.Address+"/0"); w.Code != http.StatusNotFound || len(opened) != 1 {
		t.Errorf("a POST: %d %v", w.Code, opened)
	}
	if w := get("GET", "/index.html"); w.Body.String() != "the app" {
		t.Errorf("the app's own files: %s", w.Body)
	}

	shown, _ := s.Show(repo, true)
	if csp := get("GET", shown.Address).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src data: https:;") {
		t.Errorf("with images: %s", csp)
	}
	for range kept {
		if _, err := s.Show(repo, false); err != nil {
			t.Fatal(err)
		}
	}
	if w := get("GET", v.Address); w.Code != http.StatusNotFound || len(s.pages) != kept {
		t.Errorf("an old page is still served: %d, %d kept", w.Code, len(s.pages))
	}
}
