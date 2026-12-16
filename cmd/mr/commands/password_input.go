package commands

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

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
	cmd.Flags().BoolVar(&p.stdin, "password-stdin", false, "Read the password from the first line of standard input. Required on platforms without a no-echo terminal prompt (Windows); there it must be piped, not typed")
	names := []string{"password", "password-stdin"}
	if withPrompt {
		cmd.Flags().BoolVar(&p.prompt, "prompt-password", false, "Prompt for the password on the terminal, without echo (Linux, macOS and BSD only)")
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
	labels := []string{"Password: "}
	if confirm && !p.stdin {
		labels = append(labels, "Repeat password: ")
	}
	pws, err := promptPasswords(cmd, f, labels...)
	if err != nil {
		return "", err
	}
	if len(pws) == 2 && pws[0] != pws[1] {
		return "", errors.New("the passwords do not match")
	}
	return pws[0], nil
}

// errPasswordControlBytes rejects a terminal line carrying bytes that are not
// password text. They are never dropped or rewritten: the password submitted
// must be exactly the one typed, or none.
var errPasswordControlBytes = errors.New("password contains control characters or escape sequences; use --password-stdin")

// checkPasswordLine returns raw unchanged (tabs and every other printable or
// non-ASCII byte are kept) or errPasswordControlBytes when it contains ESC
// (arrow and function keys arrive as ESC sequences), another C0 control byte
// other than tab, or DEL.
func checkPasswordLine(raw []byte) ([]byte, error) {
	for _, c := range raw {
		if (c < 0x20 && c != '\t') || c == 0x7f {
			return nil, errPasswordControlBytes
		}
	}
	return raw, nil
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
