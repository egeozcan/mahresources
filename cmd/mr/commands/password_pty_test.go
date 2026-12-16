//go:build darwin || linux

package commands

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

// R3-1: the prompt must appear only after echo is off, so a password sent the
// instant the label shows is never echoed, and an interrupt restores echo.

// ptyHelperEnv switches TestMain-free re-exec: the test binary runs the real
// resolve() against a pty and reports only the password length.
const ptyHelperEnv = "MR_PASSWORD_PTY_HELPER"

func TestPasswordPTYHelper(t *testing.T) {
	mode := os.Getenv(ptyHelperEnv)
	if mode == "" {
		t.Skip("re-exec helper")
	}
	var p passwordInput
	cmd := &cobra.Command{Use: "x"}
	addPasswordFlags(cmd, &p, "pw", true)
	cmd.SetIn(os.Stdin)
	cmd.SetErr(os.Stderr)
	if mode == "stdin-confirm" {
		// The real flag path, with confirmation otherwise enabled.
		if err := cmd.Flags().Set("password-stdin", "true"); err != nil {
			fmt.Printf("ERR:%v\r\n", err)
			os.Exit(1)
		}
	}
	if mode == "flush-probe" || mode == "flush-probe-single" {
		// R6-1, R7-1: after the restore, on any exit path, make any surviving partial line
		// readable (non-canonical, VMIN 0) and report how many bytes remain.
		passwordAfterRestore = func(fd int) {
			tio, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
			if err == nil {
				tio.Lflag &^= unix.ICANON
				tio.Cc[unix.VMIN], tio.Cc[unix.VTIME] = 0, 0
				_ = unix.IoctlSetTermios(fd, termSetReq, tio)
			}
			n, _ := unix.IoctlGetInt(fd, ioctlInQueue)
			fmt.Printf("QUEUED:%d\r\n", n)
		}
	}
	if mode == "late-signal" {
		// R6-3: deliver SIGTERM after the last read, once the watcher is
		// joined, and wait until it is queued for the final check.
		passwordBeforeFinalCheck = func(sigs <-chan os.Signal) {
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
			for i := 0; i < 400 && len(sigs) == 0; i++ {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	pw, err := p.resolve(cmd, mode == "confirm" || mode == "flush-probe" || mode == "stdin-confirm")
	if err != nil {
		fmt.Printf("ERR:%v\r\n", err)
		os.Exit(1)
	}
	fmt.Printf("LEN:%d HEX:%x\r\n", len(pw), pw)
	os.Exit(0)
}

// testPTY owns the pty pair and the child. A goroutine pumps the master into
// chunks, so every wait is a select with a timer. master.Fd() (used to query
// termios) puts the file in blocking mode and disables deadlines, so a read
// with a deadline cannot be relied on to return.
type testPTY struct {
	master, slave *os.File
	cmd           *exec.Cmd
	chunks        chan []byte
	waited        chan struct{} // closed once the single Cmd.Wait returns
	waitErr       error         // valid after waited is closed
}

const ptyTimeout = 10 * time.Second

func (p *testPTY) pump() {
	defer close(p.chunks)
	for {
		buf := make([]byte, 256)
		n, err := p.master.Read(buf)
		if n > 0 {
			p.chunks <- buf[:n]
		}
		if err != nil {
			return
		}
	}
}

// next returns the next chunk of master output, or false after d (or when the
// master is closed).
func (p *testPTY) next(d time.Duration) ([]byte, bool) {
	select {
	case b, ok := <-p.chunks:
		return b, ok
	case <-time.After(d):
		return nil, false
	}
}

// reaped waits for the child's single Cmd.Wait, up to d.
func (p *testPTY) reaped(d time.Duration) bool {
	select {
	case <-p.waited:
		return true
	case <-time.After(d):
		return false
	}
}

// fail kills and reaps the child, then fails the test; it never blocks on a
// child that stopped answering.
func (p *testPTY) fail(t *testing.T, format string, args ...any) {
	t.Helper()
	_ = p.cmd.Process.Kill()
	go func() {
		for range p.chunks { // keep draining so the exiting session leader is released
		}
	}()
	p.reaped(ptyTimeout)
	t.Fatalf(format, args...)
}

// wait reaps the child within ptyTimeout and returns its exit error.
func (p *testPTY) wait(t *testing.T) error {
	t.Helper()
	if !p.reaped(ptyTimeout) {
		p.fail(t, "child did not exit")
	}
	return p.waitErr
}

func echoOn(t *testing.T, term *os.File) bool {
	t.Helper()
	tio, err := unix.IoctlGetTermios(int(term.Fd()), ioctlGetTermios)
	if err != nil {
		t.Fatalf("tcgetattr: %v", err)
	}
	return tio.Lflag&unix.ECHO != 0
}

func startPTYHelper(t *testing.T, mode string) (*exec.Cmd, *testPTY) {
	t.Helper()
	return startPTYHelperWith(t, mode, nil, nil)
}

// startPTYHelperWith is startPTYHelper with a hook that runs on the master
// before the child starts (to preset the terminal modes it inherits) and an
// optional stderr for the child in place of the terminal.
func startPTYHelperWith(t *testing.T, mode string, pre func(master *os.File), stderr *os.File) (*exec.Cmd, *testPTY) {
	t.Helper()
	master, slave, err := openPTY()
	if err != nil {
		t.Skipf("no pty available: %v", err)
	}
	if pre != nil {
		pre(master)
	}
	t.Cleanup(func() { slave.Close(); master.Close() })
	c := exec.Command(os.Args[0], "-test.run=^TestPasswordPTYHelper$")
	c.Env = append(os.Environ(), ptyHelperEnv+"="+mode)
	c.Stdin, c.Stdout, c.Stderr = slave, slave, slave
	if stderr != nil {
		c.Stderr = stderr
	}
	c.SysProcAttr = ptySysProcAttr()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	p := &testPTY{master: master, slave: slave, cmd: c, chunks: make(chan []byte, 64), waited: make(chan struct{})}
	go p.pump()
	go func() { p.waitErr = c.Wait(); close(p.waited) }()
	return c, p
}

// readUntil accumulates master output until marker appears; on timeout it
// kills the child and fails.
func (p *testPTY) readUntil(t *testing.T, acc *bytes.Buffer, marker string) {
	t.Helper()
	deadline := time.Now().Add(ptyTimeout)
	for !strings.Contains(acc.String(), marker) {
		left := time.Until(deadline)
		if left <= 0 {
			p.fail(t, "timed out waiting for %q; got %q", marker, acc.String())
		}
		if b, ok := p.next(left); ok {
			acc.Write(b)
		} else if time.Now().Before(deadline) {
			p.fail(t, "terminal closed while waiting for %q; got %q", marker, acc.String())
		}
	}
}

func TestPasswordPromptNeverEchoes(t *testing.T) {
	for _, mode := range []string{"single", "confirm"} {
		t.Run(mode, func(t *testing.T) {
			_, p := startPTYHelper(t, mode)
			var out bytes.Buffer
			prompts := []string{"Password: "}
			if mode == "confirm" {
				prompts = append(prompts, "Repeat password: ")
			}
			const secret = "hunter2-secret"
			for _, label := range prompts {
				p.readUntil(t, &out, label)
				if echoOn(t, p.master) {
					t.Fatalf("%q was printed while terminal echo was still on", label)
				}
				// Answer the instant the prompt shows: the old order echoed this.
				if _, err := p.master.WriteString(secret + "\r"); err != nil {
					t.Fatal(err)
				}
			}
			p.readUntil(t, &out, fmt.Sprintf("LEN:%d", len(secret)))
			if err := p.wait(t); err != nil {
				t.Fatalf("helper: %v (%q)", err, out.String())
			}
			if strings.Contains(out.String(), "hunter2") {
				t.Fatalf("password was echoed: %q", out.String())
			}
			if !echoOn(t, p.master) {
				t.Fatal("echo not restored after the prompt")
			}
		})
	}
}

func TestPasswordPromptCtrlCRestoresEcho(t *testing.T) {
	_, p := startPTYHelper(t, "single")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if echoOn(t, p.master) {
		t.Fatal("echo on while prompting")
	}
	if _, err := p.master.Write([]byte("abc\x03")); err != nil {
		t.Fatal(err)
	}
	// The interrupt path ends its line; consuming it lets the child's exit
	// drain the terminal (macOS holds an exiting session leader until then).
	p.readUntil(t, &out, "Password: \r\n")
	err := p.wait(t)
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != 130 {
		t.Fatalf("exit = %v, want status 130", err)
	}
	if !echoOn(t, p.master) {
		t.Fatal("Ctrl-C left the terminal with echo off")
	}
}

// R4-2: echo must stay off for the whole exchange, including the interval
// between the first answer and the second label, and input typed ahead of the
// confirmation prompt must not be echoed.
func TestPasswordPromptEchoStaysOffBetweenEntries(t *testing.T) {
	_, p := startPTYHelper(t, "confirm")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if _, err := p.master.WriteString("firstsecret\r"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(ptyTimeout)
	for !strings.Contains(out.String(), "Repeat password: ") {
		if echoOn(t, p.master) {
			t.Fatalf("echo was on between the two prompts; output %q", out.String())
		}
		if time.Now().After(deadline) {
			p.fail(t, "timed out; got %q", out.String())
		}
		if b, ok := p.next(5 * time.Millisecond); ok {
			out.Write(b)
		}
	}
	if echoOn(t, p.master) {
		t.Fatal("echo was on when the confirmation label appeared")
	}
	if _, err := p.master.WriteString("secondsecret\r"); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "ERR:")
	if err := p.wait(t); err == nil {
		t.Fatal("mismatched confirmation should fail")
	}
	if strings.Contains(out.String(), "secret") {
		t.Fatalf("typed-ahead input was echoed: %q", out.String())
	}
	if !echoOn(t, p.master) {
		t.Fatal("echo not restored")
	}
}

// R5-3: the submitted password is exactly the typed bytes, tabs included. A
// line with escape sequences (arrow keys) is rejected, never rewritten. The
// helper reports the exact bytes resolve() returned.
func TestPasswordPromptKeepsExactBytes(t *testing.T) {
	cases := []struct{ name, in, wantHex string }{
		{"tab inside", "ab\tc\r", "61620963"},
		{"leading and trailing tab", "\tab\t\r", "09616209"},
		{"backspace by kernel", "abx\x7fc\r", "616263"},
		{"plain", "pa ss\r", "7061207373"},
		{"utf8", "p\xc3\xa4ss\r", "70c3a47373"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, p := startPTYHelper(t, "single")
			var out bytes.Buffer
			p.readUntil(t, &out, "Password: ")
			if _, err := p.master.WriteString(tc.in); err != nil {
				t.Fatal(err)
			}
			p.readUntil(t, &out, "HEX:"+tc.wantHex+"\r")
			if err := p.wait(t); err != nil {
				t.Fatalf("helper: %v (%q)", err, out.String())
			}
		})
	}
}

func TestPasswordPromptTabPasswordConfirms(t *testing.T) {
	_, p := startPTYHelper(t, "confirm")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if _, err := p.master.WriteString("a\tb\ra\tb\r"); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "LEN:3 HEX:610962\r")
	if err := p.wait(t); err != nil {
		t.Fatalf("helper: %v (%q)", err, out.String())
	}
}

func TestPasswordPromptRejectsControlSequences(t *testing.T) {
	cases := []struct{ name, in string }{
		{"left arrow", "ab\x1b[Dc\r"},
		{"up and home", "\x1b[Aab\x1b[1;5Hc\r"},
		{"ss3 arrow", "a\x1bOBb\r"},
		{"lone escape", "a\x1bb\r"},
		{"other control byte", "a\x01b\r"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, p := startPTYHelper(t, "single")
			var out bytes.Buffer
			p.readUntil(t, &out, "Password: ")
			if _, err := p.master.WriteString(tc.in); err != nil {
				t.Fatal(err)
			}
			p.readUntil(t, &out, "ERR:password contains control characters or escape sequences")
			if err := p.wait(t); err == nil {
				t.Fatal("helper should exit non-zero")
			}
			if strings.Contains(out.String(), "HEX:") {
				t.Fatalf("a password was returned: %q", out.String())
			}
		})
	}
}

