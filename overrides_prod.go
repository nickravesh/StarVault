//go:build production

package main

import (
	"starvault/core/gitengine"
	"starvault/core/vault"
)

// devOverrides is empty in release builds: they always talk to GitHub.
type devOverrides struct {
	githubAPI string
}

func overrides() devOverrides { return devOverrides{} }

func newGit(dataDir, vaultPath string, _ devOverrides) (vault.Git, error) {
	return gitengine.New(gitengine.Options{AppDir: dataDir, SafeDirs: []string{vaultPath}})
}
