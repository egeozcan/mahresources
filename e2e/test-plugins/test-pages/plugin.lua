-- Fixture for the structured plugin pages specs: listed pages with titles,
-- descriptions and order, an index page, context pages, a legacy mah.menu link
-- on an untitled page, and a shortcode so the plugin has generated docs.
-- Seven navigation entries: index, legacy, beta, alpha, reports,
-- reports/monthly and Documentation.
plugin = {
    name = "test-pages",
    label = "Test Pages",
    version = "1.0.0",
    description = "Fixture plugin with several structured pages",
}

local function body(title, extra)
    return '<div data-testid="tp-content"><h2>' .. title .. '</h2><p>' .. (extra or "") .. '</p></div>'
end

function init()
    mah.page("index", function(ctx)
        return body("About this plugin", "The plugin index page.")
    end, {
        title = "Overview",
        description = "The index page of the Test Pages fixture.",
        hide_sidebar = true,
    })

    mah.page("alpha", function(ctx)
        return body("Alpha section", 'Open the <a data-testid="tp-item-link" href="/plugins/test-pages/item?id=1">item detail</a>.')
    end, { title = "Alpha", description = "The first listed page.", order = 20 })

    -- The title carries markup-looking characters to prove they are escaped.
    mah.page("beta", function(ctx)
        return body("Beta section", "The second listed page.")
    end, { title = [[Beta Quote' "<b>]], description = "Sorts before Alpha.", order = 10 })

    mah.page("reports", function(ctx)
        return body("Reports section", "Reports index.")
    end, { title = "Reports", description = "A listed page with a listed child path.", order = 30 })

    mah.page("reports/monthly", function(ctx)
        return body("Monthly section", 'Open the <a data-testid="tp-detail-link" href="/plugins/test-pages/reports/monthly/detail">detail page</a>.')
    end, { title = "Monthly reports", description = "A listed page under a listed path.", order = 40 })

    -- Context pages: not listed, reached by link.
    mah.page("reports/monthly/detail", function(ctx)
        return body("Monthly detail section", "Hangs under reports/monthly by path prefix.")
    end, { title = "Monthly detail", menu = false, description = "A context page with a default parent." })

    mah.page("item", function(ctx)
        local id = (ctx.query or {}).id or "none"
        return body("Item section", "Item " .. mah.html_escape(tostring(id)))
    end, { title = "Item detail", menu = false, parent = "alpha" })

    -- A page with no options, listed through the legacy mah.menu call.
    mah.page("legacy", function(ctx)
        return body("Legacy section", "Listed by mah.menu only.")
    end)
    mah.menu("Legacy", "legacy")

    -- A page that fails, for the handler-error state.
    mah.page("broken", function(ctx)
        error("fixture failure")
    end, { title = "Broken", menu = false })

    mah.shortcode({
        name = "hello",
        label = "Hello",
        render = function(ctx) return "<span>hello</span>" end,
        description = "Renders a greeting.",
        examples = { { title = "Basic", code = "[plugin:test-pages:hello]" } },
    })
end
