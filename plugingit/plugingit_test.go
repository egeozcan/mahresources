package plugingit

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// testRepo is a real repository on disk, driven by the host git with the same
// isolation the client uses, so a developer's global config cannot leak in.
type testRepo struct {
	t   *testing.T
	dir string
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := &testRepo{t: t, dir: t.TempDir()}
	r.git("init", "--quiet", "-b", "main", ".")
	return r
}

func (r *testRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *testRepo) commit(files map[string]string) string {
	r.t.Helper()
	for name, body := range files {
		p := filepath.Join(r.dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git("add", "-A")
	r.git("commit", "--quiet", "-m", "c")
	return r.git("rev-parse", "HEAD")
}

func fileClient() *Client { return New([]string{"file"}) }

func TestValidateURL(t *testing.T) {
	c := New([]string{"https"})
	ok := []string{"https://github.com/a/b.git", "https://git.example.com:8443/x"}
	for _, u := range ok {
		if err := c.ValidateURL(u); err != nil {
			t.Errorf("%s: unexpected error %v", u, err)
		}
	}
	bad := map[string]string{
		"https://user:token@github.com/a/b": "credentials",
		"https://token@github.com/a/b":      "credentials",
		"http://github.com/a/b":             "not allowed",
		"git@github.com:a/b.git":            "not allowed",
		"/tmp/repo":                         "not allowed",
		"file:///tmp/repo":                  "not allowed",
		"-uhttps://x":                       "start with '-'",
		"ext::sh -c touch% /tmp/pwned":      "whitespace",
		"ext::sh":                           "transport-helper",
		"https://":                          "no host",
		"":                                  "empty",
	}
	for u, want := range bad {
		err := c.ValidateURL(u)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want error containing %q", u, err, want)
		}
	}
	if err := New([]string{"ssh"}).ValidateURL("git@github.com:a/b.git"); err != nil {
		t.Errorf("scp-like ssh URL refused with ssh allowed: %v", err)
	}
}

func TestValidateRefAndSubdir(t *testing.T) {
	for _, ref := range []string{"", "main", "v1.2.3", "feature/x", "release-1.0"} {
		if err := ValidateRef(ref); err != nil {
			t.Errorf("%q: %v", ref, err)
		}
	}
	for _, ref := range []string{"-x", "a..b", "a/", "x.lock", "a b", "a//b", "--upload-pack=evil"} {
		if err := ValidateRef(ref); err == nil {
			t.Errorf("%q accepted", ref)
		}
	}
	if got, err := CleanSubdir("/plugins/foo/"); err != nil || got != "plugins/foo" {
		t.Errorf("CleanSubdir: %q %v", got, err)
	}
	for _, s := range []string{"../x", "a/../b", "a/./b", ".git", "a\\b"} {
		if _, err := CleanSubdir(s); err == nil {
			t.Errorf("subdir %q accepted", s)
		}
	}
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "1.2.3", 0},
		{"v1.10.0", "v1.9.9", 1},
		{"v2.0.0-rc1", "v2.0.0", -1},
		{"v2.0.0-rc1", "v1.9.0", 1},
		{"stable", "v0.0.1", -1},
	}
	for _, c := range cases {
		if got := CompareSemver(c.a, c.b); got != c.want {
			t.Errorf("CompareSemver(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestLsRemoteResolveAndLatest(t *testing.T) {
	repo := newTestRepo(t)
	c1 := repo.commit(map[string]string{"plugin.lua": "-- v1"})
	repo.git("tag", "v1.0.0")
	repo.git("tag", "-a", "-m", "annotated", "v1.1.0")
	repo.git("tag", "v2.0.0-beta")
	repo.git("tag", "stable")
	repo.git("branch", "dev")

	c := fileClient()
	ctx := context.Background()
	refs, err := c.LsRemote(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if refs.DefaultBranch != "main" {
		t.Errorf("default branch = %q", refs.DefaultBranch)
	}
	if refs.Tags["v1.1.0"] != c1 {
		t.Errorf("annotated tag not peeled: %q vs %q", refs.Tags["v1.1.0"], c1)
	}

	def, err := ResolveInstall(refs, "")
	if err != nil || def.Kind != TrackBranch || def.Ref != "main" || def.Commit != c1 {
		t.Fatalf("default: %+v %v", def, err)
	}
	tag, err := ResolveInstall(refs, "v1.0.0")
	if err != nil || tag.Kind != TrackTag {
		t.Fatalf("tag: %+v %v", tag, err)
	}
	pinned, err := ResolveInstall(refs, c1)
	if err != nil || pinned.Kind != TrackCommit {
		t.Fatalf("sha: %+v %v", pinned, err)
	}
	if _, err := ResolveInstall(refs, "nope"); err == nil {
		t.Fatal("unknown ref resolved")
	}

	// Tag tracking picks the highest release, never the pre-release.
	latest, newer, err := Latest(refs, TrackTag, "v1.0.0", c1)
	if err != nil || !newer || latest.Ref != "v1.1.0" {
		t.Fatalf("latest tag: %+v newer=%v err=%v", latest, newer, err)
	}
	// A non-semver tag follows itself.
	if _, newer, _ := Latest(refs, TrackTag, "stable", c1); newer {
		t.Fatal("unmoved non-semver tag reported newer")
	}

	c2 := repo.commit(map[string]string{"plugin.lua": "-- v2"})
	refs, _ = c.LsRemote(ctx, repo.dir)
	latest, newer, err = Latest(refs, TrackBranch, "main", c1)
	if err != nil || !newer || latest.Commit != c2 {
		t.Fatalf("branch: %+v newer=%v err=%v", latest, newer, err)
	}
	if _, newer, _ := Latest(refs, TrackCommit, c1, c1); newer {
		t.Fatal("pinned commit reported newer")
	}
	repo.git("branch", "-D", "dev")
	refs, _ = c.LsRemote(ctx, repo.dir)
	if _, _, err := Latest(refs, TrackBranch, "dev", c1); err == nil {
		t.Fatal("deleted branch not reported")
	}
}

func TestFetchBranchTagAndCommit(t *testing.T) {
	repo := newTestRepo(t)
	c1 := repo.commit(map[string]string{"plugin.lua": "-- one", "public/a.txt": "a"})
	repo.git("tag", "v1.0.0")
	c2 := repo.commit(map[string]string{"plugin.lua": "-- two"})

	c := fileClient()
	ctx := context.Background()
	cases := []struct {
		target Target
		want   string
		body   string
	}{
		{Target{Kind: TrackBranch, Ref: "main"}, c2, "-- two"},
		{Target{Kind: TrackTag, Ref: "v1.0.0"}, c1, "-- one"},
		{Target{Kind: TrackCommit, Ref: c1, Commit: c1}, c1, "-- one"},
	}
	for i, tc := range cases {
		dest := filepath.Join(t.TempDir(), "out")
		got, err := c.Fetch(ctx, repo.dir, tc.target, dest)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if got != tc.want {
			t.Errorf("case %d: commit %s want %s", i, got, tc.want)
		}
		body, _ := os.ReadFile(filepath.Join(dest, "plugin.lua"))
		if string(body) != tc.body {
			t.Errorf("case %d: body %q", i, body)
		}
		if _, err := os.Stat(filepath.Join(dest, ".git")); !os.IsNotExist(err) {
			t.Errorf("case %d: .git left behind", i)
		}
	}
}

func TestFetchRefusesDisallowedScheme(t *testing.T) {
	repo := newTestRepo(t)
	repo.commit(map[string]string{"plugin.lua": "--"})
	c := New([]string{"https"})
	if _, err := c.Fetch(context.Background(), repo.dir, Target{Kind: TrackBranch, Ref: "main"}, filepath.Join(t.TempDir(), "o")); err == nil {
		t.Fatal("file repo fetched with only https allowed")
	}
}

func TestFetchIgnoresHostGitConfig(t *testing.T) {
	// A global insteadOf would redirect the fetch to another repository. The
	// client must not read it.
	repo := newTestRepo(t)
	repo.commit(map[string]string{"plugin.lua": "-- real"})
	decoy := newTestRepo(t)
	decoy.commit(map[string]string{"plugin.lua": "-- decoy"})

	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[url \""+decoy.dir+"\"]\n\tinsteadOf = "+repo.dir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	dest := filepath.Join(t.TempDir(), "o")
	if _, err := fileClient().Fetch(context.Background(), repo.dir, Target{Kind: TrackBranch, Ref: "main"}, dest); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(dest, "plugin.lua"))
	if string(body) != "-- real" {
		t.Fatalf("host git config redirected the fetch: %q", body)
	}
}

func TestValidateTree(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateTree(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "link")); err != nil {
		t.Skip("symlinks unsupported")
	}
	if err := ValidateTree(dir); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("symlink accepted: %v", err)
	}
}

func TestParseLsRemote(t *testing.T) {
	sha := strings.Repeat("a", 40)
	peel := strings.Repeat("b", 40)
	out := "ref: refs/heads/trunk\tHEAD\n" + sha + "\tHEAD\n" + sha + "\trefs/heads/trunk\n" +
		sha + "\trefs/tags/v1.0.0\n" + peel + "\trefs/tags/v1.0.0^{}\n" + "garbage\n"
	refs := parseLsRemote([]byte(out))
	if refs.DefaultBranch != "trunk" || refs.Heads["trunk"] != sha || refs.Tags["v1.0.0"] != peel {
		t.Fatalf("%+v", refs)
	}
}

func TestLsRemoteIgnoresTheWorkingDirectorysRepository(t *testing.T) {
	// The server may run from inside a checkout. Its .git/config must not
	// redirect the listing, or refs would come from one repository and the
	// fetch from another.
	repo := newTestRepo(t)
	repo.commit(map[string]string{"plugin.lua": "-- real"})
	decoy := newTestRepo(t)
	decoy.commit(map[string]string{"plugin.lua": "-- decoy"})
	decoy.git("branch", "only-in-decoy")

	host := newTestRepo(t)
	host.git("config", "url."+decoy.dir+".insteadOf", repo.dir)
	t.Chdir(host.dir)

	refs, err := fileClient().LsRemote(context.Background(), repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := refs.Heads["only-in-decoy"]; ok {
		t.Fatal("the working directory's repository config redirected ls-remote")
	}
}

func TestFetchStopsAtTheSizeLimit(t *testing.T) {
	repo := newTestRepo(t)
	big := make([]byte, 2<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	repo.commit(map[string]string{"plugin.lua": "-- p", "blob.bin": string(big)})

	old := MaxFetchBytes
	MaxFetchBytes = 256 << 10
	t.Cleanup(func() { MaxFetchBytes = old })
	dest := filepath.Join(t.TempDir(), "o")
	if _, err := fileClient().Fetch(context.Background(), repo.dir, Target{Kind: TrackBranch, Ref: "main"}, dest); !errors.Is(err, errFetchTooLarge) {
		t.Fatalf("fetch of an oversized repository: %v", err)
	}
}

func TestFetchStopsAtTheFileLimit(t *testing.T) {
	repo := newTestRepo(t)
	files := map[string]string{"plugin.lua": "-- p"}
	for i := 0; i < 300; i++ {
		files[filepath.Join("many", strings.Repeat("f", 1)+string(rune('a'+i%26))+strconv.Itoa(i))] = "x"
	}
	repo.commit(files)

	old := MaxFetchFiles
	MaxFetchFiles = 100
	t.Cleanup(func() { MaxFetchFiles = old })
	dest := filepath.Join(t.TempDir(), "o")
	if _, err := fileClient().Fetch(context.Background(), repo.dir, Target{Kind: TrackBranch, Ref: "main"}, dest); !errors.Is(err, errFetchTooLarge) {
		t.Fatalf("fetch of a repository with too many files: %v", err)
	}
}

func TestAFullCommitIdPinsEvenWhenABranchIsNamedAfterIt(t *testing.T) {
	sha := strings.Repeat("c", 40)
	refs := RemoteRefs{Heads: map[string]string{sha: strings.Repeat("d", 40)}, Tags: map[string]string{}}
	got, err := ResolveInstall(refs, sha)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != TrackCommit || got.Commit != sha {
		t.Fatalf("resolved %+v, want the commit pinned", got)
	}
}

func TestLatestPicksDeterministicallyAmongTagsOfOneVersion(t *testing.T) {
	refs := RemoteRefs{Heads: map[string]string{}, Tags: map[string]string{
		"1.2.0": strings.Repeat("1", 40), "v1.2.0": strings.Repeat("2", 40),
		"1.3.0": strings.Repeat("3", 40), "v1.3.0": strings.Repeat("4", 40),
	}}
	for i := 0; i < 50; i++ {
		got, newer, err := Latest(refs, TrackTag, "1.2.0", strings.Repeat("1", 40))
		if err != nil || !newer || got.Ref != "v1.3.0" {
			t.Fatalf("pass %d: %+v newer=%v err=%v, want v1.3.0 every time", i, got, newer, err)
		}
	}
	if _, newer, _ := Latest(RemoteRefs{Tags: map[string]string{"1.2.0": strings.Repeat("1", 40), "v1.2.0": strings.Repeat("2", 40)}}, TrackTag, "1.2.0", strings.Repeat("1", 40)); newer {
		t.Fatal("a tag naming the installed version was offered as newer")
	}
}

func TestFetchFromASHA256Repository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := &testRepo{t: t, dir: t.TempDir()}
	cmd := exec.Command("git", "init", "--quiet", "--object-format=sha256", "-b", "main", ".")
	cmd.Dir = r.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("this git cannot create SHA-256 repositories: %s", out)
	}
	commit := r.commit(map[string]string{"plugin.lua": "-- sha256"})
	if len(commit) != 64 {
		t.Fatalf("commit id %q is not SHA-256", commit)
	}
	refs, err := fileClient().LsRemote(context.Background(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	target, err := ResolveInstall(refs, "")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "o")
	got, err := fileClient().Fetch(context.Background(), r.dir, target, dest)
	if err != nil {
		t.Fatalf("fetch from a SHA-256 repository: %v", err)
	}
	if got != commit {
		t.Fatalf("fetched %s, want %s", got, commit)
	}
}
