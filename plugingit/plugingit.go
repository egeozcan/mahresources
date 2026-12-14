// Package plugingit fetches plugin source trees from git repositories with the
// system git binary.
//
// It is a leaf: it knows nothing about plugins beyond "a tree with plugin.lua at
// its root", so the decisions about names, consent and activation stay in the
// layers that own them. Everything here is about running git safely against a
// repository the operator named but did not write:
//
//   - Only the schemes the operator allowed are reachable, enforced by git
//     itself through GIT_ALLOW_PROTOCOL, which also covers redirects and
//     submodule URLs, not only the URL validated here.
//   - No system or global git configuration is read, so an insteadOf rule or a
//     credential helper on the host cannot redirect or authenticate a fetch the
//     operator did not configure here. Hooks are pointed at an empty path.
//   - Nothing prompts. A repository that needs credentials fails unless the
//     operator configured a token for its host (WithCredentials), which is
//     offered only over https and only to that host.
//   - Submodules are never fetched.
package plugingit

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Track kinds: how a source decides what its next version is.
const (
	// TrackBranch follows the head commit of a branch.
	TrackBranch = "branch"
	// TrackTag follows the highest semver tag, or, for a tag that is not semver,
	// that same tag moving to another commit.
	TrackTag = "tag"
	// TrackCommit is pinned and never offered an update.
	TrackCommit = "commit"
)

// Limits applied to every fetched tree.
const (
	MaxTreeBytes   = 100 << 20
	MaxTreeFiles   = 10000
	commandTimeout = 2 * time.Minute
	maxLsRemoteOut = 16 << 20
)

// ErrGitUnavailable is returned when no git binary can be found.
var ErrGitUnavailable = errors.New("git is not installed on the server")

// Client runs git with a fixed scheme allowlist.
type Client struct {
	bin     string
	schemes []string
	creds   []Credential
	// extraConfig is appended to the -c options; tests use it to trust a
	// local HTTPS server's certificate.
	extraConfig []string
}

// New builds a client that may reach only the given URL schemes. Unknown
// scheme names are kept: git rejects them itself, and the allowlist is the
// operator's to widen.
func New(schemes []string) *Client {
	var cleaned []string
	seen := map[string]bool{}
	for _, s := range schemes {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		cleaned = append(cleaned, s)
	}
	return &Client{bin: "git", schemes: cleaned}
}

// Schemes returns the allowed schemes.
func (c *Client) Schemes() []string { return append([]string(nil), c.schemes...) }

// Available reports whether the git binary can be found.
func (c *Client) Available() error {
	if _, err := exec.LookPath(c.bin); err != nil {
		return ErrGitUnavailable
	}
	return nil
}

var scpLike = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^/]`)

// URLScheme returns the transport git would use for raw: the URL scheme, "ssh"
// for the scp-like user@host:path form, and "file" for a local path.
func URLScheme(raw string) string {
	if scpLike.MatchString(raw) {
		return "ssh"
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" && len(u.Scheme) > 1 {
		return strings.ToLower(u.Scheme)
	}
	return "file"
}

// ValidateURL refuses a URL git must not be given: one outside the scheme
// allowlist, one that could be read as an option, and one that carries
// credentials, which would then be stored and shown on the manage page.
func (c *Client) ValidateURL(raw string) error {
	if strings.TrimSpace(raw) != raw || raw == "" {
		return fmt.Errorf("repository URL is empty or has surrounding spaces")
	}
	if strings.HasPrefix(raw, "-") {
		return fmt.Errorf("repository URL may not start with '-'")
	}
	if strings.ContainsAny(raw, "\x00\n\r\t ") {
		return fmt.Errorf("repository URL contains whitespace or control characters")
	}
	if strings.Contains(raw, "::") {
		// git's remote-helper syntax (ext::, fd::) runs arbitrary transports.
		return fmt.Errorf("repository URL uses git's transport-helper syntax, which is not allowed")
	}
	scheme := URLScheme(raw)
	allowed := false
	for _, s := range c.schemes {
		if s == scheme {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("repository URL scheme %q is not allowed (allowed: %s)", scheme, strings.Join(c.schemes, ", "))
	}
	if scheme != "file" && scheme != "ssh" {
		u, err := url.Parse(raw)
		if err != nil {
			return fmt.Errorf("repository URL is not valid: %w", err)
		}
		if u.User != nil {
			return fmt.Errorf("repository URL may not contain credentials")
		}
		if u.Host == "" {
			return fmt.Errorf("repository URL has no host")
		}
	}
	if scheme == "ssh" && strings.HasPrefix(raw, "ssh://") {
		if u, err := url.Parse(raw); err == nil && u.User != nil {
			if _, hasPassword := u.User.Password(); hasPassword {
				return fmt.Errorf("repository URL may not contain credentials")
			}
		}
	}
	return nil
}

var refGrammar = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/+-]{0,199}$`)

