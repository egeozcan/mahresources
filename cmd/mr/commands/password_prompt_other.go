//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package commands

import (
	"errors"
	"os"

	"github.com/spf13/cobra"
)

// promptPasswords refuses. Without a termios implementation (Windows, Solaris
// and other targets) there is no way to keep echo off across the whole
// exchange: a per-prompt term.ReadPassword prints the label first and leaves
// echo on between entries, so typed or pasted input could reach the
// transcript. Standard input from a pipe or file never echoes, so that is the
// only supported source here.
func promptPasswords(_ *cobra.Command, _ *os.File, _ ...string) ([]string, error) {
	return nil, errors.New("a no-echo terminal prompt is not supported on this platform; pipe the password on standard input with --password-stdin (for example: printf '%s\\n' \"$PW\" | mr ... --password-stdin)")
}
