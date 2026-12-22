// Command fakegithub serves a fake GitHub API and local git repos, so a
// development build of StarVault can be run end to end without the network:
//
//	go run ./tools/fakegithub -root /tmp/sv-fixtures
//
// It prints the two environment variables to start the app with. Release
// builds ignore them (the overrides are compiled out with -tags production).
//
// It also prints a control URL that changes things the way they change on
// GitHub, for trying the living vault by hand (the development self-test
// uses it too):
//
//	curl "$STARVAULT_FAKE_CONTROL/push?repo=spf13/cobra"
//	curl "$STARVAULT_FAKE_CONTROL/rewrite?repo=spf13/cobra"
//	curl "$STARVAULT_FAKE_CONTROL/branch?repo=spf13/cobra&name=feature"
//	curl "$STARVAULT_FAKE_CONTROL/delete-branch?repo=spf13/cobra&name=feature"
//	curl "$STARVAULT_FAKE_CONTROL/unstar?repo=spf13/cobra"   (and /star)
//	curl "$STARVAULT_FAKE_CONTROL/add?repo=new/repo"         (a new repo, starred)
//	curl "$STARVAULT_FAKE_CONTROL/rename?repo=spf13/cobra&to=spf13/cobra2"
//	curl "$STARVAULT_FAKE_CONTROL/delete?repo=spf13/cobra"   (and /block?reason=dmca, /restore)
//	curl "$STARVAULT_FAKE_CONTROL/offline"                   (the API can't be reached; /online ends it)
//	curl "$STARVAULT_FAKE_CONTROL/log"
//
// With -churn 2s it changes a random repo every 2 seconds.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"starvault/core/testsupport"
)

var owners = []string{"charmbracelet", "spf13", "toolsmith", "maya-dev", "orbit", "acme-labs", "fernlab", "quietbyte"}
var words = []string{"bubbletea", "cobra", "fastjson", "dotfiles", "engine", "lipgloss", "viper", "parser", "glow", "atlas",
	"ripple", "lantern", "harbor", "compass", "meadow", "ember", "cinder", "summit", "beacon", "willow"}
var langs = []string{"Go", "Rust", "TypeScript", "Python", "C", "Zig", ""}

// richReadme has what a README may hold: a script, a picture in the repo
// and one elsewhere, links, and a word that's nowhere else.
const richReadme = `# Lantern

<p align="center"><img src="logo.png" alt="Lantern's logo" width="48"></p>
<script>document.title = "a README ran a script"</script>

![build](https://ci.invalid/badge.svg) A quiet little thing, good for zanzibarite collectors.

## Usage

See the [guide](docs/guide.md), the [site](https://lantern.invalid/) or [below](#licence).

~~~go
lantern.Light("the way")
~~~

| Option | Default |
|--------|--------:|
| glow   | 11      |

- [x] light
- [ ] dark

## Licence

> MIT, as ever.
`

