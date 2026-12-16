package commands

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// passwordInput is a command's password source. A value on argv (--password)
// lands in shell history and is readable by other local users through the
// process list, so two other sources exist: --password-stdin reads one line
// from standard input, and with neither flag (or --prompt-password where the
// password is optional) a terminal prompts without echo.
type passwordInput struct {
	value  string
	stdin  bool
	prompt bool
}

// addPasswordFlags declares --password and --password-stdin, and, when
// withPrompt is set, --prompt-password. They are mutually exclusive.
func addPasswordFlags(cmd *cobra.Command, p *passwordInput, usage string, withPrompt bool) {
	cmd.Flags().StringVar(&p.value, "password", "", usage+". Visible in shell history and the process list; prefer --password-stdin or the prompt")
	cmd.Flags().BoolVar(&p.stdin, "password-stdin", false, "Read the password from the first line of standard input")
	names := []string{"password", "password-stdin"}
	if withPrompt {
		cmd.Flags().BoolVar(&p.prompt, "prompt-password", false, "Prompt for the password on the terminal, without echo")
		names = append(names, "prompt-password")
	}
	cmd.MarkFlagsMutuallyExclusive(names...)
}

// given reports whether any password flag was passed.
func (p *passwordInput) given(cmd *cobra.Command) bool {
	return cmd.Flags().Changed("password") || p.stdin || p.prompt
}

// resolve returns the password from --password, --password-stdin or a no-echo
// terminal prompt, in that order. confirm asks twice on the terminal, for a
// password being set rather than checked.
func (p *passwordInput) resolve(cmd *cobra.Command, confirm bool) (string, error) {
	if cmd.Flags().Changed("password") {
		if p.value == "" {
			return "", errors.New("--password is empty")
		}
		return p.value, nil
	}
	f, isFile := cmd.InOrStdin().(*os.File)
	isTerminal := isFile && term.IsTerminal(int(f.Fd()))
	// --password-stdin on a terminal would echo what the user types, so it
	// reads through the no-echo prompt, but once: it promises the first line,
	// so confirmation is reserved for the default prompt and --prompt-password.
	if p.stdin && !isTerminal {
		return readPasswordLine(cmd.InOrStdin())
	}
	if !isTerminal {
		return "", errors.New("no password given: pass --password-stdin to read it from standard input, or run in a terminal to be prompted")
	}
	pw, err := promptPassword(cmd, f, "Password: ")
	if err != nil {
		return "", err
	}
	if confirm && !p.stdin {
		again, err := promptPassword(cmd, f, "Repeat password: ")
		if err != nil {
			return "", err
		}
		if again != pw {
			return "", errors.New("the passwords do not match")
		}
	}
	return pw, nil
}

// promptPassword reads one line from the terminal f with echo off for the
// whole exchange. Echo is switched off (term.MakeRaw) BEFORE the label is
// printed: a user or script that answers the instant the prompt appears would
// otherwise have the password echoed in the window between the label and
// term.ReadPassword's own echo-off. This function is the single owner of the
// terminal state: setup, the interrupt/terminate path and restoration all go
// through one sync.Once-guarded restore.
//
// Raw mode also turns off the terminal's own line editing and signal keys, so
// the line is assembled here: Enter ends it, Backspace/Delete erase a rune,
// Ctrl-C restores the terminal and exits 130, Ctrl-D on an empty line is an
// end of input, other control bytes are ignored.
func promptPassword(cmd *cobra.Command, f *os.File, label string) (string, error) {
	fd := int(f.Fd())
	stderr := cmd.ErrOrStderr()
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", fmt.Errorf("read password: disable terminal echo: %w", err)
	}
	var once sync.Once
	restore := func() { once.Do(func() { _ = term.Restore(fd, state) }) }
	defer restore()

	sigs := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer func() {
		signal.Stop(sigs)
		close(done)
	}()
	interrupted := func() {
		restore()
		fmt.Fprintln(stderr)
		os.Exit(130)
	}
	go func() {
		select {
		case <-sigs:
			interrupted()
		case <-done:
		}
	}()

	// Raw mode disables output post-processing, so the label has no newline
	// to translate; the newline after the line is written once restored.
	fmt.Fprint(stderr, label)
	pw, rerr := readRawLine(f)
	if errors.Is(rerr, errInterrupted) {
		interrupted()
	}
	restore()
	fmt.Fprintln(stderr)
	if rerr != nil {
		return "", fmt.Errorf("read password: %w", rerr)
	}
	if len(pw) == 0 {
		return "", errors.New("empty password")
	}
	return string(pw), nil
}

var errInterrupted = errors.New("interrupted")

// readRawLine reads a line from a terminal in raw mode.
func readRawLine(r io.Reader) ([]byte, error) {
	var line []byte
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n == 1 {
			switch c := buf[0]; {
			case c == '\r' || c == '\n':
				return line, nil
			case c == 0x03:
				return nil, errInterrupted
			case c == 0x04:
				if len(line) == 0 {
					return nil, io.EOF
				}
				return line, nil
			case c == 0x7f || c == 0x08:
				if len(line) > 0 {
					_, size := utf8.DecodeLastRune(line)
					line = line[:len(line)-size]
				}
			case c < 0x20:
				// Other control bytes (escape sequences, Tab) are not password text.
			default:
				if len(line) >= maxPasswordLine {
					return nil, fmt.Errorf("password is too long (limit %d bytes)", maxPasswordLine)
				}
				line = append(line, c)
			}
		}
		if err != nil {
			if err == io.EOF && len(line) > 0 {
				return line, nil
			}
			return nil, err
		}
	}
}

// readPasswordLine reads the first line of r, without its line ending. A line
// longer than maxPasswordLine is rejected rather than truncated.
func readPasswordLine(r io.Reader) (string, error) {
	// The buffer holds the longest accepted line plus a CRLF ending, so
	// ReadSlice reports ErrBufferFull exactly when the line is too long.
	b, err := bufio.NewReaderSize(r, maxPasswordLine+2).ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", fmt.Errorf("--password-stdin line is too long (limit %d bytes)", maxPasswordLine)
	}
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read password from standard input: %w", err)
	}
	// A carriage return is part of the ending only when a newline follows it.
	line := string(b)
	if strings.HasSuffix(line, "\n") {
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	}
	if len(line) > maxPasswordLine {
		return "", fmt.Errorf("--password-stdin line is too long (limit %d bytes)", maxPasswordLine)
	}
	if line == "" {
		return "", errors.New("--password-stdin read an empty password")
	}
	return line, nil
}

// maxPasswordLine bounds the password read from standard input, in bytes,
// excluding the line ending. Bcrypt uses only the first 72 bytes, so this is
// generous; it exists so a wrong redirect cannot make mr buffer a whole file.
const maxPasswordLine = 4096