// R4-7, R6-2: every terminating signal while prompting restores echo and the
// suspend character, and exits 130.
func TestPasswordPromptSignalRestoresEcho(t *testing.T) {
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			c, p := startPTYHelper(t, "confirm")
			var out bytes.Buffer
			p.readUntil(t, &out, "Password: ")
			if echoOn(t, p.master) {
				t.Fatal("echo on while prompting")
			}
			if err := c.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			p.readUntil(t, &out, "Password: \r\n")
			err := p.wait(t)
			ee, ok := err.(*exec.ExitError)
			if !ok || ee.ExitCode() != 130 {
				t.Fatalf("exit = %v, want status 130", err)
			}
			if !echoOn(t, p.master) {
				t.Fatal("signal left the terminal with echo off")
			}
			if got := termios(t, p.master).Cc[unix.VSUSP]; got == termVDisable {
				t.Fatal("signal left the suspend character unbound")
			}
		})
	}
}

func termios(t *testing.T, term *os.File) *unix.Termios {
	t.Helper()
	tio, err := unix.IoctlGetTermios(int(term.Fd()), ioctlGetTermios)
	if err != nil {
		t.Fatalf("tcgetattr: %v", err)
	}
	return tio
}

// R6-2: Ctrl-\ (SIGQUIT from the terminal) restores the terminal.
func TestPasswordPromptCtrlBackslashRestoresEcho(t *testing.T) {
	_, p := startPTYHelper(t, "single")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if _, err := p.master.Write([]byte("abc\x1c")); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "Password: \r\n")
	ee, ok := p.wait(t).(*exec.ExitError)
	if !ok || ee.ExitCode() != 130 {
		t.Fatalf("exit = %v, want status 130", ee)
	}
	if !echoOn(t, p.master) {
		t.Fatal("Ctrl-\\ left the terminal with echo off")
	}
}

