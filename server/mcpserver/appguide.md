# Building a note app

A note app is a small web page (HTML, CSS and JavaScript) that lives in a note and runs for people who open the note's share link. It collects entries or shows data from this server. You write the page, you propose what data it may touch (grants), and a person approves.

## The three calls

1. `app_guide` (this text).
2. `create_app` with `title`, `html` and `grants`. It creates the note and the app block in one step and returns `contentHash`, each grant's `{id, version}`, `lint` and `render`.
3. `approve_app_grants` with `blockId`, `contentHash`, the `grants` pairs and `share: true`. The user is asked once to confirm. It publishes the page, enables the grants, shares the note and returns `shareUrl`.

`get_app` shows the current state, the draft code and what to do next. `canApproveHere` in its answer says whether this client can show the confirmation. When it is false, stop after step 2 and give the user the `approveUrl`: opening it shows the Approve dialog with everything selected, and one click publishes and shares. Do not call `share_note` as well; approving with `share: true` already shares, and a second call asks the user a second time.

Nothing is visible to visitors until a person approves. Saving a grant never exposes anything, and a change that widens what visitors can do puts the grant back to pending.

## What the page is

- A body fragment: no `<html>`, `<head>`, `<body>` or `<main>`. The wrapper supplies them, a `<main>` named after the app, `lang`, a base stylesheet and a bridge called `mah`.
- It runs in a sandboxed frame with no network: no `fetch`, no external scripts, styles, images or fonts (use `data:` URLs or inline SVG), no libraries. `localStorage`, `sessionStorage`, `window.open`, `target="_blank"`, `alert`, `confirm` and `prompt` do nothing. Keep state in memory or in a grant, and use in-page dialogs.
- Its only data path is `mah`. A call that no enabled grant allows is refused.
- The share page already has the note name as `h1` and the app as an `h2` section. Start your own headings at `h3`.
- Build every value into the page with `textContent`, never `innerHTML`: entries come from other visitors, so HTML in them would run in the page.
- Size limit: 512 KiB of HTML. Larger gets HTTP 413.

## The bridge

```
await mah.ready()                                   // the host answered
await mah.info()                                    // {title, grants:[...], visitorKnown}
await mah.list('rsvps', {page: 1, where: {going: 'yes'}})   // {entries:[{id, created, mine, fields}], hasMore}
await mah.create('rsvps', {name: 'Ada', going: 'yes'})      // {entry}
await mah.update('rsvps', entryId, {going: 'no'})           // {entry}; entry ids are opaque strings
await mah.remove('rsvps', entryId)                          // {}
await mah.query('open_tasks', {q: 'paint'}, {page: 1})      // {rows, hasMore, total?}
mah.resize(640)                                     // fix the frame height in pixels
mah.announce('Saved')                               // say something through the host's live region
```

Each data call takes `{quiet: true}` as its last option to stop the host showing its own error toast; use it when your page reports the error itself in an `aria-live` region.

Failures reject with a `MahError`:

- `code`: `not_found`, `forbidden`, `invalid`, `rate_limited`, `limit_reached`, `unavailable`, `too_large` or `timeout`.
- `message`: plain language a visitor can read. Show it as it is.
- `fieldErrors`: `{field: message}` for `invalid`, for example `{name: "Required."}`.
- `retryAfter`: seconds, for `rate_limited`.

A `timeout` on a create may still have saved the entry. List again (when the grant allows `list`) before sending it twice.

"Own" means created in this browser. Visitors who clear cookies or block them lose access to their own entries (`info().visitorKnown` is false then). Say so near the form: "You can change your answer from this browser."

## Limits visitors meet

- 20 writes a minute per connection, 120 calls a minute per connection.
- Queries: 120 a minute and 4 at once per link, at most 200 rows a page and 50 pages. There is no `GROUP BY`, so a dashboard is a list of rows with tallies computed in the page. Anything bigger belongs in a saved MRQL query for signed-in users.
- An entry's fields add up to at most 16 KiB. A form collects at most `maxEntries` live entries (deleting one frees a slot).

## Accessibility is checked

Lint refuses to save a page when, certainly, a form control has no label, an `<img>` has no `alt`, a `<button>` has no name, a form that writes has no `aria-live` or `role="status"|"alert"` region, or a script does not parse. Everything else is a warning in `lint.warnings`: fix them too. Your own work also needs:

- Every control labelled (`<label for>`), personal-data inputs with `autocomplete` (`name`, `email`).
- Errors shown in an `aria-live` region and beside the field, and after a successful send move focus to the status message (`tabindex="-1"`).
- Contrast of at least 4.5:1, targets of at least 24 by 24 px (the base stylesheet does this for controls), and no layout that needs horizontal scrolling at 320 px.

`render` in the answer lists the controls with their computed accessible names, the buttons, the heading outline and every literal `mah.*` call with the grant it names. `render.problems` lists calls that cannot work: a grant that does not exist, or an operation the grant does not permit. The report is read from the code, so a call assembled at run time (`mah['cr'+'eate']`) is not in it.

