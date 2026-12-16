package commands

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"mahresources/cmd/mr/client"
	"mahresources/cmd/mr/output"
)

// recordingServer answers every mr password-carrying call and records the
// decoded JSON body of each request by path.
func recordingServer(t *testing.T) (*httptest.Server, map[string]map[string]any) {
	t.Helper()
	bodies := map[string]map[string]any{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies[r.URL.Path] = body
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/auth/me":
			_, _ = w.Write([]byte(`{"csrfToken":"c"}`))
		case "/v1/account/tokens":
			_, _ = w.Write([]byte(`{"token":"T"}`))
		default:
			_, _ = w.Write([]byte(`{"ID":4,"username":"u","role":"editor"}`))
		}
	}))
	t.Cleanup(s.Close)
	t.Setenv("MR_TOKEN_FILE", filepath.Join(t.TempDir(), "token"))
	return s, bodies
}

func runWithStdin(cmd *cobra.Command, stdin string, args ...string) error {
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	return cmd.Execute()
}

// #130: a password can be piped in, so it never lands on argv or in history.
func TestPasswordStdin(t *testing.T) {
	s, bodies := recordingServer(t)
	c := client.New(s.URL)
	opts := &output.Options{Quiet: true}

	if err := runWithStdin(newAuthLoginCmd(c, opts), "secret pw\n", "--username", "alice", "--password-stdin"); err != nil {
		t.Fatalf("auth login --password-stdin: %v", err)
	}
	if got := bodies["/v1/auth/login"]; got["username"] != "alice" || got["password"] != "secret pw" {
		t.Fatalf("login body = %v", got)
	}

	if err := runWithStdin(newUserCreateCmd(c, opts), "bobs-password\r\n", "--username", "bob", "--role", "editor", "--password-stdin"); err != nil {
		t.Fatalf("user create --password-stdin: %v", err)
	}
	if got := bodies["/v1/users"]; got["password"] != "bobs-password" {
		t.Fatalf("user create body = %v", got)
	}

	if err := runWithStdin(newUserUpdateCmd(c, opts), "reset-password", "4", "--password-stdin"); err != nil {
		t.Fatalf("user update --password-stdin: %v", err)
	}
	if got := bodies["/v1/user"]; got["password"] != "reset-password" {
		t.Fatalf("user update body = %v", got)
	}
}

// With no password source and no terminal to prompt on, the commands fail
// clearly instead of sending an empty password or hanging.
func TestPasswordMissingWithoutTerminal(t *testing.T) {
	s, bodies := recordingServer(t)
	c := client.New(s.URL)
	opts := &output.Options{Quiet: true}

	cases := map[string]func() error{
		"auth login": func() error { return runWithStdin(newAuthLoginCmd(c, opts), "", "--username", "alice") },
		"user create": func() error {
			return runWithStdin(newUserCreateCmd(c, opts), "", "--username", "bob", "--role", "editor")
		},
		"user update --prompt-password": func() error {
			return runWithStdin(newUserUpdateCmd(c, opts), "", "4", "--prompt-password")
		},
		"auth login, empty stdin": func() error {
			return runWithStdin(newAuthLoginCmd(c, opts), "\n", "--username", "alice", "--password-stdin")
		},
	}
	for name, run := range cases {
		err := run()
		if err == nil || !strings.Contains(err.Error(), "password") {
			t.Errorf("%s: err=%v, want a clear password error", name, err)
		}
	}
	if len(bodies) != 0 {
		t.Fatalf("requests were sent without a password: %v", bodies)
	}
}

