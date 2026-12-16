//go:build darwin || linux

package commands

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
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
	pw, err := p.resolve(cmd, mode == "confirm")
	if err != nil {
		fmt.Printf("ERR:%v\r\n", err)
		os.Exit(1)
	}
	fmt.Printf("LEN:%d\r\n", len(pw))
	os.Exit(0)
}

type testPTY struct {
	master, slave *os.File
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
	master, slave, err := openPTY()
	if err != nil {
		t.Skipf("no pty available: %v", err)
	}
	t.Cleanup(func() { master.Close(); slave.Close() })
	c := exec.Command(os.Args[0], "-test.run=^TestPasswordPTYHelper$")
	c.Env = append(os.Environ(), ptyHelperEnv+"="+mode)
	c.Stdin, c.Stdout, c.Stderr = slave, slave, slave
	c.SysProcAttr = ptySysProcAttr()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	return c, &testPTY{master, slave}
}

// readUntil accumulates master output until marker appears or the deadline.
func (p *testPTY) readUntil(t *testing.T, acc *bytes.Buffer, marker string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	buf := make([]byte, 256)
	for !strings.Contains(acc.String(), marker) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q; got %q", marker, acc.String())
		}
		_ = p.master.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, _ := p.master.Read(buf)
		acc.Write(buf[:n])
	}
}

func TestPasswordPromptNeverEchoes(t *testing.T) {
	for _, mode := range []string{"single", "confirm"} {
		t.Run(mode, func(t *testing.T) {
			c, p := startPTYHelper(t, mode)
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
			if err := c.Wait(); err != nil {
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
	c, p := startPTYHelper(t, "single")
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
	waited := make(chan error, 1)
	go func() { waited <- c.Wait() }()
	var err error
	select {
	case err = <-waited:
	case <-time.After(10 * time.Second):
		_ = c.Process.Kill()
		p.readUntil(t, &out, "\x00never")
	}
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != 130 {
		t.Fatalf("exit = %v, want status 130", err)
	}
	if !echoOn(t, p.master) {
		t.Fatal("Ctrl-C left the terminal with echo off")
	}
}
