//go:build linux

package plugin_commands

import (
	"runtime"
	"syscall"
)

// Locked in init, the main goroutine stays on the process's main thread.
func init() { runtime.LockOSThread() }

// exitThread ends the calling thread only. Syscall, unlike RawSyscall, tells
// the scheduler, which hands the thread's work to another one.
func exitThread() { _, _, _ = syscall.Syscall(syscall.SYS_EXIT, 0, 0, 0) }
