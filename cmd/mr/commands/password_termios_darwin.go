//go:build darwin

package commands

import "golang.org/x/sys/unix"

const (
	termGetReq = unix.TIOCGETA
	termSetReq = unix.TIOCSETA
)
