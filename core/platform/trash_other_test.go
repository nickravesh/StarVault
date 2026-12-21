//go:build !darwin && !windows

package platform

import "testing"

func TestEscapeTrashPath(t *testing.T) {
	if got := escapePath("/vault/.starvault/removed/12/my repo#1"); got != "/vault/.starvault/removed/12/my%20repo%231" {
		t.Errorf("escaped %q", got)
	}
}
