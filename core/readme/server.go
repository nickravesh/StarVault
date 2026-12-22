package readme

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Path is where the app's handler serves READMEs.
const Path = "/readme/"

// kept is how many rendered READMEs are kept: the one on screen, and the
// few before it, whose links may still be clicked while the next one loads.
const kept = 4

//go:embed readme.css
var style string

// Server keeps the READMEs on screen and serves them to their frames. Each
// has an address nobody can guess. A click on a link asks for its number,
// and the server hands the real address to open.
type Server struct {
	open func(url string) error

	mu    sync.Mutex
	pages []page // newest last
}

type page struct {
	key    string
	doc    Doc
	images bool
}

// NewServer returns a server that opens links with open.
func NewServer(open func(url string) error) *Server { return &Server{open: open} }

// View is a README ready to be shown.
type View struct {
	// Address is what the frame loads.
	Address string `json:"address"`
	// Name is the file, inside the repo.
	Name string `json:"name"`
	// RemoteImages counts the images on other servers, shown or not.
	RemoteImages int  `json:"remoteImages"`
	Truncated    bool `json:"truncated"`
}

// Show renders a repo's README and serves it.
func (s *Server) Show(repo Repo, images bool) (View, error) {
	b := make([]byte, 16)
	rand.Read(b)
	key := hex.EncodeToString(b)
	d, err := Render(repo, Path+key, images)
	if err != nil {
		return View{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pages = append(s.pages, page{key: key, doc: d, images: images})
	if n := len(s.pages) - kept; n > 0 {
		s.pages = append([]page{}, s.pages[n:]...)
	}
	return View{Address: Path + key, Name: d.Name, RemoteImages: d.RemoteImages, Truncated: d.Truncated}, nil
}

// Handler serves READMEs, and passes everything else on.
func (s *Server) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		rest, ok := strings.CutPrefix(req.URL.Path, Path)
		if !ok {
			next.ServeHTTP(w, req)
			return
		}
		key, number, isLink := strings.Cut(rest, "/")
		p, ok := s.page(key)
		if !ok || (req.Method != http.MethodGet && req.Method != http.MethodHead) {
			http.NotFound(w, req)
			return
		}
		if !isLink {
			p.serve(w)
			return
		}
		n, err := strconv.Atoi(number)
		if err != nil || n < 0 || n >= len(p.doc.Links) {
			http.NotFound(w, req)
			return
		}
		if req.Method == http.MethodGet {
			_ = s.open(p.doc.Links[n])
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *Server) page(key string) (page, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pages {
		if p.key == key {
			return p, true
		}
	}
	return page{}, false
}

// serve writes the page. Its policy allows its own style and embedded
// images, other servers' images once the user asked for them, and the small
// hidden frame that links open in: WebKit empties a frame whose link is
// answered with nothing, so it's never the README's own. (On Windows, Wails
// hears of those links only because the window gives the README's frame the
// app's origin: frontend/src/lib/Readme.svelte.) The app's address
// is named because 'self' doesn't match a custom scheme in WebKit.
func (p page) serve(w http.ResponseWriter) {
	img := "data:"
	if p.images {
		img += " https:"
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policyFor(img))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="`)
	b.WriteString(policyFor(img))
	b.WriteString(`"><meta name="referrer" content="no-referrer"><meta name="color-scheme" content="light dark"><title>README</title><style>`)
	b.WriteString(style)
	b.WriteString(`</style></head><body><iframe name="links" title="" hidden></iframe><main>`)
	b.WriteString(p.doc.Body)
	b.WriteString(`</main></body></html>`)
	_, _ = w.Write([]byte(b.String()))
}

func policyFor(img string) string {
	return "default-src 'none'; style-src 'unsafe-inline'; img-src " + img +
		"; frame-src 'self' wails: http://wails.localhost; base-uri 'none'; form-action 'none'"
}
