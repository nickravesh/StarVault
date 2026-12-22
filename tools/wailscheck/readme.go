package main

import (
	"cmp"
	"fmt"
	"net/http"
	"path"
	"runtime"
	"sync"
)

// readmeCheck stands in for StarVault's README view: a page the app's own
// handler serves into a sandboxed frame. Wails has no hook for a link that
// leaves a frame, so each link points at the handler, which would open the
// browser. WebKit empties a frame whose link is answered with "no content",
// so the links open in a small hidden frame inside the page, and the page
// itself stays. Its policy names the app's address, because 'self' doesn't
// match a custom scheme in WebKit.
//
// The app's frame runs no scripts. This one may, only to click its own links
// when the page around it says so, and to report where it is.
//
// On Windows, a click in such a frame never reaches the app: Wails uses
// WebView2's older request filter, which is deprecated because of how it
// treats frames. So there the README's frame has the app's origin, and still
// no scripts ("origin"). Each system has to pass with the frame it gets; the
// other ways are measured, to notice when the stricter frame works on
// Windows, and to have something to fall back on.
type readmeCheck struct {
	mu   sync.Mutex
	hits map[string]int
}

// readmeWays are the ways besides a frame with no origin: the frame opens the
// link itself, it has the app's origin, and both.
var readmeWays = []string{"self", "origin", "origin-self"}

const readmeCheckPage = `<!DOCTYPE html><meta charset="utf-8">
<iframe name="links" hidden></iframe>
<p>README <a id="stay" target="links" href="/readme/link/1">a link</a> <a id="top" target="_top" href="/readme/top">out of the frame</a>
<img src="/readme/image"></p>
<script>
  const tell = (m) => parent.postMessage(m, "*");
  document.addEventListener("securitypolicyviolation", (e) => tell({ readmeBlocked: e.effectiveDirective + " " + e.blockedURI }));
  window.addEventListener("message", (e) => document.getElementById(e.data.click)?.click());
  setInterval(() => tell({ readmeAt: location.pathname }), 100);
</script>`

// The script here must not run in the frames with an origin. The page around
// them can reach in, and clicks for itself.
const readmeWayPage = `<!DOCTYPE html><meta charset="utf-8">
<iframe name="links" hidden></iframe>
<p><a id="self" href="/readme/link/self">self</a> <a id="origin" target="links" href="/readme/link/origin">origin</a>
<a id="origin-self" href="/readme/link/origin-self">both</a> <a id="top" target="_top" href="/readme/top">out of the frame</a>
<img src="/readme/image"></p>
<script>
  window.addEventListener("message", (e) => document.getElementById(e.data.click)?.click());
  setInterval(() => parent.postMessage({ readmeWayAt: location.pathname }, "*"), 100);
</script>`

const readmeCheckPolicy = "default-src 'none'; script-src 'unsafe-inline'; img-src data:; frame-src 'self' wails: http://wails.localhost"

func (c *readmeCheck) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/readme/page":
			c.hit("page")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", readmeCheckPolicy)
			fmt.Fprint(w, readmeCheckPage)
		case "/readme/way":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", readmeCheckPolicy)
			fmt.Fprint(w, readmeWayPage)
		case "/readme/link/self", "/readme/link/origin", "/readme/link/origin-self":
			c.hit(path.Base(req.URL.Path))
			w.WriteHeader(http.StatusNoContent)
		case "/readme/link/1":
			c.hit("link")
			w.WriteHeader(http.StatusNoContent)
		case "/readme/arrived": // asked by the page around the frame
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprint(w, c.count(cmp.Or(req.URL.Query().Get("way"), "link")))
		case "/readme/image":
			c.hit("image")
			w.WriteHeader(http.StatusNotFound)
		case "/readme/top":
			c.hit("top")
			w.WriteHeader(http.StatusNoContent)
		default:
			next.ServeHTTP(w, req)
		}
	})
}

func (c *readmeCheck) hit(what string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hits == nil {
		c.hits = map[string]int{}
	}
	c.hits[what]++
}

func (c *readmeCheck) count(what string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits[what]
}

// report turns what the handler saw, and what the page said, into checks.
func (c *readmeCheck) report(r *results, page map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	stayed, _ := page["readmeStayed"].(string)
	clicks, _ := page["readmeClicks"].(float64)
	windows := runtime.GOOS == "windows"
	r.check("a link in a README frame reaches the app, and the frame stays", !windows,
		c.hits["page"] == 1 && c.hits["link"] == 1 && clicks == 1 && stayed == "/readme/page",
		fmt.Sprintf("page loads: %d; clicks: %v; link requests: %d, the first after %v ms; the frame was then at %q; the browser blocked: %v",
			c.hits["page"], clicks, c.hits["link"], page["readmeLinkMs"], stayed, page["readmeBlocked"]))
	ways, _ := page["readmeWays"].(map[string]any)
	for _, w := range readmeWays {
		way, _ := ways[w].(map[string]any)
		stayed, _ := way["stayed"].(bool)
		ran, _ := way["ran"].(bool)
		pass := c.hits[w] == 1 && stayed && (w == "self" || !ran)
		r.check("a README link the "+w+" way", windows && w == "origin", pass,
			fmt.Sprintf("requests: %d; after %v ms; the README stayed: %v; its script ran: %v", c.hits[w], way["ms"], stayed, ran))
	}
	r.check("a README frame can't replace the window or load what its policy forbids", true,
		c.hits["page"] == 1 && c.hits["top"] == 0 && c.hits["image"] == 0,
		fmt.Sprintf("requests from a link out of the frame: %d; from a forbidden image: %d", c.hits["top"], c.hits["image"]))
}
