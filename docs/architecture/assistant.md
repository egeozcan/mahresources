# The assistant

A chat with a model about what a person added to the chat. The decision and its alternatives are in [ADR 0016](../adr/0016-the-assistant-reads-only-what-was-added-to-the-chat.md), the design in `docs/plans/2027-01-02-assistant.md`, the words (Chat, Access, Reach, Card, Proposal) in `GLOSSARY.md`, and what people read in `docs-site/docs/features/assistant.md`.

## The rule

> The model reads nothing of the library that the person did not add to the chat. It changes nothing and loads no address unless the person pressed Allow.

Every part below serves it. Keep these true:

- **One way to read.** `bindAssistantReach` (`application_context/assistant_access.go`) is the only place that makes the context the tools read through. `internal/arch/assistant_reach_test.go` pins that. The context has two locks: a `scopeFilter` with `reach` set, so the GORM callbacks confine every statement and refuse every write, and the principal "a guest without a group", which whatever reads around the callbacks (MRQL, search, tree queries) answers with nothing. A reader that knows neither shows nothing.
- **Never more than the person sees.** Every id of a reach is resolved through the person's own scoped context.
- **A tagged or linked group gives itself, not its contents.** Such ids go in the reach's single rows and never among its trees. Links count one step out from a whole tree, both ways.
- **The reach is made anew before every step** of a turn and again before every call of a tool, together with the account (`Assistants.desk`). The model can take minutes for an answer, and what was taken back meanwhile is taken back. Removed access, a moved group, a changed role or an ended session therefore count in the middle of a turn.
- **Missing and not added are one answer** (`errAssistantUnavailable`). Counts, owners and links say only that something was not added, never how much or what.
- **A proposal names only what is in reach.** That holds for owners, links, blocks and `@` mentions, which become links when saved. Otherwise allowing an edit would widen what is read. Saving an answer leaves the plain name of every other mention, for the same reason.
- **A file that the library has already stays what it is.** `AddResource` would answer with the resource that is there, and by that the chat would come to read something nobody added. The person is told its name on the card; the assistant hears only that there is one.
- **Allow runs in the person's own request**, with their role and groups, through the functions every other page uses (`assistant_requests.go`, `assistant_write.go`). A turn has no way to write.
- **The card is what is stored.** Cards are made from the stored proposal (`assistant_view.go`). Something new in a proposal has to appear on the card, and a test compares the two.
- **Tag names are not given away.** The model sees tags on what it reads. `list_tags` exists only where `ai_assistant_all_tags` is on or `ai_assistant_tags` names some. A proposal gives tags by name, and the model is not told which existed. The card tells the person.
- **The browser asks no other site for anything.** See "Output".

`testAssistantTellsOnlyWhatWasAdded` (`server/api_tests/assistant_test.go`) tries every reading tool with every kind of access and account against a library full of marked names, and compares what reached the provider with what was added. A new tool belongs in it.

## The parts

| Part | Where |
| --- | --- |
| Access and reach | `application_context/assistant_access.go`, `scoping.go` |
| Turns: steps, limits, stop, what a page waits for | `application_context/assistant_turn.go` |
| Chats, messages, requests, files | `models/assistant_model.go`, `application_context/assistant_store.go`, `assistant_files.go` |
| System prompt, and a chat as a provider takes it | `application_context/assistant_prompt.go` |
| Tools that read | `application_context/assistant_tools.go`, `assistant_read_tools.go` |
| Tools that show and ask | `application_context/assistant_show_tools.go` |
| Proposals, and carrying them out | `application_context/assistant_proposals.go`, `assistant_write.go` |
| Categories, types and templates | `application_context/assistant_definitions.go`, with the workshop from `server/api_handlers/assistant_templates.go` |
| Links | `application_context/assistant_links.go` |
| Decisions | `application_context/assistant_requests.go` |
| Save as note | `application_context/assistant_save.go` |
| The chat as the page shows it | `application_context/assistant_view.go` |
| Routes, Markdown | `server/assistant_handlers.go`, `assistant_markdown.go`, `assistant_openapi.go` |
| The window | `templates/partials/assistant*.tpl`, `src/components/assistant/`, `public/index.css` |

## Who has it

People who may write (admin, editor, user), from a browser session. Guests, API tokens and MCP are refused (`assistantOpen`). With sign-in off, chats belong to the root administrator. The button is shown only while an administrator has chosen a provider. Chats are private to the account; an administrator cannot read somebody else's.

## Turns

A turn begins when the person sends a message, decides about the last open card of an answer, or presses Go on. It belongs to the server, not to the request that began it, and carries on when the page is left.

