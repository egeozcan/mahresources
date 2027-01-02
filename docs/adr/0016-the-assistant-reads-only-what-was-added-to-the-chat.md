---
status: accepted
---

# The assistant reads only what a person added to the chat, and changes nothing without their press

The assistant is a general chat with an AI provider. It starts with no access to the library at all. A person adds a group, a note, a resource or a tag to a chat, and a window says what that lets the model read, how much it is and who receives it. What the added items resolve to is the chat's reach. Everything the model is given goes through one read-only database context bound to that reach, and everything it wants to change or load from the web is a card the person allows or denies.

The reach is enforced where the subtree of a group-limited account is already enforced: in the GORM callbacks that see every statement. A tool therefore cannot forget to check. The bound context also carries the principal "a guest without a group", which the code outside those callbacks (MRQL, search, tree queries) already treats as "sees nothing". A reader that was never taught about the reach answers nothing instead of everything.

## Considered options

- **Everything the account can read**, as in a Generation run's Envelope. Rejected: the request was the opposite, and a chat is open-ended where a run has one purpose.
- **A check in each tool.** Rejected: the next tool is the one that forgets it, and templates and shortcodes read on their own.
- **A snapshot of the ids at the moment of adding.** Rejected: a note written into an added group a minute later would be invisible for no reason a person could guess. The window says that later additions count.
- **Letting the model ask for access.** Rejected for now: a text the model has just read could talk it into asking, and people press Allow on questions that interrupt them.
- **Privacy mode**, which replaces values with placeholders. Rejected: a conversation about one's own notes needs the notes. Explicit access and a named destination take its place.

## Consequences

- Tag names can say something about a library by themselves. The model sees the tags of what it can read. Reading all tag names is a setting, off by default, and an administrator can list single tags that may be read.
- Linked entities are one step and only where the person ticked it. A linked or tagged group gives itself, never its contents.
- A proposal may only name what is within reach. Otherwise saving a link would be a way to widen it.
- An edit runs in the person's own request with their own role, never in the model's turn.
- Text the model reads can try to steer it: a note, a web page, a file. It can then still read only the reach, and every change and every link waits for the person. Allowing a whole domain is the widest opening, because an address can carry text away. The card says so.
- Output is shown without loading anything from other hosts. A picture address in an answer could otherwise carry a note's text to its server.
- A plugin's page script runs in the application's origin with the person's session, so it can press Allow. It can already do everything that person can, so the chat gives it no new power. `mah.agent` keeps its own rule (ADR 0015).
- Chats are stored, unlike plugin requests, because a person wants to continue them. They hold copies of what was read. Removing access stops further reading and does not rewrite what was already said.
- API tokens and MCP cannot drive a chat. A program that wants a model has its own.
