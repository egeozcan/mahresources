-- Fixture without a label and without an index page: its plugin home is the
-- generated one. Two listed pages and one documented shortcode, so the home shows
-- the Documentation section.
plugin = {
    name = "test-pages-lite",
    version = "1.0.0",
    description = "Fixture plugin without an index page",
}

function init()
    mah.page("one", function(ctx)
        return '<div data-testid="tpl-content"><h2>One section</h2></div>'
    end, { title = "One", description = "First lite page.", order = 1 })

    mah.page("two", function(ctx)
        return '<div data-testid="tpl-content"><h2>Two section</h2></div>'
    end, { title = "Two", description = "Second lite page.", order = 2 })

    mah.shortcode({
        name = "greet",
        label = "Greet",
        render = function(ctx) return "<span>hi</span>" end,
        description = "Renders a short greeting.",
        examples = { { title = "Basic", code = "[plugin:test-pages-lite:greet]" } },
    })
end