// R6-2: Ctrl-Z cannot stop the prompt: the suspend character is unbound, so
// the byte reaches the line and the line is rejected; it is bound again after.
func TestPasswordPromptCtrlZCannotSuspend(t *testing.T) {
	_, p := startPTYHelper(t, "single")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if got := termios(t, p.master).Cc[unix.VSUSP]; got != termVDisable {
		t.Fatalf("VSUSP = %#x while prompting, want unbound", got)
	}
	if _, err := p.master.WriteString("ab\x1ac\r"); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "ERR:password contains control characters")
	if err := p.wait(t); err == nil {
		t.Fatal("helper should exit non-zero")
	}
	if got := termios(t, p.master).Cc[unix.VSUSP]; got == termVDisable {
		t.Fatal("suspend character not restored")
	}
}

// R6-1: aborting must discard what was typed but not submitted, or the next
// reader of the terminal (the parent shell) would read and echo it.
func TestPasswordPromptAbortFlushesTypedInput(t *testing.T) {
	c, p := startPTYHelper(t, "flush-probe")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if _, err := p.master.WriteString("first\rpending-secret"); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "Repeat password: ")
	time.Sleep(100 * time.Millisecond) // let the line discipline queue the partial line
	if err := c.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "QUEUED:")
	p.readUntil(t, &out, "\r\n")
	if ee, ok := p.wait(t).(*exec.ExitError); !ok || ee.ExitCode() != 130 {
		t.Fatalf("want exit 130, got %v", ee)
	}
	if !strings.Contains(out.String(), "QUEUED:0\r") {
		t.Fatalf("typed input survived the abort: %q", out.String())
	}
}

