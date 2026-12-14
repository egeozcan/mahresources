package plugingit

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestParseCredentials(t *testing.T) {
	creds, err := ParseCredentials(" github.com=github_pat_A , Git.Example.com:8443=me:glpat-B ")
	if err != nil {
		t.Fatal(err)
	}
	want := []Credential{
		{Host: "github.com", Username: "x-access-token", Token: "github_pat_A"},
		{Host: "git.example.com:8443", Username: "me", Token: "glpat-B"},
	}
	if len(creds) != len(want) {
		t.Fatalf("got %d credentials, want %d", len(creds), len(want))
	}
	for i := range want {
		if creds[i] != want[i] {
			t.Errorf("entry %d: got host=%q user=%q token-match=%v", i, creds[i].Host, creds[i].Username, creds[i].Token == want[i].Token)
		}
	}
	ports, err := ParseCredentials("a.com:0443=t1,b.com:08443=t2")
	if err != nil || ports[0].Host != "a.com" || ports[1].Host != "b.com:8443" {
		t.Errorf("ports not canonical: %v %v", ports, err)
	}
	if empty, err := ParseCredentials("  "); err != nil || len(empty) != 0 {
		t.Errorf("empty spec: %d %v", len(empty), err)
	}

	bad := map[string]string{
		"github.com":                         "host=token",
		"=SECRETTOKEN":                       "host",
		"github.com=":                        "empty token",
		"github.com=me:":                     "empty token",
		"github.com=:SECRETTOKEN":            "empty user",
		"https://github.com=SECRETTOKEN":     "host",
		"github.com/org=SECRETTOKEN":         "host",
		"github.com:99999=SECRETTOKEN":       "host",
		"github.com=SECRET TOKEN":            "whitespace",
		"a.com=SECRETTOKEN,A.com=SECRETTWO":  "twice",
		"a.com=SECRETTOKEN,a.com:443=SECRET": "twice",
		"github.com=SECRET\x01TOKEN":         "control",
		"bad_host!.com=SECRETTOKEN":          "host",
		"github.com=SECRETTOKEN,,b.com=x":    "empty entry",
	}
	for spec, wantErr := range bad {
		_, err := ParseCredentials(spec)
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%q: got %v, want error containing %q", spec, err, wantErr)
			continue
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: error leaks the token: %v", spec, err)
		}
	}
}

func TestCredentialDoesNotPrintItsToken(t *testing.T) {
	c := Credential{Host: "github.com", Username: "x-access-token", Token: "SECRETTOKEN"}
	for _, s := range []string{fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c), fmt.Sprint([]Credential{c})} {
		if strings.Contains(s, "SECRET") {
			t.Errorf("formatted credential leaks the token: %s", s)
		}
	}
}

func TestTokenIsNeverInGitArguments(t *testing.T) {
	c := New([]string{"https"}).WithCredentials([]Credential{{Host: "github.com", Username: "u", Token: "SECRETTOKEN"}})
	for _, a := range c.configArgs() {
		if strings.Contains(a, "SECRETTOKEN") {
			t.Fatalf("token in argv: %q", a)
		}
	}
}

// authServer serves the repositories under root over HTTPS with git's own
// smart-HTTP backend, behind Basic auth for want (user:token). It records the
// Authorization header of every request.
type authServer struct {
	*httptest.Server
	mu    sync.Mutex
	auths []string
}

func (s *authServer) seenAuth() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, a := range s.auths {
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}

func gitBackend(t *testing.T, root string) http.Handler {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	if err := exec.Command(gitBin, "http-backend", "-h").Run(); err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Skipf("git http-backend unavailable: %v", err)
		}
	}
	return &cgi.Handler{
		Path: gitBin,
		Args: []string{"http-backend"},
		Env: []string{
			"GIT_PROJECT_ROOT=" + root,
			"GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=" + os.DevNull,
		},
	}
}