// ValidateRef checks a branch, tag or commit name. Empty means "the default
// branch" and is valid.
func ValidateRef(ref string) error {
	if ref == "" {
		return nil
	}
	if !refGrammar.MatchString(ref) || strings.Contains(ref, "..") ||
		strings.Contains(ref, "//") || strings.HasSuffix(ref, "/") ||
		strings.HasSuffix(ref, ".lock") || strings.HasSuffix(ref, ".") {
		return fmt.Errorf("ref %q is not a valid branch, tag or commit name", ref)
	}
	return nil
}

var subdirSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)

// CleanSubdir validates the optional path of the plugin inside the repository
// and returns it in slash form. Empty means the repository root.
func CleanSubdir(subdir string) (string, error) {
	subdir = strings.Trim(subdir, "/")
	if subdir == "" {
		return "", nil
	}
	parts := strings.Split(subdir, "/")
	if len(parts) > 8 {
		return "", fmt.Errorf("subdirectory %q is too deep", subdir)
	}
	for _, p := range parts {
		if !subdirSegment.MatchString(p) {
			return "", fmt.Errorf("subdirectory %q is not a plain relative path", subdir)
		}
	}
	return strings.Join(parts, "/"), nil
}

var shaGrammar = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// IsFullSHA reports whether ref is a full commit id.
func IsFullSHA(ref string) bool { return shaGrammar.MatchString(ref) }

// env is the environment every git process runs with: the parent's, minus any
// GIT_* variable that could redirect it, plus the restrictions. HOME and
// XDG_CONFIG_HOME point at home, an empty directory, so neither a ~/.gitconfig
// (which git before 2.32 reads despite GIT_CONFIG_GLOBAL) nor a ~/.netrc can
// configure or authenticate a fetch; ssh finds ~/.ssh through the password
// database, not $HOME, so keys keep working, and gets the original HOME and
// XDG_CONFIG_HOME back for an ssh_config that names them. NETRC (a netrc path
// libcurl 8.16+ reads) is dropped too. SSH_ASKPASS is dropped because
// git runs it for credentials even with GIT_TERMINAL_PROMPT=0. A call that
// carries a token also drops the shell settings that could make its helper
// trace the token to stderr. Names compare case-insensitively: Windows
// environment names are.
func (c *Client) env(home string) []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "MAH_PLUGIN_GIT_") ||
			name == "HOME" || name == "XDG_CONFIG_HOME" || name == "SSH_ASKPASS" || name == "NETRC" ||
			(len(c.creds) > 0 && droppedShellVars[name]) {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, c.credentialEnv()...)
	return append(out,
		"HOME="+home,
		"XDG_CONFIG_HOME="+home,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL="+strings.Join(c.schemes, ":"),
		"GIT_SSH_COMMAND="+sshCommand(),
		"GIT_SSH_VARIANT=ssh",
		"LC_ALL=C",
	)
}

// sshCommand runs ssh without prompts, with the server's own HOME and
// XDG_CONFIG_HOME (unset if the server had none), which git's environment
// replaces. The prefix hides "ssh" from git's variant detection, so env sets
// GIT_SSH_VARIANT=ssh alongside it.
func sshCommand() string {
	var prefix string
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME"} {
		if v, ok := os.LookupEnv(name); ok {
			prefix += name + "=" + shellQuote(v) + "; export " + name + "; "
		} else {
			prefix += "unset " + name + "; "
		}
	}
	return prefix + "ssh -o BatchMode=yes"
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

var droppedShellVars = map[string]bool{"SHELLOPTS": true, "BASHOPTS": true, "BASH_ENV": true, "ENV": true, "PS4": true}

// configArgs are the -c options that precede every subcommand.
func (c *Client) configArgs() []string {
	args := append(baseArgs(), c.credentialArgs()...)
	return append(args, c.extraConfig...)
}

func baseArgs() []string {
	return []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "submodule.recurse=false",
		"-c", "fetch.recurseSubmodules=false",
		"-c", "transfer.fsckObjects=true",
		"-c", "advice.detachedHead=false",
		"-c", "init.defaultBranch=main",
	}
}