func TestPasswordFlagsAreMutuallyExclusive(t *testing.T) {
	s, bodies := recordingServer(t)
	c := client.New(s.URL)
	opts := &output.Options{Quiet: true}
	err := runWithStdin(newAuthLoginCmd(c, opts), "x\n", "--username", "alice", "--password", "pw", "--password-stdin")
	if err == nil {
		t.Fatal("--password with --password-stdin must be rejected")
	}
	err = runWithStdin(newUserUpdateCmd(c, opts), "x\n", "4", "--password", "pw", "--prompt-password")
	if err == nil {
		t.Fatal("--password with --prompt-password must be rejected")
	}
	if len(bodies) != 0 {
		t.Fatalf("requests were sent: %v", bodies)
	}
}

// R1-14: an explicitly empty --password fails locally for every command; it
// must not spend a login attempt or create an account with an empty password.
func TestPasswordFlagEmptyRejectedLocally(t *testing.T) {
	s, bodies := recordingServer(t)
	c := client.New(s.URL)
	opts := &output.Options{Quiet: true}
	cases := map[string]func() error{
		"auth login": func() error {
			return runWithStdin(newAuthLoginCmd(c, opts), "", "--username", "alice", "--password", "")
		},
		"user create": func() error {
			return runWithStdin(newUserCreateCmd(c, opts), "", "--username", "bob", "--role", "editor", "--password", "")
		},
		"user update": func() error {
			return runWithStdin(newUserUpdateCmd(c, opts), "", "4", "--password", "")
		},
	}
	for name, run := range cases {
		err := run()
		if err == nil || !strings.Contains(err.Error(), "empty") {
			t.Errorf("%s: err=%v, want an empty-password error", name, err)
		}
	}
	if len(bodies) != 0 {
		t.Fatalf("requests were sent with an empty password: %v", bodies)
	}
}

// R1-16: the first stdin line is bounded; oversize input is rejected, not
// truncated, and nothing is sent.
func TestPasswordStdinBounded(t *testing.T) {
	s, bodies := recordingServer(t)
	c := client.New(s.URL)
	opts := &output.Options{Quiet: true}

	for name, in := range map[string]string{
		"with newline":    strings.Repeat("a", maxPasswordLine+1) + "\n",
		"no newline":      strings.Repeat("a", 1<<20),
		"crlf over bound": strings.Repeat("a", maxPasswordLine+1) + "\r\n",
	} {
		err := runWithStdin(newAuthLoginCmd(c, opts), in, "--username", "alice", "--password-stdin")
		if err == nil || !strings.Contains(err.Error(), "too long") {
			t.Errorf("%s: err=%v, want a too-long error", name, err)
		}
	}
	if len(bodies) != 0 {
		t.Fatalf("requests were sent for oversize input: %v", bodies)
	}

	edge := strings.Repeat("a", maxPasswordLine)
	for name, in := range map[string]string{"lf": edge + "\n", "crlf": edge + "\r\n", "eof": edge} {
		delete(bodies, "/v1/auth/login")
		if err := runWithStdin(newAuthLoginCmd(c, opts), in, "--username", "alice", "--password-stdin"); err != nil {
			t.Fatalf("edge %s: %v", name, err)
		}
		if got := bodies["/v1/auth/login"]; got["password"] != edge {
			t.Fatalf("edge %s: password length %d, want %d", name, len(got["password"].(string)), len(edge))
		}
	}
}

// R2-5: only a CRLF ending is stripped; a bare carriage return at EOF is part
// of the password.
func TestPasswordStdinCarriageReturn(t *testing.T) {
	s, bodies := recordingServer(t)
	c := client.New(s.URL)
	opts := &output.Options{Quiet: true}

	for in, want := range map[string]string{
		"pw\r":     "pw\r",
		"pw\r\n":   "pw",
		"pw\n":     "pw",
		"p\rw\r\n": "p\rw",
	} {
		if err := runWithStdin(newAuthLoginCmd(c, opts), in, "--username", "alice", "--password-stdin"); err != nil {
			t.Fatalf("stdin %q: %v", in, err)
		}
		if got := bodies["/v1/auth/login"]["password"]; got != want {
			t.Fatalf("stdin %q: password = %q, want %q", in, got, want)
		}
	}
}
