//go:build !darwin && !linux

package commands

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// promptPasswords asks for one password per label with term.ReadPassword.
//
// Limitation: on platforms without the termios path (Windows), echo is turned
// off per prompt, so it is on again between two entries and before the first
// is read, and interrupt handling is the platform default. The unix build
// (password_prompt_unix.go) owns the terminal across the whole exchange.
func promptPasswords(cmd *cobra.Command, f *os.File, labels ...string) ([]string, error) {
	stderr := cmd.ErrOrStderr()
	out := make([]string, 0, len(labels))
	for _, label := range labels {
		fmt.Fprint(stderr, label)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(stderr)
		if err != nil {
			return nil, fmt.Errorf("read password: %w", err)
		}
		pw := cleanPasswordLine(b)
		if len(pw) == 0 {
			return nil, errors.New("empty password")
		}
		out = append(out, string(pw))
	}
	return out, nil
}
