# An AI assistant that reads only what you add to the chat

## Context

Mahresources has AI in three narrow places: MRQL writing, template writing and plugin agent tasks.
There is no general assistant you can talk to about your own material. You asked for one with a strict
rule: **it can read nothing in the library that you did not add to the chat**. It answers in text, tables,
charts and HTML. It asks questions. It proposes saving or changing things, and you allow or deny each one.

Most of the hard parts exist already: three provider adapters with tools and images, the template tools,
template revisions, subtree scoping in the database layer, note blocks, the note-app sandbox, and guarded
URL fetching. New work is the access rule, the chat itself (storage, turns, panel) and the request cards.

### Decided with you

| Question | Decision |
|---|---|
| Templates | Reads, drafts, checks and previews alone over many turns. Every save waits for Allow. |
| Quiet allow/deny | Nothing is sent now. The outcome goes along with your next message. |
| Allowed domains | For this chat only. |
| Tag names | Model sees tags on entities it can read. Seeing all names is a setting, off by default, plus an allow list of tags. |
| Adding by tag | "Everything tagged nature". A tagged group gives only the group itself, not its tree. |
| Relations and references | Optional per group. One step out from the whole tree. Linked items are readable, their own trees and links are not. |
| Window | Beside the page on wide screens, over it on narrow ones. Shares its place with Jobs. |
| HTML | Static in the chat. Runs only after being saved as a note app, under the existing approval. |

### Assumptions (say so if one is wrong)

- Off until an admin picks a provider for it in settings, like the other AI features.
- Guests cannot use it. It needs a signed-in browser session; API tokens and MCP cannot drive it.
- Access is live: what is added later to an added group or tag becomes readable too. The popup says so.
- Removing access stops further reading at once. What was already read stays in that chat, and the UI says so.
- Something the assistant creates with your Allow is added to that chat's access. The card says so.
- Chats stay until you delete them or the account is deleted. With login off, chats belong to the root admin.

