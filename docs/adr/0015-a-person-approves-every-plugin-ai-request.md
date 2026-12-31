---
status: accepted
---

# A person approves every request a plugin makes to an AI, in a frame the plugin cannot reach

A plugin with the capability `agent` describes a request to an AI provider. The server freezes it and renders it into a sandboxed frame inside the plugin's page. A person reads it there and presses Send, and only that press starts the call. Lua has no function that sends, and nothing without a browser behind it can start a request.

A plugin's page script runs in the application's origin with the person's session. Any button the page itself holds is one `click()` away from being pressed by the plugin that is asking, so the approval cannot be a button of the page. The frame's document has an opaque origin (`sandbox` in its CSP). It carries one-time tokens that the send route takes, and leaves one to the page only in the handler of a trusted click. The server hands the frame's document out only where the browser's `Sec-Fetch-*` headers say that a frame of this origin asks, and only to the browser session that prepared the request.

## Considered options

- **An Approve button in the page**, like the Disclosure of a Generation run. Rejected: that page belongs to the application, a plugin's page does not.
- **A window or tab of its own.** Rejected. It is the one thing a page's style cannot hide, but a navigation loses what the person typed, and on a phone the question would stand in one tab and the form in another. Every honest plugin would pay for that against one that has the person's session anyway.
- **A second origin for the frame**, such as another port. Rejected: it would protect plain HTTP too, at the price of one more port to open and explain in every deployment. HTTPS closes that gap along with others.
- **Tools that the model calls.** Rejected. Each result is new material that leaves the server and would need its own approval, which is what a follow-up message is.
- **"Always allow this task".** Rejected: it makes the next photo one that nobody looked at.

## Consequences

- Over plain HTTP a browser sends no `Sec-Fetch-*` headers, so a script could fetch the frame and read a token. Requests without them are refused unless an administrator turns on `ai_plugin_allow_plain_http`, and then the window says what it cannot hold.
- The headers prove a browser only to somebody who cannot write them. The host's own fetches leave `Sec-Fetch-Site` out (`hostfetch.ClaimsToBeAPage`), so no plugin says it through `mah.http` or a download. With sign-in on, another program lacks the person's session. With sign-in off everybody is the same person, and a program that reaches the server, such as a command a plugin may run, can send a request itself. This is documented.
- What the window shows and what goes out are made from the same segments. A test takes the real provider request and fails on any string in it that the frame did not show.
- A page written to deceive can still hide the frame or say something untrue beside it. This is documented, and an end-to-end test holds the known gap.
- The window opens with the first provider of the settings chosen, and after a try with the one that try went to, so that nobody who sent to the model at home sends the same photo elsewhere with the next press. The custom provider is called "your own model" only where its address is a local one.
- Requests, answers and conversations live in memory. A restart ends them, and the person starts again.
- The capability is new, so no older consent covers it, and plugins list it in `optional_capabilities`, which older servers ignore.
