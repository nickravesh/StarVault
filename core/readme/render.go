package readme

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	ghtml "github.com/yuin/goldmark/renderer/html"
	nethtml "golang.org/x/net/html"
)

const (
	maxLinks       = 5000
	maxImage       = 2 << 20 // one image from the repo
	maxImagesTotal = 8 << 20 // all of them
	maxText        = 32 << 10
)

// Repo is the repo whose README is shown.
type Repo struct {
	Dir      string // its folder
	FullName string // "owner/name"
	Branch   string // its default branch
}

// Doc is a rendered README.
type Doc struct {
	// Name is the file, inside the repo: "docs/README.md".
	Name string
	// Body is sanitised HTML. Its links are numbered: "<prefix>/3".
	Body string
	// Links are the addresses the numbers stand for: only http, https and
	// mailto.
	Links []string
	// RemoteImages counts the images on other servers.
	RemoteImages int
	// Truncated is set when only the start of a very long file is shown.
	Truncated bool
}

// Render renders a repo's README. prefix is the address links are numbered
// under. With images, pictures on other servers are loaded; without, their
// descriptions are shown, because loading one tells its server who reads.
func Render(repo Repo, prefix string, images bool) (Doc, error) {
	root, err := os.OpenRoot(repo.Dir)
	if err != nil {
		return Doc{}, err
	}
	defer root.Close()
	src, err := read(root)
	if err != nil {
		return Doc{}, err
	}
	d := Doc{Name: src.path, Truncated: src.truncated}
	var body []byte
	if src.markdown {
		if body, err = toHTML(src.text); err != nil {
			src.markdown = false
		}
	}
	if !src.markdown {
		d.Body = "<pre>" + html.EscapeString(src.text) + "</pre>"
		return d, nil
	}
	r := &rewriter{root: root, repo: repo, prefix: prefix, images: images, doc: &d, slugs: map[string]int{}}
	r.base, _ = url.Parse("https://github.com/" + repo.FullName + "/blob/HEAD/" + (&url.URL{Path: src.path}).EscapedPath())
	d.Body = r.rewrite(policy().SanitizeBytes(body))
	return d, nil
}

// Text returns the words of a repo's README for Find, up to 32 KB; "" when
// it has none.
func Text(dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	src, err := read(root)
	root.Close() // Windows can't move a folder that's open
	if err == ErrNone {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var body []byte
	if src.markdown {
		if body, err = toHTML(src.text); err != nil {
			src.markdown = false
		}
	}
	if !src.markdown {
		return cutText(strings.Join(strings.Fields(src.text), " ")), nil
	}
	var b strings.Builder
	z := nethtml.NewTokenizer(bytes.NewReader(body))
	skip := ""
	for b.Len() < maxText {
		tt := z.Next()
		if tt == nethtml.ErrorToken {
			break
		}
		switch tt {
		case nethtml.StartTagToken:
			if name, _ := z.TagName(); skip == "" && (string(name) == "script" || string(name) == "style") {
				skip = string(name)
			}
		case nethtml.EndTagToken:
			if name, _ := z.TagName(); string(name) == skip {
				skip = ""
			}
		case nethtml.TextToken:
			if skip == "" {
				for _, w := range strings.Fields(string(z.Text())) {
					b.WriteString(html.UnescapeString(w))
					b.WriteByte(' ')
				}
			}
		}
	}
	return cutText(strings.TrimSpace(b.String())), nil
}

func cutText(s string) string {
	if len(s) <= maxText {
		return s
	}
	return strings.ToValidUTF8(s[:maxText], "")
}

var markdown = sync.OnceValue(func() goldmark.Markdown {
	// Raw HTML goes through, because READMEs use it for layout. Everything
	// is sanitised afterwards.
	return goldmark.New(
		goldmark.WithExtensions(deadline{}, extension.Linkify, extension.Strikethrough, extension.TaskList, extension.Footnote,
			extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute))),
		goldmark.WithRendererOptions(ghtml.WithUnsafe()))
})

// toHTML renders Markdown, unsanitised, or gives up with errTooSlow.
func toHTML(text string) (out []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			if p != errTooSlow {
				panic(p)
			}
			out, err = nil, errTooSlow
		}
	}()
	pc := parser.NewContext()
	pc.Set(deadlineKey, time.Now().Add(renderTime))
	var b bytes.Buffer
	if err := markdown().Convert([]byte(text), &b, parser.WithContext(pc)); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// policy is everything a README may contain. There are no scripts, styles,