`check` (null until someone opens the draft) is what the draft preview's own page reported about itself, so the app's code can influence it. Treat it as advisory and never tell the user the app was verified accessible; the confirmation they see says "reported by the app's own page, not verified".

## Grants

A grant is `{name, kind, label, config}`. `name` is `[a-z][a-z0-9_]{0,39}` and unique in the app. `label` is what visitors and the approval dialog call it. A whole set is validated together and refused together; an error names the JSON path to fix, so change only the paths it names. At most 20 grants per app.

There are two kinds.

- `collection`: visitors create, list, update and delete entries. Each entry is a normal note in the grant's group, with the fields in its metadata. Visitors reach only entries this grant created, and only declared fields.
- `query`: visitors run one fixed MRQL query, optionally with typed `$params`, and read only the declared fields of the rows. It is read-only.

GRANT_SCHEMA

### Example: an RSVP form

```html example:rsvp-app
EXAMPLE_RSVP_APP
```

```json example:rsvp-grants
EXAMPLE_RSVP_GRANTS
```

`"groupId": "new"` makes `create_app` create a dedicated group for the entries. Pass an existing group's id to collect into a group you already have. `email` is `private`: it is stored and the owner sees it, and visitors never get it back. `listScope: "own"` means a visitor lists only their own entry. `"all"` shows every entry's non-private fields to anyone with the link, and its summary says so in bold.

### Example: a read-only dashboard

```html example:dashboard-app
EXAMPLE_DASHBOARD_APP
```

```json example:dashboard-grants
EXAMPLE_DASHBOARD_GRANTS
```

Replace `42` with the id of the group whose subtree holds the notes. The query runs inside that subtree only, as the person who shared the note, and no further. A `$param` compared against a field needs that field in `fields`. The query must name one entity with `type = ...`, and it may not use `SCOPE`, a `scope` condition, `GROUP BY`, aggregates such as `COUNT()`, `LIMIT`, `SIMILAR TO`, `ownResources`, `ownNotes`, fields of linked items (`notes.name`, `groups.meta.x`) or `ORDER BY RANDOM()`. Visitors see whatever matches the query at the time they look: anyone who can add a matching note adds a row, with no new approval.

## Approval

- `propose_app_grants` replaces the whole grant set. Pass every existing grant's version in `expectedVersions` (name to version); a wrong or missing one is HTTP 409. Use `dryRun: true` to check a set and read its summaries before saving anything. A save that changes an enabled grant in any way except narrowing puts it back to pending; `takenOffline` names those first. Removing a collection grant, or one of its private fields, while entries hold values for it is HTTP 409 `private_entries`. `stripPrivateFields: true` removes those private values from the entry notes for good, which cannot be undone: the user is asked to confirm, with the number of entries and the keys that go, and a `dryRun` with it strips nothing and reports what it would in `strips`. Pass it only when the user asks. Removing a grant, or renaming one (which removes the old name), while it holds live entries is HTTP 409 `grant_has_entries`: the entry notes stay, but they lose their link to the app, so they leave the owner's entries view, visitors can no longer edit their own, and they stop counting toward `maxEntries`. `dropEntries: true` saves anyway; the user is asked to confirm, with the number of entries per grant, and a `dryRun` with it drops nothing and reports what it would in `drops`. Pass it only when the user asks.
- `approve_app_grants` takes the exact `{id, version}` pairs and the `contentHash` of the draft the user should review. Stale values give HTTP 409 with the current ones: call `get_app`, check what changed, and approve again. Structural accessibility findings from the draft preview refuse the approval until fixed (or `acknowledgeCheck: "problems"` when the user asks to publish anyway).
- `update_app` takes an optional `baseHash`, the `draftContentHash` you read from `get_app` (or got back from your last `update_app`). A stale one is HTTP 409 with the current hash and saves nothing, so you never overwrite an edit someone else made; without it the last write wins. The check and the write are one step.
- Visitors run the published code. Editing with `update_app` only changes the draft. `get_app` shows `draftContentHash` and `publishedContentHash`; when they differ, publish with `approve_app_grants` and the new hash, passing the grants to keep live. One confirmation covers publishing and sharing together.
- `app_call` tests the data path without a browser. `mode: "draft"` (the default) uses sample data and touches nothing. `mode: "published"` runs the real dispatcher as you: a create inserts a real entry (it counts toward `maxEntries` and shows in `list_app_entries`). It cannot delete; delete test entries as notes.
- `pause_app` stops all visitor data at once; `resume_app` asks the user to confirm. `rotate_share_link` replaces the link and kills the old one, after a confirmation.

## Fixing errors

- A 422 from `create_app`, `update_app` or `propose_app_grants` lists each problem with its line or JSON path. Fix those and call again.
- `titleField` must name a declared field that is required, a string and not private.
- A query grant that projects `meta.<k>` for a field that is private in one of the app's collections is refused.
- HTTP 403 naming a group means the account cannot write to (or see) it; pick another.
- `shareUrl` without a host means the server has no public address set: use `shareUrlGuess` and pass on the note about the admin setting.
