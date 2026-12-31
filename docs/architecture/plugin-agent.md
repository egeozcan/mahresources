# Requests to an AI from plugins

`mah.agent` lets a plugin describe a request to an AI provider that a person reads and sends. The decision and its alternatives are in [ADR 0015](../adr/0015-a-person-approves-every-plugin-ai-request.md), the full design in `docs/plans/2026-12-30-plugin-agent.md`, and what plugin authors read in `docs-site/docs/features/plugin-agent.md`.

## The rule

> `mah.agent` sends nothing to a provider unless a person pressed Send in the review window that holds it.

Every part below serves it. Keep these true:

- **One caller.** `PluginAgents.callProvider` (`application_context/plugin_agent_call.go`) is the only place where something of a plugin's leaves for a provider, and `Send` is the only way there. `internal/arch/plugin_agent_test.go` pins both.
- **Only `GET review` mints tokens.** Minting drops the earlier ones of that request. One Send consumes those of all destinations, whatever becomes of the call. No other response contains one.
- **A request belongs to the browser session that prepared it**: account, hash of the session cookie, role and scope. Every route after `prepare` compares all of it. Bearer tokens are refused, so neither a script with a token nor MCP can approve.
- **The window and the wire are made from the same segments** (`instructionSegments`, `formatSegments`, `messageSegments`). Something new that goes out has to be a segment. `TestPluginAgentRoutes_TheFrameShowsAllThatIsSent` compares the two for every adapter.
- **Nothing of a provider's goes back out**: no replay payload, no tool history. A follow-up carries the earlier messages and the answers as text.
- **What stands in the frame is on the server.** The page sends the frame two words, `sending` and `stopped`. An outcome is stored and rendered by `review`.
- **The recipient does not change by itself.** `Review` puts the one of the last try first, and the frame opens with the first one chosen. If that one is gone, the window says so. "Your own model" is the name of a local address only (`customDestinationName`).
- **The host never says it is a page.** `Sec-Fetch-Site` is left out of `mah.http` and of downloads (`hostfetch.ClaimsToBeAPage`). A new way for a plugin to send requests has to leave it out too.
- **`prepare` and `done` cannot write.** They run under the same allow-list as a model preview (`guardMahTable`, `model_preview.go`), so a new writer in `mah` is refused until somebody lists it.

## The parts

| Part | Where |
| --- | --- |
| `mah.agent`, running `prepare` and `done` | `plugin_system/agent_api.go` |
| Reading an answer against its schema | `plugin_system/agent_reply.go` |
| Files and pictures | `application_context/plugin_agent_files.go`, on the display converter |
| Requests, conversations, tokens, memory limits | `application_context/plugin_agent_store.go` |
| Prepare, send, stop, finish | `application_context/plugin_agent.go` |
| Wording, wire, the call, the one repeat, the log entry | `application_context/plugin_agent_call.go` |
| Who is on offer | `application_context/ai_plugin_destinations.go` |
| Routes, session and header checks | `server/plugin_agent_handlers.go` |
| The frame | `server/plugin_agent_frame.{go,html,css,js}` |
| Dialog, form attributes, `mahAgent` | `src/components/pluginAgent.js`, `src/components/pluginAgent/` |

`plugin_system` knows neither providers nor sessions. It gets the provider's state through `AgentProviders`, and learns whether the person could approve from a mark that `withPluginAgentApproval` puts on the context. Work without the mark (a job, a hook, a schedule) reads `not_allowed`.

## States

`ready` → `sending` → `answered` → `finished`, or from `sending` back to `ready` with an outcome. `answered` with a `done` that failed is shown as `done_failed`. A `done` that returns `ask` leads from `answered` to `ready` with the next message.

- The call runs under its own context. `stop`, `discard`, the timeout, two minutes without a question from the page, an update or disabling of the plugin, and the server's shutdown end it.
- `finish` runs `done` under the request's own lock, so that a second one waits and gets the same result.
- A request expires ten minutes after its last change, but not while it is `sending`. A conversation is kept for 30 minutes.
- An account has two open requests, and a third replaces the oldest that is not `sending`. It has one running call.

## The page asks, nothing is held open

The page asks `state` every two seconds. An event stream was built on paper and dropped: writes into a dead connection succeed for minutes, a phone freezes a page that is not in front, and a proxy may hold back what is quiet. Each needed a rule of its own, and a question that gets no answer is simply asked again.

## Traps

- Small JSON becomes large in memory: `[[],[],…]` takes 60 to 100 times its size as Lua tables. `AgentValuesFit` counts the values of `params` and of answers before they become any.
- The schema library fails on a nil pointer over a number like `1e10000000`, and outside of a request's goroutine that ends the server. `AgentReplyFormat.Read` hands it plain numbers only, and `ask` recovers.
- The same library cannot be stopped, goes into every alternative and keeps each error with its whole place. A schema that refers to itself through `anyOf` took gigabytes over 400 bytes of answer. `replyWorkFits` goes the same way first and counts, for each value at each schema also what the library does there by itself (`ownWork`: all names of an object, each value of an `enum`, a text at its `pattern`, whose cost goes with the steps of the compiled pattern); what is over `agentReplyMaxWork` is refused. A keyword that a new version of the library checks has to be added there. `$dynamicRef` is refused, since it leads elsewhere each time. What just fits takes about a second and 300 MB at worst; a long text counts even where nothing is asked of it, since the library copies it each time.
- An answer that ends inside its object is no answer, also where a part of it is whole. `findJSONObject` reads such a one once and not again from each brace.
- `fillForm` cannot know what the page's script will show or hide. It looks again every 50 ms until the form stays as it is, and gives back what a field held that is hidden by then.
- The frame cannot reload itself. A navigation from an opaque origin carries no cookie. The page does it with `contentWindow.location.replace(url)`, and not through `src`, which adds a history entry.
- A frame that fails to load is blank and tells nobody. The dialog has its own line and Cancel for that, shown when the frame has not said within two seconds that it is there.
- A dialog with an opacity or transform animation counts as covered for `trackVisibility`, and Send would not arm.
- Chrome blocks `focus()` in a sandboxed frame that never had the focus, so the frame's script waits for its window's `focus` event.
- `CustomProvider` gets no tool fields at all, because many local servers refuse them. Its schema stands in the text.
- Anthropic refuses a blank text part, and OpenAI's models without reasoning refuse to be asked for encrypted reasoning (`ConversationRequest.NoReplay`).
- `mask-image` on the frame is not reported by any browser. The hostile fixture (`e2e/test-plugins/test-agent-hostile`) holds that gap, so that a browser that closes it is noticed.
