//go:build linux

package commands

import "golang.org/x/sys/unix"

const (
	termGetReq = unix.TCGETS
	termSetReq = unix.TCSETS
)
