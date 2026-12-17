//go:build !windows

package commands

import "os"

// isPipeBackedTerminal is false off Windows: a real tty is detected by
// term.IsTerminal and nothing else presents a terminal as a pipe.
func isPipeBackedTerminal(*os.File) bool { return false }
