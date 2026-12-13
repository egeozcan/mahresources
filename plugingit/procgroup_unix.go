//go:build unix

package plugingit

import (
	"os/exec"
	"syscall"
)

// inOwnProcessGroup makes cancelling cmd kill git together with the
// transport, pack and helper processes it started, not git alone.
func inOwnProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
