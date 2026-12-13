//go:build !unix

package plugingit

import "os/exec"

// inOwnProcessGroup is a no-op here: cancelling kills git, and WaitDelay
// bounds the wait on anything it started.
func inOwnProcessGroup(cmd *exec.Cmd) {}
