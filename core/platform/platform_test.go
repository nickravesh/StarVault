package platform

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDataDirOverride(t *testing.T) {
	t.Setenv("STARVAULT_DATA_DIR", "/tmp/sv-test")
	if d, _ := DataDir(); d != "/tmp/sv-test" {
		t.Errorf("got %s", d)
	}
	t.Setenv("STARVAULT_DATA_DIR", "")
	d, err := DataDir()
	if err != nil || !strings.HasSuffix(d, "StarVault") || !filepath.IsAbs(d) {
		t.Errorf("got %s %v", d, err)
	}
}

func TestOpenersEndWithSystem(t *testing.T) {
	o := Openers()
	if len(o) == 0 || o[len(o)-1] != SystemOpener {
		t.Errorf("openers %v", o)
	}
}

func TestOpenRefusesRelativeAndUnknown(t *testing.T) {
	if err := Open("system", "relative/path"); err == nil {
		t.Error("relative paths must be refused")
	}
	if err := Open("rm -rf", t.TempDir()); err != ErrUnknownOpener {
		t.Errorf("unknown opener: %v", err)
	}
	if err := Reveal("x"); err == nil {
		t.Error("relative reveal must be refused")
	}
}