// R6-3: a signal delivered after the last read, before the password is
// returned, wins over the completed read.
func TestPasswordPromptSignalAfterLastReadWins(t *testing.T) {
	_, p := startPTYHelper(t, "late-signal")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if _, err := p.master.WriteString("hunter2\r"); err != nil {
		t.Fatal(err)
	}
	ee, ok := p.wait(t).(*exec.ExitError)
	if !ok || ee.ExitCode() != 130 {
		t.Fatalf("exit = %v, want status 130 (output %q)", ee, out.String())
	}
	for b, ok := p.next(50 * time.Millisecond); ok; b, ok = p.next(50 * time.Millisecond) {
		out.Write(b)
	}
	if strings.Contains(out.String(), "LEN:") {
		t.Fatalf("a password was returned despite the signal: %q", out.String())
	}
	if !echoOn(t, p.master) {
		t.Fatal("echo not restored")
	}
}

// R6-11: --password-stdin on a terminal reads through the no-echo prompt once,
// without confirmation, and submits exactly the typed bytes.
func TestPasswordPromptStdinFlagOnTerminal(t *testing.T) {
	_, p := startPTYHelper(t, "stdin-confirm")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if echoOn(t, p.master) {
		t.Fatal("echo on while prompting")
	}
	if _, err := p.master.WriteString("sT\tdin-secret\r"); err != nil {
		t.Fatal(err)
	}
	const wantHex = "7354096469" + "6e2d736563726574" // sT<TAB>din-secret
	p.readUntil(t, &out, "LEN:13 HEX:"+wantHex+"\r")
	if err := p.wait(t); err != nil {
		t.Fatalf("helper: %v (%q)", err, out.String())
	}
	got := out.String()
	if strings.Contains(got, "Repeat") || strings.Count(got, "Password: ") != 1 {
		t.Fatalf("want exactly one prompt: %q", got)
	}
	if strings.Contains(got, "din-secret") {
		t.Fatalf("password was echoed: %q", got)
	}
	if !echoOn(t, p.master) {
		t.Fatal("echo not restored")
	}
}

