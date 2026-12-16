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
// Echo is cleared, and input transformations that would rewrite the bytes
// (ISTRIP, IGNCR, INLCR, IUCLC) are too. The terminal stays in canonical mode, so the kernel
// keeps doing the line editing (Backspace, Ctrl-U, Ctrl-W, Ctrl-D, CR to LF)
// and ISIG stays on, so Ctrl-C raises SIGINT instead of arriving as a byte.
// SIGINT, SIGTERM, SIGQUIT (Ctrl-\) and SIGHUP are registered BEFORE the
// terminal is touched, and the suspend characters are unbound while echo is
// off, so no key can stop or kill the process with the terminal still quiet.
// A signal that lands during the prompt, or after the last read but before
// the password is returned, is buffered and handled through the abort path:
// unread input is flushed (so a half-typed password cannot reach the next
// reader), the terminal is restored, and the process exits 130. A delivered
// signal always wins over a completed read.
//
// Canonical mode does not interpret escape sequences: an arrow key arrives as
// ESC [ D. checkPasswordLine rejects such a line instead of rewriting it, so
// the submitted password is always exactly the bytes typed.
func promptPasswords(cmd *cobra.Command, f *os.File, labels ...string) ([]string, error) {
	fd := int(f.Fd())
	stderr := cmd.ErrOrStderr()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP)
	// While the terminal is quiet a write to a closed stderr pipe must come
	// back as EPIPE, not kill the process before the terminal is restored:
	// Go exits on SIGPIPE from fd 1 and 2 unless the program has asked for it.
	// Nothing reads pipes; the buffered channel just absorbs the signal.
	pipes := make(chan os.Signal, 1)
	signal.Notify(pipes, syscall.SIGPIPE)
	defer signal.Stop(pipes)
	defer signal.Stop(sigs)

	saved, err := unix.IoctlGetTermios(fd, termGetReq)
	if err != nil {
		return nil, fmt.Errorf("read password: disable terminal echo: %w", err)
	}
	var once sync.Once
	// restore is the one way out of the quiet terminal, on every path
	// (success, rejected or failed read, signal). It flushes unread input while
	// restoring: a plain set keeps the canonical queue, so a second pasted line
	// left over after a rejected first one, or anything typed past the expected
	// lines, would be read (and echoed or recorded) by the parent shell.
	restore := func() {
		once.Do(func() {
			_ = unix.IoctlSetTermios(fd, termSetFlushReq, saved)
			if passwordAfterRestore != nil {
				passwordAfterRestore(fd)
			}
		})
	}
	abort := func() {
		restore()
		fmt.Fprintln(stderr)
		os.Exit(130)
	}
	defer restore()

	quiet := *saved
	quiet.Lflag &^= unix.ECHO
	quiet.Lflag |= unix.ICANON | unix.ISIG
	// The password is exactly the bytes typed: inherited input processing
	// must not rewrite them (ISTRIP drops the eighth bit, IGNCR drops CR,
	// INLCR turns LF into CR). ICRNL stays on, because canonical mode ends
	// the line on LF and Enter sends CR.
	quiet.Iflag &^= unix.ISTRIP | unix.IGNCR | unix.INLCR
	quiet.Iflag |= unix.ICRNL
	clearExtraInputTransforms(&quiet)
	unbindSuspend(&quiet)
	if err := unix.IoctlSetTermios(fd, termSetReq, &quiet); err != nil {
		return nil, fmt.Errorf("read password: disable terminal echo: %w", err)
	}

	done := make(chan struct{})
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		select {
		case <-sigs:
			abort()
		case <-done:
		}
	}()
	// finish ends terminal ownership: it joins the watcher, restores the
	// terminal while the signals are still registered, then stops delivery
	// (after which nothing more can arrive) and lets a signal that landed at
	// any point, including between the join and here, win over the result.
	finish := func() {
		close(done)
		<-joined
		restore()
		if passwordBeforeFinalCheck != nil {
			passwordBeforeFinalCheck(sigs)
		}
		signal.Stop(sigs)
		select {
		case <-sigs:
			abort()
		default:
		}
	}

	out := make([]string, 0, len(labels))
	for _, label := range labels {
		if _, werr := fmt.Fprint(stderr, label); werr != nil {
			finish()
			return nil, fmt.Errorf("write password prompt: %w", werr)
		}
		raw, rerr := readTerminalLine(f)
		fmt.Fprintln(stderr)
		if rerr != nil {
			finish()
			return nil, fmt.Errorf("read password: %w", rerr)
		}
		pw, cerr := checkPasswordLine(raw)
		if cerr != nil {
			finish()
			return nil, cerr
		}
		if len(pw) == 0 {
			finish()
			return nil, errors.New("empty password")
		}
		out = append(out, string(pw))
	}
	finish()
	return out, nil
}

// passwordBeforeFinalCheck is a test seam: it runs after the watcher has been
// joined and the terminal restored, before signal delivery is stopped and the
// final check, so a test can deliver a signal in exactly that interval.
var passwordBeforeFinalCheck func(sigs <-chan os.Signal)

// passwordAfterRestore is a test seam: it runs on every exit path right after
// the terminal is restored, so a test can inspect what input survived.
var passwordAfterRestore func(fd int)

// readTerminalLine reads one canonical-mode line. The kernel hands back at
// most one line per read, so a single bounded read is the whole line; a read
// without a trailing newline is a Ctrl-D flush of what was typed so far, and
// a zero-byte read is Ctrl-D on an empty line. A line over maxPasswordLine is
// rejected, not truncated.
func readTerminalLine(r io.Reader) ([]byte, error) {
	buf := make([]byte, maxPasswordLine+2) // limit + LF + one byte to detect overflow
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
	// Canonical mode already turned Enter's CR into the LF stripped above, so
	// a CR still present is a literal one (quoted with Ctrl-V). Leave it for
	// checkPasswordLine to reject rather than silently dropping it.
	if len(line) > maxPasswordLine {
		return nil, fmt.Errorf("password is too long (limit %d bytes)", maxPasswordLine)
	}
	return line, nil
}
