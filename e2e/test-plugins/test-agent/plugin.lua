-- Fixture for the specs of mah.agent: one task for each thing the review window and
-- the bridge have to do, and pages to start them from.
plugin = {
    name = "test-agent",
    label = "Agent fixture",
    version = "1.0.0",
    description = "Asks an AI in every way there is",
    api_version = 1,
    capabilities = { "pages", "actions", "kv", "db:read" },
    optional_capabilities = { "agent" },
}

local function page(body, title)
    return '<h2 data-testid="agent-page">' .. title .. "</h2>" .. body
end

local function register_tasks()
    -- Text in, text out, with corrections.
    mah.agent.task({
        id = "ask", label = "Ask a question", purpose = "Shows the answer on this page.",
        files = { accept = { "image", "pdf", "text" }, max = 3 },
        prepare = function(ctx)
            if ctx.previous then return { content = ctx.params.fix or "" } end
            if ctx.params.refuse then mah.abort("Ask something shorter.") end
            if ctx.params.broken then error("a mistake of the author's") end
            local content = { ctx.params.question or "Look at this." }
            if ctx.params.letter then content[#content + 1] = { text = ctx.params.letter, name = "letter" } end
            content[#content + 1] = { attached = true }
            return { instructions = "Answer in one sentence.", content = content }
        end,
    })
    -- A second message that done asks for.
    mah.agent.task({
        id = "twice", label = "Ask twice", purpose = "Needs a second message.",
        prepare = function(ctx)
            return { instructions = "Count.", content = "one", state = { round = 1 }, reply = {
                type = "object", required = { "n" }, properties = { n = { type = "integer" } } } }
        end,
        done = function(ctx)
            if ctx.state.round == 1 then return { ask = { content = "and after " .. ctx.reply.n .. "?", state = { round = 2 } } } end
            return { total = ctx.reply.n }
        end,
    })
    -- done fails once for each person who asks.
    mah.agent.task({
        id = "stumble", label = "Stumble once", purpose = "Its first try with the answer fails.",
        prepare = function() mah.kv.set("stumbled", false) return { instructions = "Say something.", content = "Go." } end,
        done = function(ctx)
            if not mah.kv.get("stumbled") then
                mah.kv.set("stumbled", true)
                error("the first time")
            end
            return { reply = ctx.reply }
        end,
    })
    -- An action on a picture and one on a note.
    mah.agent.task({
        id = "describe", label = "Describe this picture", purpose = "Shows a text you can copy.",
        files = { accept = { "image" }, max = 1 },
        prepare = function(ctx) return { instructions = "Describe the picture in " .. (ctx.params.length or "two") .. " sentences.", content = { { attached = true } } } end,
        done = function(ctx)
            mah.kv.set("draft:" .. ctx.conversation, { text = ctx.reply })
            return { redirect = "/plugins/test-agent/draft?id=" .. ctx.conversation }
        end,
    })
    mah.agent.task({
        id = "title", label = "Find a title", purpose = "Suggests a title.",
        prepare = function(ctx) return { instructions = "Suggest a title.", content = mah.db.get_note(ctx.entity.id).description or "" } end,
        done = function(ctx) return { reply = ctx.reply } end, -- no redirect: an action has nowhere to show this
    })
    mah.action({ id = "describe", label = "Describe with AI", entity = "resource", agent = "describe", placement = { "detail", "card" },
        params = { { name = "length", type = "text", label = "Sentences", default = "two" } },
        filters = { content_types = { "image/jpeg", "image/png" } } })
    mah.action({ id = "title", label = "Title with AI", entity = "note", agent = "title" })
end

function init()
    if mah.agent then register_tasks() end

    mah.page("ask", function(ctx)
        local status = mah.agent and mah.agent.status() or { available = false, reason = "no module" }
        return page('<p data-testid="agent-status">' .. mah.html_escape(mah.json.encode(status)) .. "</p>" .. [[
<form data-mah-agent="test-agent:ask" id="ask">
  <label>Question <input name="question" value="What is this?"></label>
  <label>File <input type="file" name="file" multiple></label>
  <button>Ask</button>
</form>
<p id="answer" data-testid="agent-answer"></p>
<form data-mah-agent="test-agent:ask" id="correct" hidden>
  <label>Correction <input name="fix"></label>
  <button>Correct it</button>
</form>
<dialog id="own"><form data-mah-agent="test-agent:ask" id="inside"><label>Question <input name="question" value="From a dialog"></label><button>Ask from here</button></form></dialog>
<button type="button" id="open-own">Open a dialog</button>
<script>
document.getElementById('open-own').addEventListener('click', () => document.getElementById('own').showModal());
document.addEventListener('mah-agent-done', (event) => {
  event.preventDefault();
  document.getElementById('answer').textContent = event.detail.result.reply;
  const correct = document.getElementById('correct');
  correct.dataset.mahAgentConversation = event.detail.conversation;
  correct.hidden = false;
});
document.addEventListener('mah-agent-expired', () => { document.getElementById('answer').textContent = 'expired'; });
</script>]], "Ask")
    end, { title = "Ask" })

    mah.page("draft", function(ctx)
        local draft = mah.kv.get("draft:" .. (ctx.query.id or ""))
        return page(draft and '<p data-testid="agent-draft">' .. mah.html_escape(draft.text) .. "</p>" or "<p>There is no such text.</p>", "Draft")
    end, { title = "Draft", menu = false })
end
