//go:build linux

package commands

import "golang.org/x/sys/unix"

const (
	termGetReq = unix.TCGETS
	termSetReq = unix.TCSETS
	// termSetFlushReq sets the state after discarding unread input.
	termSetFlushReq = unix.TCSETSF
	// termVDisable is _POSIX_VDISABLE: a c_cc slot holding it is unbound.
	termVDisable = 0
)

// unbindSuspend disables the suspend character (Ctrl-Z), so it cannot stop
// the process while echo is off.
func unbindSuspend(t *unix.Termios) {
	t.Cc[unix.VSUSP] = termVDisable
}
