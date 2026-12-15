-- Example plugin for mahresources
-- Place plugin directories in the plugins/ folder (or your configured -plugin-path)
-- Note: query results are capped at 100 (default limit: 20)

plugin = {
    api_version = 1,
    -- Exactly what the live code below uses. The commented-out examples further
    -- down demonstrate mah.db, mah.http, mah.kv and mah.api; uncommenting one
    -- means adding its capability here too, which is the point — a plugin
    -- declares what it uses, not what it might one day use. get_setting and log
    -- need no capability.
    capabilities = { "hooks", "inject", "pages" },
    name = "example-plugin",
    label = "Example Plugin",
    version = "1.0.1",
    description = "Demonstrates the plugin API -- inject HTML, hook events, and use settings",
    settings = {
        { name = "greeting", type = "string", label = "Greeting Message", default = "Hello from Example Plugin!" },
        { name = "show_footer", type = "boolean", label = "Show Footer Banner", default = true },
    }
}

function init()
    -- Inject a small footer note on every page (controlled by settings)
    mah.inject("page_bottom", function(ctx)
        local show = mah.get_setting("show_footer")
        if show == false then return "" end
        local greeting = mah.get_setting("greeting") or "Powered by plugins"
        return '<div style="text-align:center;padding:4px;color:#767676;font-size:12px;">' .. mah.html_escape(greeting) .. '</div>'
    end)

    -- Log when a note is created
    mah.on("after_note_create", function(note)
        mah.log("info", "Note created: " .. (note.name or "unknown"))
    end)

    -- Log when a resource is uploaded
    mah.on("after_resource_create", function(resource)
        mah.log("info", "Resource created: " .. (resource.name or "unknown"))
    end)

    -- Example: fetch data from an external API (async, non-blocking)
    -- mah.http.get("https://api.example.com/status", function(resp)
    --     if resp.error then
    --         mah.log("error", "HTTP request failed: " .. resp.error)
    --         return
    --     end
    --     mah.log("info", "API status: " .. resp.status_code .. " body: " .. resp.body)
    -- end)

    -- Example: POST with custom headers
    -- mah.http.post("https://api.example.com/notify", '{"event":"init"}', {
    --     headers = { ["Content-Type"] = "application/json", ["Authorization"] = "Bearer token" },
    --     timeout = 15
    -- }, function(resp)
    --     if resp.error then
    --         mah.log("error", "Notification failed: " .. resp.error)
    --     end
    -- end)

    -- Register custom plugin pages. A page with a title is listed in the
    -- Plugins menu, in the page strip and on the plugin home; "order" sorts
    -- listed pages (lower first). Page output starts at h2, because the host
    -- renders the page title as the h1.
    mah.page("info", function(ctx)
        local greeting = mah.get_setting("greeting") or "Hello!"
        return "<p>" .. mah.html_escape(greeting) .. "</p><p>This page is rendered by Lua.</p>"
            .. '<p><a href="/plugins/example-plugin/item?id=1">Open item 1</a></p>'
    end, {
        title = "Plugin info",
        description = "A page that reads a plugin setting and links to a detail page.",
        order = 10,
    })

    mah.page("settings-preview", function(ctx)
        local greeting = mah.get_setting("greeting") or "Hello!"
        local footer = mah.get_setting("show_footer")
        return "<h2>Current settings</h2><ul><li>greeting: " .. mah.html_escape(tostring(greeting))
            .. "</li><li>show_footer: " .. mah.html_escape(tostring(footer)) .. "</li></ul>"
    end, {
        title = "Settings preview",
        description = "Shows the values of this plugin's settings.",
        order = 20,
    })

    -- A context page: menu = false keeps it out of navigation. It is reached by
    -- a link from another page (mah.menu paths cannot carry a query string), and
    -- "parent" gives it the Plugin info crumb and strip entry.
    mah.page("item", function(ctx)
        local id = (ctx.query or {}).id or "?"
        return "<p>Detail for item " .. mah.html_escape(tostring(id)) .. ".</p>"
    end, {
        title = "Item detail",
        menu = false,
        parent = "info",
    })

    -- =========================================================================
    -- Entity CRUD API Examples (mah.db.*)
    -- =========================================================================
    -- All write functions return (result, nil) on success or (nil, error_string)
    -- on failure. Always check for errors in production plugins.

    -- ---- Creating entities ----

    -- Create a tag
    -- local tag, err = mah.db.create_tag({ name = "auto-tagged" })
    -- if err then mah.log("error", "create_tag failed: " .. err) end

    -- Create a category (for groups / note types)
    -- local cat, err = mah.db.create_category({ name = "Automation" })

    -- Create a resource category
    -- local rcat, err = mah.db.create_resource_category({ name = "Generated" })

    -- Create a note type
    -- local ntype, err = mah.db.create_note_type({ name = "Plugin Log" })

    -- Create a group (owner_id is optional)
    -- local group, err = mah.db.create_group({
    --     name        = "Plugin Workspace",
    --     description = "Created by example-plugin",
    --     category_id = cat.id,   -- reference a category created above
    -- })

    -- Create a note (note_type_id is optional)
    -- local note, err = mah.db.create_note({
    --     name         = "Auto-generated note",
    --     description  = "Created during plugin init",
    --     note_type_id = ntype.id,
    -- })

    -- ---- Updating entities ----
    -- NOTE: updates replace ALL fields; omitted fields revert to defaults.

    -- Update a tag by ID (first arg = id, second arg = fields to set)
    -- local updated_tag, err = mah.db.update_tag(tag.id, { name = "renamed-tag" })

    -- Update a group
    -- local updated_group, err = mah.db.update_group(group.id, {
    --     description = "Updated description",
    -- })

    -- Update a note
    -- local updated_note, err = mah.db.update_note(note.id, {
    --     name = "Revised note title",
    -- })

    -- ---- Deleting entities ----

    -- Delete returns true on success or (nil, error_string) on failure
    -- local ok, err = mah.db.delete_tag(tag.id)
    -- local ok, err = mah.db.delete_note(note.id)
    -- local ok, err = mah.db.delete_group(group.id)
    -- local ok, err = mah.db.delete_resource(42)
    -- local ok, err = mah.db.delete_category(cat.id)
    -- local ok, err = mah.db.delete_resource_category(rcat.id)
    -- local ok, err = mah.db.delete_note_type(ntype.id)

    -- ---- Managing relationships ----

    -- Add/remove tags: mah.db.add_tags(entity_type, entity_id, {tag_id, ...})
    -- entity_type is "note", "resource", or "group"
    -- local ok, err = mah.db.add_tags("note", note.id, {tag.id})
    -- local ok, err = mah.db.remove_tags("note", note.id, {tag.id})

    -- Add/remove groups: mah.db.add_groups(entity_type, entity_id, {group_id, ...})
    -- entity_type is "note" or "resource"
    -- local ok, err = mah.db.add_groups("resource", 1, {group.id})
    -- local ok, err = mah.db.remove_groups("resource", 1, {group.id})

    -- Attach/detach resources to/from a note
    -- local ok, err = mah.db.add_resources_to_note(note.id, {1, 2, 3})
    -- local ok, err = mah.db.remove_resources_from_note(note.id, {3})

    -- ---- Group relations & relation types ----

    -- local rtype, err = mah.db.create_relation_type({ name = "depends-on" })
    -- local rel, err = mah.db.create_group_relation({
    --     from_group_id     = group.id,
    --     to_group_id       = 42,
    --     relation_type_id  = rtype.id,
    -- })
    -- local ok, err = mah.db.delete_group_relation(rel.id)
    -- local ok, err = mah.db.delete_relation_type(rtype.id)

    -- =========================================================================
    -- JSON API Endpoint Example (mah.api)
    -- =========================================================================
    -- Register a JSON API endpoint at /v1/plugins/example-plugin/status
    -- mah.api("GET", "status", function(ctx)
    --     local notes = mah.db.query_notes({ limit = 0 })
    --     local resources = mah.db.query_resources({ limit = 0 })
    --     ctx.json({
    --         plugin = "example-plugin",
    --         notes = #notes,
    --         resources = #resources,
    --         greeting = mah.get_setting("greeting")
    --     })
    -- end)

    -- POST endpoint with custom status and body parsing
    -- mah.api("POST", "webhook", function(ctx)
    --     local payload = mah.json.decode(ctx.body)
    --     mah.kv.set("last_webhook", payload)
    --     mah.log("info", "Webhook received", payload)
    --     ctx.status(201)
    --     ctx.json({ received = true })
    -- end, { timeout = 60 })
end
