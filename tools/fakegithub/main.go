// Command fakegithub serves a fake GitHub API and local git repos, so a
// development build of StarVault can be run end to end without the network:
//
//	go run ./tools/fakegithub -root /tmp/sv-fixtures
//
// It prints the two environment variables to start the app with. Release
// builds ignore them (the overrides are compiled out with -tags production).
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"starvault/core/testsupport"
)

var owners = []string{"charmbracelet", "spf13", "toolsmith", "maya-dev", "orbit", "acme-labs", "fernlab", "quietbyte"}
var words = []string{"bubbletea", "cobra", "fastjson", "dotfiles", "engine", "lipgloss", "viper", "parser", "glow", "atlas",
	"ripple", "lantern", "harbor", "compass", "meadow", "ember", "cinder", "summit", "beacon", "willow"}
var langs = []string{"Go", "Rust", "TypeScript", "Python", "C", "Zig", ""}

func main() {
	root := flag.String("root", "", "folder for the fixture repos (created; required)")
	n := flag.Int("n", 60, "number of starred repos")
	login := flag.String("login", "maya-dev", "the fake user's login")
	delay := flag.Duration("delay", 400*time.Millisecond, "delay per API request, to make streaming visible")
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

	fmt.Printf("STARVAULT_GITHUB_API=%s\nSTARVAULT_GIT_BASE=%s\n", gh.URL(), fx.BaseURL())
	fmt.Printf("Fake user: %s (%d stars). Ctrl-C to stop.\n", *login, *n)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
}
