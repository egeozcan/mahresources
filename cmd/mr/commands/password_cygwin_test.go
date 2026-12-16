package commands

import (
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// R8-1: the pty pipe names Cygwin and MSYS2 use.
func TestIsCygwinPTYName(t *testing.T) {
	for name, want := range map[string]bool{
		`\cygwin-1888ae32e00d56aa-pty0-to-master`:   true,
		`\msys-dd50a72ab4668b33-pty12-from-master`:  true,
		`\msys-dd50a72ab4668b33-pty1-to-master`:     true,
		`\cygwin-1888ae32e00d56aa-pty0-to-master-x`: false,
		`\cygwin-1888ae32e00d56aa-pty-to-master`:    false,
		`\cygwin-1888ae32e00d56aa-ptyx-to-master`:   false,
		`\cygwin-xyz-pty0-to-master`:                false,
		`\cygwin--pty0-to-master`:                   false,
		`\cygwin-1888ae32e00d56aa-pty0-to-slave`:    false,
		`\cygwin-1888ae32e00d56aa-pty0-via-master`:  false,
		`\mingw-1888ae32e00d56aa-pty0-to-master`:    false,
		`\cygwin-1888ae32e00d56aa-pipe0-to-master`:  false,
		`\Device\NamedPipe\something`:               false,
		``:                                          false,
	} {
		if got := isCygwinPTYName(name); got != want {
			t.Errorf("isCygwinPTYName(%q) = %v, want %v", name, got, want)
		}
	}
}

// A pipe-backed terminal is refused before anything is read, for
// --password-stdin and the default prompt alike; an ordinary pipe still reads.
func TestPasswordRefusesPipeBackedTerminal(t *testing.T) {
	orig := pipeBackedTerminal
	t.Cleanup(func() { pipeBackedTerminal = orig })
	for _, tc := range []struct {
		name   string
		pty    bool
		stdin  bool
		wantOK bool
	}{
		{"pty with --password-stdin", true, true, false},
		{"pty default prompt", true, false, false},
		{"ordinary pipe with --password-stdin", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pipeBackedTerminal = func(*os.File) bool { return tc.pty }
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			w.WriteString("secret\n")
			w.Close()
			var p passwordInput
			cmd := &cobra.Command{Use: "x"}
			addPasswordFlags(cmd, &p, "pw", true)
			cmd.SetIn(r)
			p.stdin = tc.stdin
			pw, err := p.resolve(cmd, false)
			if tc.wantOK {
				if err != nil || pw != "secret" {
					t.Fatalf("pw, err = %q, %v", pw, err)
				}
				return
			}
			if err != errPipeBackedTerminal || !strings.Contains(err.Error(), "Cygwin") {
				t.Fatalf("err = %v, want errPipeBackedTerminal", err)
			}
		})
	}
}