// frames, forms, objects, SVG or MathML, and no style, class, srcset or
// event attributes.
var policy = sync.OnceValue(func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("h1", "h2", "h3", "h4", "h5", "h6", "p", "br", "hr", "div", "span", "center", "section",
		"strong", "b", "em", "i", "u", "s", "del", "ins", "mark", "small", "sub", "sup", "q", "cite", "abbr",
		"code", "pre", "kbd", "samp", "var", "tt", "blockquote",
		"ul", "ol", "li", "dl", "dt", "dd", "details", "summary",
		"table", "caption", "thead", "tbody", "tfoot", "tr", "th", "td", "a", "img", "input")
	p.AllowAttrs("id").Matching(regexp.MustCompile(`^[\p{L}\p{N}_:.\-]{1,200}$`)).Globally()
	p.AllowAttrs("name").Matching(regexp.MustCompile(`^[\p{L}\p{N}_:.\-]{1,200}$`)).OnElements("a")
	p.AllowAttrs("title").OnElements("abbr")
	p.AllowAttrs("align").Matching(regexp.MustCompile(`(?i)^(left|right|center|justify)$`)).
		OnElements("h1", "h2", "h3", "h4", "h5", "h6", "p", "div", "table", "tr", "th", "td", "img")
	p.AllowAttrs("start").Matching(bluemonday.Integer).OnElements("ol")
	p.AllowAttrs("colspan", "rowspan").Matching(regexp.MustCompile(`^[0-9]{1,3}$`)).OnElements("th", "td")
	p.AllowAttrs("open").Matching(regexp.MustCompile(`^(|open)$`)).OnElements("details")
	p.AllowAttrs("width", "height").Matching(regexp.MustCompile(`^[0-9]{1,4}(px|%)?$`)).OnElements("img", "th", "td", "table")
	p.AllowAttrs("alt").OnElements("img")
	p.AllowAttrs("type", "checked").OnElements("input")
	// Addresses are checked, and replaced, by rewriter.
	p.AllowAttrs("href").OnElements("a")
	p.AllowAttrs("src").OnElements("img")
	p.AllowRelativeURLs(true)
	p.AllowURLSchemes("http", "https", "mailto")
	return p
})

// rewriter writes the sanitised HTML again, with every link numbered, every
// image embedded, loaded or described, and headings that can be linked to.
type rewriter struct {
	root   *os.Root
	repo   Repo
	prefix string
	base   *url.URL // the README's own address on GitHub
	images bool
	doc    *Doc
	slugs  map[string]int
	used   int // bytes of images embedded

	out     strings.Builder
	heading string          // the heading being written, with its text and
	text    strings.Builder // contents held back until its id is known
	inner   strings.Builder
}

func (r *rewriter) rewrite(clean []byte) string {
	z := nethtml.NewTokenizer(bytes.NewReader(clean))
	for {
		tt := z.Next()
		if tt == nethtml.ErrorToken {
			r.endHeading()
			return r.out.String()
		}
		t := z.Token()
		switch tt {
		case nethtml.TextToken:
			if r.heading != "" {
				r.text.WriteString(t.Data)
			}
			r.write(html.EscapeString(t.Data))
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			switch t.Data {
			case "a":
				r.link(t)
			case "img":
				r.image(t)
			case "input":
				if attr(t, "type") == "checkbox" {
					box := "☐"
					if has(t, "checked") {
						box = "☑"
					}
					r.write(box)
				}
			case "h1", "h2", "h3", "h4", "h5", "h6":
				r.endHeading()
				r.heading = t.String()
			default:
				r.write(t.String())
			}
		case nethtml.EndTagToken:
			if r.heading != "" && len(t.Data) == 2 && t.Data[0] == 'h' && t.Data != "hr" {
				r.endHeading()
				continue
			}
			r.write(t.String())
		}
	}
}

func (r *rewriter) write(s string) {
	if r.heading != "" {
		r.inner.WriteString(s)
		return
	}
	r.out.WriteString(s)
}

// endHeading writes the heading held back, with the id GitHub would give it
// so that links inside the README reach it.
func (r *rewriter) endHeading() {
	if r.heading == "" {
		return
	}
	tag, inner, text := r.heading, r.inner.String(), r.text.String()
	r.heading = ""
	r.inner.Reset()
	r.text.Reset()
	r.out.WriteString(tag)
	if slug := r.slug(text); slug != "" {
		r.out.WriteString(`<span id="` + html.EscapeString(slug) + `"></span>`)
	}
	r.out.WriteString(inner + "</" + tag[1:3] + ">")
}

func (r *rewriter) slug(text string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.IsMark(c) || c == '-' || c == '_':
			b.WriteRune(c)
		case c == ' ':
			b.WriteByte('-')
		}
	}
	s := b.String()
	if s == "" || len(s) > 200 {
		return ""
	}
	n := r.slugs[s]
	r.slugs[s]++
	if n > 0 {
		s += "-" + strconv.Itoa(n)
	}
	return s
}

func (r *rewriter) link(t nethtml.Token) {
	var b strings.Builder
	b.WriteString("<a")
	for _, k := range []string{"id", "name"} {
		if v := attr(t, k); v != "" {
			b.WriteString(" " + k + `="` + html.EscapeString(v) + `"`)
		}
	}
	href := strings.TrimSpace(attr(t, "href"))
	if frag, ok := strings.CutPrefix(href, "#"); ok {
		// GitHub writes ids as "user-content-…", and some READMEs link so.
		if f, err := url.PathUnescape(frag); err == nil {
			frag = f
		}
		frag = strings.TrimPrefix(frag, "user-content-")
		b.WriteString(` href="#` + html.EscapeString((&url.URL{Fragment: frag}).EscapedFragment()) + `"`)
	} else if to := r.address(href); to != "" && len(r.doc.Links) < maxLinks {
		r.doc.Links = append(r.doc.Links, to)
		b.WriteString(` target="links" href="` + html.EscapeString(r.prefix+"/"+strconv.Itoa(len(r.doc.Links)-1)) +
			`" title="` + html.EscapeString(to) + `"`)
	}
	b.WriteString(">")
	r.write(b.String())
}

