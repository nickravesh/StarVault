//go:build !production

package gitengine

// allowSystemGit lets development builds fall back to the git on PATH.
// Release builds (-tags production) only ever use StarVault's own git (K1).
const allowSystemGit = true

// UseDevBase makes the engine download from base instead of
// https://github.com/, for running against local fixtures. Development
// builds only: release builds don't have this function.
func UseDevBase(o *Options, base string) {
	o.baseURL = base
	o.allowFile = true
}
