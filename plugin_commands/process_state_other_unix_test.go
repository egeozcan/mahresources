//go:build aix || dragonfly || freebsd || netbsd || openbsd || solaris

package plugin_commands

import (
	"errors"
	"syscall"
)

// testProcessHasLiveState has only signal zero here, which also finds a zombie.
func testProcessHasLiveState(pid int) (bool, error) {
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if err == nil || errors.Is(err, syscall.EPERM) {
		return true, nil
	}
	return false, err
}