// address turns a link into the full address it stands for on GitHub, or ""
// for one that StarVault doesn't open.
func (r *rewriter) address(href string) string {
	if href == "" || r.base == nil {
		return ""
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if u.Scheme == "" && u.Host == "" && strings.HasPrefix(u.Path, "/") {
		// GitHub reads "/docs" as the repo's docs folder.
		u.Path = "/" + r.repo.FullName + "/blob/HEAD" + u.Path
		u.RawPath = ""
	}
	u = r.base.ResolveReference(u)
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return ""
		}
	case "mailto":
	default:
		return ""
	}
	return escapeURL(u)
}

// escapeURL writes an address with everything that isn't plain in one
// percent-encoded. url.URL leaves a query, and what follows mailto:, as it
// was written.
func escapeURL(u *url.URL) string {
	var b strings.Builder
	for _, c := range []byte(u.String()) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte("\"<>`{}|\\^", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func (r *rewriter) image(t nethtml.Token) {
	src, alt := strings.TrimSpace(attr(t, "src")), attr(t, "alt")
	if src == "" {
		return
	}
	size := ""
	for _, k := range []string{"width", "height", "align"} {
		if v := attr(t, k); v != "" {
			size += " " + k + `="` + html.EscapeString(v) + `"`
		}
	}
	name, remote := r.locate(src)
	if name != "" {
		if data := r.embed(name); data != "" {
			r.write(`<img src="` + data + `" alt="` + html.EscapeString(alt) + `"` + size + `>`)
			return
		}
	}
	if remote != "" {
		r.doc.RemoteImages++
		if r.images {
			r.write(`<img src="` + html.EscapeString(remote) + `" alt="` + html.EscapeString(alt) + `"` + size + ` loading="lazy">`)
			return
		}
	}
	if alt == "" {
		return
	}
	r.write(`<span class="picture">` + html.EscapeString(alt) + `</span>`)
}

// locate says where an image is: a file in the repo, an address on another
// server, or both when a link to GitHub names a file the repo has.
func (r *rewriter) locate(src string) (name, remote string) {
	u, err := url.Parse(src)
	if err != nil || r.base == nil {
		return "", ""
	}
	if u.Scheme == "" && u.Host == "" {
		if strings.HasPrefix(u.Path, "/") {
			name = path.Clean(u.Path[1:])
		} else {
			name = path.Join(path.Dir(r.doc.Name), u.Path)
		}
		if name == ".." || strings.HasPrefix(name, "../") {
			name = ""
		}
		return name, ""
	}
	u = r.base.ResolveReference(u)
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		u.Scheme = "https"
	default:
		return "", ""
	}
	if u.Host == "" || u.User != nil {
		return "", ""
	}
	remote = escapeURL(u)
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	switch strings.ToLower(u.Host) {
	case "raw.githubusercontent.com": // owner/name/branch/path
		if len(parts) > 3 && r.ours(parts[0], parts[1], parts[2]) {
			name = path.Join(parts[3:]...)
		}
	case "github.com": // owner/name/raw/branch/path, or blob
		if len(parts) > 4 && (parts[2] == "raw" || parts[2] == "blob") && r.ours(parts[0], parts[1], parts[3]) {
			name = path.Join(parts[4:]...)
		}
	}
	if strings.HasPrefix(name, "..") {
		name = ""
	}
	return name, remote
}

func (r *rewriter) ours(owner, name, branch string) bool {
	return strings.EqualFold(owner+"/"+name, r.repo.FullName) && (branch == "HEAD" || branch == r.repo.Branch)
}

// pictures are the image types shown. An SVG in an <img> runs no scripts
// and loads nothing.
var pictures = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true}

// embed returns a repo's image as a data: address, or "" if it's too big,
// isn't an image, or isn't inside the repo.
func (r *rewriter) embed(name string) string {
	b, truncated, err := readFile(r.root, name, maxImage)
	if err != nil || truncated || len(b) == 0 || r.used+len(b) > maxImagesTotal {
		return ""
	}
	kind, _, _ := strings.Cut(http.DetectContentType(b), ";")
	if !pictures[kind] {
		if !strings.EqualFold(path.Ext(name), ".svg") || !bytes.Contains(b, []byte("<svg")) {
			return ""
		}
		kind = "image/svg+xml"
	}
	r.used += len(b)
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(b)
}

func attr(t nethtml.Token, key string) string {
	for _, a := range t.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func has(t nethtml.Token, key string) bool {
	for _, a := range t.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}
