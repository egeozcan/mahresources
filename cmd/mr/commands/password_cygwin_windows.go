//go:build windows

package commands

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// isPipeBackedTerminal reports whether f is the pipe end of a Cygwin or MSYS2
// pty. term.IsTerminal only asks GetConsoleMode, which fails for those, yet
// the terminal behind them echoes input. Ordinary pipes and files are not
// matched: only the pty naming scheme is.
func isPipeBackedTerminal(f *os.File) bool {
	h := windows.Handle(f.Fd())
	if t, err := windows.GetFileType(h); err != nil || t != windows.FILE_TYPE_PIPE {
		return false
	}
	// FILE_NAME_INFO: a uint32 length in bytes, then the UTF-16 name. Held as
	// uint16s so both parts are aligned.
	var buf [2 + windows.MAX_PATH]uint16
	if err := windows.GetFileInformationByHandleEx(h, windows.FileNameInfo, (*byte)(unsafe.Pointer(&buf[0])), uint32(unsafe.Sizeof(buf))); err != nil {
		return false
	}
	n := *(*uint32)(unsafe.Pointer(&buf[0])) / 2
	if n == 0 || int(n) > windows.MAX_PATH {
		return false
	}
	return isCygwinPTYName(windows.UTF16ToString(buf[2 : 2+n]))
}