func newAuthServer(t *testing.T, next http.Handler, user, token string) *authServer {
	t.Helper()
	s := &authServer{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.auths = append(s.auths, r.Header.Get("Authorization"))
		s.mu.Unlock()
		if u, p, ok := r.BasicAuth(); !ok || u != user || p != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// trusting returns a client that trusts the test servers' certificates and
// may use only https.
func trusting(t *testing.T, creds []Credential, servers ...*httptest.Server) *Client {
	t.Helper()
	var bundle []byte
	for _, s := range servers {
		bundle = append(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})...)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	c := New([]string{"https"}).WithCredentials(creds)
	c.extraConfig = []string{"-c", "http.sslCAInfo=" + caFile}
	return c
}

func hostOf(s *httptest.Server) string { return strings.TrimPrefix(s.URL, "https://") }

// bareRepo publishes a one-commit repository as <root>/plugin.git.
func bareRepo(t *testing.T) (root, commit string) {
	t.Helper()
	repo := newTestRepo(t)
	commit = repo.commit(map[string]string{"plugin.lua": "-- private"})
	root = t.TempDir()
	cmd := exec.Command("git", "clone", "--quiet", "--bare", repo.dir, filepath.Join(root, "plugin.git"))
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone --bare: %v\n%s", err, out)
	}
	return root, commit
}

func TestFetchFromAPrivateRepositoryWithAToken(t *testing.T) {
	root, commit := bareRepo(t)
	srv := newAuthServer(t, gitBackend(t, root), "x-access-token", "s3cret")
	url := srv.URL + "/plugin.git"
	ctx := context.Background()

	anon := trusting(t, nil, srv.Server)
	if _, err := anon.LsRemote(ctx, url); err == nil {
		t.Fatal("ls-remote without a token succeeded against a private repository")
	}

	c := trusting(t, []Credential{{Host: hostOf(srv.Server), Username: "x-access-token", Token: "s3cret"}}, srv.Server)
	// A wrapper records, per git subcommand, whether the token was in its
	// environment.
	if runtime.GOOS == "windows" {
		t.Skip("the recording wrapper is a shell script")
	}
	gitBin, _ := exec.LookPath("git")
	logFile := filepath.Join(t.TempDir(), "calls.log")
	wrapper := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nfor a; do case $a in -c) skip=1;; *) if [ -z \"$skip\" ]; then echo \"$a ${MAH_PLUGIN_GIT_TOKEN_0:-none}\" >> '" + logFile + "'; break; fi; skip=;; esac; done\nexec '" + gitBin + "' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c.bin = wrapper
	refs, err := c.LsRemote(ctx, url)
	if err != nil {
		t.Fatalf("ls-remote with token: %v", err)
	}
	if refs.Heads["main"] != commit {
		t.Fatalf("main = %q, want %q", refs.Heads["main"], commit)
	}
	dest := filepath.Join(t.TempDir(), "out")
	got, err := c.Fetch(ctx, url, Target{Kind: TrackBranch, Ref: "main", Commit: commit}, dest)
	if err != nil || got != commit {
		t.Fatalf("fetch with token: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "plugin.lua")); err != nil {
		t.Fatalf("fetched tree has no plugin.lua: %v", err)
	}
	calls, _ := os.ReadFile(logFile)
	want := "ls-remote s3cret\ninit none\nfetch s3cret\ncheckout none\nrev-parse none\n"
	if string(calls) != want {
		t.Fatalf("token per git call:\n%s\nwant:\n%s", calls, want)
	}
}

func TestATokenIsOnlyGivenToItsOwnHost(t *testing.T) {
	root, _ := bareRepo(t)
	srv := newAuthServer(t, gitBackend(t, root), "x-access-token", "s3cret")
	other := newAuthServer(t, http.NotFoundHandler(), "x", "y")

	c := trusting(t, []Credential{{Host: hostOf(other.Server), Username: "x-access-token", Token: "s3cret"}}, srv.Server, other.Server)
	if _, err := c.LsRemote(context.Background(), srv.URL+"/plugin.git"); err == nil {
		t.Fatal("ls-remote succeeded with a token configured for another host")
	}
	if got := srv.seenAuth(); len(got) != 0 {
		t.Fatalf("server received credentials meant for another host: %d requests", len(got))
	}
}

func TestATokenDoesNotFollowARedirectToAnotherHost(t *testing.T) {
	for _, afterAuth := range []bool{false, true} {
		t.Run(map[bool]string{false: "before auth", true: "after auth"}[afterAuth], func(t *testing.T) {
			root, _ := bareRepo(t)
			target := newAuthServer(t, gitBackend(t, root), "x-access-token", "s3cret")
			redirector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, _, ok := r.BasicAuth(); afterAuth && !ok {
					w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				http.Redirect(w, r, target.URL+r.URL.RequestURI(), http.StatusFound)
			}))
			t.Cleanup(redirector.Close)

			// The token belongs to the redirecting host, which a repository on a
			// shared host could make send git elsewhere. The redirect target
			// requires the same token, so the fetch only succeeds if the token
			// leaks across. A host with a token is never redirected at all.
			c := trusting(t, []Credential{{Host: hostOf(redirector), Username: "x-access-token", Token: "s3cret"}}, redirector, target.Server)
			_, err := c.LsRemote(context.Background(), redirector.URL+"/plugin.git")
			target.mu.Lock()
			reached := len(target.auths)
			target.mu.Unlock()
			if reached != 0 {
				t.Fatalf("git followed the redirect to another host (%d requests, %d with credentials), ls-remote err=%v", reached, len(target.seenAuth()), err)
			}
			if err == nil {
				t.Fatal("ls-remote succeeded through a cross-host redirect")
			}
		})
	}
}