**Not in this version:** chat search, rename or export, scripts running inside the chat, moving, deleting or
merging entities, `mr` CLI commands, a suggestion inside the lightbox (the resource's own page has it).

## How it works for the person

**Panel.** A Chat button sits beside Jobs in the header. Opening one closes the other. From 1200px up the page
makes room and stays usable. Below that the panel covers the page and holds focus, like Jobs. It survives page
loads (open state, chat and unsent draft are kept per tab). Opening shows the last chat, with *New chat* and
*Chats* (list, continue, delete) at the top.

**Adding things.** "You're viewing *Recipes* · Add" appears above the input on group, note, resource and tag
pages when the chat does not have that item yet. A + button opens the existing entity picker, or a file
chooser. Paste and drop work too. Added items wait as chips until you send. The assistant is not told what
you are viewing unless you add it.

**The access popup** opens at Send when the message adds access. Per item it says what becomes readable, with
counts ("12 subgroups, 340 notes, 1,204 resources"), a *Relations and references* checkbox with the number it
adds, and who receives it (provider, model, host; a warning if the connection is unencrypted). Confirm sends.

**While it works** the answer streams in. Each thing it read is listed ("Read note *Lasagne*"). Stop ends it. The
turn carries on if you go to another page.

**Cards** are what it asks of you: questions, changes, links. Each change or link has Allow and Deny. Each set
of cards has one checkbox, *Tell the assistant and let it go on* (on by default). Unticked, your decision is
carried out and the model hears of it with your next message. You can ignore cards and just write on; they
stay open.

## Design

### 1. Access (the part that must not be wrong)

New `application_context/assistant_access.go`. Words for the glossary: **Access** (an item you added),
**Reach** (everything the access resolves to right now).

- One constructor, `bindReach(ctx, person, chat)`, returns a **read-only context** the tools run on. An arch test
  pins it as the only way the assistant gets one.
- It resolves ids **through the person's own scoped context**, so reach can never exceed what they can see:
  tree groups (`collectSubtreeGroupIDs`), plus extra ids per table for single items, tagged items and, where
  ticked, one step over `group_related_groups`, `groups_related_notes`, `groups_related_resources`,
  `resource_notes` and `group_relations`, both directions.
- `scopeFilter` (`scoping.go:40`) gains `extra map[table][]uint` and `readOnly`. `scopeReadCallback` becomes "owner in
  tree OR id in extra". Tagged and linked groups go in `extra`, **never** in `allowed`, or their contents would
  become readable. Create, update and delete callbacks refuse a read-only filter.
- Its principal is a guest without a scope group, which already means "deny" in `principalForcedScope`. So raw SQL,
  MRQL, search and tree queries that bypass the callbacks return nothing instead of everything.
- Rebuilt before **every** model step, together with the credential re-check from
  `server/template_run_access.go`. A removed item, a moved group or a demoted account takes effect mid-turn.
- Output names an owner or link only when it is within reach. Otherwise "3 linked items not added to this chat".
  Missing and not-added answers are the same (`ErrTemplateRunEntityUnavailable` pattern).
- Extra ids are capped (200,000 per chat). Over that the popup refuses the option with the number.

**Proposals cannot widen reach.** A proposal may name only entities within reach: owners, links and `@mentions` in
text (mentions become links on save). Moving an existing entity is not offered.

**Tags.** `list_tags` exists only when the setting allows all names or the allow list is not empty. Proposals give
tags by name; the card marks which are new *to you*. The model is not told which already existed.

### 2. Storage

`models/assistant_model.go`, `application_context/assistant_chat_context.go`, following `saved_search_context.go` (every
query filters on `ctx.actingUserID()`).

| Table | Holds |
|---|---|
| `assistant_chats` | user, title (from the first message), provider, domain rules, turn state |
| `assistant_messages` | sequence, role, parts as JSON text, replay payload, model, usage |
| `assistant_access` | kind, entity id, name when added, relations on/off |
| `assistant_files` | original and prepared copy under private `_assistant/` storage |
| `assistant_requests` | card payload, base values, status, result, whether the model was told |

Wire into `migrateModels` (`main.go:1355`), `models/saved_sql_tables.go` (all hidden), `api_test_utils.go:137` and
`DeleteUser` (`user_context.go:203`). Files go with their chat, plus an orphan sweep at boot.

### 3. Turns

`application_context/assistant_turn.go`, with the lifetime pattern of `PluginAgents` (`context.go:1199`, `main.go:647`).

- A turn runs on a server-lifetime context: one per chat, two per account, through the shared provider slots,
  `callProvider`, `failure()` and `record()` from `plugin_agent_call.go` (factored out, not copied).
- Limits are constants: 16 steps, 10 minutes, a token budget, the same rate limiter. Plain text with no tool call
  ends a turn. So does any card that needs an answer.
- A long chat drops its oldest tool results and pictures first and leaves a stub. Your own words are never dropped.
- Never a model call or a second connection inside a transaction. A restart marks a running turn interrupted,
  with a Retry button.
- **Streaming** is added to all three adapters. Each is split into build and parse. Deltas are assembled into the
  same JSON the non-streaming reply has and go through the same parser. Existing callers stay as they are.
- The browser long-polls `updates?after=N`. The server renders partial Markdown to clean HTML, so there is one
  renderer and one sanitizer.

### 4. Tools

| Kind | Tools |
|---|---|
| Read | `list_entities`, `get_entity` (with blocks), `view_resource` (picture, PDF, text), `query` (MRQL inside one added group), `list_types`, `get_type`, `list_tags` (if enabled) |
| Templates | existing guide, `get_template`, `lint`, `preview`, shortcode docs via `NewTemplateToolExecutor`, bound to the reach context |
| Show | `show_table`, `show_chart`, `show_html`, `show_entities` |
| Ask | `ask_questions`, `propose_create`, `propose_edit`, `propose_definition`, `load_url` |

- `view_resource` and attachments reuse `PreparePluginAgentFile` and the core of `readResource`
  (`plugin_agent.go:265`), and its size limits.
- `query` uses the note-apps precedent: a guest scoped to that one group (`note_app_context.go` `queryContext`).
- Results are fenced and capped with `ShapeToolResult`. Tools the account's role could never use are not offered.

### 5. Output

- **Text:** Markdown with raw HTML off, then always `SanitizeUserHTML`, even with login off. Pictures from other
  hosts become plain links: otherwise a picture address could carry your notes out. Shortcodes are never run.
- **Tables** reuse the table block (`blockTable.js`) and `buildCsv`. **Charts** reuse `mrqlChart.js`. **HTML** goes through
  `cleanDraftHtml` and `staticFrameDocument` into an iframe with an empty `sandbox`.
- **Questions:** one to five per card, single or multiple choice, optional free text, Skip.
- **Keep:** *Save as note* on any answer (text, table and chart data become blocks; HTML becomes a note app through
  `CreateNoteApp`). *Download* for tables (.csv) and HTML (.html).

### 6. Changes to your library

- The model's proposal is checked when it is made (fields, `MetaSchema`, role, reach). Errors go back to the
  model to fix before you see a card.
- Cards show exactly what will be stored: a full preview for new items, before and after for edits. They warn when
  text contains shortcodes or loads something from another site. New items have a *Save in* group picker.
- **Allow runs in your own request with your own role**, never in the turn. Create uses `prepareNoteWrite`/`writeNote`
  and blocks in one transaction (the `CreateNoteApp` shape), `CreateGroup` and `AddResource`. Edit uses the `Patch*` functions in
  `plugin_db_adapter.go`, because the plain updates replace every field and would lose data.
- Edits keep the base value of each touched field. If one changed since, the card refreshes and asks again.
- A double click or a second tab cannot run a card twice (status changes with a conditional update).
- **Categories, resource categories and note types** go through the same card with a per-slot diff
  (`models.DiffTemplateSnapshots`), lint results and a notice that templates run as code for everyone. Role rules stay:
  categories admin only, note types editor and up. Every save is a template revision, so it can be restored.

### 7. Links

The card shows the whole address with *Allow once*, *Allow example.com*, *Deny*, *Deny example.com*. "Domain" is the registrable
one (`publicsuffix`). A redirect to another domain stops and asks again. Fetching uses
`ctx.hostFetchPolicy`, so private addresses stay blocked, with size and time limits. Pages become readable text;
pictures and PDFs go in as files. Loaded text is fenced as material, never as instructions.

### 8. Settings

Feature `assistant` in `aiFeatures` (`ai_generation.go`): provider, also-offered providers, model, token limit, timeout,
picture and PDF input. Plus `ai_assistant_all_tags` (off) and `ai_assistant_tags` (allow list, a tag picker). If you
switch a chat to another provider, a popup says the whole chat so far goes there.

### Accepted limits (recorded in ADR 0016)

- Text the assistant reads may try to steer it. It can then still do nothing you did not allow: it reads only
  the reach, and every change and link waits for you. A whole-domain Allow is the widest opening; the popup says so.
- A plugin's page script already acts with your session, so it could press Allow as you. This adds no new power
  over what such a script can do today.

## Phases

Each phase starts with failing tests and ends with its suites green and a commit on `claude/modest-newton-movzqt`.

- [x] **0. Baseline.** Copy this plan to `docs/plans/2027-01-02-assistant.md`, run `generate-index.sh`, run all suites, write ADR 0016 and glossary terms.
- [x] **1. Access core.** `scoping.go`, `assistant_access.go`, counts for the popup, the full access matrix, SQLite and Postgres.
- [x] **2. Settings and storage.** Feature, tag settings, tables, chat CRUD, account deletion.
- [x] **3. Streaming** in the three adapters, against fake servers.
- [x] **4. Turn engine and read tools.** `internal/arch/plugin_agent_test.go` gains the one new `Converse` caller.
- [x] **5. HTTP API.** `server/api_handlers/assistant_handlers.go`, routes, `authz_policy.go`, `route_body_limit.go`, MCP `excluded` list, OpenAPI.
- [x] **6. Panel.** `templates/partials/assistantPanel.tpl`, `assistantAccessDialog.tpl`, `src/components/assistant/`, `public/index.css`, `base.tpl`, the swap with `jobPanel.js`, access popup, suggestion, files.
- [x] **7. Output and questions.**
- [x] **8. Proposals** for notes, groups, resources and blocks; *Save as note*.
- [x] **9. Categories, types and templates.**
- [x] **10. Links.**
- [x] **11. Docs and review.** `docs/architecture/assistant.md`, updates to configuration, ai-generation and authentication, a docs-site page, security review of the diff, review section here.

## Verification

- **Suites, before and after:** `go test --tags 'json1 fts5' ./...`, the Postgres suite, `npm run test:unit`, full e2e (Chromium, `--trace off`), OpenAPI
  generation and validation, CSS scan, docs-site build.
- **Access matrix (the main one):** for each access kind, every read tool is tried against inside, outside, linked, tagged,
  moved, deleted and removed-mid-turn entities, for admin, editor, user and group-limited user. Nothing outside reach may appear,
  including in counts, owner names, error text, MRQL or template previews.
- **Leaks:** remote pictures in Markdown, `//host` addresses, HTML output and saved text make no request (checked in the browser).
- **Races:** double Allow, edit under an open card, chat deleted mid-turn, restart mid-turn.
- **E2E with the fake provider** (`e2e/fixtures/agent.fixture.ts`): recipe photo → proposes note with the recipe type → Allow →
  note exists with type, metadata and blocks; the access popup; quiet Deny reaching the model with the next message; category
  drafted over several steps then allowed; domain rule and cross-domain redirect; Jobs and Chat swapping; list, continue and
  delete; panel surviving navigation; phone width; axe on every state.
- **By hand:** drive the real app, take screenshots at wide and phone width. One short run against the live OpenAI API, which is
  connected here, to check streaming with a real provider. That costs a small amount on your account; tell me to skip it
  if you would rather not.

## Review

Done as planned. Smaller than planned: a link to another domain does not ask in the middle of a load. The load ends, the
assistant hears where it led, and may ask for that address in a card of its own. Also added: each text on a card can be
read as it is stored, a question card keeps half an answer, and the limit is 60 messages a minute.

Three reviews of the finished branch, by agents that had not seen it before, found 44 faults. All are fixed, each with a
test that fails on the old code where a test could show it. The ones that say something about the design:

- **A card has to show all that is stored.** A block could carry a key the card did not know, Markdown can hide text, and
  a mention in a text becomes a link. Blocks are now written in one canonical form from what the card shows, the source
  of a text stands under it, and its mentions stand among the links.
- **The library answers as well.** `AddResource` returns the resource that is there when a file is known already. By that
  the chat would have come to read something nobody added. The person hears its name now, the assistant only that it exists.
- **Before every step was not often enough.** An answer can take minutes. The reach is made again before every call of a tool.
- **Two cards for one domain** could be decided against each other at the same moment. The last word holds.
- **A message belongs to the chat it was written in**, also if another one is shown while it is being sent.

`PatchGroup`, which plugins use too, kept only the first 50 related groups of a group. That was so before, and is fixed.

Seen and left as it is: the form for editing a group is filled from the same list of 50. Saving it drops the others; a group
with 60 related groups had 50 afterwards.

Checked:

- Everything passes: Go, 54 packages; the tests for Postgres; 4,069 JavaScript tests; staticcheck, gofmt, CSS scan, OpenAPI,
  CLI docs, docs site. End to end with sign-in off and on, 3,841 passed and 7 skipped, as many as before. Two tests of other
  pages passed only when run again (`ws7-mobile-and-layout.spec.ts:486`, `resource-reduction.spec.ts:296`); before the work it
  was four, others each time.
- A real provider: OpenAI with two models, over made-up content. The answer streamed, a note that was not added stayed
  unknown, and a photo of a recipe became a card and then a note. The two other wire formats are checked against their
  documentation and fake servers only.

Accepted limits are in ADR 0016.
