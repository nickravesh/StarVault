//go:build !production

package main

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"starvault/core/diskguard"
	"starvault/core/domain"
	"starvault/core/gitengine"
	"starvault/core/platform"
	"starvault/core/vault"
)

// devOverrides point a development build at a fake GitHub and local git
// fixtures, for end-to-end runs without the network. Release builds
// (-tags production) compile this out.
type devOverrides struct {
	githubAPI  string
	gitBase    string
	diskMargin int64
	// timescale speeds up the hourly and daily schedules (60 makes an hour
	// a minute), so they can be watched in a development run.
	timescale float64
	// moveCopy makes Move vault copy and verify even on the same volume
	// (STARVAULT_MOVE_COPY=1), so the self-test covers the copy.
	moveCopy bool
	// diskExtra adds room to the disk's real free space
	// (STARVAULT_DISK_EXTRA=100GB), so a small disk can allow the fake
	// GitHub's "20 GB" repo, which is really a few KB.
	diskExtra int64
}

func overrides() devOverrides {
	o := devOverrides{githubAPI: os.Getenv("STARVAULT_GITHUB_API"), gitBase: os.Getenv("STARVAULT_GIT_BASE")}
	if m := os.Getenv("STARVAULT_DISK_MARGIN"); m != "" {
		n, err := parseSize(m)
		if err != nil {
			log.Fatalf("STARVAULT_DISK_MARGIN: %v", err)
		}
		o.diskMargin = n
	}
	if m := os.Getenv("STARVAULT_DISK_EXTRA"); m != "" {
		n, err := parseSize(m)
		if err != nil {
			log.Fatalf("STARVAULT_DISK_EXTRA: %v", err)
		}
		o.diskExtra = n
	}
	if ts := os.Getenv("STARVAULT_TIMESCALE"); ts != "" {
		f, err := strconv.ParseFloat(ts, 64)
		if err != nil || f < 1 {
			log.Fatalf("STARVAULT_TIMESCALE: want a number of at least 1, got %q", ts)
		}
		o.timescale = f
	}
	o.moveCopy = os.Getenv("STARVAULT_MOVE_COPY") == "1"
	if o.githubAPI != "" || o.gitBase != "" || o.diskMargin > 0 || o.timescale > 1 {
		log.Printf("development overrides: GitHub API %q, git base %q, disk margin %d bytes, timescale %g",
			o.githubAPI, o.gitBase, o.diskMargin, o.timescale)
	}
	return o
}

// devVaultFolder is the vault folder the welcome screen offers when
// STARVAULT_VAULT_DIR is set, so a development run never defaults to the
// real ~/StarVault.
func devVaultFolder() string { return os.Getenv("STARVAULT_VAULT_DIR") }

// apply shortens the vault's schedules by the timescale, and forces Move
// vault's copy if asked.
func (o devOverrides) apply(c *vault.Config) {
	c.MoveCopy = o.moveCopy
	if o.timescale <= 1 {
		return
	}
	scale := func(d time.Duration) time.Duration { return time.Duration(float64(d) / o.timescale) }
	c.ListEvery = scale(domain.ListEvery)
	c.CheckEvery = scale(domain.CheckEvery)
	c.CheckJitter = scale(domain.CheckJitter)
	c.ConfirmAfter = scale(domain.GoneConfirmAfter)
	c.ProbeEvery = scale(domain.GoneProbeEvery)
	c.AIMDStep = scale(domain.AIMDStep)
	c.VerifyEvery, c.VerifyFullEvery = scale(domain.VerifyEvery), scale(domain.VerifyFullEvery)
	c.RepackEvery = scale(domain.RepackEvery)
	c.Recheck = max(scale(30*time.Second), 200*time.Millisecond)
}

// newSecrets keeps the GitHub token in memory, so a development build never
// touches the real Keychain, which would ask about every new binary.
func newSecrets() platform.SecretStore { return &platform.MemorySecret{} }

// newAutostart doesn't register development builds to start at login
// unless STARVAULT_AUTOSTART=1, so a test run never adds a login item for
// a binary that will be rebuilt or deleted.
func newAutostart(app *application.App) autostarter {
	if os.Getenv("STARVAULT_AUTOSTART") == "1" {
		return app.Autostart
	}
	return devAutostart{}
}

type devAutostart struct{}

func (devAutostart) Enable() error {
	log.Printf("development build: start at login not registered (set STARVAULT_AUTOSTART=1 to register)")
	return nil
}

func (devAutostart) Disable() error { return nil }

func newDisk(vaultPath string, o devOverrides) vault.Disk {
	g := diskguard.NewWithStat(vaultPath, func(p string) (diskguard.Space, error) {
		sp, err := diskguard.Stat(p)
		sp.Free += o.diskExtra
		sp.Total += o.diskExtra
		return sp, err
	})
	if o.diskMargin > 0 {
		g.WithMargin(o.diskMargin)
	}
	return g
}

// parseSize reads sizes like "1GB", "500MB" or a plain byte count.
func parseSize(s string) (int64, error) {
	units := map[string]int64{"KB": 1 << 10, "MB": 1 << 20, "GB": 1 << 30, "TB": 1 << 40}
	s = strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	for suffix, m := range units {
		if strings.HasSuffix(s, suffix) {
			s, mult = strings.TrimSpace(strings.TrimSuffix(s, suffix)), m
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("want a size like 1GB, got %q", s)
	}
	return n * mult, nil
}

func newGit(dataDir, vaultPath string, o devOverrides) (vault.Git, error) {
	opts := gitengine.Options{AppDir: dataDir, SafeDirs: []string{vaultPath}}
	if o.gitBase != "" {
		gitengine.UseDevBase(&opts, o.gitBase)
	}
	return gitengine.New(opts)
}