// Input typed ahead of the confirmation label sits in the queue while the
// first answer is processed; none of it may reach the transcript.
func TestPasswordPromptTypedAheadIsNotEchoed(t *testing.T) {
	_, p := startPTYHelper(t, "confirm")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if _, err := p.master.WriteString("samesecret\rsamesecret\r"); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "LEN:10")
	if err := p.wait(t); err != nil {
		t.Fatalf("helper: %v (%q)", err, out.String())
	}
	if strings.Contains(out.String(), "secret") {
		t.Fatalf("typed-ahead input was echoed: %q", out.String())
	}
}

// R7-1: every exit path flushes unread input, not only signal aborts. Each
// case queues bytes past what the prompt consumes; none may survive.
func TestPasswordPromptFlushesQueuedInputOnEveryExit(t *testing.T) {
	cases := []struct {
		name, in string
		wantErr  bool
	}{
		{"rejected first entry with confirmation queued", "a\x01b\rsecond-secret\r", true},
		{"mismatch", "one-secret\rtwo-secret\rextra-secret\r", true},
		{"success with extra input", "same-secret\rsame-secret\rextra-secret\r", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, p := startPTYHelper(t, "flush-probe")
			var out bytes.Buffer
			p.readUntil(t, &out, "Password: ")
			if _, err := p.master.WriteString(tc.in); err != nil {
				t.Fatal(err)
			}
			p.readUntil(t, &out, "QUEUED:")
			p.readUntil(t, &out, "\r\n")
			if tc.wantErr {
				p.readUntil(t, &out, "ERR:")
			} else {
				p.readUntil(t, &out, "LEN:11")
			}
			err := p.wait(t)
			if tc.wantErr != (err != nil) {
				t.Fatalf("exit = %v, wantErr %v (%q)", err, tc.wantErr, out.String())
			}
			if !strings.Contains(out.String(), "QUEUED:0\r") {
				t.Fatalf("queued input survived: %q", out.String())
			}
			if strings.Contains(out.String(), "secret") {
				t.Fatalf("input was echoed: %q", out.String())
			}
		})
	}
}

// R7-5: a literal CR (quoted with Ctrl-V) reaches the reader; it must be
// rejected as a control character, not silently dropped.
func TestPasswordPromptRejectsLiteralTrailingCR(t *testing.T) {
	_, p := startPTYHelper(t, "single")
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if _, err := p.master.WriteString("abc\x16\r\n"); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "ERR:password contains control characters")
	if err := p.wait(t); err == nil {
		t.Fatal("helper should exit non-zero")
	}
	if strings.Contains(out.String(), "HEX:") {
		t.Fatalf("a password was returned: %q", out.String())
	}
}

// R8-7: inherited input transformations must not rewrite the password, and the
// terminal's original modes come back afterwards.
func TestPasswordPromptClearsInputTransforms(t *testing.T) {
	const transforms = unix.ISTRIP | unix.IGNCR | unix.INLCR
	var before uint64
	_, p := startPTYHelperWith(t, "single", func(master *os.File) {
		tio := termios(t, master)
		tio.Iflag |= transforms
		if err := unix.IoctlSetTermios(int(master.Fd()), termSetReq, tio); err != nil {
			t.Fatal(err)
		}
		before = uint64(tio.Iflag)
	}, nil)
	var out bytes.Buffer
	p.readUntil(t, &out, "Password: ")
	if got := termios(t, p.master).Iflag; got&transforms != 0 || got&unix.ICRNL == 0 {
		t.Fatalf("Iflag while prompting = %#x, want transforms cleared and ICRNL kept", got)
	}
	if _, err := p.master.WriteString("sample\xc3\xa9\r"); err != nil {
		t.Fatal(err)
	}
	p.readUntil(t, &out, "LEN:8 HEX:73616d706c65c3a9\r")
	if err := p.wait(t); err != nil {
		t.Fatalf("helper: %v (%q)", err, out.String())
	}
	if got := uint64(termios(t, p.master).Iflag); got != before {
		t.Fatalf("Iflag after = %#x, want the original %#x", got, before)
	}
}

// R8-2: a stderr whose reader is gone must not kill the process with echo off.
// The prompt write fails, the terminal is restored and the error is returned.
func TestPasswordPromptClosedStderrRestoresEcho(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	_, p := startPTYHelperWith(t, "single", nil, w)
	var out bytes.Buffer
	p.readUntil(t, &out, "ERR:write password prompt")
	werr := p.wait(t)
	ee, ok := werr.(*exec.ExitError)
	if !ok || ee.ExitCode() != 1 {
		t.Fatalf("exit = %v, want a clean status 1, not a signal death (%q)", werr, out.String())
	}
	if !echoOn(t, p.master) {
		t.Fatal("closed stderr left the terminal with echo off")
	}
}
