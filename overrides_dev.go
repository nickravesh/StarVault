//go:build !production

package main

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"starvault/core/diskguard"
	"starvault/core/gitengine"
	"starvault/core/vault"
)

// devOverrides point a development build at a fake GitHub and local git
// fixtures, for end-to-end runs without the network. Release builds
// (-tags production) compile this out.
type devOverrides struct {
	githubAPI  string
	gitBase    string
	diskMargin int64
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
	if o.githubAPI != "" || o.gitBase != "" || o.diskMargin > 0 {
		log.Printf("development overrides: GitHub API %q, git base %q, disk margin %d bytes", o.githubAPI, o.gitBase, o.diskMargin)
	}
	return o
}

func newDisk(vaultPath string, o devOverrides) vault.Disk {
	g := diskguard.New(vaultPath)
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
