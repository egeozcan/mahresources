package main

import (
	"flag"
	"strings"
	"testing"
)

func TestParseBoolEnv(t *testing.T) {
	cases := []struct {
		value   string
		want    bool
		wantErr bool
	}{
		{"", false, false},
		{"1", true, false},
		{"true", true, false},
		{"TRUE", true, false},
		{"t", true, false},
		{"0", false, false},
		{"false", false, false},
		{"yes", false, true},
		{"on", false, true},
		{"enabled", false, true},
		{"1 ", false, true},
	}
	for _, c := range cases {
		t.Setenv("MR_TEST_BOOL", c.value)
		got, err := parseBoolEnv("MR_TEST_BOOL")
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("parseBoolEnv(%q) = %v, %v; want %v, error %v", c.value, got, err, c.want, c.wantErr)
		}
		if err != nil && !strings.Contains(err.Error(), "MR_TEST_BOOL") {
			t.Errorf("error for %q does not name the variable: %v", c.value, err)
		}
	}
}

// AUTH_ENABLED=yes used to read as false and start an open instance (#131).
// An unrecognised value of a security switch stops startup, unless the
// switch's own flag was given and so the variable is not used.
func TestInvalidSecurityBoolEnv(t *testing.T) {
	newFlags := func(args ...string) *flag.FlagSet {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		for _, s := range securityBoolEnvs {
			fs.Bool(s.flag, false, "")
		}
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return fs
	}

	t.Setenv("AUTH_ENABLED", "yes")
	t.Setenv("SESSION_COOKIE_SECURE", "")
	t.Setenv("TRUST_PROXY_HEADERS", "")
	err := invalidSecurityBoolEnv(newFlags())
	if err == nil || !strings.Contains(err.Error(), "AUTH_ENABLED") {
		t.Fatalf("AUTH_ENABLED=yes: err=%v, want an error naming AUTH_ENABLED", err)
	}
	if err := invalidSecurityBoolEnv(newFlags("-auth")); err != nil {
		t.Fatalf("an explicit -auth makes the variable irrelevant, got %v", err)
	}

	t.Setenv("AUTH_ENABLED", "true")
	t.Setenv("TRUST_PROXY_HEADERS", "on")
	err = invalidSecurityBoolEnv(newFlags())
	if err == nil || !strings.Contains(err.Error(), "TRUST_PROXY_HEADERS") {
		t.Fatalf("TRUST_PROXY_HEADERS=on: err=%v, want an error naming it", err)
	}
	t.Setenv("TRUST_PROXY_HEADERS", "")
	if err := invalidSecurityBoolEnv(newFlags()); err != nil {
		t.Fatalf("valid values: %v", err)
	}
	if !envBool("AUTH_ENABLED") {
		t.Fatal("AUTH_ENABLED=true must enable auth")
	}
}

func TestAuthModeLine(t *testing.T) {
	if got := authModeLine(true); got != "authentication: ENABLED" {
		t.Errorf("enabled: %q", got)
	}
	if got := authModeLine(false); !strings.HasPrefix(got, "authentication: DISABLED") || !strings.Contains(got, "administrator") {
		t.Errorf("disabled: %q", got)
	}
}

// Before #131 only the literal "1" turned these switches on, so a deployment
// with AUTH_ENABLED=true ran with authentication off. Every true spelling other
// than "1" is now honoured, and startup says so for each switch it changes.
func TestSecurityBoolEnvWarnings(t *testing.T) {
	newFlags := func(args ...string) *flag.FlagSet {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		for _, s := range securityBoolEnvs {
			fs.Bool(s.flag, false, "")
		}
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return fs
	}

	t.Setenv("AUTH_ENABLED", "true")
	t.Setenv("SESSION_COOKIE_SECURE", "T")
	t.Setenv("TRUST_PROXY_HEADERS", "TRUE")
	got := securityBoolEnvWarnings(newFlags())
	want := []string{
		"WARNING: AUTH_ENABLED=true is now honoured as true; before this release only 1 enabled it",
		"WARNING: SESSION_COOKIE_SECURE=T is now honoured as true; before this release only 1 enabled it",
		"WARNING: TRUST_PROXY_HEADERS=TRUE is now honoured as true; before this release only 1 enabled it",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// A flag given on the command line wins, so its variable changes nothing.
	got = securityBoolEnvWarnings(newFlags("-auth", "-session-cookie-secure=false"))
	if len(got) != 1 || !strings.HasPrefix(got[0], "WARNING: TRUST_PROXY_HEADERS=TRUE ") {
		t.Fatalf("with -auth and -session-cookie-secure given: %q", got)
	}

	// "1" behaved the same before; false, empty and invalid values never warn
	// (an invalid one stops startup in invalidSecurityBoolEnv instead).
	for _, v := range []string{"1", "", "0", "false", "FALSE", "yes"} {
		t.Setenv("AUTH_ENABLED", v)
		t.Setenv("SESSION_COOKIE_SECURE", v)
		t.Setenv("TRUST_PROXY_HEADERS", v)
		if got := securityBoolEnvWarnings(newFlags()); len(got) != 0 {
			t.Errorf("value %q: unexpected warnings %q", v, got)
		}
	}
}
