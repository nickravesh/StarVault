//go:build !production

package main

import (
	"log"
	"os"

	"starvault/core/gitengine"
	"starvault/core/vault"
)

// devOverrides point a development build at a fake GitHub and local git
// fixtures, for end-to-end runs without the network. Release builds
// (-tags production) compile this out.
type devOverrides struct {
	githubAPI string
	gitBase   string
}

func overrides() devOverrides {
	o := devOverrides{githubAPI: os.Getenv("STARVAULT_GITHUB_API"), gitBase: os.Getenv("STARVAULT_GIT_BASE")}
	if o.githubAPI != "" || o.gitBase != "" {
		log.Printf("development overrides: GitHub API %q, git base %q", o.githubAPI, o.gitBase)
	}
	return o
}

func newGit(dataDir, vaultPath string, o devOverrides) (vault.Git, error) {
	opts := gitengine.Options{AppDir: dataDir, SafeDirs: []string{vaultPath}}
	if o.gitBase != "" {
		gitengine.UseDevBase(&opts, o.gitBase)
	}
	return gitengine.New(opts)
}
