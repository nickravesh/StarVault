package platform

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// OSVersion names the system and its version, for problem reports.
func OSVersion() string {
	v := windows.RtlGetVersion()
	name := "Windows 10"
	if v.BuildNumber >= 22000 {
		name = "Windows 11" // it still calls itself 10.0
	}
	return fmt.Sprintf("%s (build %d)", name, v.BuildNumber)
}
