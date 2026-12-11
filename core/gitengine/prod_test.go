//go:build production

package gitengine

import (
	"errors"
	"testing"
)

// Release builds never fall back to the system git (K1).
func TestReleaseBuildRefusesSystemGit(t *testing.T) {
	t.Setenv("STARVAULT_GIT", "")
	if _, err := resolveGit(""); !errors.Is(err, ErrNoGit) {
		t.Fatalf("want ErrNoGit without a bundled git, got %v", err)
	}
}
