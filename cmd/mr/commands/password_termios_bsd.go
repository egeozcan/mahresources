//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package commands

import "golang.org/x/sys/unix"

const (
	termGetReq = unix.TIOCGETA
	termSetReq = unix.TIOCSETA
)
