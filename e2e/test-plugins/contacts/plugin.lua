-- The example of docs-site/docs/features/plugin-agent.md, word for word: a photo of a
-- business card fills in a form, and saving that form is ordinary plugin code.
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