func TestGitEnvironmentDropsOverridesAndShellTracing(t *testing.T) {
	t.Setenv("git_ssl_no_verify", "1")
	t.Setenv("SHELLOPTS", "xtrace")
	t.Setenv("BASH_ENV", "/tmp/x")
	t.Setenv("MAH_PLUGIN_GIT_TOKEN_0", "planted")
	t.Setenv("SSH_ASKPASS", "/usr/bin/askpass")
	t.Setenv("NETRC", "/tmp/netrc")
	c := New([]string{"https"}).WithCredentials([]Credential{{Host: "a.com", Username: "u", Token: "real"}})
	for _, kv := range c.env(t.TempDir()) {
		name, val, _ := strings.Cut(kv, "=")
		switch {
		case strings.EqualFold(name, "GIT_SSL_NO_VERIFY"), name == "SHELLOPTS", name == "BASH_ENV", name == "SSH_ASKPASS", name == "NETRC":
			t.Errorf("inherited %s reaches git", name)
		case name == "MAH_PLUGIN_GIT_TOKEN_0" && val != "real":
			t.Errorf("inherited %s=%s reaches git", name, val)
		}
	}
}

func TestATokenlessCallKeepsShellSettings(t *testing.T) {
	t.Setenv("BASH_ENV", "/etc/agent.sh")
	for _, kv := range New([]string{"ssh"}).env(t.TempDir()) {
		if kv == "BASH_ENV=/etc/agent.sh" {
			return
		}
	}
	t.Fatal("BASH_ENV dropped from a call that carries no token")
}

func TestEachCallCarriesOnlyItsOwnHostsToken(t *testing.T) {
	c := New([]string{"https", "ssh"}).WithCredentials([]Credential{
		{Host: "a.com", Username: "u", Token: "tokenA"},
		{Host: "b.com:8443", Username: "u", Token: "tokenB"},
	})
	cases := map[string]string{
		"https://A.com/x.git":      "tokenA",
		"https://a.com:443/x.git":  "tokenA",
		"https://b.com:8443/x.git": "tokenB",
		"https://b.com/x.git":      "",
		"https://c.com/x.git":      "",
		"git@a.com:x.git":          "",
		"ssh://git@a.com/x.git":    "",
	}
	for u, want := range cases {
		env := strings.Join(c.forURL(u).env(t.TempDir()), "\n")
		for _, tok := range []string{"tokenA", "tokenB"} {
			if has := strings.Contains(env, tok); has != (tok == want) {
				t.Errorf("%s: %s present=%v, want token %q", u, tok, has, want)
			}
		}
	}
}