- One turn in a chat, two in an account, 16 steps, 10 minutes, and a budget of 1.5 million tokens in which cached ones count a quarter. An account may begin 60 turns a minute.
- Plain text without a tool call ends a turn. So does a step with a card.
- A message is stored when it is whole. What is written in between lives in memory (`assistantTurn.text`) and is lost with the server; the chat then reads `interrupted`, and Try again goes on from the last whole step.
- The provider's calls go through `callProvider`'s slots and failure texts, as those of plugins do. `internal/arch/plugin_agent_test.go` lists who may call `Converse`.
- A long chat leaves out its oldest tool results, pictures and documents when it is sent. The person's words, the calls and their pairing stay.
- No transaction holds a model call, a plugin hook or a second connection (`sqlite-transactions.md`).

The page asks `GET /v1/assistant/chats/{id}/updates?after=` and is answered when there is something new, after 25 seconds at the latest. It gets HTML for the text that is being written, so there is one renderer and one sanitizer.

## Cards

`open` → `working` → `allowed`, `denied`, `answered` or `skipped`. The step to `working` is a conditional update, so a second press or a second tab finds the card decided. A card that failed goes back to `open` with its reason. One that was `working` when the server ended goes back with a warning to check first.

- A card shows all that is stored. A block is written in one canonical form from what the card shows (`assistantBlockContent`): an unknown key, a second spelling of a key or a cell without a column is refused. Markdown can hide text, so its source stands under the rendered text, and the items it mentions stand under the links.
- An edit changes only what its card shows. A note is written as a whole, so it is read again if anything of it changed between reading and writing.
- What is done is done once. If a link or the room in the chat fails after the item was made, the card says so and stays allowed. A note that cannot be made takes the files saved for it back with it.
- A card keeps the values its changes start from. If one of them has changed by the time of Allow, nothing is saved, and the card shows the new state and asks again.
- With "Tell the assistant" ticked, the last decision of an answer begins the next turn. Without it nothing is sent, and what became of the cards goes along with the next message (`AssistantContent.Told`). An open card is told as undecided.
- What was created under Allow joins the access of the chat. The card says so.
- Types are saved through the same functions as their forms, with a template revision, and only by who may edit them: categories by administrators, note types also by editors.

## Links

Every address is shown whole, because it can carry out what was read. A rule for a domain holds in one chat, and the last one decided holds: it stands on one card, whichever was decided before or is still being carried out (`takeAssistantDecision`). "Domain" is what somebody registered (`publicsuffix`), a bare host for addresses and single names. A redirect to another domain ends the load. The request goes through the host's own fetch policy (`host-fetch.md`), carries the User-Agent of the other remote fetches, no cookie and no referrer, and its answer becomes a file of the chat.

## Output

- Markdown with HTML as text, headings below the window's own, and always the sanitizer, with sign-in on or off. Pictures become links, and a link to another site says which one. Shortcodes do not run.
- A page of HTML is rebuilt from an allow-list (`cleanDraftHtml`), and shown in a frame with an empty `sandbox` and a policy that loads nothing. Its scripts run only after Save as note app, in the sandbox of note apps, which have no network and no grants (`note-apps.md`).
- The chat turns off DNS prefetching for the page (`base.tpl`), since a host's name can carry text too.

## The window

- From 1200 pixels on it is a region beside the page, which makes room (`.assistant-open`). Below, it is a modal dialog over the page. `base.tpl` sets the class before the first paint when the tab had the chat open.
- It stands in `body` and not in `.overlays`: beside the page, the search and the menu of the header lie over it. Over the page, a rule in `index.css` keeps the page from scrolling, not `x-trap.noscroll`.
- It shares its place with Jobs. Each closes when the other opens (`jobs-panel-opened`, `blockingModal`).
- The tab keeps which chat is shown and what was not sent, half-answered questions too (`sessionStorage`, by account). The server keeps the rest.
- A message leaves the box once the server has it, and only what was sent of it. From then on the page follows the answer (`follow`), which also reads the chat and tries again until it gets through.
- What was begun for one chat ends when another one is shown (`_load`): a message goes only to the chat it was written in.
- Focus moves after something is done only if the person is still where they began it (`focusAfter`).
- What becomes readable is shown in a native dialog between Send and sending. Nothing is sent before.

## Traps

- The entity picker gives focus back to what opened it, a moment after `onClose`. Hide that button before the picker opens if focus is to go elsewhere.
- Alpine puts a field that no component declares on the outermost one. The window's components declare each of theirs, `_root` included; a card once overwrote the window's.
- `x-show` shows an element only a frame later. What takes focus as it appears uses `x-if`.
- axe cannot run in a frame without scripts and waits for it for ever. The spec leaves the frame out.
- `capWrite` lets people in; what they may change is decided again by each function that saves.
- `GET viewing` tells the page whether what it shows was added. The model is never told what the person looks at.
- On Postgres a nil slice of ids becomes `null` in JSON, and SQLite's `LOWER` knows only ASCII. Tags are compared in Go.