// run executes git and returns stdout, capped at limit bytes. With no dir it
// runs in a new empty directory, so no repository around the server's working
// directory lends git its config (an insteadOf there would redirect the URL).
func (c *Client) run(ctx context.Context, dir string, limit int64, args ...string) ([]byte, error) {
	if err := c.Available(); err != nil {
		return nil, err
	}
	home, err := os.MkdirTemp("", "mah-git-home-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	if dir == "" {
		tmp, err := os.MkdirTemp("", "mah-git-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		dir = tmp
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.bin, append(c.configArgs(), args...)...)
	cmd.Dir = dir
	inOwnProcessGroup(cmd)
	cmd.Env = append(c.env(home), "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	cmd.Stdin = nil
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, n: 8 << 10}
	stdout := &cappedBuffer{limit: limit}
	cmd.Stdout = stdout
	// A helper git started (a credential or transport helper) can keep the
	// output pipes open after git itself is killed; without a delay, Wait
	// would block on them past the timeout.
	cmd.WaitDelay = 5 * time.Second
	waitErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("git %s timed out after %s", args[0], commandTimeout)
	}
	if waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay) {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return nil, fmt.Errorf("git %s failed: %s", args[0], c.redact(msg))
	}
	if stdout.over {
		return nil, fmt.Errorf("git %s produced more output than allowed", args[0])
	}
	return stdout.buf.Bytes(), nil
}

// cappedBuffer keeps the first limit bytes written to it and notes whether
// there were more. It never fails a write, so git is not blocked on a full
// pipe.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int64
	over  bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.limit - int64(b.buf.Len())
	if int64(len(p)) > room {
		b.over = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := len(p)
		if k > l.n {
			k = l.n
		}
		_, _ = l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// RemoteRefs is what a repository advertises.
type RemoteRefs struct {
	// DefaultBranch is the branch HEAD points at, empty when the server does
	// not say.
	DefaultBranch string
	Heads         map[string]string
	// Tags maps a tag name to the commit it points at (peeled).
	Tags map[string]string
}

// LsRemote lists a repository's branches, tags and default branch.
func (c *Client) LsRemote(ctx context.Context, repoURL string) (RemoteRefs, error) {
	if err := c.ValidateURL(repoURL); err != nil {
		return RemoteRefs{}, err
	}
	out, err := c.forURL(repoURL).run(ctx, "", maxLsRemoteOut, "ls-remote", "--symref", "--", repoURL, "HEAD", "refs/heads/*", "refs/tags/*")
	if err != nil {
		return RemoteRefs{}, err
	}
	return parseLsRemote(out), nil
}

func parseLsRemote(out []byte) RemoteRefs {
	refs := RemoteRefs{Heads: map[string]string{}, Tags: map[string]string{}}
	peeled := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		left, right, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if strings.HasPrefix(left, "ref: ") {
			if right == "HEAD" {
				refs.DefaultBranch = strings.TrimPrefix(strings.TrimPrefix(left, "ref: "), "refs/heads/")
			}
			continue
		}
		if !IsFullSHA(left) {
			continue
		}
		switch {
		case strings.HasPrefix(right, "refs/heads/"):
			refs.Heads[strings.TrimPrefix(right, "refs/heads/")] = left
		case strings.HasPrefix(right, "refs/tags/") && strings.HasSuffix(right, "^{}"):
			peeled[strings.TrimSuffix(strings.TrimPrefix(right, "refs/tags/"), "^{}")] = left
		case strings.HasPrefix(right, "refs/tags/"):
			refs.Tags[strings.TrimPrefix(right, "refs/tags/")] = left
		}
	}
	for name, sha := range peeled {
		refs.Tags[name] = sha
	}
	return refs
}

// Target is one resolved version of a source: what to fetch and which commit
// that was when it was resolved.
type Target struct {
	Kind   string
	Ref    string
	Commit string
}

// ResolveInstall decides what an install of ref means. Empty is the default
// branch; a name present as both a branch and a tag is refused as ambiguous.
func ResolveInstall(refs RemoteRefs, ref string) (Target, error) {
	if err := ValidateRef(ref); err != nil {
		return Target{}, err
	}
	if ref == "" {
		if refs.DefaultBranch == "" {
			return Target{}, fmt.Errorf("the repository does not advertise a default branch; give a branch or tag")
		}
		sha, ok := refs.Heads[refs.DefaultBranch]
		if !ok {
			return Target{}, fmt.Errorf("the repository's default branch %q has no commits", refs.DefaultBranch)
		}
		return Target{Kind: TrackBranch, Ref: refs.DefaultBranch, Commit: sha}, nil
	}
	// A full commit id pins that commit even if a branch or tag carries the
	// same name: what the operator typed is what is installed.
	if IsFullSHA(ref) {
		return Target{Kind: TrackCommit, Ref: ref, Commit: ref}, nil
	}
	headSHA, isHead := refs.Heads[ref]
	tagSHA, isTag := refs.Tags[ref]
	switch {
	case isHead && isTag:
		return Target{}, fmt.Errorf("%q is both a branch and a tag in this repository", ref)
	case isHead:
		return Target{Kind: TrackBranch, Ref: ref, Commit: headSHA}, nil
	case isTag:
		return Target{Kind: TrackTag, Ref: ref, Commit: tagSHA}, nil
	}
	return Target{}, fmt.Errorf("%q is not a branch or tag of this repository (a commit must be given as its full id)", ref)
}

