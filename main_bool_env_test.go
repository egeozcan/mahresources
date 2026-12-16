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
