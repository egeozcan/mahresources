---
sidebar_position: 17
title: Asking an AI from a Plugin
---

# Asking an AI from a Plugin

A plugin can hand a photo, a document or a text to an AI model and use the answer: read a business card into a form, find the date in a letter, describe a picture. The provider, the model and the key are the ones an administrator set up on this server.

**Nothing is sent unless a person presses Send.** A plugin only describes a request. The application shows it in a window of its own, with everything that would go out and to whom, and sends it when the person agrees. There is no function that sends from Lua. Hooks, jobs, schedules, shortcodes and page renders cannot start a request, and a call ends when its page is gone. How far this holds against a plugin written to get around it is said [at the end](#what-the-window-protects-against).

## Set it up

1. At `/admin/settings`, in the card for AI generation, open **Requests from plugins** and choose a provider and a model. This is off until somebody chooses, also on a server that has keys for the other AI features. See [runtime settings](../configuration/runtime-settings.md).
2. At `/plugins/manage`, enable the plugin and allow its permission `agent`.

Browsers protect the review window only over HTTPS and on `localhost`. Over plain HTTP the application refuses these requests, unless an administrator turns on **Also over plain HTTP**. Turn that on only if you trust every plugin that has this permission: without HTTPS, a plugin written to do so could press Send itself.

## A complete example

A page with two forms. The first takes the photo, the second gets the answer. There is no JavaScript in this plugin.

```lua
plugin = {
    name = "contacts",
    label = "Contacts",
    version = "1.0.0",
    description = "Keeps contacts, also from a photo of a business card",
    api_version = 1,
    capabilities = { "pages", "db:write" },
    optional_capabilities = { "agent" },
}

local READ_FORM = [[
<form data-mah-agent="contacts:business-card" data-mah-agent-fill="#contact">
  <p><label>Business card <input type="file" name="card" accept="image/*,.pdf" multiple required></label></p>
  <p><label>Anything to add? <input name="note"></label></p>
  <button class="rounded bg-amber-700 px-4 py-2 text-white hover:bg-amber-800">Read it</button>
</form>]]

local CONTACT_FORM = [[
<form id="contact" method="post" action="/plugins/contacts/save" %s>
  <p><label>Name <input name="name" required></label></p>
  <p><label>Phone <input name="phone"></label></p>
  <p><label>Kind <select name="kind"><option value="person">A person</option><option value="company">A company</option></select></label></p>
  <button class="rounded bg-amber-700 px-4 py-2 text-white hover:bg-amber-800">Save</button>
</form>]]

function init()
    if mah.agent then -- nil on older hosts and until it is approved
        mah.agent.task({
            id = "business-card",
            label = "Read a business card",
            purpose = "Fills in the contact form. You check it before it is saved.",
            files = { accept = { "image", "pdf", "text" }, max = 2 },

            -- Runs when the person starts the task, as that person. Describes the request.
            prepare = function(ctx)
                return {
                    instructions = "Read the business card. Leave out what is not on it.",
                    content = { "The card:", { attached = true }, ctx.params.note or "" },
                    reply = {
                        type = "object",
                        required = { "name" },
                        properties = {
                            name = { type = "string" },
                            phone = { type = "string" },
                            kind = { enum = { "person", "company" } },
                        },
                    },
                }
            end,

            -- Runs when the answer is there and fits. What it returns goes to the page.
            done = function(ctx)
                return { fields = ctx.reply }
            end,
        })
    end

    mah.page("new", function(ctx)
        local can_read = mah.agent and mah.agent.status().available
        return "<h2>New contact</h2>" .. (can_read and READ_FORM or "")
            .. CONTACT_FORM:format(can_read and "hidden" or "")
    end, { title = "New contact" })

    mah.page("save", function(ctx)
        local contact = ctx.params
        local note, err = mah.db.create_note({ name = contact.name, description = contact.phone or "" })
        if not note then
            return "<p>Not saved: " .. mah.html_escape(err) .. "</p>"
        end
        return '<p>Saved: <a href="/note?id=' .. note.id .. '">' .. mah.html_escape(note.name) .. "</a></p>"
    end, { title = "Contact saved", menu = false })
end
```

What the person gets: they choose a photo and press **Read it**. The review window opens, shows the photo as it goes out, the note, the instructions and the provider. They press **Send**. The answer fills the second form, which they check and save. Saving is an ordinary form of the plugin.

## Try it without a key

`scripts/fake-ai-provider.mjs` stands in for a provider. It needs Node and nothing else, and answers with an example that fits your schema, or with the contents of a file.

```bash
node scripts/fake-ai-provider.mjs 8099 my-answer.json
```

Then set the **custom** provider's base URL to `http://127.0.0.1:8099/v1`, give it any model name, and choose it for requests from plugins.

## The permission

List `agent` in `optional_capabilities`, not in `capabilities`:

```lua
capabilities = { "pages", "db:write" },
optional_capabilities = { "agent" },
```

An older server refuses a plugin whose `capabilities` hold a name it does not know, and the whole plugin is gone after its update. A name in `optional_capabilities` is ignored there. On a server that knows it, the plugin runs without it until an administrator allows it. In both cases `mah.agent` is `nil`, so `if mah.agent then` is the whole check. See [plugin permissions](./plugin-permissions.md#optional-capabilities).

## mah.agent.task(config)

Registers a task, in `init()`.

| Field | Meaning |
| --- | --- |
| `id` | `a-z`, `0-9`, `_` and `-`, at most 50 characters. A page starts the task as `plugin:id`. |
| `label` | The title of the request in the review window. |
| `purpose` | Optional. One sentence on what the answer is used for. |
| `files` | Optional. For resources of the library the plugin also needs the capability `db:read`. `accept` is a list of `"image"`, `"pdf"` and `"text"` (images alone if left out), `max` the number of files, 1 to 10 (1 if left out). A task without `files` takes none. |
| `prepare` | Function. Describes the request. |
| `done` | Optional function. Gets the answer. Without it, the page gets `{ reply = … }`, which a script can use and a form cannot. |

### prepare(ctx)

Runs when the person starts the task, as that person, for at most 30 seconds.

| Field | Meaning |
| --- | --- |
| `ctx.params` | What the page passed. Do not trust it, as with a `mah.api` body. From a form the values are strings; a name that ends in `[]`, or that several controls share, is a list. |
| `ctx.files` | One entry per file: `field` (the name of its input), `name`, `kind`, `size`; for an image `width` and `height`; for a text `text`. The bytes of an image or PDF are never there. |
| `ctx.resources` | One entry per chosen resource: `id`, `name`, `content_type`. The person can see each of them. |
| `ctx.entity` | `type` and `id` when an [action](#from-an-entitys-page) started the task. |
| `ctx.previous` | In a correction: the last answer. |
| `ctx.state` | In a correction: the `state` of the message before. |
| `ctx.principal` | Who asks, as in [`mah.api` handlers](./plugin-lua-api.md#handler-context). |

It returns a table:

| Field | Meaning |
| --- | --- |
| `instructions` | What the model is to do, at most 8,000 characters. Required in the first message, not allowed in a later one. |
| `content` | A string, or a list of parts in reading order. |
| `reply` | Optional. A JSON Schema of the answer, at most 24 KB, with `type = "object"` at its root. Without it the answer is a text. |
| `state` | Optional. A table of up to 64 KB that stays on the server and comes back in `done` and in a correction. |

The parts of `content`:

| Part | What goes out |
| --- | --- |
| a string | Your own words. An empty string is no part. |
| `{ attached = true }` | Every file, then every resource. |
| `{ file = n }`, `{ resource = id }` | One of them. |
| `{ text = "…", name = "recipe page" }` | Text **from elsewhere**, such as a page you fetched or a letter somebody pasted. It goes out marked and named like a file, so that the model does not take it for instructions. |

A file or resource that no part names is not sent, and the window says so.

`mah.abort("Choose a recipe first.")` refuses with a sentence for the person. Any other error is written to the server's log, which is what the program prints and not the page `/logs`, and the person reads that the plugin could not prepare this.

An empty list in a schema has to be `mah.json.array({})`, because Lua's `{}` is an empty object.

### done(ctx)

Runs once the answer is there and fits the schema. It gets what `prepare` got, and:

| Field | Meaning |
| --- | --- |
| `ctx.reply` | The answer: a table that fits `reply`, or a string. |
| `ctx.state` | What `prepare` returned as `state`. |
| `ctx.conversation` | The id with which the page can ask for a correction. |

The table it returns goes to the page. Two keys mean something to a form: `fields` and `redirect`, [below](#a-form-without-javascript).

To ask once more, return `{ ask = { content = …, state = … } }`. The person sees and sends that message like the first. A conversation has at most 6 messages.

An answer that fits the schema can still be a poor one. Try your task with the smallest model somebody may choose: it leaves out fields that are not `required`, puts a value into the wrong one, translates, and gives more items than you asked for. Tell the person what you could not use, and do not drop it in silence.

If `done` fails, the answer is kept. The person can press **Try again**, which runs `done` alone and costs nothing.

### Both may read, neither may write

`prepare` and `done` can read with `mah.db`, use `mah.kv` and `mah.log`, and fetch with `mah.http.*_sync`. Everything that changes the library raises an error. Return the answer to your page, let the person look at it, and save it from your own form or endpoint. What a model read off a photo is only a suggestion.

## mah.agent.status()

Says whether the person whose request is being served could ask now. It asks nobody.

| Field | Meaning |
| --- | --- |
| `available` | Show your button when this is true. |
| `reason` | Why not: `off` or `not_configured` (an administrator has to choose a provider), `not_allowed` (a guest, an API token, or nobody at all, as in a job), `plain_http` (no secure connection). |
| `provider`, `model` | Who answers. |
| `images`, `pdf` | Whether any provider on offer reads them. |

## A form without JavaScript

| Attribute | On | Meaning |
| --- | --- | --- |
| `data-mah-agent="plugin:task"` | the form | Submitting it starts the task. Its named fields become `ctx.params`, its files `ctx.files`. |
| `data-mah-agent-fill="#contact"` | the form | The form that `fields` of the result fills. |
| `data-mah-agent-resources="12,15"` | the form | Resources to attach. |
| `data-mah-agent-conversation="…"` | the form | Makes it a correction of that conversation. |

What happens with the result:

- **`fields`** shows the other form if it was hidden, and sets its controls by name. They are set as values and never as markup. A control that is hidden, disabled, read-only, a password or a file is left alone, so that a card that says "id: 99" cannot steer what is saved. That holds for the form as it is once your script has followed: a field that another one shows is filled in, and one that the answer hides gets back what it held. `null`, and a value that a select does not have, leave the control as it is. What the answer before put into the form, and nobody has changed since, is taken out first, so that two cards do not mix.
- **`redirect`** opens a page of this server.

The form fires `mah-agent-done` with `{ result, conversation }` in `event.detail`. Call `preventDefault()` in a listener to use the result yourself. `mah-agent-expired` says that a conversation is no longer kept.

:::warning
An answer is text from a photo or a letter that anybody may have written. Put it into the page as text, never as HTML: with `mah.html_escape` in Lua and with `textContent` in a script.
:::

## From a script

```js
const { status, result, conversation } = await mahAgent.run('contacts:business-card', {
  params: { note: 'the back is empty' }, files: input.files, resources: [12],
});
if (status === 'done') show(result.fields);

// A correction. The person sees and sends it like the first message.
await mahAgent.run('contacts:business-card', { conversation, params: { fix: 'the phone is mobile' } });
```

`status` is `done`, `cancelled` or `expired`. Refusals, provider errors and new tries happen inside the window. `run` rejects only for a mistake in the page: an unknown option, a request that is already open, or another dialog in the way.

`mahAgent.pickResources({ accept, max })` lets the person choose files from the library and resolves to their ids.

A correction calls `prepare` again with `ctx.previous`. It then returns only `content` and, if needed, `state`:

```lua
prepare = function(ctx)
    if ctx.previous then return { content = ctx.params.fix } end
    -- the first message
end
```

A conversation is kept for 30 minutes after its last message.

## From an entity's page

An [action](./plugin-actions.md) can start a task. Give it `agent` in place of `handler`. A complete plugin:

```lua
plugin = {
    name = "pictures", label = "Pictures", version = "1.0.0", api_version = 1,
    description = "Describes a picture",
    capabilities = { "pages", "actions", "kv", "db:read" }, -- db:read is needed to attach a resource
    optional_capabilities = { "agent" },
}

function init()
    mah.page("draft", function(ctx)
        local draft = mah.kv.get("draft:" .. (ctx.query.id or ""))
        return "<h2>Description</h2><p>" .. mah.html_escape(draft and draft.text or "This is no longer kept.") .. "</p>"
    end, { title = "Description", menu = false })

    if not mah.agent then return end
    mah.agent.task({
        id = "describe", label = "Describe this picture", purpose = "Shows a text you can copy.",
        files = { accept = { "image" }, max = 1 },
        prepare = function()
            return { instructions = "Describe the picture in two sentences.", content = { { attached = true } } }
        end,
        done = function(ctx)
            mah.kv.set("draft:" .. ctx.conversation, { text = ctx.reply })
            return { redirect = "/plugins/pictures/draft?id=" .. ctx.conversation }
        end,
    })
    mah.action({
        id = "describe", label = "Describe with AI", entity = "resource", agent = "describe",
        filters = { content_types = { "image/jpeg", "image/png" } },
    })
end
```

On a resource, the resource is attached. On a note or group, the task gets `ctx.entity`. `done` has to return a `redirect`, because there is no page of the plugin to show a result on. The action is offered only where a provider is set up that can read the resource. `agent` cannot be combined with `handler`, `async`, `bulk_max`, `confirm`, `retry`, `cancel` or a bulk placement.

## What goes out

- Pictures are turned upright, made smaller (2,048 pixels on the longer side) and encoded again, which removes the location and camera details. JPEG, PNG, WebP, GIF, TIFF and BMP are read. HEIC, AVIF and JPEG XL are too where ImageMagick is installed.
- A PDF goes out as it is, with everything in it. At most 10 MB.
- Text files are UTF-8, at most 200 KB, and a whole message at most 200,000 characters.
- Together the files of a request are at most 24 MB, and what the page passes beside them at most 1 MB and 10,000 values. An answer has at most 10,000 values too. `pattern` and `format` are for short values: a text of more than about 100 KB with one of them can count as too much to check. A schema may refer to itself with `$ref`; `$dynamicRef` is not supported. With alternatives (`anyOf`, `oneOf`) that contain each other, checking gets several times as much work with each level. Two or three such kinds fit about four levels of an ordinary document, and beyond that the person is told that the answer was too long. One kind of block with an `enum` for its type has no such limit.
- When an answer does not fit the schema, the application asks once more, with the same content, the model's own answer and what was wrong with it. The window says so.
- The **custom** provider, which is how a model at home is set up, gets the schema as text. All others get it as a tool.

The server keeps all of this in memory only: a request for ten minutes, and once it is answered, as part of its conversation, the message with its pictures and the answer for 30 minutes after the last message. The [activity log](./activity-log.md) gets one entry per call: who, which plugin and task, which provider and model, sizes, tokens and duration. It holds no content and no file names.

## What the window protects against

The window is a sandboxed frame that the server renders. A script of the plugin's page cannot read it, press its button, fetch it, or change what it says.

It holds against a plugin that is careless, a page with a mistake in it, and a photo that gives orders. It cannot hold against everything a plugin could do that was written to deceive you: its page can cover the window with something else, or say something untrue beside it. Such a plugin has your session anyway. Install only plugins you trust.

It also cannot tell you from another program that reaches the server and speaks like a browser. With sign-in on, that program lacks your session. With sign-in off everybody is the same person, so whatever runs beside the server, such as a command that a plugin may run, could send a request itself. The functions of `mah.http` cannot, because they never send the header `Sec-Fetch-Site`, by which the server knows a page. **Also over plain HTTP** takes this protection away as well, since the server then does without the header.
