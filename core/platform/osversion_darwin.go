package platform

import "golang.org/x/sys/unix"

// OSVersion names the system and its version, for problem reports.
func OSVersion() string {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return "macOS"
	}
	return "macOS " + v
}
