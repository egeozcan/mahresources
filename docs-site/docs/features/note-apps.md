---
title: Note Apps
description: Shared notes that run small apps built by you or an AI agent, with data access that a person approves
---

# Note Apps

A **note app** is a small web page (HTML, CSS and JavaScript) stored in a note as an `app` block. People who open the note's [share link](./note-sharing.md) use the page without an account. It can collect entries (an RSVP form, a task board, a sign-up sheet) or show data from your instance (a read-only dashboard).

You write the page, or have an AI agent write it through [MCP](./mcp-server.md). What the page may read or write is not in the page. It is declared separately as **grants**, and a person approves every grant before any visitor can use it.

:::warning Approval needs sign-in to mean anything
With sign-in off (`-auth` not set), approval is open to any caller of the REST API: a script cannot be told apart from you, so it can call the enable route and approve its own grants. The confirmation still holds for MCP agents and for the browser, but not for a direct API call. Turn sign-in on if anyone or anything other than you can reach the server. See [Sign-in off is a boundary](#sign-in-off-is-a-boundary).
:::

## How It Works

- The app runs in a sandboxed frame with no network access: no `fetch`, no external scripts, styles, images or fonts. The frame has its own origin, so it never acts with your session or the visitor's.
- The frame talks to the page around it through a small bridge, `mah`. The page around it forwards each call to the share server, which checks it against the app's grants.
- A call that no enabled grant allows is refused.
- A visitor can never exceed the rights of the person who shared the note. With sign-in off, that is the implicit administrator.

Note apps need the share server. Set `-share-port` as described in [Public Sharing Deployment](../deployment/public-sharing.md). Without it the app still previews on the note page, but nobody else can reach it.

## Grants

A grant is `{name, kind, label, config}`. `name` matches `[a-z][a-z0-9_]{0,39}` and is unique in the app. `label` is what the approval dialog and the Exposure panel call it, at most 200 characters. An app has at most 20 grants, and a note has at most 10 apps (the limit holds however the block is added: `create_app`, the REST routes, or the block picker).

There are two kinds. A grant set is validated as a whole and refused as a whole, and each error names a JSON path. Keys are matched exactly: `Fields` or `PERMISSIONS` is refused as an unknown key.

### Collection grants

Visitors create, list, update and delete **entries**. Each entry is a normal [note](../concepts/notes.md) in the grant's group, with the visitor's values in its metadata. A visitor reaches only entries this grant created, and only the declared fields.

| Key | Required | Default | Meaning |
|-----|----------|---------|---------|
| `groupId` | yes | | Group the entry notes are created in. The saver must be able to write to it. `"new"` (when creating an app or saving grants) creates a dedicated group named `<note name>: <grant label>` inside the note's owner group |
| `noteTypeId` | no | none | Note Type given to every entry |
| `tags` | no | none | Tag IDs applied to every entry |
| `titleField` | yes | | The field that becomes the entry's note name. It must be declared, `required`, of type `string` and not `private` |
| `permissions` | yes | | At least one of `list`, `create`, `update`, `delete` |
| `listScope` | no | `own` | `own`: a visitor lists only entries created in their browser. `all`: every entry's non-private fields, to anyone with the link |
| `editScope` | no | `own` | For `update` and `delete`: `own` or `all`. `all` lets anyone with the link change or delete any entry |
| `fields` | yes | | 1 to 30 field declarations, below |
| `maxEntries` | yes | | 1 to 10000 live entries. Deleting an entry frees its slot |

Each field has these keys:

| Key | Applies to | Meaning |
|-----|-----------|---------|
| `name` | all | `[a-zA-Z][a-zA-Z0-9_]{0,39}`, unique in the grant |
| `type` | all | `string` (one line), `text` (multi-line), `number`, `boolean`, `enum`, `date` (`YYYY-MM-DD`) |
| `required` | all | Default `false`. A create without it is refused. An update cannot blank it |
| `private` | all | Default `false`. The visitor can write it, but never gets it back: not in `list`, not in the answer to `create` or `update`. `mah.info()` still lists the field by name with `private: true`, so the app knows the input exists, but never a value. You see it in the entries dialog |
| `searchable` | non-private | Default `false`. Adds the value to what global search finds ([Entries and search](#entries-and-search)) |
| `maxLength` | `string`, `text` | `string`: at most 500, default 200. `text`: at most 5000, default 2000 |
| `min`, `max`, `integer` | `number` | Optional bounds, and whole numbers only |
| `format` | `string` | Only `"email"` |
| `options` | `enum` | 1 to 50 distinct options of at most 100 characters |

Values with control characters or bidirectional override characters are refused (a line break is allowed in `text` only). An entry's metadata is at most 16 KiB. The `titleField` value goes through the same checks as any note name.

### Query grants

Visitors run one fixed [MRQL](./mrql.md) query and read only the declared fields of the matching rows. It is read-only.

| Key | Required | Meaning |
|-----|----------|---------|
| `mrql` | yes | The query. It must name one entity with a top-level `type = "resource"`, `"note"` or `"group"` (AND-ed, not under `OR` or `NOT`). At most 4096 bytes |
| `params` | no | Up to 10 typed `$params` a visitor may fill in: `string` (with `maxLength`, default 200), `number` (with `min`, `max`) or `enum` (with `options`). Each has a `default`. Every declared param must be used, and every `$name` in the query must be declared |
| `fields` | yes | 1 to 30 of `id`, `name`, `description`, `created`, `updated`, `tags` (names), `meta.<key>`, and for resource queries `contentType`, `fileSize`, `width`, `height` |
| `scopeGroupId` | one of the two | The query sees only this group's subtree. The saver must be able to see the group |
| `scope` | one of the two | `"everything"` instead of `scopeGroupId`. Only an account that is not confined to a subtree may save it |
| `limit` | yes | Rows per page, 1 to 200. A visitor can page up to 50 pages, so at most `limit` x 50 rows are reachable |
| `total` | no | Default `false`. When `true`, each answer also carries the total number of matching rows |

A query grant is refused when its query:

- contains `SCOPE`, a `scope` condition, `GROUP BY`, aggregates such as `COUNT()` (with or without `GROUP BY`), `LIMIT`, `OFFSET`, `SIMILAR TO` or `ORDER BY RANDOM()`;
- uses `ownResources` or `ownNotes` (also `.count` and in `ORDER BY`), or a field of linked items such as `notes.name` or `groups.meta.x`, because they describe rows the grant does not return;
- uses `TEXT ~ $param` (a full-text match searches name and description whether or not they are listed; `TEXT ~ "fixed words"` is fine);
- compares a `$param` against a field that is not also in `fields`, so a visitor can only probe values they are shown;
- projects, filters on or sorts by `meta.<key>` where `<key>` is a `private` field of a collection grant the query could reach (same note, or a group inside the query's scope). A filter counts with any operator and a fixed value too (`meta.secret = "x"`, `IN`, `IS EMPTY`, under `NOT` or `OR`): the rows that match would show the value even though the key is dropped from every row.

A date in a `string` param works as in any query: with `created <= $until`, `"2026-07-14"` includes that whole day, and `"2026-07"` and `"2026"` are a whole month and year. A date that does not exist is refused with a message on the param. Functions and relative dates such as `TODAY()` and `+7d` can be written in the query, but not given by a visitor.

Visitor-supplied values are bound as values, never spliced into the query text. `%` and `_` in a `~` match are literal.

A query grant is live: it returns whatever matches at the time a visitor looks. Anyone who can add a matching note adds a row, with no new approval. The approval covers the query and its scope, not the rows.

## Building an App with an Agent

An agent builds an app with the [MCP server](./mcp-server.md) (`-mcp`). The client must speak MCP 2026-07-28 and support form elicitation, because the last step needs a person's confirmation. `mr mcp` does, and passes the confirmation to the client that drives it.

The shortest flow is three calls:

1. **`app_guide`** returns the reference an agent needs: the `mah` bridge, the grant schema, accessibility rules, two worked example apps (an RSVP form and a read-only dashboard) and the limits.
2. **`create_app`** with `title`, `html` and `grants` creates the note and the app block in one step. Grants are saved as `pending`. The answer has `contentHash`, each grant's `{id, version}`, `lint` (errors refuse the save with HTTP 422), `render` (what the code does, read from the HTML) and `nextSteps`.
3. **`approve_app_grants`** with `blockId`, `contentHash`, `grants` (the `{id, version}` pairs) and `share: true`. The user is asked once to confirm. It publishes the page, enables the grants, shares the note and returns `shareUrl`.

Nothing is visible to visitors before step 3.

| Tool | Class | What it does |
|------|-------|--------------|
| `app_guide` | read | The guide above |
| `create_app` | mutating | Create the note and app block, optionally with grants |
| `update_app` | mutating | Change the draft's `title`, `html` or `lang`. Omitted fields keep their value |
| `propose_app_grants` | mutating | Replace the whole grant set. `expectedVersions` must list every existing grant by name. `dryRun: true` validates without saving |
| `approve_app_grants` | destructive | Publish the draft and enable named grants, optionally sharing in the same step |
| `get_app` | read | State, grants with versions and problems, the draft code, hashes, lint, render, the browser check and visitor health reports, `canApproveHere`, `approveUrl` and `nextSteps` |
| `list_app_entries` | read | The owner's view of a collection grant's entries. Private fields are included, so the agent receives what visitors typed into them |
| `app_call` | mutating | Call the bridge as the app would. `mode: "draft"` (default) uses sample data and touches nothing. `mode: "published"` runs the real dispatcher as you: a create inserts a real entry, and `delete` is not available |
| `pause_app` | mutating | Refuse every visitor data call at once |
| `resume_app` | destructive | Lift a pause |
| `rotate_share_link` | destructive | Replace the share link; the old one stops working. When it makes you the sharer of grants you approved, it needs a person like an approval does |
| `share_note` | destructive | The existing share operation. When the note holds an enabled grant it needs a person like an approval does. Do not call it after `approve_app_grants` with `share: true` |

`call_operation` reaches the same operations (`createNoteApp`, `updateNoteAppContent`, `putNoteAppGrants`, `enableNoteAppGrants`, `disableNoteAppGrants`, `pauseNoteApp`, `resumeNoteApp`, `listNoteAppEntries`, `noteAppCall`, `rotateNoteShare`) with the same confirmation text. `mr` has no note app commands in this version.

### What an agent cannot do

An agent can save any code and any grants. Saving never exposes anything:

- A new grant is `pending`.
- A change to an existing grant that is not a [narrowing](#narrowing-and-widening) puts it back to `pending`.
- Enabling a grant, publishing code and resuming a paused app are the **approval** operations. Only a person can complete them.
- Sharing a note whose app holds an enabled grant, and replacing a share link in a way that makes you the sharer of grants you approved, turn those grants on for visitors, so they need a person too. A bearer token on the REST API gets 403 with the note page's address, an MCP call needs a confirmation, and in [strict mode](#strict-mode) it is refused. A note with no enabled grant shares as it always did.

A client that cannot show the confirmation is refused with the text of what it would have confirmed. The agent then hands the user `approveUrl` (`/note?id=<note>&appApprove=<block>`): it opens the Approve dialog on the note page with the pending grants selected. The person ticks "Also share this note publicly at a link" to share in the same step, and one click publishes. `get_app` reports `canApproveHere` so the agent knows which path it is on.

### The confirmation

The confirmation text is built by the server from the stored rows the call pins, never from text the agent supplies. It starts with the accessibility check line, then one line for each grant (200 characters at most: what visitors can do, the target group and the fields, then the label you gave it), then what the code does with data, the code's short hash and size, how the code differs from the published code as approximate counts of added and removed lines (not the diff text), lint warnings and a link to the note page. The Approve dialog on the note page shows the line diff itself. The message is capped at 8 KiB. Every grant keeps its own detail block, and a query grant's block always carries the whole MRQL text, never a clipped copy. If the grants, their full query texts and the code summary cannot fit together, the server refuses the call before asking anyone and points to the note page's approve link instead of showing a partial list. It also says when approving with `share` makes the note public, and when it takes over a share from another account. A grant names its target group by name and id, so two groups with the same name can be told apart. Grants that are live for the old code and not named in the approval are listed as stopping, because approving new code re-approves only the grants it names. Deleting a note that holds an app, and unsharing a note, get their own confirmation lines: how many entries lose their private fields, that the share link stops working, and which enabled grants go back to pending.

The confirmation binds `blockId`, `contentHash`, every `{id, version}`, `share` and `acknowledgeCheck`. If the draft or any grant changed after the agent read it, the call fails with HTTP 409 before anyone is asked, and the answer names what moved. The agent reads `get_app` and approves again.

What an MCP confirmation proves is that the client completed the confirmation round trip, not that a person read it. A client built to auto-accept confirmations, or a script that answers them over raw HTTP with your token, can approve. That is the same trust every destructive MCP operation already places in the client. If you do not want to extend it to approvals, use [strict mode](#strict-mode).

## Approving

A person approves on the note page, in the Approve dialog, or through an MCP confirmation. The dialog states "You are approving this code. It sees everything visitors type into it." and opens on a line diff of the draft against the published code (before anything is published it lists the whole draft as added lines, with hidden characters shown by code point), then lists the grants it would enable with their summaries, then:

- the accessibility check result, and whether the code has been run in a browser yet;
- the code's lint warnings;
- what the share page will show (the note name and its apps);
- for query grants, the first 5 rows a visitor would get, run as you;
- an "Also share this note publicly at a link" box. While it is ticked, the confirm button reads "Approve and share" (or "Publish code only and share" when no grant is selected) and a sentence beside it says the note becomes public.

Approving does three things in one transaction: it copies the draft to the **published** code, enables the named grants pinned to that exact code, and optionally shares the note.

You can approve with no grants selected. That publishes the code and enables nothing. An enabled grant you leave unselected stays enabled but is approved only for the old code, so visitors lose it until you approve it again; the dialog names each such grant before you confirm.

### Draft and published

The app block's stored content is the **draft**. Visitors never run it. They run the **published** copy, and a grant serves visitors only while its approval matches the published code. Editing the HTML changes the draft only: visitors keep the published version and its working grants until someone approves the new code. The panel says "Visitors see the version published on `<date>`. Your changes are a draft." and offers Review and publish. The code editor sends the draft hash it read as `baseHash`; if the draft changed since, the save is refused with a 409 and the editor keeps your text and offers to load the current code. A caller that omits `baseHash` overwrites the draft. The check and the write happen in one step, so of two saves that read the same draft exactly one applies and the other gets the 409. The MCP `update_app` tool takes the same optional `baseHash`: pass the `draftContentHash` from `get_app`.

Publishing new code re-pins only the grants named in that approval. A grant approved against older code stays `enabled`, shows the problem "Approved for older code: approve again to run the published version." and serves visitors nothing until it is approved again. An app that was never published shows visitors "This app hasn't been published yet."

The draft preview on the note page runs the draft against **sample data**, so it never reads or writes a real entry. It runs automatically, is inert until you press Interact with draft, and records an accessibility check against the draft's hash. The published preview runs the published code against the real grants as you, and its writes are real.

### Accessibility check before publishing

The draft preview reports structural problems (a control, image or button with no accessible name) back to the server. If the draft has any, approving returns HTTP 409 `a11y_problems` unless the request carries `acknowledgeCheck: "problems"` (the "Publish anyway" tick). Contrast findings are heuristic warnings and never block. A draft that no browser has run yet can be approved, and the dialog and the confirmation both say it has not been checked. The check is reported by the app's own page, so it is advisory.

### Who the visitors act as

With sign-in on, a visitor acts as the account that **shared the note**, and a grant serves only while its approver is that account. Consequences:

- If another account [rotates](#pausing-rotating-and-stopping) the link, every enabled grant that account did not approve goes back to pending in the same step, so rotating back later does not bring the old approvals back. Rotating as the current sharer changes no approval. A note that already has a share link keeps its sharer when someone shares it again. The panel says "Shared by Alice but approved by Bob: approve again to run as Alice" for a grant approved by another account that is still enabled, for example one approved while Alice was not yet the sharer.
- Approving with "Also share" over another account's share takes it over: the token stays, you become the sharer, and the enabled grants on the note that you did not approve (in this call or earlier) go back to pending, while the ones you approved earlier go live. The dialog and the MCP confirmation say so before you confirm.
- The Approve dialog sends the takeover for you when you are not the sharer, and says that every other enabled grant on the note that you do not approve in the same step goes back to pending. An approval through the REST API or MCP without `share: true` over another account's share enables the grants, but they stay inert until the sharer and the approver match.
- A share with no recorded sharer (shared before sign-in was enabled), a deleted or disabled sharer, or a grant approved while sign-in was off is inert too. The panel says why. A guest-role sharer can read but not write.
- The sharer's rights are read on every call. A group moved out of their subtree, or a role change, takes effect on the next call.

With sign-in off there are no identities. Visitors act as the implicit administrator, and approvals record no approver.

### Strict mode

By default an MCP confirmation can approve. Strict mode makes approval **browser-only**: enabling a grant and resuming a paused app refuse every caller except a cookie browser session. An agent ends at `approveUrl`, and a person clicks Approve on the note page. An MCP call to either operation is refused before any confirmation is shown, with the note page link, so nobody is asked to confirm something that will be refused. Strict mode covers approving and resuming, and also sharing a note that holds an enabled grant and rotating a link in a way that turns grants on: an MCP call to `share_note` or `rotate_share_link` in those cases is refused with the note page link. Sharing a note with no enabled grant stays an ordinary share confirmation.

| Setting | Value |
|---------|-------|
| Flag | `-note-apps-browser-approval` |
| Environment | `NOTE_APPS_BROWSER_APPROVAL=1` |
| Runtime setting | `note_apps_browser_approval` (0 or 1), on the admin settings page under "Approve note apps in the browser only" |
| Default | off |

The flag sets the startup value and the runtime setting overrides it. The server **refuses to start** with the flag set and sign-in off, and with sign-in off the effective value is always off: the settings page shows the control disabled with "Needs sign-in to be on". See [Runtime Settings](../configuration/runtime-settings.md).

### Sign-in off is a boundary

With sign-in off, a script that calls the REST API directly is indistinguishable from you, so a direct call to the enable route succeeds. The approval gate holds for MCP agents (the confirmation is still required) and for the UI, but not for raw REST. Use sign-in on any server that untrusted programs can reach. The note page says so: "With authentication off, anyone who can reach this server's API can approve grants." A program that drives your own logged-in browser can likewise click Approve as you.

With sign-in on, the REST enable route accepts exactly two kinds of request: a cookie session (a person at the page) and an MCP call whose confirmation succeeded. A bearer token on its own gets 403 with the approve link.

## What Visitors Can and Cannot Do

A visitor with the link sees the note name and the app, and can use the bridge:

| Call | Grant | Result |
|------|-------|--------|
| `mah.info()` | any | App title and the enabled grants: label, permissions, declared fields (a private field is listed by name with `private: true`, never with a value) and params. Never group IDs, tag IDs or the MRQL |
| `mah.list(grant, {page, where})` | collection with `list` | Up to 100 entries a page, newest first. `where` matches one non-private `enum` or `boolean` field exactly |
| `mah.create(grant, fields)` | collection with `create` | Creates the entry note through the normal note path, so plugin hooks, mentions and the activity log all apply |
| `mah.update(grant, id, fields)` | collection with `update` | Partial update of declared fields |
| `mah.remove(grant, id)` | collection with `delete` | Deletes the entry note |
| `mah.query(grant, params, {page})` | query | Rows with only the declared fields |

Visitors **cannot**:

- reach any note, resource or group that a grant does not name, or any field outside a declaration or `fields` list;
- send a key that is not declared, or one that only matches after case or Unicode folding. The whole call is refused with a message per field;
- read a `private` field;
- upload files, or reach the network, `localStorage` or other pages from the app;
- change the query, its `ORDER BY` or its `LIMIT`;
- use a grant that is pending, disabled, removed, approved for older code, or approved by an account other than the sharer;
- use the app after the note is unshared or the link is rotated (404), or while it is paused.

Entry IDs a visitor sees are random 26-character strings, not note IDs.

### Whose entries are "own"

`own` means created in this browser. The first call to an app sets a visitor cookie, `mah_v`: 256 random bits, `HttpOnly`, `SameSite=Strict`, scoped to the share path, valid for a year, and `Secure` over TLS or when `-share-public-url` is `https`. Only its SHA-256 is stored. Scripts, including the app, cannot read it.

A visitor who clears cookies, switches device or blocks cookies loses access to their own entries (`update` and `delete` get `not_found`). `mah.info()` reports `visitorKnown: false` in that case. The entries stay in your data. Rotating the link changes the cookie's path, so entries made through the old link belong to no visitor.

### Messages visitors see

Every refusal reaches the visitor even if the app swallows the error: the share page shows it in a toast that stays in view, announces it, and dismisses it with Escape or a button. An app can pass `{quiet: true}` to render the error itself.

| Code | Message |
|------|---------|
| `forbidden` (grant not serving) | This app isn't accepting that right now. |
| `forbidden` (permission not granted) | This app doesn't allow that. |
| `not_found` | That entry doesn't exist or can't be changed from here. |
| `invalid` | Some fields need attention. (one message per field alongside) |
| `rate_limited` | Too many requests from your connection. Try again in N seconds. |
| `limit_reached` | This form has reached its limit and isn't taking more entries. |
| `unavailable` | This app is temporarily unavailable. |
| `too_large` | That's more data than this app accepts. |
| `timeout` | The server didn't answer in time. Try again. (for a write: We couldn't confirm this was saved. Check before trying again.) |

The host messages are English whatever the app's `lang`.

## App-only Share Pages

A note with at least one app block shares **only its apps**. The share page shows the note name and the app blocks in order. It shows no description, no other block of any type, no attached file and no Note Type template, whatever `ApplyTemplatesToShares` says. Every other share route (`/s/{token}/resource/{hash}`, a block's state and calendar routes) answers 404 for such a note.

This means adding a block, attaching a file or editing the description after approval cannot put anything on the public page. The Exposure panel lists what the share leaves out under "Not shared while this note has an app". Deleting the last app block of a shared note also stops sharing the note, in the same transaction, so the existing link never starts showing the rest of the note. The delete prompt on the note page and the confirmation over MCP both say so first: "This note is shared. Deleting its last app also stops sharing the note." Share the note again from the sidebar if you want it public without the app. A note without an app block shares exactly as described in [Note Sharing](./note-sharing.md).

The app's HTML never appears in the share page's own source. The page holds only a frame that points at `/s/{token}/app/{blockId}/frame`, which serves the published code.

## The Exposure Panel

Under the app on the note page, the Exposure panel shows what is exposed right now. Its heading says one of:

- "Not shared: only people who can edit this note can use it."
- "Shared publicly at `<link>`" with a Copy button.
- "Paused: visitors can view the app but every data request is refused."

Each grant has a row with:

- its label and a state badge (Pending approval, Enabled, Disabled);
- a `problem` line when an enabled grant is inert (the sharer cannot write to the group, the group is gone, the query no longer validates, the approval does not match the sharer or the published code);
- the plain-language summary, rendered by the server from the saved config: what visitors can do, which fields (and which are write-only), the group entries land in, entry count against `maxEntries`, and for a query grant the full MRQL text and "up to N per page, N x 50 in total". Wide scopes (`listScope: "all"`, `editScope: "all"`, `scope: "everything"`) are in bold, and so is a query that reaches the group of a collection grant whose visitors see only their own entries: its line says visitors see every visitor's entries in that group through the query, and the headline and the MCP confirmation line carry a short marker for it;
- who approved it and when;
- controls to narrow, widen, approve, disable or enable, view entries, and remove.

A warning banner above everything lists enabled grants that are inert, with the fix. Below the grants the panel shows the visitor-reported health: script errors by class and position, accessibility counts and refusal codes from the last 24 hours. These come from visitors' browsers and are marked "not verified", because anyone with the link can send them. They carry fixed codes and numbers only, never text.

If an enabled plugin has note hooks, the panel names it, because a visitor's entry is an ordinary note write that those plugins see.

An editor sees all of this. A user who can view the note but not edit it sees a card that says "Only people who can edit this note can open or manage this app", and the draft HTML is not sent to them.

### Narrowing and widening

Anyone who can edit the note can change grants. A change is classified against the grant's currently stored config (what visitors are being served):

- **Narrowing** takes effect at once and the grant keeps its state. The narrowing changes are:
  - fewer `permissions`;
  - `editScope` or `listScope` from `all` to `own`;
  - a field removed, made `private`, made `required`, or its `searchable` removed;
  - a lower `maxLength` or `max`, a higher `min` (compared as effective values after defaults, so absent to 500 on a `string` is widening and absent to 100 is narrowing);
  - `integer: true` or `format: "email"` added;
  - an enum option removed;
  - `maxEntries` or `limit` lowered;
  - `total` from `true` to `false`;
  - a query's `scopeGroupId` moved to a descendant of the old group;
  - a query param's `maxLength`, range or options shrunk;
  - a projected query field removed.
- **Neutral**: a label-only change bumps the version and keeps the state. Visitors keep seeing the approved label.
- **Widening** is every other change, including a new field, a changed `groupId`, `noteTypeId`, `tags`, `titleField`, `mrql` or param set, or a higher limit. The grant goes back to `pending` and visitors are refused until it is approved again.

`permissions` and fields are compared as sets, so reordering is not a change. The editor warns before a save that would take an enabled grant offline, and `propose_app_grants` returns `takenOffline` first.

Lowering `maxEntries` below the current count deletes nothing. New entries are refused (`limit_reached`) while the count is over the cap, and `list`, `update` and `delete` keep working. The panel shows "612 of 500 (over the cap; new entries are refused)".

The panel has one-click controls for the common narrowing edits (permission checkboxes, remove a field, make a field private, lower a limit) and a Widen this grant form for the common widening edits (add a field, raise a limit, allow another permission), which saves the grant as pending. Everything else is edited in the grants JSON editor, whose Review changes button dry-runs the save and shows each grant's change before you commit.

Every save sends the versions it read. If another editor changed a grant in the meantime, the save fails with HTTP 409 and the panel reloads.

### Pausing, rotating and stopping

- **Pause** is one click and needs no confirmation. Every visitor data call gets `forbidden` and the share page shows "Paused". Grants and approvals are untouched. **Resume** restores exactly what was approved before, and needs the same human approval as enabling (a light confirmation in the UI).
- **Rotate link** replaces the share token. The old link answers 404 at once and the rotating account becomes the sharer. When that account is already the sharer, grants stay exactly as they are. With sign-in on and a different account becoming the sharer, every enabled grant that the new sharer did not approve goes back to pending, so it needs approval again, and the dialog says so. A grant the rotating account approved itself stays enabled: when it was inert because someone else was the sharer, rotating turns it on, so a bearer token cannot do it. Use the note page, or confirm it over MCP.
- **Stop sharing** clears the share and moves every enabled grant of the note's apps to `pending` in the same transaction. Configs, published code and entries are kept. Sharing again exposes nothing until a person approves again. Bulk unshare and the `/admin/shares` page do the same.
- **Remove** deletes a grant. Removing, rotating, stopping sharing or deleting the app block never deletes entry notes: they are your data. Removing a collection grant leaves its entry notes as ordinary notes with their meta. Because nothing would mark their private keys private once the grant is gone, a save that removes a collection grant, turns it into a query grant, or drops one of its private fields while its entries hold values for it is refused with 409 `private_entries`. Send `stripPrivateFields: true` (the same option on `propose_app_grants`) to remove those private keys from the entry notes in the same save; their other fields stay. Over MCP a save with `stripPrivateFields` needs a confirmation that says how many entries lose which keys, because the values cannot be recovered; a dry run strips nothing and needs none. Removing a grant that holds entries, and renaming one (which removes the old name), is a separate refusal: 409 `grant_has_entries`, naming each grant and its entry count, because the entry notes lose their link to the app. They leave your entries view, visitors can no longer edit their own entry, and they stop counting toward `maxEntries`. Send `dropEntries: true` to save anyway; the editor asks you to confirm on that 409. Over MCP a save with `dropEntries` needs a confirmation that says how many entries lose their link, and a dry run with it drops nothing and reports the counts in `drops`. Deleting the app block, or the note that holds it, is not refused: it removes the private keys from the entry notes in the same transaction (the notes themselves stay), and the delete confirmation says how many entries that touches.

Pausing and resuming change no grant's state or version, and removing a grant leaves the other grants alone. Disabling a grant, stopping sharing, and a change of sharer by rotating or by approving with sharing (with sign-in on) each move the grants they turn off to `pending` and raise their version, so an approval prepared before it fails with 409 instead of turning them back on. Read the grants again, then approve.

## Entries and Search

Entries are ordinary notes in the grant's group. The entries dialog (View entries) lists one grant's entries with every field, including private ones, a link to each note, who made it (Visitor, or Test for an owner preview) and an Open all notes in `<group>` link that filters the notes list by group. It offers Delete test entries and Delete all entries (each after a confirmation that states the count and group). If you edit an entry while a visitor updates it, the later save wins. An account confined to a subtree that does not include the grant's group can edit the note but gets 403 from the entries route, no entry count in the grant list, and the group shown by id instead of by name.

How to find entries:

- **Global search** finds an entry by its `titleField` value (the note name) and by fields marked `searchable`. The entry's description is generated from the searchable, non-private fields, one `<field>: <value>` paragraph each, and regenerated on every visitor update. The generator keeps letters, digits and spaces literally and writes every other character as an HTML entity, so visitor text can never render as markup, a shortcode or a template. The description is owned by the app: a manual edit is overwritten on the next visitor update. A private field cannot be searchable. Non-searchable fields are **not** found by search. Read field values from the note's metadata, not from the description, in API consumers.
- **MRQL** finds entries by any field: `type = note AND owner = <group id> AND meta.going = "yes"`.

The note name is set from `titleField` when the entry is created, and later updates do not change it.

## Limits

Per process, in memory, in fixed one-minute windows:

| Limit | Value |
|-------|-------|
| Writes (create, update, delete) per visitor address and link | 20 a minute |
| Calls (all operations) per visitor address and link | 120 a minute |
| Writes per link, all addresses | 300 a minute |
| Calls per link | 600 a minute |
| Query calls per link | 120 a minute |
| Queries running at once per link | 4 |
| Health reports per link | 30 a minute |

A frame load costs one call. A request to the call route costs one call as soon as its token and block resolve, before its body is read, so a malformed, oversized or non-JSON body costs what a good one does. A write or query then also spends its write or query budget once the body is decoded, without a second call. An over-budget request gets HTTP 429 with `Retry-After`, and the budget that refused it is not charged; a write that passes the call budget and is refused by the write budget has still spent its one call. Only requests for a token and block that resolve are counted, so random tokens cannot fill the limiter. A deployment that runs several share-server processes gets that many times each budget. The per-entry update lock is also per process, so with several processes two visitors changing one entry can race, and the last write wins.

Other limits:

| Limit | Value |
|-------|-------|
| App HTML | 512 KiB |
| App title | 120 characters, with no control or formatting characters (bidirectional overrides, zero-width characters) |
| Call body | 64 KiB |
| Grants per app | 20 |
| Entries per grant | `maxEntries`, at most 10000 |
| Entry metadata | 16 KiB |
| Query rows | `limit` (at most 200) x 50 pages |
| Time for one call | 12 seconds |

One abuser can use up a link's per-link budget, which blocks other visitors of that link for the minute. Pause or rotate the link.

The owner routes that save apps carry their own body limits (4 MiB to create an app or save its content, 256 KiB for grants, 64 KiB for calls, 16 KiB for approvals), and `-max-json-body` still applies on top. See [Advanced Configuration](../configuration/advanced.md).

### Behind a reverse proxy

The per-address limits key on the same client address the login limiter uses. By default that is the connecting peer, so behind a reverse proxy every visitor shares the proxy's address and the per-address limits collapse into the per-link limits. Set `-trust-proxy-headers` (`TRUST_PROXY_HEADERS=1`) when a trusted proxy sets `X-Forwarded-For`. The rightmost entry is used, so exactly one trusted proxy must sit in front. Never set it on a directly exposed server. See [Authentication](./authentication.md) and [Reverse Proxy Configuration](../deployment/reverse-proxy.md).

## Share Links

`shareUrl` is `{base}/s/<token>` when `-share-public-url` is set (also runtime-editable as `share_public_url`). When it is not set, the server does not invent a base from the bind address: the tools return the relative `/s/<token>` and a `shareUrlGuess` built from the MCP request's scheme and host with the `-share-port`, plus a sentence to pass on ("This link assumes visitors reach the share server at the same host on port 8282. If that is wrong, ask the admin to set the share URL in Admin settings"). With no `-share-port`, `get_app.nextSteps` says sharing is off. See [Public Sharing Deployment](../deployment/public-sharing.md).

## Accessibility

The wrapper around every app provides a floor: the document `lang` (from the app's `lang`, default `en`), a title, a `main` landmark named after the app, a visible focus outline, 24 by 24 px minimum targets, light color scheme, reduced-motion and forced-colors handling. The share page around it has a skip link, a labelled section per app, a live status line, and the refusal toast.

Saving an app is refused when static analysis is certain of one of these: a form control with no label, an `<img>` without `alt`, a `<button>` without a name, a `<main>` (the wrapper has one) or `<html>`, `<head>`, `<body>`, `<!doctype>` in the fragment, a form that writes with no `aria-live` or `role="status"|"alert"` region, or a script that does not parse. Everything else is a warning: external URLs, `localStorage`, `target="_blank"`, `alert`/`confirm`/`prompt`, `innerHTML`, skipped heading levels, duplicate IDs and more. At runtime the page re-checks the live DOM for unnamed controls, images and buttons and for low contrast, and reports to the owner.

What is tested is the share page, the example apps in `app_guide` and the apps the test suite builds through MCP. Accessibility of an arbitrary app beyond this floor is the author's responsibility.

## Limitations

- Entries are normal notes. Another shared note that lists the same group (a table or references block, an `[mrql]` shortcode) can show their metadata, including private fields.
- A query grant projecting, filtering on or sorting by `meta.<key>` is checked against private fields by name, conservatively. The check also runs when a group moves into a query's scope, and again when you approve the grant. At run time a query that filters on (with a `$param` or a fixed value), or sorts by, a key that is private in any grant with an entry in the query's scope is refused (`unavailable`) whether or not rows match, so a visitor cannot learn anything from which calls fail.
- A query with `scope: "everything"` reads the approver's whole visible system.
- Approved code is trusted with what visitors type, including write-only fields. A sandboxed frame can still navigate itself, so a malicious app could carry visitor input out. Approval is pinned to the exact code hash for this reason, and any change to the code needs approval again. A frame that navigates itself is replaced with a notice.
- Visitor entries run `before_note_*` and `after_note_*` plugin hooks like any note write.
- `own` is per browser, not per person.
- Group export and import, note duplication and Note Type templates never copy grants, published code or entries. An imported or copied app has zero grants and is inert.
- Changes take effect for every request that starts after they commit. A revocation that commits during a visitor's single write statement can miss that write.
- Not supported: aggregate (`GROUP BY`) queries, visitor file uploads, thumbnails through query grants, visitor accounts, CAPTCHA, outbound network access, plugin-defined grant kinds.
