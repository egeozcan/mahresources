# HTTP edge, login rate limiting and sessions: issue batch

Branch `fix/issues-http-login-sessions`. One record for eleven issues fixed together: what each fix decided, how it was checked, and what is left.

## Issues and decisions

- [x] **#188** Trust-off HTTP tests for both login endpoints and the session IP. Test only. Checked by forcing `clientIP(r, true)` at the call sites: all four tests fail.
- [x] **#168** The login limiter's `ip:` key (and the AI-generation key with auth off) masks native IPv6 to its /64 (`application_context.RateLimitAddress`). Audit rows and session IPs keep the full address. The prefix is hardcoded; no flag until someone needs another one.
- [x] **#173** The login key table no longer refuses untracked keys at capacity. It is bounded per kind (25,000 IP keys, 25,000 username keys). IP keys are evicted least recently charged first; keys with a reservation in flight are pinned outside the recency list, so eviction is O(1). Live username keys are never evicted. A full username table reclaims expired keys (a sweep at most once a second), and otherwise admits the new username untracked, limited by its IP key. Trade-off accepted: an attacker with enough addresses can flush IP state, but cannot lock anyone out with completed attempts. One exception remains: when every tracked IP key has an attempt in flight, a new address gets 429 until one completes.
- [x] **#174** The generation limiter sweeps at most once a second when a new key arrives at capacity; it still fails closed.
- [x] **#170** `withCSRFProtection` refuses a request with no session before reading its body.
- [x] **#98** For an urlencoded token field the middleware buffers the body (net/http's 10 MB form limit) and puts it back unchanged. Plugin pages and `mah.api` remove `csrf_token` pairs at the handoff, after their own size limits, whatever way the request authenticated. The middleware looks for a body token only in a POST, PUT or PATCH whose Content-Type `plugin_system.CSRFTokenBodyKind` classifies as urlencoded (master's #118 predicate, shared with the plugin body redactor, adopted on the rebase onto 31755429); it leaves `r.PostForm`/`r.Form` populated as master did; the token is read with `url.ParseQuery`, so a form over Go's field-count limit yields no token. The buffer is read through `requestBodySpooler.holdInMemory`, so it counts against the #218 spool's 64 MiB memory budget (503 when it is spent, never spilled), and `withAccountRecheckAfterBody` adopts the held body instead of spooling a second copy; a body past 10 MiB or the route's limit answers 413 rather than 403 (coordinator review of PR #223). The API decoder is unchanged from master. The plugin handoff uses master's `RedactCredentialBody` (#118); this branch's own `StripCredentialFormFields` was dropped on that rebase, and its cases now test `stripCredentialPairs`. A page's `ctx.params` is parsed from the original bytes before the credentials are dropped. Multipart detection is unchanged from master.
- [x] **#175** Both `/public/` mounts share `publicAssetFileServer`, which answers 404 for a directory without an `index.html` instead of listing it; a directory with one still serves it, as `http.FileServer` does.
- [x] **#96** `ChangeOwnPassword` runs bcrypt before the transaction and compares hashes under the user-management lock, as login does; an account disabled in between is refused (403).
- [x] **#116** Expired sessions are purged at startup and hourly, in batches (`FOR UPDATE SKIP LOCKED` on Postgres, so the sweep never deadlocks with a user mutation). A login past 50 sessions evicts the least recently seen live ones, never the one just issued; its timestamps are taken under the lock, and a replacement already expired rolls back instead of evicting. On SQLite, session timestamps are now written in UTC, legacy offset text is rewritten once by the sweep, and until that finishes every comparison is offset-aware (`julianday`). The CLI logout half was already on master.
- [x] **#131** `AUTH_ENABLED`, `SESSION_COOKIE_SECURE` and `TRUST_PROXY_HEADERS` use `strconv.ParseBool`; an invalid value fails startup unless the flag is given. Startup logs the auth mode, and warns for each of the three that is on with a value other than `1` (before this release only `1` enabled them; the upgrade note is in docs-site authentication.md and the PR body).
- [x] **#130** `mr auth login`, `mr user create` and `mr user update` take `--password-stdin` or a no-echo prompt; `mr user update` adds `--prompt-password`. The prompt (darwin, Linux, the BSDs) turns echo off before printing, keeps the bytes typed (rejecting control and escape bytes), flushes queued input on every exit, and restores the terminal on SIGINT, SIGTERM, SIGQUIT, SIGHUP and SIGPIPE. Other systems, and Cygwin/MSYS terminals on Windows, are asked to pipe the password instead.

## Verification

- A failing test first for each behaviour change, then the fix (Go unit tests under `server/`, `server/api_tests/`, `application_context/`, `cmd/mr/commands/`, `plugin_system/`).
- Postgres: `TestExpiredSessionSweepSkipsRowsHeldByAUserMutationPG`.
- A manual run of the built binary: `AUTH_ENABLED=yes` exits 1 naming the variable; `true` and unset log the two mode lines.
- Full suites (Go SQLite and Postgres, browser E2E, CLI E2E) before the PR.

## Review

pi review loop over the branch diff. Round 1: 7 blocking findings (session cap bind limit and self-eviction, shutdown deadline, CSRF replay allocation and plugin API limit, limiter pending-key walk and username expiry). Round 2: 3 (Postgres sweep deadlock, expired rows displacing live ones at the cap, case-sensitive content-type checks). All fixed. Rounds 3 to 8: 3, 3, 4, 4, 3 and 6 blocking findings. Most were edge cases in the new terminal prompt (echo before the prompt, queued input, signals, terminal flags) and in SQLite's offset-bearing timestamp text (session timestamps are now written in UTC and legacy rows rewritten once). Round 9 (a fallback reviewer, after the first model refused and the second timed out): 0 blocking.

Deferred:

- A test that drives `main()` itself for the boolean variables (`main` is one function; the helpers are unit-tested).
- Postgres overlap tests for the session cap and the self-service password change.
- A page where users list and revoke their own sessions (`GetSessionsForUser` exists).
- The template-run and note-app limiters still key on the full IPv6 address (`TemplateRunAccountKey`, `note_app_limiter.go`); #168 named only the login and generation keys.
- A sweep blocked in SQLite's busy handler can outlive the five-second shutdown join (bounded; the process exit ends it).
- A startup test that the sweep is wired into `main`.