// logo is a small PNG.
var logo = func() string {
	img := image.NewRGBA(image.Rect(0, 0, 48, 48))
	for i := range 48 * 48 {
		img.Set(i%48, i/48, color.RGBA{uint8(200 + i%48), uint8(120 + i/48), 60, 255})
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.String()
}()

// fakeToken is a token the fake GitHub accepts. It opens nothing.
const fakeToken = "github_pat_fake0fake0fake0fake0fake"

func main() {
	root := flag.String("root", "", "folder for the fixture repos (created; required)")
	n := flag.Int("n", 60, "number of starred repos")
	login := flag.String("login", "maya-dev", "the fake user's login")
	delay := flag.Duration("delay", 400*time.Millisecond, "delay per API request, to make streaming visible")
	churn := flag.Duration("churn", 0, "change a random repo this often (0: never)")
	seed := flag.Int64("seed", 1, "random seed for -churn")
	flag.Parse()
	if *root == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := os.MkdirAll(*root, 0o755); err != nil {
		log.Fatal(err)
	}
	fx := testsupport.NewGitFixtures(*root)
	gh := testsupport.NewFakeGitHub()
	defer gh.Close()
	gh.Delay = *delay

	u := &testsupport.FakeUser{ID: 4242, Login: *login, Name: "Maya Chen"}
	now := time.Now().UTC()
	for i := 0; i < *n; i++ {
		full := fmt.Sprintf("%s/%s", owners[i%len(owners)], words[i%len(words)])
		if i >= len(words) {
			full = fmt.Sprintf("%s-%d", full, i/len(words)+1)
		}
		spec := testsupport.FixtureSpec{FullName: full, Commits: 1 + i%4,
			Files: map[string]string{"README.md": "# " + full + "\n\nA fixture repo for StarVault.\n", "main.go": "package main\n"}}
		sizeKB := int64(20 + (i*7919)%9000)
		switch i {
		case 3, 17, 29: // big enough to watch the progress bar
			spec.BigFileBytes = 40 << 20
			sizeKB = 41 << 10
		case 7: // 2.5 GB on GitHub: current version only
			sizeKB = 2500 << 10
		case 13: // 20 GB on GitHub: waits for your OK
			sizeKB = 20 << 20
		}
		if err := fx.Add(spec); err != nil {
			log.Fatalf("fixture %s: %v", full, err)
		}
		u.Starred = append(u.Starred, testsupport.FakeStar{
			StarredAt: now.Add(-time.Duration(i) * 37 * time.Hour),
			Repo: &testsupport.FakeRepo{ID: int64(1000 + i), FullName: full, SizeKB: sizeKB, DefaultBranch: "main",
				Description: "A fixture repo for trying StarVault", Language: langs[i%len(langs)],
				Topics: []string{"fixture"}, PushedAt: now.Add(-time.Duration(i) * time.Hour), Stars: 10 * i},
		})
	}
	gh.AddUser(u)
	// A second profile to follow: a few repos of their own, and some that
	// the first one starred too.
	sam := &testsupport.FakeUser{ID: 9002, Login: "sam-ops", Name: "Sam Ops"}
	for i := range 6 {
		full := fmt.Sprintf("samsown/%s", words[i])
		if err := fx.Add(testsupport.FixtureSpec{FullName: full, Commits: 2,
			Files: map[string]string{"README.md": "# " + full + "\n\nOne of Sam's own.\n"}}); err != nil {
			log.Fatalf("fixture %s: %v", full, err)
		}
		sam.Starred = append(sam.Starred, testsupport.FakeStar{StarredAt: now.Add(-time.Duration(i) * 11 * time.Hour),
			Repo: &testsupport.FakeRepo{ID: int64(5000 + i), FullName: full, SizeKB: int64(30 + i), DefaultBranch: "main",
				Description: "A tool Sam uses", Language: langs[i%len(langs)], Topics: []string{"ops"}, PushedAt: now.Add(-time.Duration(i) * time.Hour), Stars: 3 * i}})
	}
	for i := 1; i < len(u.Starred) && i < 12; i += 2 {
		if u.Starred[i].Repo.SizeKB < 100<<10 {
			sam.Starred = append(sam.Starred, testsupport.FakeStar{Repo: u.Starred[i].Repo, StarredAt: now.Add(-time.Duration(100+i) * time.Hour)})
		}
	}
	gh.AddUser(sam)
	// Repos nobody starred, for adding by hand.
	for i, name := range []string{"loose/lantern", "loose/harbor", "loose/quarry"} {
		files := map[string]string{"README.md": "# " + name + "\n\nNobody starred this one.\n"}
		switch name {
		case "loose/harbor":
			files[".gitmodules"] = "[submodule \"quarry\"]\n\tpath = quarry\n\turl = ../quarry\n"
		case "loose/lantern":
			files = map[string]string{"README.md": richReadme, "logo.png": logo, "docs/guide.md": "# Guide\n"}
		}
		if err := fx.Add(testsupport.FixtureSpec{FullName: name, Commits: 2, Files: files}); err != nil {
			log.Fatalf("fixture %s: %v", name, err)
		}
		gh.AddRepo(&testsupport.FakeRepo{ID: int64(6000 + i), FullName: name, SizeKB: int64(40 + i), DefaultBranch: "main",
			Description: "A repo nobody starred", Language: "Go", PushedAt: now.Add(-time.Duration(i) * time.Hour)})
	}
	gh.AddToken(fakeToken, testsupport.FakeToken{Login: *login, Expires: now.Add(80 * 24 * time.Hour)})
	world := testsupport.NewWorld(gh, fx, *login)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	go func() { log.Fatal(http.Serve(ln, control(world))) }()

	fmt.Printf("STARVAULT_GITHUB_API=%s\nSTARVAULT_GIT_BASE=%s\n", gh.URL(), fx.BaseURL())
	fmt.Printf("STARVAULT_FAKE_CONTROL=http://%s\n", ln.Addr())
	fmt.Printf("A token it accepts: %s\n", fakeToken)
	fmt.Printf("Fake users: %s (%d stars) and sam-ops (%d).\nRepos nobody starred: loose/lantern, loose/harbor, loose/quarry. Ctrl-C to stop.\n", *login, *n, len(sam.Starred))

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if *churn > 0 {
		// The large repos stay as they are: they're held or current-only.
		big := map[int64]bool{1007: true, 1013: true}
		go func() {
			if err := world.Churn(ctx, *churn, *seed, func(id int64) bool { return big[id] }); err != nil {
				log.Printf("churn stopped: %v", err)
			}
		}()
		fmt.Printf("Changing a random repo every %s.\n", *churn)
	}
	<-ctx.Done()
}

// control serves the change endpoints listed in the package comment.
func control(w *testsupport.World) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		action := strings.Trim(r.URL.Path, "/")
		if action == "log" {
			fmt.Fprintln(rw, strings.Join(w.Log(), "\n"))
			return
		}
		if action == "offline" || action == "online" {
			w.GH.SetOffline(action == "offline")
			fmt.Fprintf(rw, "%s: done\n", action)
			return
		}
		name := r.FormValue("repo")
		if action == "add" {
			if _, err := w.Add(name); err != nil {
				http.Error(rw, err.Error(), http.StatusInternalServerError)
				return
			}
			fmt.Fprintf(rw, "%s %s: done\n", action, name)
			return
		}
		id, ok := w.Find(name)
		if !ok {
			http.Error(rw, fmt.Sprintf("no repo %q", name), http.StatusNotFound)
			return
		}
		var err error
		switch action {
		case "push":
			err = w.Push(id)
		case "rewrite":
			err = w.Rewrite(id)
		case "branch":
			err = w.Branch(id, r.FormValue("name"))
		case "delete-branch":
			err = w.DeleteBranch(id, r.FormValue("name"))
		case "unstar":
			err = w.Unstar(id)
		case "star":
			err = w.Star(id)
		case "rename":
			err = w.Rename(id, r.FormValue("to"))
		case "delete":
			err = w.Delete(id)
		case "block":
			reason := r.FormValue("reason")
			if reason == "" {
				reason = "dmca"
			}
			err = w.Block(id, reason)
		case "restore":
			err = w.Restore(id)
		default:
			http.Error(rw, "unknown action "+action, http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(rw, err.Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(rw, "%s %s: done\n", action, name)
	})
}