func TestARedirectIntoATokenHostGetsNoToken(t *testing.T) {
	root, _ := bareRepo(t)
	target := newAuthServer(t, gitBackend(t, root), "x-access-token", "s3cret")
	mirror := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	t.Cleanup(mirror.Close)
	c := trusting(t, []Credential{{Host: hostOf(target.Server), Username: "x-access-token", Token: "s3cret"}}, mirror, target.Server)
	_, err := c.LsRemote(context.Background(), mirror.URL+"/plugin.git")
	if got := target.seenAuth(); len(got) != 0 {
		t.Fatalf("token host received its token through another host's redirect (%d requests), err=%v", len(got), err)
	}
	if err == nil {
		t.Fatal("ls-remote through a redirect into the token host succeeded")
	}
}

func TestTheAccountsNetrcIsIgnored(t *testing.T) {
	root, _ := bareRepo(t)
	srv := newAuthServer(t, gitBackend(t, root), "x-access-token", "s3cret")
	home := t.TempDir()
	host, _, _ := strings.Cut(hostOf(srv.Server), ":")
	netrc := "machine " + host + " login x-access-token password s3cret\n"
	if err := os.WriteFile(filepath.Join(home, ".netrc"), []byte(netrc), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if _, err := trusting(t, nil, srv.Server).LsRemote(context.Background(), srv.URL+"/plugin.git"); err == nil {
		t.Fatal("ls-remote authenticated from the account's .netrc")
	}
	if got := srv.seenAuth(); len(got) != 0 {
		t.Fatalf("credentials from .netrc were sent (%d requests)", len(got))
	}
}

func TestGitDiagnosticsAreRedacted(t *testing.T) {
	c := New([]string{"https"}).WithCredentials([]Credential{{Host: "a.com", Username: "u", Token: "s3cret"}})
	basic := base64.StdEncoding.EncodeToString([]byte("u:s3cret"))
	got := c.redact("fatal: password=s3cret rejected; sent Basic " + basic)
	if strings.Contains(got, "s3cret") || strings.Contains(got, basic) {
		t.Fatalf("token survives redaction: %q", got)
	}
	if got := c.redact("error: cut off at the cap: s3cr"); strings.Contains(got, "s3cr") {
		t.Fatalf("a token cut off at the end survives redaction: %q", got)
	}
}

func TestSSHGetsTheServersOwnHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	t.Setenv("HOME", "/srv/it's home")
	t.Setenv("XDG_CONFIG_HOME", "") // restores the original after the test
	os.Unsetenv("XDG_CONFIG_HOME")
	// Run the command the way git does, in git's environment, with a fake ssh
	// that reports what it sees.
	bin := t.TempDir()
	fake := "#!/bin/sh\nprintf '%s|%s' \"$HOME\" \"${XDG_CONFIG_HOME-unset}\"\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", sshCommand()+` "$@"`, "ssh", "git@example.com")
	cmd.Env = append(New([]string{"ssh"}).env(t.TempDir()), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil || string(out) != "/srv/it's home|unset" {
		t.Fatalf("ssh would see %q (%v), command %q", out, err, sshCommand())
	}
}

func TestATokenIsNeverSentOverPlainHTTP(t *testing.T) {
	root, _ := bareRepo(t)
	var mu sync.Mutex
	var auths []string
	backend := gitBackend(t, root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		if _, _, ok := r.BasicAuth(); !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	c := New([]string{"http"}).WithCredentials([]Credential{{Host: host, Username: "x-access-token", Token: "s3cret"}})
	if _, err := c.LsRemote(context.Background(), srv.URL+"/plugin.git"); err == nil {
		t.Fatal("ls-remote over http succeeded with a token")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, a := range auths {
		if a != "" {
			t.Fatal("token sent over plain http")
		}
	}
}

func TestSSHWithAnExplicitPortReachesSSH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	bin := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "args")
	// Like an ssh wrapper without -G support: git's variant probe fails.
	fake := "#!/bin/sh\nfor a; do [ \"$a\" = -G ] && exit 255; done\necho \"$@\" > '" + argsFile + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, _ = New([]string{"ssh"}).LsRemote(context.Background(), "ssh://git@example.com:2222/x.git")
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("git never ran ssh: %v", err)
	}
	if !strings.Contains(string(args), "-p 2222") || !strings.Contains(string(args), "BatchMode=yes") {
		t.Fatalf("ssh got %q, want BatchMode and -p 2222", args)
	}
}
