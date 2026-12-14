# Access tokens for private plugin repositories over HTTPS

Today a private repository can only be installed over `ssh`. A token cannot be
given: a URL with credentials is refused (it would be stored and shown), the
host's git config and credential helpers are ignored, and git never prompts.

## Behavior

- New environment-only setting `PLUGIN_GIT_TOKENS` (no flag: a flag shows in
  `ps`, and a flag defaulting to the variable prints it in `-h`): comma-separated
  `host=token` or `host=user:token` entries, e.g.
  `github.com=github_pat_xxx,git.example.com:8443=me:glpat-yyy`. The user name
  defaults to `x-access-token`, which GitHub accepts with a token.
- A host is a lowercase host name with an optional port. A malformed entry, an
  empty token or the same host twice stops startup with an error that names the
  entry but never prints the token.
- A token is used only for `https://<host>` URLs. It is never sent over `http`,
  never written to the database, the URL, the page or a log.
- A token is only answered for its own host. A redirect to another host gets no
  credential.

## Mechanism

For each entry, git gets `-c credential.https://<host>.helper=<helper>`, where
the helper is a shell function that answers `get` with the user name and
password read from `MAH_PLUGIN_GIT_USER_<i>` / `MAH_PLUGIN_GIT_TOKEN_<i>`,
which are set only in the git child's environment. The token is therefore not
in any process's argv. Git asks a helper only after the server answers 401, and
matches `credential.<url>` against the host it is actually talking to, so
public repositories and other hosts are unaffected.

Rejected: `http.<url>.extraHeader` with an `Authorization` header. It is sent
on the first request without a challenge, and whether it survives a cross-host
redirect depends on the libcurl version.

## Done when

- [x] Unit tests in `plugingit` against a local HTTPS smart-HTTP server
      (`git http-backend` behind Basic auth): a fetch with the right token
      succeeds; without one it fails; a token for another host is not sent; a
      redirect from the token's host to another host does not carry it.
- [x] `ParseCredentials` tests: formats, defaults, duplicates, malformed input,
      the token absent from error messages.
- [x] Wired through `main.go` (env only) → `MahresourcesConfig` → `newPluginSourceService`.
- [x] Docs: `configuration.md`, `plugin-git-sources.md`, docs-site plugin page,
      CLI help for `plugin install`.
- [x] Go unit tests, SQLite + Postgres api_tests, plugin E2E (browser + CLI).

## Review

pi (gpt-6.2-sol:high) review, round 1. Fixed: the flag printed the token in
`-h` (now env-only, unset after reading); git < 2.32 could pass a token to a
global `store` helper (empty `credential.helper` resets the list); a redirect
after auth was followed (`followRedirects=false` per token host, tested before
and after auth); `SHELLOPTS=xtrace` could trace the token into `last_error`
(shell variables dropped, stderr redacted); the `GIT_*` filter was
case-sensitive (Windows); `host` and `host:443` passed the duplicate check.
Rejected: giving each git process only its own host's token, since git is the
trust boundary and gets one URL per call.

Round 2. Fixed: git < 2.32 still read `~/.gitconfig` (e.g. `http.sslVerify`)
and libcurl read `~/.netrc` even with no token configured (`HOME` and
`XDG_CONFIG_HOME` now point at an empty directory per call; ssh uses the
password database); a redirect from a tokenless host into a token host got the
token, and every call held every token (`forURL` passes only the URL's own
host's token, which supersedes the round-1 rejection); `SSH_ASKPASS` could run
for credentials (dropped); redaction missed the Basic-encoded form; the shell
variables were dropped for tokenless ssh wrappers too (now only with a token).

Round 3. Fixed: an inherited `NETRC` (libcurl 8.16+) could still authenticate
(dropped); an `ssh_config` naming `${HOME}`/`${XDG_CONFIG_HOME}` saw the empty
directory (ssh gets the originals back through `GIT_SSH_COMMAND`); a URL with
an explicit `:443` missed the helper on older git (both forms registered);
`init`/`checkout`/`rev-parse` held the token (only `fetch` does now); a token
cut off at the stderr cap escaped redaction; the docs said public repositories
on a token host fetch "as before", but they no longer follow redirects.

Round 4: no P0/P1. Fixed anyway: the `HOME=` prefix in `GIT_SSH_COMMAND`
made git pick the "simple" ssh variant, so a wrapper without `-G` lost its
port (`GIT_SSH_VARIANT=ssh`); an unset `XDG_CONFIG_HOME` reached ssh as the
empty directory (now unset); the Windows-incompatible wrapper test is
skipped there; docs for Compose and for reinstalling a moved repository.
Not fixed: older git missing the helper for `Example.COM` or `host:0443`
spellings (current git matches them), and up to 3 bytes of a token cut off at
the stderr cap.
