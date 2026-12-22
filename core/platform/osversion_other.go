//go:build !darwin && !windows

package platform

import (
	"os"
	"strings"
)

// OSVersion names the system and its version, for problem reports.
func OSVersion() string {
	name := "Linux"
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				name = strings.Trim(v, `"`)
			}
		}
	}
	for _, k := range []string{"XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE"} {
		if v := os.Getenv(k); v != "" {
			name += ", " + v
		}
	}
	return name
}
