//go:build production

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"starvault/core/vault"
)

// selfTest exists only in development builds (selftest_dev.go). In release
// builds every hook is a no-op.
type selfTest struct{}

func startSelfTest(*application.App, *application.WebviewWindow, *VaultService) {}

func (*selfTest) note(string)                        {}
func (*selfTest) windowError(string)                 {}
func (*selfTest) pageDone(string) bool               { return false }
func (*selfTest) folder() string                     { return "" }
func (*selfTest) chosen() string                     { return "" }
func (*selfTest) opener(o vault.Opener) vault.Opener { return o }

func (*selfTest) browser(open func(string) error) func(string) error { return open }
func (*selfTest) watch(*vault.Service)                               {}
func (*selfTest) notifier(n vault.Notifier) vault.Notifier {
	return n
}
