//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package commands

import "golang.org/x/sys/unix"

const (
	termGetReq = unix.TIOCGETA
	termSetReq = unix.TIOCSETA
	// termSetFlushReq sets the state after discarding unread input.
	termSetFlushReq = unix.TIOCSETAF
	// termVDisable is _POSIX_VDISABLE: a c_cc slot holding it is unbound.
	termVDisable = 0xff
)

// unbindSuspend disables the suspend (Ctrl-Z) and delayed-suspend (Ctrl-Y)
// characters, so neither can stop the process while echo is off.
func unbindSuspend(t *unix.Termios) {
	t.Cc[unix.VSUSP] = termVDisable
	t.Cc[unix.VDSUSP] = termVDisable
}

// clearExtraInputTransforms has nothing to add on the BSDs.
func clearExtraInputTransforms(*unix.Termios) {}