// Latest returns the newest target for a source tracking kind/ref, and whether
// it is newer than installedCommit. A pinned commit never has a newer target.
func Latest(refs RemoteRefs, kind, ref, installedCommit string) (Target, bool, error) {
	switch kind {
	case TrackCommit:
		return Target{Kind: kind, Ref: ref, Commit: installedCommit}, false, nil
	case TrackBranch:
		sha, ok := refs.Heads[ref]
		if !ok {
			return Target{}, false, fmt.Errorf("branch %q no longer exists in the repository", ref)
		}
		return Target{Kind: kind, Ref: ref, Commit: sha}, sha != installedCommit, nil
	case TrackTag:
		if _, ok := parseSemver(ref); !ok {
			sha, ok := refs.Tags[ref]
			if !ok {
				return Target{}, false, fmt.Errorf("tag %q no longer exists in the repository", ref)
			}
			return Target{Kind: kind, Ref: ref, Commit: sha}, sha != installedCommit, nil
		}
		best := ref
		for name := range refs.Tags {
			v, ok := parseSemver(name)
			if !ok || v.pre != "" {
				continue
			}
			// Tags naming the same version ("1.3.0", "v1.3.0") are ordered by
			// name, so the pick does not depend on map order. A tag naming the
			// installed version is never newer.
			c := CompareSemver(name, best)
			if c > 0 || (c == 0 && best != ref && name > best) {
				best = name
			}
		}
		if best == ref {
			sha, ok := refs.Tags[ref]
			if !ok {
				// The installed tag was deleted and nothing newer exists.
				return Target{Kind: kind, Ref: ref, Commit: installedCommit}, false, nil
			}
			return Target{Kind: kind, Ref: ref, Commit: sha}, false, nil
		}
		return Target{Kind: kind, Ref: best, Commit: refs.Tags[best]}, true, nil
	}
	return Target{}, false, fmt.Errorf("unknown track kind %q", kind)
}

// Fetch puts the tree of target into dest, which must not exist, and returns
// the commit it holds. The .git directory is removed: what remains is only
// the plugin's files.
func (c *Client) Fetch(ctx context.Context, repoURL string, target Target, dest string) (string, error) {
	if err := c.ValidateURL(repoURL); err != nil {
		return "", err
	}
	if err := ValidateRef(target.Ref); err != nil {
		return "", err
	}
	if _, err := os.Lstat(dest); err == nil {
		return "", fmt.Errorf("destination %s already exists", dest)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	// Only the network step gets the token; init, checkout and rev-parse
	// never see it.
	network, local := c.forURL(repoURL), c.forURL("")
	var want string
	switch target.Kind {
	case TrackBranch:
		want = "refs/heads/" + target.Ref
	case TrackTag:
		want = "refs/tags/" + target.Ref
	case TrackCommit:
		want = target.Commit
	default:
		return "", fmt.Errorf("unknown track kind %q", target.Kind)
	}
	// A repository's object format shows in its commit ids; the local one
	// must match it, or the fetch fails with mismatched algorithms.
	initArgs := []string{"init", "--quiet"}
	if len(target.Commit) == 64 {
		initArgs = append(initArgs, "--object-format=sha256")
	}
	steps := [][]string{
		append(initArgs, "."),
		{"fetch", "--quiet", "--depth", "1", "--no-tags", "--no-recurse-submodules", "--", repoURL, want},
		{"checkout", "--quiet", "--detach", "FETCH_HEAD"},
	}
	// A repository can be far larger than a plugin may be. The fetch and the
	// checkout are watched, and stopped once the destination passes
	// MaxFetchBytes, rather than letting them fill the disk the live plugins
	// share before ValidateTree sees the result.
	watchCtx, stopWatch := context.WithCancelCause(ctx)
	defer stopWatch(nil)
	go watchDirSize(watchCtx, dest, MaxFetchBytes, stopWatch)
	for _, args := range steps {
		step := local
		if args[0] == "fetch" {
			step = network
		}
		if _, err := step.run(watchCtx, dest, 1<<20, args...); err != nil {
			if cause := context.Cause(watchCtx); errors.Is(cause, errFetchTooLarge) {
				return "", cause
			}
			return "", err
		}
	}
	stopWatch(nil)
	if size, files := dirSize(dest); size > MaxFetchBytes || files > MaxFetchFiles {
		return "", errFetchTooLarge
	}
	out, err := local.run(ctx, dest, 1<<10, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(string(out))
	if target.Kind == TrackCommit && commit != target.Commit {
		return "", fmt.Errorf("fetched commit %s, wanted %s", commit, target.Commit)
	}
	if err := os.RemoveAll(filepath.Join(dest, ".git")); err != nil {
		return "", err
	}
	return commit, nil
}

// MaxFetchBytes and MaxFetchFiles cap what a fetch may put on disk,
// repository objects and checkout together: bytes against filling the disk,
// files against running it out of inodes. Variables so tests can lower them.
var (
	MaxFetchBytes int64 = 3 * MaxTreeBytes
	MaxFetchFiles       = 3 * MaxTreeFiles
)

var errFetchTooLarge = fmt.Errorf("the repository is larger than %d MB or %d files; a plugin may be at most %d MB and %d files", (3*MaxTreeBytes)>>20, 3*MaxTreeFiles, MaxTreeBytes>>20, MaxTreeFiles)

// watchDirSize cancels with errFetchTooLarge once dir holds more than max
// bytes, checking until ctx is done.
func watchDirSize(ctx context.Context, dir string, max int64, cancel context.CancelCauseFunc) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if size, files := dirSize(dir); size > max || files > MaxFetchFiles {
				cancel(errFetchTooLarge)
				return
			}
		}
	}
}

