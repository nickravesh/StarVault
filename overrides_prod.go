//go:build production

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"starvault/core/diskguard"
	"starvault/core/gitengine"
	"starvault/core/platform"
	"starvault/core/vault"
)

// devOverrides is empty in release builds: they always talk to GitHub.
type devOverrides struct {
	githubAPI string
}

func overrides() devOverrides { return devOverrides{} }

func (devOverrides) apply(*vault.Config) {}

func devVaultFolder() string { return "" }

func newSecrets() platform.SecretStore { return platform.NewSecretStore(platform.GitHubToken) }

func newAutostart(app *application.App) autostarter { return app.Autostart }

func newDisk(vaultPath string, _ devOverrides) vault.Disk { return diskguard.New(vaultPath) }

func newGit(dataDir, vaultPath string, _ devOverrides) (vault.Git, error) {
	return gitengine.New(gitengine.Options{AppDir: dataDir, SafeDirs: []string{vaultPath}})
}
