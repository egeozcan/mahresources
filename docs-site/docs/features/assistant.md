---
sidebar_position: 18
title: The Assistant
---

# The Assistant

The assistant is a chat with an AI model about your own library. It answers questions about your groups, notes and resources, makes tables and charts of them, turns a photo of a recipe into a note, and writes categories and their templates.

**It sees nothing of your library until you add it to the chat, and changes nothing until you press Allow.**

## Turn it on

The assistant is off until an administrator chooses a provider and a model for it, at `/admin/settings` in the card for AI generation, under **Assistant**. See [runtime settings](../configuration/runtime-settings.md#assistant). After that a **Chat** button stands beside **Jobs** in the header.

Everybody who can write has it: administrators, editors and users. Guests do not. It works in the browser only, not with an API token or over [MCP](./mcp-server.md).

## The window

On a wide screen the chat stands beside the page, and you can go on browsing while it is open. On a narrow one it covers the page. Jobs opens in the same place, so opening one closes the other.

The window shows your last chat. **New chat** begins another one, and **Chats** lists them all: pick one to go on with it, or delete it. Chats are yours alone, and stay until you delete them.

An answer is written on the server. You can leave the page while it works, and **Stop** ends it.

## Give it something to read

While you look at a group, a note, a resource or a tag, the chat offers to add it. **Add…** finds others. What you add waits above the message until you send it.

| You add | The assistant can read |
| --- | --- |
| A group | The group, all groups below it, and their notes and resources |
| A note or a resource | That one |
| A tag | Every group, note and resource that has the tag. Of a group only the group itself, not what is in it |

When your message adds something, a window opens before it is sent. It says what the assistant will be able to read in addition, how much that is, and which provider gets it. There you can also tick **Relations and references** for an item. The assistant can then read what is linked to it, or to anything in a group's tree, one step out. Of a linked group it reads only the group itself.

- Access is live. A note you put into an added group tomorrow can be read tomorrow.
- It is never more than you can see yourself.
- **It can read …** at the top of the chat lists what you added, with a button to remove each. The assistant cannot read a removed item again. What it read before stays in that chat, and goes to the provider with your next message.
- The assistant is not told what you are looking at.

**Files and pictures** can be attached, pasted or dropped into the message. Whether a model takes pictures and PDFs is part of its settings.

**Tags.** The assistant sees the tags on what it can read. It does not see the names of your other tags, because they can give something away. An administrator can change that for all tags or for single ones.

## What it answers with

Besides text it can show:

- **Tables**, which you can sort, download as CSV and save as a note.
- **Charts**, with their numbers as a table.
- **Pages of HTML.** In the chat they are still pictures without scripts. Saved, they become a [note app](./note-apps.md): their scripts run in a frame of their own, without the internet and without access to your library.
- **Lists** of items, with links.
- **Questions**, which you answer by choosing or in your own words.

**Save answer as note** keeps a whole answer.

Pictures from other sites are not shown, only linked, because their address could carry text from your library to that site.

## Allow or deny

When the assistant wants to change something, it shows a card: a new group, note or resource as it would be stored, or a change with what was there before. Nothing happens until you press **Allow**. You can choose another group to save in first.

It can work on categories, resource categories, note types and their templates for many steps by itself: read, draft, check and preview. Saving is again one card, with every change in it. Templates can contain scripts that run for everybody who sees the page, so read them as you would read code. Each save is a [template revision](./template-revisions.md) that you can take back. Categories need an administrator, note types an editor.

Under the cards stands **Tell the assistant when I have decided, and let it go on**. Untick it to decide quietly: nothing is sent, and the assistant hears of it with your next message. You can also leave a card open and write on.

The card shows a text as it will look. **As it is stored** below it opens the Markdown behind it, which can hold notes that are not to be seen in the finished text.

If the library has an attached file already, it is not saved twice. The card then links to the resource that is there, and the assistant is told only that there is one.

What you let it create can be read in that chat. If something was changed elsewhere in the meantime, the card shows the new state and asks again.

## Links

The assistant can ask to open an address on the internet. The card shows the whole address. You can allow or deny this one, or everything from its domain in this chat.

Look at the address before you allow it: it can carry text from the chat to that site. Allowing a whole domain means that you are not asked about its addresses again in this chat. Addresses in your own network are refused unless the [server allows them](../configuration/overview.md).

## What you should know

- What the assistant reads goes to the provider shown below the message box, with the rest of the chat. Choose [your own model](../configuration/runtime-settings.md#custom-openai-compatible-endpoint) if it must not leave your network. If you switch a chat to another provider, you are asked first, because the whole chat goes there.
- A text it reads, such as a web page or a note somebody else wrote, can try to give it orders. It can then still read only what you added, and every change and address still waits for you. So read the cards.
- It can be wrong. Check what matters.
- Each answer costs what the provider charges. Long chats with many files cost more.
