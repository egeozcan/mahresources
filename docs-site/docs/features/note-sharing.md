---
sidebar_position: 6
title: Note Sharing
description: Share notes publicly via secure, unguessable URLs
---

# Note Sharing

Individual notes can be published to a separate, public-facing server. Shared notes are accessible via cryptographically secure URLs without authentication, letting you share content publicly while keeping the main instance private.

## How It Works

When you share a note:

1. A 128-bit cryptographically random token is generated
2. The token is stored with the note in your database
3. A share URL is created: `/s/{token}`
4. The shared note is accessible on the share server (separate port)

The share URL is unguessable. Knowing one token does not help discover others. Tokens persist until you explicitly unshare the note.

## What Gets Shared

When a note is shared, visitors can see:

- **Note content** - The note's name, description, and text content. Raw HTML in the description and text blocks is sanitized on the share page, even with authentication off: scripts, event handlers, embedded frames, forms and Alpine directives are removed, and ordinary formatting, links and images stay.
- **Block content** - Every block type renders on the share page. Text, headings, dividers, todos, and galleries show their own content. A **calendar block** publishes only each calendar's id, name and colour, plus its proxied events (see [Shared Calendars](#shared-calendars)). A **references block** publishes the name, description, and category of each group it references. A **table block** backed by a saved query executes that query on the share server and renders the result rows (see [Interactive Blocks](#interactive-blocks-on-shared-notes)). A **spreadsheet block** publishes its whole workbook (see [Shared Spreadsheets](#shared-spreadsheets)).
- **Embedded resources** - Images and files attached to the note

What remains private:

- Tags and categories
- The note's own group memberships (a references block, however, publishes the name, description, and category of the specific groups it references)
- Metadata, **unless** the note's type opts into [applying templates to shares](#note-type-templates-on-shared-pages): a `[meta]` shortcode in a template on the share page renders the real metadata value (read-only) onto the public page
- Calendar feed URLs and resource IDs. A calendar block's subscription address is never sent to visitors
- Other notes and resources

## Apps on Shared Notes

A note with an `app` block shares only its apps: the page shows the note name and the apps, and no description, other block or attached file. Apps collect entries or show data through grants that a person approves. See [Note Apps](./note-apps.md).

Deleting the last app block of a shared note also stops sharing the note, so the existing link never starts showing the description and other blocks. The delete prompt (and the MCP confirmation) says so first. Share the note again if you want it public without the app.

With sign-in on, sharing such a note turns on the app grants a person already approved, so it needs a person as well: the note page's Share button, or an MCP confirmation. A bearer token calling `POST /v1/note/share` on a note that holds an enabled app grant gets 403 and the note page's address, and so does a bearer token rotating the link in a way that takes over the share. A note with no enabled grant is shared as before.

## Enabling Note Sharing

Note sharing requires configuring the share server. See [Public Sharing Deployment](../deployment/public-sharing.md) for detailed setup instructions.

### Share Server Configuration

| Flag | Env Variable | Default | Description |
|------|-------------|---------|-------------|
| `-share-port` | `SHARE_PORT` | (disabled) | Port for the share server |
| `-share-bind-address` | `SHARE_BIND_ADDRESS` | `0.0.0.0` | Bind address for the share server |
| `-share-public-url` | `SHARE_PUBLIC_URL` | (unset) | Externally-routable base URL for shared notes (e.g. `https://share.example.com`), used to build absolute share links. When unset, the UI shows only the relative `/s/<token>` path. Runtime-editable. |

Start the share server by specifying a port:

```bash
./mahresources \
  -db-type=SQLITE \
  -db-dsn=./data/mahresources.db \
  -file-save-path=./data/files \
  -bind-address=:8181 \
  -share-port=8383
```

Or in `.env`:

```bash
SHARE_PORT=8383
SHARE_BIND_ADDRESS=0.0.0.0
```

## Sharing a Note

### From the Note Display Page

![Note with Share button](/img/note-sharing.png)

1. Navigate to the note you want to share
2. In the sidebar, find the **Sharing** section
3. Click **Share Note**

