# Mahresources

A personal information manager for files (Resources), Notes, Groups and the taxonomy that connects them.

## Language

### Entity text

**Description**:
The free-text body of an entity, written in markdown and shown rendered on the entity's detail page. A Note's "Text" is its Description.
_Avoid_: Text field, body, notes

**Text block**:
A block of markdown text inside a Note's block list. A Note's first Text block mirrors its Description, but a Text block is not a Description.
_Avoid_: Note text, paragraph

**Table block**:
A block inside a Note's block list that shows rows and columns, either typed in or produced by a saved Query. It holds display values only; nothing in it is calculated.
_Avoid_: Spreadsheet, grid

**Spreadsheet block**:
A block inside a Note's block list that holds a workbook of one or more Sheets, whose cells take values or formulas. It reads no entity outside its Note, and writes none. It may read the Note's own Table blocks through Linked sheets.
_Avoid_: Table (that is the Table block), workbook, grid

**Sheet**:
One named page of a Spreadsheet block. Formulas may refer to cells on other Sheets of the same block, never to another block.
_Avoid_: Worksheet, tab, page

**Linked sheet**:
A read-only Sheet that shows a Table block of the same Note: the table's column labels in its first row, then its rows. The workbook stores only the link for it, never the table's rows, which are read from the table each time the block renders. Formulas reach the table through this Sheet.
_Avoid_: Table sheet, imported sheet, copy

**Query Text**:
The SQL a saved Query runs. It is code, not prose, and is never rendered as markdown.
_Avoid_: Query description, query body

### Templates

**Template comment**:
A region of a template or a Description that is removed before it renders. Nothing inside it runs, and none of it is rendered.
_Avoid_: HTML comment (that one is sent to the browser), commented-out shortcode

### Template generation

**Generation run**:
One user request to have an AI provider draft template content, from the approved Disclosure to the returned Draft. It is made of one or more Turns.
_Avoid_: generation, session, job, conversation

**Turn**:
One exchange with the AI provider inside a Generation run: the model either asks for a Tool or submits a Draft.
_Avoid_: call, step, round, iteration

**Tool**:
A read-only operation the model may ask the server to perform during a Turn, such as linting or previewing its own Draft, or reading something inside the Envelope.
_Avoid_: function, action, command

**Disclosure**:
The statement, shown to the user for approval before a Generation run starts, of where the run sends data and what it may send.
_Avoid_: consent dialog, prompt preview

**Envelope**:
What a Generation run's Tools may read and do, as approved in the Disclosure: everything the account can read, plus whichever opt-ins the user ticked for that run. A Tool asking for anything outside it is refused.
_Avoid_: scope (that is the account's subtree permission, which bounds the Envelope), context, grounding

**Seed**:
The entities and editor content a Generation run's first Turn carries without the model asking for them. It is where the model starts, not a limit on what it may read.
_Avoid_: samples (those are one part of the Seed), grounding

**Related entity**:
An entity one step from another along ownership (up to the owner, down to what it owns) or along a link (Group Relations, related Resources, shared Groups and Notes).
_Avoid_: child (that is only the downward direction), neighbour, linked entity

**Draft**:
Template content the model submitted at the end of a Generation run. It is held for the user's review as text and reaches the editors only when the user applies it.
_Avoid_: generation, result, suggestion, output

**Privacy mode**:
A way of running a Generation run in which every Entity value is replaced by a Placeholder before it reaches the AI provider. It is on for every run unless the user turns it off in that run's Disclosure, which an administrator can forbid.
_Avoid_: redaction, anonymisation, incognito, safe mode

**Entity value**:
Text a person put into their entities: names, Descriptions, Text blocks, meta values, tag names, filenames, URLs, Category descriptions, revision labels. Field names, MetaSchema, template source and the user's own request are not Entity values; they are the vocabulary a template is written in.
_Avoid_: user data, content, PII

**Placeholder**:
What the provider sees in place of an Entity value under Privacy mode. Within one Generation run, equal values get the same Placeholder. It tells the model the value's shape (kind, rough length, one line or markdown), never its content.
_Avoid_: token (that is the provider's billing unit), mask, redaction

### Requests to an AI from plugins

**Agent task**:
Something a plugin can ask an AI, registered by its `init()`: "Read a business card". It describes a Request and receives the answer; it cannot send.
_Avoid_: agent (nothing here acts on its own), prompt, tool

**Request**:
What one start of an Agent task would send: the plugin's instructions, its message, the attached material and the form of the answer. It is frozen before a person sees it, and what they see is what goes out.
_Avoid_: call (that is one exchange with the provider), job

**Review window**:
The application's window over a plugin's page in which a person reads a Request and presses Send. Its content is a sandboxed frame that the page's script can neither read nor operate.
_Avoid_: consent dialog, Disclosure (that is the statement before a Generation run), popup

**Destination**:
One provider with its model and address that a Request could go to. The person chooses among those the administrator put on offer.
_Avoid_: backend, endpoint

### Assistant

**Chat**:
One conversation between a person and the assistant, kept until they delete it. It belongs to one account.
_Avoid_: session (that is a sign-in), thread, conversation, Generation run

**Access**:
An item a person added to a Chat so that the assistant may read it: a group, a note, a resource or a tag, each with or without its relations and references.
_Avoid_: attachment (that is a file the person sent along), context, permission, Envelope

**Reach**:
Everything the Access of a Chat resolves to right now: the trees of added groups, added single entities, everything with an added tag, and what those link to where the person asked for it. The assistant can read nothing else.
_Avoid_: scope (that is the account's subtree permission, which bounds the Reach), Envelope, snapshot

**Card**:
Something the assistant asks of the person and waits for: questions, a Proposal, or a link it wants to load.
_Avoid_: Request (that is what a plugin sends to an AI), approval, popup

**Proposal**:
A Card that would change the library if the person allows it. It shows exactly what would be stored.
_Avoid_: Draft (that is the result of a Generation run), suggestion, edit
