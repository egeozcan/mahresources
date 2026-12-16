//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package commands

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

// promptPasswords asks for one password per label on the terminal f and is
// the single owner of the terminal state across ALL of them: echo is switched
// off once, before the first label is printed, and restored once after the
// last answer, so nothing typed between two prompts (a confirmation answered
// the instant it is asked, or typed ahead) is ever echoed.
//
// Only ECHO is cleared. The terminal stays in canonical mode, so the kernel
// keeps doing the line editing (Backspace, Ctrl-U, Ctrl-W, Ctrl-D, CR to LF)
// and ISIG stays on, so Ctrl-C raises SIGINT instead of arriving as a byte.
// SIGINT and SIGTERM are registered BEFORE the terminal is touched; a signal
// that lands while the state is being changed is buffered and handled through
// the same restore path (exit 130) as soon as the state is saved.
//
// Canonical mode does not interpret escape sequences: an arrow key arrives as
// ESC [ D. checkPasswordLine rejects such a line instead of rewriting it, so
// the submitted password is always exactly the bytes typed.
func promptPasswords(cmd *cobra.Command, f *os.File, labels ...string) ([]string, error) {
	fd := int(f.Fd())
	stderr := cmd.ErrOrStderr()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	defer func() {
		signal.Stop(sigs)
		close(done)
	}()

	saved, err := unix.IoctlGetTermios(fd, termGetReq)
	if err != nil {
		return nil, fmt.Errorf("read password: disable terminal echo: %w", err)
	}
	var once sync.Once
	restore := func() { once.Do(func() { _ = unix.IoctlSetTermios(fd, termSetReq, saved) }) }
	defer restore()

	quiet := *saved
	quiet.Lflag &^= unix.ECHO
	quiet.Lflag |= unix.ICANON | unix.ISIG
	quiet.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, termSetReq, &quiet); err != nil {
		return nil, fmt.Errorf("read password: disable terminal echo: %w", err)
	}

	go func() {
		select {
		case <-sigs:
			restore()
			fmt.Fprintln(stderr)
			os.Exit(130)
		case <-done:
		}
	}()

	out := make([]string, 0, len(labels))
	for _, label := range labels {
		fmt.Fprint(stderr, label)
		raw, rerr := readTerminalLine(f)
		fmt.Fprintln(stderr)
		if rerr != nil {
			return nil, fmt.Errorf("read password: %w", rerr)
		}
		pw, cerr := checkPasswordLine(raw)
		if cerr != nil {
			return nil, cerr
		}
		if len(pw) == 0 {
			return nil, errors.New("empty password")
		}
		out = append(out, string(pw))
	}
	return out, nil
}

// readTerminalLine reads one canonical-mode line. The kernel hands back at
// most one line per read, so a single bounded read is the whole line; a read
// without a trailing newline is a Ctrl-D flush of what was typed so far, and
// a zero-byte read is Ctrl-D on an empty line. A line over maxPasswordLine is
// rejected, not truncated.
func readTerminalLine(r io.Reader) ([]byte, error) {
	buf := make([]byte, maxPasswordLine+3) // limit + CRLF + one byte to detect overflow
	n, err := r.Read(buf)
	if n == 0 {
		if err == nil {
			err = io.EOF
		}
		return nil, err
	}
	line := buf[:n]
	if line[len(line)-1] == '\n' {
		line = line[:len(line)-1]
	}
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	if len(line) > maxPasswordLine {
		return nil, fmt.Errorf("password is too long (limit %d bytes)", maxPasswordLine)
	}
	return line, nil
}
