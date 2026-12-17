---
sidebar_position: 7
title: Activity Log
---

# Activity Log

Most create, update, and delete operations are recorded, and request-driven writes capture the HTTP request context (path, user agent, IP) that triggered them. With `-auth` on, an entry also names the account that acted (see [Who acted](#who-acted)). Coverage is not universal. The generic inline quick-edit path does not log name, description, or metadata edits; it is used by the simpler entities (Tag, Category, Query, Note Type, Series, Resource Category, Template Partial, group relations, and group relation types) and also by the inline quick-edits on Notes, Groups, and Resources (though the full create and update paths for Notes, Groups, and Resources still log normally); plugin and background-worker writes log without request context; the hash and thumbnail workers log at batch granularity or not at all; and some bulk operations record a single aggregate entry. Log entries are written synchronously but with fire-and-forget error handling -- errors during log writes are printed to stdout but never propagate to break the original operation.

![Activity log showing recent entity changes](/img/activity-log.png)

## Log Entry Properties

| Property | Type | Description |
|----------|------|-------------|
| `level` | string | `info`, `warning`, or `error` |
| `action` | string | `create`, `update`, `delete`, `system`, `progress`, `plugin`, `reset`, `login`, `logout`, or `error` |
| `entityType` | string | Entity kind: `resource`, `note`, `group`, etc. |
| `entityId` | uint | ID of the affected entity (nullable) |
| `entityName` | string | Name of the entity at the time of the action |
| `message` | string | Human-readable description |
| `details` | JSON | Additional context as a JSON object |
| `requestPath` | string | HTTP path that triggered the action |
| `userAgent` | string | Client user agent |
| `ipAddress` | string | Client IP address |
| `userId` | uint | ID of the account that acted. Omitted when no account acted |
| `username` | string | Username of that account, copied when the entry is written, so it still reads after the account is renamed or deleted. Work an account started that writes after the account was deleted, such as a plugin run, carries `userId` with no `username`. Omitted when no account acted |

## Log Levels

| Level | Usage |
|-------|-------|
| `info` | Normal operations -- entity creation, updates, deletions |
| `warning` | Non-critical issues that may need attention |
| `error` | Failed operations or system errors |

## Log Actions

| Action | Description |
|--------|-------------|
| `create` | A new entity was created |
| `update` | An existing entity was modified |
| `delete` | An entity was deleted |
| `system` | System-level events (startup, migration, configuration, background cleanup such as the [link sweep](../configuration/advanced.md#link-cleanup)) |
| `progress` | Long-running operation progress updates |
| `plugin` | Plugin hook or action execution events |
| `reset` | A runtime setting was reset to its default |
| `login` | A sign-in: `info` when it succeeded, `warning` when the credential was refused (see [Refused sign-ins are aggregated](#refused-sign-ins-are-aggregated)) |
| `logout` | A sign-out |
| `error` | An error condition (e.g., emitted by the background hash worker) |

## Who acted

An entry carries `userId` and `username` when an account acted:

- With `-auth` on, an entry written while serving an authenticated request names that account. Work done for an account outside a request, such as a plugin writing on behalf of the account that ran it, names that account too.
- A sign-in names the account that signed in, and a sign-out names the owner of the session it ended. Both hold with `-auth` off as well, because the sign-in and sign-out routes stay available.

Every other entry names no account: entries written with authentication off, startup and maintenance work, and writes that run on the system's own identity. The IP address is the connecting peer unless `-trust-proxy-headers` is set (see [Authentication](./authentication.md#login-rate-limiting)), so a client cannot change the recorded address, or the recorded account, by sending `X-Forwarded-For`.

Account and administration events are recorded as well:

| Event | `action` | `entityType` | Notes |
|-------|----------|--------------|-------|
| Sign-in | `login` | `user` | `entityId` and the actor are the account that signed in |
| Refused sign-in | `login` (level `warning`) | `user` | When an account has the attempted username, `entityId` and `entityName` are that account's id and stored username. When no account has it, the username is not recorded at all, because people paste passwords into that field, and the message reads `Rejected login for an unknown username`. No acting account is named and the password is never recorded. Repeats are folded into one row, see below |
| Sign-out | `logout` | `user` | Through `POST /logout` or `POST /v1/auth/logout`, written only when the request's session cookie named a session that was revoked. A request authenticated by an API token alone ends no session and writes no entry |
| Account created or deleted | `create`, `delete` | `user` | `details` holds the username, display name, role, scope group and disabled flag |
| Account updated | `update` | `user` | `details.changes` lists each changed field as `{"from": ..., "to": ...}`; `details.passwordChanged` is `true` when the password was replaced. The password and its hash are never recorded |
| Password reset or changed | `update` | `user` | An administrator's reset and a user changing their own password |
| API token created or revoked | `create`, `delete` | `api_token` | `details` holds the owner's `userId` and the token prefix, never the token |
| Plugin enabled or disabled | `update` | `plugin` | `details.enabled` |
| Plugin access for group-limited accounts changed | `update` | `plugin` | `details.allowScopedPrincipals` |
| Plugin settings saved | `update` | `plugin` | `details.settingKeys` names the submitted keys; the values are not recorded because they can be secrets |
| Runtime setting changed or reset | `update`, `reset` | `runtime_setting` | Existing entry; it now names the account too |

### Refused sign-ins are aggregated

Unauthenticated traffic cannot grow the log without bound, whatever `-login-max-attempts` is set to (it is off by default). A refused sign-in writes a row as follows:

- The first refusal of a client IP and username pair writes a row at once. Further refusals of the same pair within the next minute write nothing; they are counted.
- The first refusal of that pair after the minute writes a row whose `details` hold `suppressedSinceLastEntry`, the number of refusals folded in since the pair's previous row. The message says the same, for example `Rejected login (49 more for this username and address folded in)`.
- All pairs together write at most 60 rows per minute. Refusals over that cap, and refusals of new pairs while 10000 pairs are already tracked, are counted, and the next row written reports them in `details.suppressedOtherAttempts`.
- The minutes are fixed windows, not a rolling minute. A pair's window starts at its written row. The window for the 60-row cap starts at the first refusal after the previous window ended, so up to 120 rows can fall within a rolling minute that spans two windows.
- The counters live in the server's memory, so a restart starts them afresh. The sign-in response and the login rate limiter are not affected.

## Viewing Logs

:::note Administrator only
With `-auth` enabled, the activity log page and the `/v1/log*` endpoints are administrator-only. Editors, users and guests receive `403`.
:::

### In the UI

Navigate to `/logs` to see a chronological list of all logged operations. Each entry shows the level, action, entity link, acting account, message, and timestamp, and links to `/log?id=N` for the full entry. Clicking an account name lists that account's entries by its user id (`/logs?UserID=N`), so the entries stay together after the account is renamed. The filter sidebar has both a User ID and a Username field.

Entity detail pages also display recent log entries for that specific entity.

### Filtering

Filter log entries by combining any of these parameters:

| Parameter | Type | Description |
|-----------|------|-------------|
| `level` | string | Filter by level: `info`, `warning`, `error` |
| `action` | string | Filter by action: `create`, `update`, `delete`, `system`, `progress`, `plugin`, `reset`, `login`, `logout`, `error` |
| `entityType` | string | Filter by entity kind |
| `entityId` | uint | Filter by specific entity ID |
| `userId` | uint | Filter by the acting account's ID |
| `username` | string | Filter by the acting account's username (exact match) |
| `Message` | string | Search by log message |
| `RequestPath` | string | Filter by HTTP request path |
| `CreatedBefore` | timestamp | Entries created before this time |
| `CreatedAfter` | timestamp | Entries created after this time |
| `SortBy` | string[] | Sort field(s) |

## Configuration

### Log Cleanup

Old log entries can be deleted automatically at startup:

| Flag | Env Variable | Default | Description |
|------|-------------|---------|-------------|
| `-cleanup-logs-days` | `CLEANUP_LOGS_DAYS` | `0` (disabled) | Delete entries older than N days on startup |

```bash
./mahresources -cleanup-logs-days=90 ...
```

Set to `0` (default) to retain all log entries indefinitely.

## API Endpoints

### List Log Entries

```
GET /v1/logs
```

| Parameter | Type | Description |
|-----------|------|-------------|
| `level` | string | Filter by log level |
| `action` | string | Filter by action type |
| `entityType` | string | Filter by entity kind |
| `entityId` | uint | Filter by entity ID |
| `userId` | uint | Filter by the acting account's ID |
| `username` | string | Filter by the acting account's username (exact match) |
| `Message` | string | Search by log message |
| `RequestPath` | string | Filter by HTTP request path |
| `CreatedBefore` | timestamp | Entries before this time |
| `CreatedAfter` | timestamp | Entries after this time |
| `SortBy` | string[] | Sort field(s) |
| `page` | int | Page number, 1-based (default 1). 50 entries per page. |

```bash
curl "http://localhost:8181/v1/logs?level=error"
```

```json
{
  "logs": [
    {
      "id": 42,
      "createdAt": "2025-03-01T10:30:00Z",
      "level": "error",
      "action": "system",
      "entityType": "",
      "entityName": "",
      "message": "Failed to generate thumbnail",
      "details": {"resourceId": 1234},
      "requestPath": "/v1/resource/preview",
      "userAgent": "Mozilla/5.0",
      "ipAddress": "127.0.0.1"
    }
  ],
  "totalCount": 1,
  "page": 1,
  "perPage": 50
}
```

### Get Single Log Entry

```
GET /v1/log
```

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | uint | Log entry ID |

```bash
curl "http://localhost:8181/v1/log?id=42"
```

### Get Logs for a Specific Entity

```
GET /v1/logs/entity
```

| Parameter | Type | Description |
|-----------|------|-------------|
| `entityType` | string | Entity kind (e.g., `resource`, `note`) |
| `entityId` | uint | Entity ID |
| `page` | int | Page number, 1-based (default 1). 50 entries per page. |

```bash
curl "http://localhost:8181/v1/logs/entity?entityType=resource&entityId=123"
```

Returns log entries for the specified entity, most recent first, 50 per page. The response carries `totalCount`, `page` and `perPage`.

## Troubleshooting

### Log table growing too large

Enable automatic cleanup at startup:

```bash
./mahresources -cleanup-logs-days=30 ...
```

### Missing log entries

Log writes are fire-and-forget -- if the database insert fails (e.g., disk full, connection lost), the error is printed to stdout but the original operation still succeeds. Check stdout output for write failures.