When shared:
- A "Shared" badge appears
- An **Unshare** button becomes available

Under `-auth`, the share URL and the Share/Unshare controls are shown only to accounts that may share (admin, editor and user). A read-only guest sees just the "Shared" badge, never the token.

If `SHARE_PUBLIC_URL` is configured, the absolute share URL is copied to your clipboard automatically and displayed with a copy button. If it is unset, no clipboard copy happens: a warning is shown and only the relative `/s/<token>` path is displayed, which you must append to your server's public URL manually.

### Using the API

Share a note programmatically:

```bash
# Share a note
curl -X POST "http://localhost:8181/v1/note/share?noteId=123"

# Response:
# { "shareToken": "a1b2c3d4...", "shareUrl": "/s/a1b2c3d4..." }
```

Unshare a note:

```bash
curl -X DELETE "http://localhost:8181/v1/note/share?noteId=123"
```

## Accessing Shared Notes

Shared notes are accessed on the share server:

```
http://your-share-server:8383/s/{token}
```

### Share Server Routes

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/s/{token}` | View the shared Note |
| `POST` | `/s/{token}/block/{blockId}/state` | Update block state (todo checkboxes only; other block types are rejected with HTTP 403; bodies over 64 KiB are rejected with HTTP 413) |
| `GET` | `/s/{token}/block/{blockId}/calendar/events` | Get calendar events for a calendar block |
| `GET` | `/s/{token}/resource/{hash}` | Access a Resource file by its hash |

The share server runs on a separate port and serves only these routes plus the static assets under `/public/` that the shared page needs. Resource access is validated -- the server checks that the requested Resource belongs to the shared Note (either through direct associations or gallery block references).

## Note Type Templates on Shared Pages

By default a public share page ignores the note type's [custom templates](../features/custom-templates.md) -- it renders only the note's own name, description, and blocks. A note type can opt in to applying its presentation to shared pages with the **Apply templates to public share pages** checkbox on the note type form (`ApplyTemplatesToShares`, off by default, so existing shares never change appearance without an explicit choice).

When enabled, these slots apply to the `/s/<token>` page for notes of that type:

- **Custom Share Header** - rendered above the note content. When it is empty, **Custom Header** is used instead.
- **Custom Share Footer** - rendered below the note content.
- **Custom CSS** - injected as an inline `<style>` block, with the CSS of the header in use and of the footer.

To keep an internal Custom Header off the share page, fill in Custom Share Header. If nothing should take its place, set it to a comment such as `[comment]none[/comment]`, which renders nothing.

The other slots do **not** apply: a share page has no sidebar and no card or list context. A share page of a note with an [app](./note-apps.md) shows no note type template at all.

Templates run in a **restricted mode** appropriate to an anonymous, unauthenticated surface:

- **No queries.** `[mrql]` and `[pivot]` shortcodes do not execute -- running queries on the public surface would leak data beyond the shared note and add unauthenticated database load. They render as an HTML comment, not as results and not as leaked shortcode text.
- **No plugins.** Plugin shortcodes (`[plugin:...]`) do not run -- plugin code executes against the unscoped database. They also render as an HTML comment.
- **Read-only metadata.** `[meta]` renders in display mode only: the share page never shows an edit control that would POST back to the primary server. Note that the metadata **value itself is still published** onto the public page as read-only text, so a template on the share page that references a `[meta]` field exposes that field's value to anyone with the URL.
- **Whole-page reload.** A `[reload]` button renders normally, but a share page renders its slots without the deferred tokens that make a single block or slot re-renderable, so there is nothing smaller for the button to refresh -- activating it reloads the whole page. For the same reason an `[autorefresh]` block renders once and never refreshes; with `[meta]` read-only there are no edits to follow anyway.

`[property]`, `[conditional]`, `[each]`, `[link]`, and `[partial]` work normally -- they are pure functions over the already-shared note.

## Interactive Blocks on Shared Notes

Two block types respond to visitor interaction on shared notes: **todos**, which visitors can toggle, and **calendars**, which visitors can browse (view-only).

### Table Blocks and Saved Queries

A table block backed by a saved query runs that query on the share server for every visitor, unauthenticated, and renders the result rows. This is **not** gated by the note type's **Apply templates to public share pages** setting, so it happens on any shared note that contains such a block. Only share notes whose backing queries are safe to expose publicly. Manual (non-query) table blocks simply render their stored cells.

### Referenced Items Follow the Sharer's Access

Gallery, references, saved-query table and calendar blocks point at other items by ID. With `-auth` enabled, the share server looks those items up **as the account that shared the note**, as that account stands when the page is viewed:

- An administrator, editor or unrestricted user's share shows every item the blocks reference.
- A group-limited user's share shows only items inside that user's group. A referenced resource, group or ICS file outside it is left out of the page, and its file is not served. Saved-query tables render no rows, because saved SQL queries are not available to group-limited accounts.
- If the sharing account is deleted or disabled, the share page still opens, but no referenced item resolves.

A group-limited user also cannot add such a reference in the first place: adding or editing a gallery, references or calendar block that points outside their group, or a table backed by a saved query, is refused. Sharing a note whose blocks already contain one is refused with HTTP 403.

A share minted before the sharing account was recorded (before this rule existed) keeps resolving references as it always did, with no restriction. To apply the rule to such a share, unshare the note and share it again. Without `-auth`, nothing changes.

### Shared Todos

Visitors can check and uncheck todo items on shared notes. Changes are visible to all viewers because state is global. The shared todos component performs optimistic updates with rollback on server error, syncing state to `POST /s/{token}/block/{blockId}/state`.

Adding, removing, or editing todo items is not allowed on shared views -- only toggling the checked state.

The state request body is capped at 64 KiB regardless of `Content-Type`; larger bodies get HTTP 413. The server does not store the body as sent. It stores only `{"checked": [...]}`, filtered to the block's own item IDs with duplicates removed, so unknown keys and IDs that are not items are dropped. A visitor's toggle on a page that is out of date (an item was deleted) still succeeds, and the dead ID is simply not stored.

### Shared Calendars

Calendar blocks on shared notes are view-only. Visitors can browse month and agenda views and see events sourced from the block's ICS feed, but they cannot create, edit, or delete events. The share server rejects state writes for every block type except todos (HTTP 403, BH-031), so calendar changes never persist. `GET /s/{token}/block/{blockId}/calendar/events` serves the events for display only. Visitors see each calendar's id, name and colour, but never its feed URL or resource ID. If a calendar fails to load, the page shows a generic "calendar unavailable" message. The detailed error is written to the server log for the operator.

### Shared Spreadsheets

A spreadsheet block renders as a read-only grid, computed in the visitor's browser, so it needs JavaScript; without it the block says "This spreadsheet needs JavaScript." Visitors can move around the grid, filter it and resize columns, but nothing is saved, and the share server refuses every write to it.

The page receives the whole workbook, not only what the grid shows: every formula, the cells of rows a filter hides, every sheet, and the workbook's `meta`. Remove anything you do not want visitors to read before sharing.

A linked sheet (see [Linking a table to a spreadsheet](../user-guide/managing-notes.md#linking-a-table-to-a-spreadsheet)) is filled from the linked table block of the shared note. The page embeds each linked table next to the workbook, in the form the page's own table block shows it: the column labels and each row's values in those columns, without column ids or other keys, capped at 250,000 cells. A query table's rows are the ones the share page runs for its table block, so a query the share cannot run gives an empty sheet. A link to anything that is not a table block of this note gets nothing. A float in a linked sheet keeps every stored digit, while the shared table prints it with six decimals.

### Shared Block Constraints

| Capability | Todos | Calendar |
|-----------|-------|----------|
| View content | Yes | Yes |
| Toggle/check items | Yes | -- |
| Browse month/agenda views | -- | Yes |
| View ICS-sourced events | -- | Yes |
| Create custom events | -- | No |
| Edit/delete custom events | -- | No |
| Add/remove items | No | -- |
| Edit block content | No | No |

## Finding Shared Notes

Filter your notes list to show only shared notes:

1. Go to **Notes** in the navigation menu
2. In the filter panel, check **Shared Only**
3. Click **Search**

This shows all notes that currently have a share token.

## Auditing Shares

`/admin/shares` lists every note currently holding a share token, with four columns: Name, Public URL, Created and Revoke. Rows are ordered newest share first; a share minted before the creation timestamp was recorded shows **(unknown)** there rather than a back-filled date. The Public URL column renders an absolute link when `-share-public-url` is set, and the relative `/s/<token>` path otherwise.

Select several rows and revoke them in one request. The dashboard and its bulk revocation both require the editor role under `-auth`, unlike per-note sharing.

## Unsharing Notes

To stop sharing a note:

1. Navigate to the shared note
2. In the sidebar **Sharing** section, click **Unshare**

When unshared:
- The share token is deleted
- The share URL immediately stops working
- If you share again later, a new token is generated

## Security Considerations

### Token Security

- Tokens are 128-bit cryptographically random values
- Generated using Go's `crypto/rand` package
- Represented as 32-character hex strings
- Cannot be predicted or enumerated

### Network Architecture

For public sharing:

1. Keep your main Mahresources instance on a private network
2. Expose only the share server port through a reverse proxy
3. Use HTTPS for the public share server
4. Add rate limiting on the share server

See [Public Sharing Deployment](../deployment/public-sharing.md) for detailed security guidance.

### Data Exposure

Before sharing a note, review its content carefully:
- The note's full text will be publicly visible
- Any embedded resources (images, files) will be accessible
- Block content (including todo items) will be visible
- A spreadsheet block's whole workbook is sent to the visitor's browser, including formulas, rows hidden by a filter and every sheet
- A spreadsheet's linked tables are sent with it, as the rows the page's table blocks already show

## API Reference

### Share Note

```
POST /v1/note/share?noteId={id}
```

Response:
```json
{
  "shareToken": "a1b2c3d4e5f6...",
  "shareUrl": "/s/a1b2c3d4e5f6..."
}
```

If the note is already shared, returns the existing token. Under `-auth`, a group-limited caller gets HTTP 403 when a block of the note references an item outside the caller's group or a saved query (see [Referenced Items Follow the Sharer's Access](#referenced-items-follow-the-sharers-access)).

### Unshare Note

```
DELETE /v1/note/share?noteId={id}
```

Response:
```json
{
  "success": true
}
```

### Bulk Unshare

```
POST /v1/admin/shares/bulk-revoke
```

Form-encoded, with the `ids` field repeated once per note. Non-numeric and zero values are skipped. Requires the editor role under `-auth`.

Response:
```json
{
  "success": true,
  "revoked": 2,
  "attempts": 2
}
```

Without `Accept: application/json` the request redirects to `/admin/shares`.

### List Shared Notes

```
GET /v1/notes?Shared=1
```

Returns all notes that have a share token, each with `"hasShare": true`. List responses never include the token itself; read it from `GET /v1/note?id={id}` (accounts that may share) or `POST /v1/note/share`, which returns the existing token for a note that is already shared (to the accounts that may be handed it, see below).

### Where the Token Appears

The share token is a bearer credential: anyone holding it can open the note on the share server and toggle its todos, without an account. It is therefore not part of the note's JSON. Only `GET /v1/note` returns `shareToken`, and only to a principal that may share the note (admin, editor or user, or any request with auth disabled). A user confined to a group gets the token of an existing share only if it is the account that shared the note; for any other share, including one with no recorded sharer, `GET /v1/note` omits `shareToken`, `POST /v1/note/share` answers 403, and the note page shows the Shared badge without the link. The share server resolves a note as its sharer, so the token carries the sharer's reach. `POST /v1/note/share` and the [shares dashboard](#auditing-shares) show it too. Every other payload that carries a note (`GET /v1/notes`, MRQL results, and notes nested in groups, resources, tags and note types) has `hasShare` instead. Tokens collected before this restriction remain valid until the note is unshared; unshare and reshare a note to rotate its token.
