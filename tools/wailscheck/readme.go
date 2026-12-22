package main

import (
	"fmt"
	"net/http"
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
// The app's frame runs no scripts. This one may, only to click its own links.
type readmeCheck struct {
	mu   sync.Mutex
	hits map[string]int
}

const readmeCheckPage = `<!DOCTYPE html><meta charset="utf-8">
<iframe name="links" hidden></iframe>
<p>README <a id="stay" target="links" href="/readme/link/1">a link</a> <a id="top" target="_top" href="/readme/top">out of the frame</a>
<img src="/readme/image"></p>
<script>
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  (async () => {
    document.getElementById("top").click();
    await sleep(300);
    document.getElementById("stay").click();
    await sleep(700);
    parent.postMessage({ readmeStayed: location.pathname }, "*");
  })();
</script>`

func (c *readmeCheck) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/readme/page":
			c.hit("page")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; img-src data:; frame-src 'self' wails: http://wails.localhost")
			fmt.Fprint(w, readmeCheckPage)
		case "/readme/link/1":
			c.hit("link")
			w.WriteHeader(http.StatusNoContent)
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

// report turns what the handler saw, and what the page said, into checks.
func (c *readmeCheck) report(r *results, page map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	stayed, _ := page["readmeStayed"].(string)
	r.check("a link in a README frame reaches the app, and the frame stays", true,
		c.hits["page"] == 1 && c.hits["link"] == 1 && stayed == "/readme/page",
		fmt.Sprintf("page loads: %d; link requests: %d; the frame was then at %q", c.hits["page"], c.hits["link"], stayed))
	r.check("a README frame can't replace the window or load what its policy forbids", true,
		c.hits["page"] == 1 && c.hits["top"] == 0 && c.hits["image"] == 0,
		fmt.Sprintf("requests from a link out of the frame: %d; from a forbidden image: %d", c.hits["top"], c.hits["image"]))
}
