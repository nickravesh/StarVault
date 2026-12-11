//go:build !windows

package gitengine

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts git in its own process group, so cancelling kills
// its helpers (remote-https, index-pack) too, and nothing keeps writing into
// a staging folder that's being discarded.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