// dirSize sums the sizes of the regular files under dir and counts its
// entries, without following links. Entries that vanish mid-walk (git renames
// as it goes) are skipped.
func dirSize(dir string) (total int64, entries int) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		entries++
		if d.Type().IsRegular() {
			if info, infoErr := d.Info(); infoErr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total, entries
}

// SourceMarker is reserved for the installed commit. It moves with the tree
// through staging, installation and rollback.
const SourceMarker = ".mah-source"

// ValidateTree refuses a fetched tree with symlinks, special files, or more
// than the size limits. A symlink is refused outright: the plugin's public/
// directory is served over HTTP, and a link there could point anywhere.
func ValidateTree(root string) error {
	var files int
	var bytesTotal int64
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		mode := d.Type()
		switch {
		case mode&fs.ModeSymlink != 0:
			return fmt.Errorf("the repository contains a symbolic link (%s); plugins installed from git may not", filepath.ToSlash(rel))
		case d.IsDir():
			return nil
		case !mode.IsRegular():
			return fmt.Errorf("the repository contains a special file (%s)", filepath.ToSlash(rel))
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// Revalidating a staged tree counts only the repository's files.
		if rel == SourceMarker && info.Size() <= 64 {
			return nil
		}
		files++
		if files > MaxTreeFiles {
			return fmt.Errorf("the plugin has more than %d files", MaxTreeFiles)
		}
		bytesTotal += info.Size()
		if bytesTotal > MaxTreeBytes {
			return fmt.Errorf("the plugin is larger than %d MB", MaxTreeBytes>>20)
		}
		return nil
	})
}

type semver struct {
	major, minor, patch int
	pre                 string
}

var semverRE = regexp.MustCompile(`^v?(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

func parseSemver(s string) (semver, bool) {
	m := semverRE.FindStringSubmatch(s)
	if m == nil {
		return semver{}, false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	c, _ := strconv.Atoi(m[3])
	return semver{a, b, c, m[4]}, true
}

// IsSemver reports whether s is a semantic version, with or without a v.
func IsSemver(s string) bool {
	_, ok := parseSemver(s)
	return ok
}

// CompareSemver orders two semantic versions; a string that is not one sorts
// below every one that is. A pre-release sorts below its release, and two
// pre-releases compare by their identifiers as plain strings.
func CompareSemver(a, b string) int {
	va, okA := parseSemver(a)
	vb, okB := parseSemver(b)
	switch {
	case !okA && !okB:
		return 0
	case !okA:
		return -1
	case !okB:
		return 1
	}
	for _, d := range [][2]int{{va.major, vb.major}, {va.minor, vb.minor}, {va.patch, vb.patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case va.pre == vb.pre:
		return 0
	case va.pre == "":
		return 1
	case vb.pre == "":
		return -1
	}
	return strings.Compare(va.pre, vb.pre)
}
