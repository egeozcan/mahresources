---
sidebar_position: 19
title: Authentication & RBAC
description: Opt-in user accounts and four-role access control for Mahresources
---

# Authentication & RBAC

Mahresources ships with optional user accounts and role-based access control (RBAC). It is **off by default** -- the application is designed for private, trusted networks, and out of the box it has no login screen at all. When you need accountability, multiple users, or scoped read-only access, you can turn authentication on with a single flag.

## How it works when auth is off

By default (`-auth` not set), there are no users, no login page, and no permission checks. Every request runs as an implicit administrator with full access. This is the historical Mahresources behavior, and it keeps existing deployments, the `mr` CLI, and the test suite working unchanged.

Content created this way is attributed to the [root administrator](#the-root-administrator). Background Jobs are not: work submitted by the implicit administrator, including downloads, exports, imports and summary exports, records no owner or actor. Neither does a Retry, Continue or Repeat made with auth off; the source Job keeps any attribution it already had, while its successor records none. A Job started for an account stored with its source names that account: a plugin schedule's runs and a deferred download can have an owner and actor, and a plugin command import can have an actor. The Job Center offers no Owner or Actor filter with auth off.

:::warning Put a reverse proxy in front if it is exposed
With auth off, Mahresources has no login and no permission checks: anyone who can reach it has full administrative access. If this instance is reachable from outside your trusted network, front it with a reverse proxy that enforces authentication. See [Reverse Proxy Configuration](../deployment/reverse-proxy.md). Turning `-auth` on later does not remove this need; built-in auth and a reverse proxy are complementary.
:::

## Enabling authentication

Turn auth on with the `-auth` flag or `AUTH_ENABLED=1`. `AUTH_ENABLED`, `SESSION_COOKIE_SECURE` and `TRUST_PROXY_HEADERS` accept `1`, `t`, `T`, `TRUE`, `true` or `True` to turn on and `0`, `f`, `F`, `FALSE`, `false` or `False` to turn off (the spellings `strconv.ParseBool` accepts; other mixed case such as `tRuE` is rejected). Unset or empty means off. Any other value (`yes`, `on`, a trailing space) stops startup with an error naming the variable instead of quietly leaving the switch off, unless the matching flag (`-auth`, `-session-cookie-secure`, `-trust-proxy-headers`) is given on the command line: the flag overrides the variable, so an invalid value there does not stop startup. Startup logs `authentication: ENABLED` or `authentication: DISABLED`, and notes when `-create-admin-user` is given while auth is off.

:::warning Upgrading: `true` now turns these switches on
Before this release only the value `1` turned on `AUTH_ENABLED`, `SESSION_COOKIE_SECURE` and `TRUST_PROXY_HEADERS`; `true` or `TRUE` left the switch off. Those values now turn it on, and startup logs a warning such as `WARNING: AUTH_ENABLED=true is now honoured as true; before this release only 1 enabled it` for each variable that is on but not set to exactly `1`. Check each one before you upgrade:

- **`AUTH_ENABLED=true`** turns sign-in on. If no administrator has a password you set, nobody can sign in: the [root administrator](#the-root-administrator) created while auth was off has a random password that is never printed. Start once with `-create-admin-user` and `-create-admin-password` to set one.
- **`SESSION_COOKIE_SECURE=true`** makes the browser send the session cookie only over HTTPS, so sign-in fails if Mahresources is served over plain HTTP.
- **`TRUST_PROXY_HEADERS=true`** takes the client address from `X-Forwarded-For`. Without a reverse proxy that sets that header, any client can forge it and choose the address used for login throttling and the audit log.

To keep the old behavior, unset the variable or set it to `0`.
:::

```bash
./mahresources \
  -db-type=SQLITE \
  -db-dsn=./mahresources.db \
  -file-save-path=./files \
  -bind-address=:8181 \
  -auth
```

Once enabled, every request must authenticate. Unauthenticated browser requests are redirected to `/login`; unauthenticated API requests are rejected.

### Bootstrapping the first admin

You cannot log in until at least one account exists. Create the first administrator at startup with `-create-admin-user` and `-create-admin-password`:

```bash
./mahresources \
  -auth \
  -create-admin-user admin \
  -create-admin-password 'choose-a-strong-password' \
  -db-type=SQLITE -db-dsn=./mahresources.db -file-save-path=./files
```

This step is idempotent: on each startup it creates the account if it is missing, or resets the named account to an enabled administrator if it already exists, overwriting its password, re-enabling it if it was disabled, clearing any group scope, and revoking all of its sessions and API tokens each time. `-create-admin-user` requires `-create-admin-password`, or startup fails.

The bootstrap runs whether or not `-auth` is set, so you can seed an administrator on a running no-auth instance before turning authentication on.

:::tip Rotate the bootstrap credentials out of your launch command
Once the admin account exists and you have logged in, remove `-create-admin-password` from your start command (and your shell history / process list) and manage further accounts through the UI or the [`mr user`](../cli/user/index.md) CLI commands. Give `mr user` and `mr auth login` passwords through the no-echo prompt or `--password-stdin`, not `--password`, which has the same exposure. The no-echo prompt exists on Linux, macOS and the BSDs; on other systems such as Windows, `mr` refuses to prompt and the password must be piped with `--password-stdin`. The prompt keeps tabs and other password bytes exactly as typed, and rejects a line containing control characters or escape sequences (arrow keys, for example) instead of altering it.
:::

### The root administrator

Startup guarantees that an enabled administrator exists, in both auth modes. If none does, Mahresources creates one named `root` with a crypto-random password. That password is never printed and nobody knows it, so it does not let anyone in; it exists so the instance is never left with no administrator at all. An existing non-admin account named `root` is not hijacked: the name is suffixed to `root2`, `root3` and so on until an unused one is found.

Under `-auth`, if every enabled administrator still holds an auto-generated password, a warning is logged on every boot naming `-create-admin-user` and `-create-admin-password` as the remedy. It repeats until an operator sets a real admin password.

## The four roles

Every account has exactly one role. Capabilities are cumulative from guest up to admin.

| Role | Can do | Cannot do |
|------|--------|-----------|
| **admin** | Everything: full CRUD, plus system settings, plugin management, Categories, Resource Categories and Template Partials, user administration (`/admin/users`), and registering a file already on the server's disk as a resource (`POST /v1/resource/local`, `mr resource from-local`). | -- |
| **editor** | Full CRUD on entities (resources, notes, groups, tags, note types, series, relations, saved queries). | Create or edit Categories, Resource Categories or Template Partials; change system settings; manage users or plugins; register server-local files. |
| **user** | CRUD on resources and notes, plus subgroups, tagging, note sharing, group import/export, and running plugin actions (for a group-limited user, only for plugins an operator has opened to scoped accounts). May optionally be confined to a single Group's subtree. | Edit Categories or Resource Categories; edit note types, relations, series, or saved queries; system administration. |
| **guest** | Read-only access. Always confined to a single Group's subtree. | Any write. The [assistant](./assistant.md). Anything outside its scope group. |

Group import requires both the capability to write and an unscoped principal: a user confined to a group is refused on every import route, whatever the role. For a principal that can import, it creates the Categories, Resource Categories and Note Types an archive references. It keeps their templates, CSS, Meta schema, section config, indexed metadata keys, auto-detect rules and the "apply templates to shares" setting only for an account that may edit that kind of carrier: an admin for Categories and Resource Categories, an editor or admin for Note Types. For anyone else the row is created with its name and description only, and the import result carries a warning naming it. Whatever an import keeps must pass the same validation as saving it in the editor: a Meta schema, indexed metadata key list or auto-detect rule set that does not is cleared on the created row, and the import result carries a warning naming the carrier and the field. A carrier created bare keeps the archive's GUID, so importing the same archive again later, even as an admin, reuses the bare row; an admin adds its templates in the editor.

Group import also creates the group relation types an archive references, for any unscoped principal that may write. It creates the archive's typed relations between groups only for an editor or admin; for a user each relation is skipped, with a warning in the import result.

### Group-subtree scoping

Accounts with the **user** or **guest** role can be confined to a single Group and everything beneath it. A guest is *always* scoped; a user is scoped *optionally*. The scope is set per account via the `ScopeGroupId` field on the user.

Scoping is enforced consistently and **fail-closed** across the entire surface: list pages, single-item reads, full-text search, [MRQL](./mrql.md) queries, file and thumbnail serving, group export, and all writes. What it confines are the entities that carry an owner, Groups, Resources and Notes, and every path that reads them. Full-text search uses one index shared by every account, so for a scoped account, how long a search takes can reflect content outside its subtree.

A scoped account's edits leave alone what it cannot see. When it updates a note, resource or group inside its subtree, links from that entity to groups, notes or resources outside the subtree stay in place, whether the edit omits the list or replaces it. For a group these are its related groups. A scoped account also cannot leave a group, note or resource without an owner, because such a row is in nobody's subtree. Deleting a group moves its subgroups, notes and resources to the deleted group's parent, and saving the account's own scope group keeps that group's parent even though the account cannot see it. The same holds for group relations when a scoped account changes a group's category.

Tags, Categories, Note Types, Series, Saved Queries and Relation Types carry no owner. They are global, and every authenticated account can read them; what limits a scoped account there is its role, not its scope group.

Group-limited accounts are also refused a plugin's own surfaces by default: its pages, its `/v1/plugins/...` endpoints, and block and display rendering. An operator opens one plugin at a time with **Allow limited users** on `/plugins/manage`, or `mr plugin scoped-access <name> --allowed=true`. Opening a plugin does not widen it, because a confined caller's `mah.db` stays bound to that caller's own subtree and role. Unscoped roles (admin, editor, and an unscoped user) are unaffected. See [Plugin Permissions](./plugin-permissions.md).

### Raw HTML in descriptions and text blocks

With auth off, a Description or a note text block may contain raw HTML, including scripts and Alpine.js markup, and it renders as written. With auth on, those fields are written by accounts that are less trusted than the people who read them, so their rendered markdown is **sanitized for every role, admins included**:

- `<script>`, `<style>`, `<iframe>`, `<svg>`, forms and similar elements are removed with their content.
- Event-handler attributes (`onclick`, `onerror`, ...) and Alpine.js attributes (`x-data`, `x-init`, `@click`, `:class`, ...) are removed.
- Links and images keep only relative, `http`, `https` and `mailto` URLs (images may also use `data:image/...`).
- Ordinary markdown output (links, images, tables, code blocks, task lists), [mentions](./mentions.md) and [shortcodes](./shortcodes.md) keep working. A shortcode placed inside an HTML attribute, such as `<a href="[property path=Name]">`, is not expanded under auth, and `raw="true"` on `[property]`, `[meta inline="true"]` and `[item]` is ignored: the value is always HTML-escaped, including inside `[mrql]`, `[lazy]` and `[details]` blocks written there.

The same rule applies on the [share server](./note-sharing.md). Category, Resource Category and Note Type templates are not affected: only admins and editors can edit them, and they still accept raw HTML and `raw="true"`, except when a description or text block pulls them in through `[mrql]`.

## How to authenticate

There are two ways to present an identity.

### Browser session (login page)

Visit `/login` and sign in with a username and password. On success the server sets a session cookie, and the browser carries it on subsequent requests. Sign out with **Sign out** in the account menu. Signing out is a `POST` to `/logout` that carries the session's CSRF token; opening `/logout` directly shows a page with the same button and does not end the session by itself, so a link on another site cannot sign you out.

### API token (Bearer)

Programmatic clients authenticate with a per-user API token in the `Authorization` header:

```
Authorization: Bearer <token>
```

The `mr` CLI uses this mechanism. Mint and store a token with [`mr auth login`](../cli/auth/login.md), which saves it to the CLI credentials file; subsequent commands read it automatically. You can also supply a token directly through the `MR_TOKEN` environment variable, which overrides the stored credential. Manage your own tokens from the command line with the [`mr token`](../cli/token/index.md) commands.

## Sessions

Browser login sessions are governed by two settings:

- **`SESSION_TTL`** (`-session-ttl`) controls how long a session stays valid. The default is `720h` -- 30 days.
- **`SESSION_COOKIE_SECURE`** (`-session-cookie-secure`) marks the session cookie `Secure`, so the browser only sends it over HTTPS. Enable this whenever Mahresources is served behind TLS.

Expired sessions are deleted at startup and then once an hour. One account holds at most 50 sessions. The cap is applied when the account signs in: a login past it signs out the account's least recently used sessions rather than refusing the login. An account that already holds more than 50 live sessions keeps them until its next login. "Least recently used" goes by the last-seen time the server records, which it updates at most once a minute per session.

## CSRF protection

The session cookie is set `SameSite=Lax`, which by itself blocks cross-site state-changing requests (POST / PUT / DELETE). On top of that baseline, each session carries a random synchronizer token (defense-in-depth):

- The token is published to the page in a `<meta name="csrf-token">` tag and is also returned by `/v1/auth/me`.
- State-changing, cookie-authenticated requests must echo it. The built-in JavaScript `fetch` wrapper adds the `X-CSRF-Token` header automatically, so the UI just works. Native forms send it as a `csrf_token` form field; on a multipart upload form it is the first part of the body, and the server reads only that first part before streaming the rest, so per-upload size limits are preserved. The token is not accepted in the URL query string.
- The check is a **no-op when auth is disabled**, and it never applies to Bearer (API-token) requests, which carry no ambient cookie and are not CSRF-exposed.

You normally do not need to think about CSRF. It is handled for you. It matters only if you are scripting state-changing requests with a session cookie instead of a Bearer token.

## Audit trail

With `-auth` on, the [activity log](./activity-log.md#who-acted) names the account behind each entry written for an authenticated request, and records sign-ins, refused sign-ins, sign-outs, account and API token administration, plugin administration and runtime setting changes. Filter it by account with `/logs?username=NAME` or [`mr logs list --username`](../cli/logs/list.md).

## Requests that change something

With `-auth` on, a request from a signed-in account that carries a body is checked again once the body has arrived, so a request whose body was delayed cannot act for an account that was disabled, deleted or given another role or group in the meantime. Such a request is answered `401` when its credential no longer signs in, `403` when the account's role or group changed, and `503` with `Retry-After` when the account could not be read (for example a locked database); retry it.

To check the account first, the server reads the whole body before handling the request. Uploads of resources, resource versions, group import archives and captured video frames are streamed instead and checked as they arrive. For every other request:

- A body is held in memory up to 8 MiB, and all bodies held at once use at most 64 MiB of memory. Beyond that a body is written to a temporary file in the operating system's temporary directory (`TMPDIR` on Linux and macOS), which is removed when the request ends.
- All such temporary files together use at most 1 GiB. A request that would pass that is answered `503` with `Retry-After`.
- A body larger than its route's limit is answered `413`. A route without its own limit accepts up to 64 MiB; plugin API endpoints accept 1 MiB.
- A form body (`application/x-www-form-urlencoded`) sent with a session cookie and without the `X-CSRF-Token` header is read in memory to find its `csrf_token` field, and that one copy is the one held for the check. It counts against the same 64 MiB of memory and is never written to a temporary file: a form larger than 10 MiB is answered `413`, and one that does not fit in the memory left is answered `503` with `Retry-After`.

## Login rate-limiting

To slow down password guessing, you can throttle failed logins:

- **`LOGIN_MAX_ATTEMPTS`** (`-login-max-attempts`) is the number of failed attempts allowed within the window before further attempts are refused: API callers get HTTP 429, and the browser form is redirected to `/login?error=rate`. The default is `0`, which **disables** rate-limiting. Only a real credential rejection counts against the limit; contention answers HTTP 503 with `Retry-After` and any other failure answers HTTP 500, and neither is charged.
- **`LOGIN_ATTEMPT_WINDOW`** (`-login-attempt-window`) is the sliding window for counting attempts, and also the lockout duration once the limit is hit. The default is `15m`.

Throttling is keyed on **both** the client IP **and** the target username, so a single IP or a single account is throttled once it reaches the limit. An IPv6 client is counted by its /64 network rather than its full address, because one subscriber or server usually holds a whole /64. Counters are in-memory and per-process: they reset when the server restarts. They are bounded at 25,000 client keys and 25,000 username keys. When the client keys are full, the least recently used one is dropped. A username with failures inside the window is never dropped; when those are full and none has expired, a new username is counted by client only. A full table therefore does not lock out a client it has no record of, at a cost: an attacker who controls enough addresses to cycle the client keys also drops the counts held against them, and a username first seen while the username keys are full is not counted until room frees. The only refusal at capacity is when every client key has a login in progress; that client is refused as rate-limited (HTTP 429, or `/login?error=rate` for the form) until one finishes.

:::warning Only trust proxy headers behind a trusted proxy
By default Mahresources derives the client IP from the connection itself. If it sits behind a reverse proxy, the connection IP is the proxy, so per-IP throttling needs the real client IP from `X-Forwarded-For`. Set **`-trust-proxy-headers`** (`TRUST_PROXY_HEADERS=1`) to use that header; the **rightmost** entry is used (the address the proxy directly in front of Mahresources appended), so exactly one trusted proxy must sit in front and overwrite or append to the header (a bare IP, or `ip:port` / `[ipv6]:port`). The flag governs every client-IP use: login throttling, the IP recorded in the audit log (`/logs`), and the AI-generation rate-limit key when auth is off. Without it, a proxied deployment records the proxy address in `/logs`.

Do **not** enable it on a directly-exposed server: a client can forge `X-Forwarded-For` to give itself a fresh apparent IP on every request and defeat per-IP throttling entirely. Turn it on only when a trusted proxy sets the header for you.
:::

## Resource limits

Two limits help contain abuse by an authenticated account.

- **`MAX_USER_TOKENS`** (`-max-user-tokens`) caps how many API tokens a single user may hold. The default is `100`; `0` disables the cap. This bounds the self-service token table so one account cannot exhaust it. Hitting the cap returns HTTP 409; revoke an existing token to free a slot.

:::warning Consider setting a JSON body limit
The shared JSON request path is **unbounded by default**, which predates authentication and assumed a trusted single user. With `-auth` enabled, any authenticated account (including a read-only guest) can POST an arbitrarily large JSON body. The login endpoints (`POST /login`, `POST /v1/auth/login`) are the exception: they are always capped at 64 KiB whatever `MAX_JSON_BODY` is set to, and an oversized login request gets 413. Set **`MAX_JSON_BODY`** (`-max-json-body`) to a byte limit to cap it. It is keyed on the `application/json` content type, so multipart uploads (bounded separately by `-max-upload-size`) are unaffected. The default `0` leaves it unlimited.
:::

## Password policy

Passwords must contain at least **8 Unicode code points** and occupy at most **72 UTF-8 bytes** (bcrypt's input limit). These are different units: non-ASCII characters can use more than one byte. The policy is enforced when an account is created, when a password is changed, and for the `-create-admin-password` bootstrap. Existing accounts are not re-validated on login, so changing the policy later does not lock anyone out until their next password change.

## Managing users and your own account

- **Administrators** manage all accounts from `/admin/users`. Each row links to `/admin/users/edit?id=N`, where an existing account's username, display name, role, scope group and disabled state can be changed, and its password reset. The same operations are available from the [`mr user`](../cli/user/index.md) CLI commands.
- The user-update API is partial: omitted properties are preserved. Send JSON `scopeGroupId: null` (or an empty/zero `scopeGroupId` in form or query input) to explicitly clear an optional user scope; omitting `scopeGroupId` leaves it unchanged. JSON `password: null` is rejected. Omitting `password`, or leaving the HTML password field blank, keeps the current password.
- Saving a disabled account revokes all of that account's browser sessions and API tokens. An administrator password reset also revokes all of the target account's sessions and tokens. Changing your own password signs out other browser sessions while keeping the browser session that submitted the change active; existing API tokens remain valid.
- The last enabled administrator cannot be deleted, demoted, or disabled: the save is refused with `409 Conflict`, and the edit page comes back with the message and the values you typed. Renaming that account or setting a new password is allowed.
- A group that is still used as an account scope cannot be deleted. The delete is refused with `409 Conflict`; move or clear each affected account scope first. This prevents a scoped account from becoming unrestricted because its scope disappeared.
- Deleting an account also destroys its sessions and API tokens and clears it as the creator of everything it made. Its Jobs stay visible to administrators, marked as a deleted account's; those still waiting to run fail instead of running, and the delete confirmation says how many of its jobs have not finished. See [Job System](./job-system.md#state-and-visibility).
- Both `/admin/users` and `/admin/users/edit` are admin-only. Editors, users and guests receive `403`.
- **Every signed-in user** has a self-service account page at `/account` where they can change their own password and manage their own API tokens.

### One-time API token handling

A newly created API token is shown exactly once. Copy it before dismissing the success message: Mahresources stores only a hash and cannot display the raw token again. While a raw token is waiting to be copied, the account page blocks another token creation so a second credential cannot overwrite the first. Token lists show only metadata and a non-secret prefix. If a raw token is lost, revoke that token row and create a replacement.

## Configuration flags reference

| Flag | Env Variable | Description | Default |
|------|--------------|-------------|---------|
| `-auth` | `AUTH_ENABLED=1` | Enable user accounts + RBAC | `false` (off) |
| `-create-admin-user` | `CREATE_ADMIN_USER` | Bootstrap: create or reset this username to an enabled admin at startup (idempotent) | - |
| `-create-admin-password` | `CREATE_ADMIN_PASSWORD` | Password for `-create-admin-user` (required with it) | - |
| `-session-ttl` | `SESSION_TTL` | How long a browser login session stays valid | `720h` (30 days) |
| `-session-cookie-secure` | `SESSION_COOKIE_SECURE=1` | Mark the session cookie `Secure` (HTTPS-only) | `false` |
| `-login-max-attempts` | `LOGIN_MAX_ATTEMPTS` | Failed logins per window before HTTP 429; `0` disables | `0` (disabled) |
| `-login-attempt-window` | `LOGIN_ATTEMPT_WINDOW` | Sliding window for failed logins, and the lockout duration | `15m` |
| `-trust-proxy-headers` | `TRUST_PROXY_HEADERS=1` | Trust `X-Forwarded-For` for the client IP: login rate-limiting, audit-log IP, generation limiter keys (only behind a trusted proxy) | `false` |
| `-max-user-tokens` | `MAX_USER_TOKENS` | Maximum API tokens a single user may hold; `0` disables the cap | `100` |
| `-max-json-body` | `MAX_JSON_BODY` | Maximum `application/json` request body size in bytes; `0` disables the limit | `0` (unlimited) |
| `-note-apps-browser-approval` | `NOTE_APPS_BROWSER_APPROVAL=1` | Make [note app](./note-apps.md) approval browser-only; requires `-auth` (the server refuses to start without it) | `false` |

## Next steps

- [Reverse Proxy Configuration](../deployment/reverse-proxy.md) -- set `-session-cookie-secure` behind TLS and configure proxy headers safely.
- [`mr auth`](../cli/auth/index.md) -- authenticate the CLI and inspect the current identity.
- [`mr user`](../cli/user/index.md) -- administer accounts from the command line.
- [`mr token`](../cli/token/index.md) -- manage your own API tokens.
