package plugin_system

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahresources/auth"
)

func setupMetaEditorPlugin(t *testing.T, name, luaCode string) *PluginManager {
	t.Helper()
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, name)
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatalf("mkdir plugin dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.lua"), []byte(luaCode), 0o644); err != nil {
		t.Fatalf("write plugin.lua: %v", err)
	}
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("NewPluginManager: %v", err)
	}
	t.Cleanup(pm.Close)
	if err := pm.EnablePlugin(name); err != nil {
		t.Fatalf("EnablePlugin(%q): %v", name, err)
	}
	return pm
}

func TestMetaEditorRegistrationAndRender(t *testing.T) {
	pm := setupMetaEditorPlugin(t, "test-editors", `
plugin = {
    api_version = 1,
    name = "test-editors",
    version = "1.0",
    capabilities = { "render" },
}
function init()
    mah.meta_editor({
        type = "color-swatch",
        label = "Color Swatch",
        description = "Pick a hex color",
        priority = 25,
        match = {
            paths = { "color", "*.color" },
            path_regex = "(?i)(?:^|\\.)color$",
            entity_types = { "resource", "note", "group" },
            category_ids = { 2, 5 },
            schema_types = { "string" },
            schema_formats = { "color" },
            object_keys = { "hex" },
            value_types = { "string", "null" },
        },
        ui = {
            layout = "card",
            hide_label = true,
            hide_description = false,
            allow_raw_toggle = true,
            accent_color = "#b45309",
            min_height = "96px",
        },
        scripts = { "js/swatch.js" },
        styles = { "css/swatch.css" },
        render = function(ctx)
            local ro = ctx.read_only and "ro" or "rw"
            local conc = ctx.concrete and "concrete" or "advisory"
            return string.format(
                '<div data-val="%s" data-path="%s" data-eid="%d" data-cid="%d" data-mode="%s" data-ro="%s" data-conc="%s" data-fid="%s"></div>',
                mah.html_escape(tostring(ctx.value or "")),
                mah.html_escape(ctx.field_path or ""),
                ctx.entity_id or 0,
                ctx.category_id or 0,
                mah.html_escape(ctx.mode or ""),
                ro,
                conc,
                mah.html_escape(ctx.field_id or "")
            )
        end,
    })

    mah.meta_editor({
        type = "dynamic-ui",
        label = "Dynamic UI",
        render = function(ctx)
            return {
                html = '<span>dynamic</span>',
                ui = {
                    layout = "full",
                    hide_label = true,
                    accent_color = "#0f766e",
                    min_height = "8rem",
                },
            }
        end,
    })
end
`)

	editors := pm.GetMetaEditors()
	if len(editors) != 2 {
		t.Fatalf("expected 2 registered meta editors, got %d", len(editors))
	}
	if editors[0].TypeName != "plugin:test-editors:color-swatch" || editors[1].TypeName != "plugin:test-editors:dynamic-ui" {
		t.Fatalf("unexpected sorted order: %q, %q", editors[0].TypeName, editors[1].TypeName)
	}

	me := editors[0]
	if me.EditorName != "color-swatch" || me.Priority != 25 || me.UI.Layout != "card" || !me.UI.HideLabel || !me.UI.AllowRawToggle || me.UI.AccentColor != "#b45309" || me.UI.MinHeight != "96px" {
		t.Fatalf("unexpected meta editor fields: %+v", me)
	}
	if len(me.Scripts) != 1 || me.Scripts[0] != "/plugins/test-editors/public/js/swatch.js" {
		t.Fatalf("unexpected scripts: %+v", me.Scripts)
	}
	if len(me.Styles) != 1 || me.Styles[0] != "/plugins/test-editors/public/css/swatch.css" {
		t.Fatalf("unexpected styles: %+v", me.Styles)
	}

	// Verify AuthoringSnapshot includes MetaEditors sorted.
	snap := pm.AuthoringSnapshot()
	if len(snap.MetaEditors) != 2 || snap.MetaEditors[0] != "plugin:test-editors:color-swatch" {
		t.Fatalf("unexpected snapshot.MetaEditors: %+v", snap.MetaEditors)
	}

	// Render as writer (admin principal).
	adminCtx := auth.WithPrincipal(context.Background(), &auth.Principal{Role: "admin", UserID: 1})
	res, err := pm.RenderMetaEditor(adminCtx, "test-editors", "plugin:test-editors:color-swatch", MetaEditorRenderContext{
		Value:      "#ff0000",
		FieldPath:  "theme.color",
		FieldLabel: "Theme Color",
		Required:   true,
		Concrete:   true,
		EntityType: "group",
		EntityID:   42,
		CategoryID: 5,
		Mode:       "schema",
		FieldID:    "field-theme_2ecolor",
	})
	if err != nil {
		t.Fatalf("RenderMetaEditor: %v", err)
	}
	for _, want := range []string{`data-val="#ff0000"`, `data-path="theme.color"`, `data-eid="42"`, `data-cid="5"`, `data-mode="schema"`, `data-ro="rw"`, `data-conc="concrete"`, `data-fid="field-theme_2ecolor"`} {
		if !strings.Contains(res.HTML, want) {
			t.Errorf("rendered HTML missing %s: %s", want, res.HTML)
		}
	}
	if len(res.Scripts) != 1 || len(res.Styles) != 1 {
		t.Fatalf("expected scripts and styles on render result, got %+v", res)
	}

	// Render as guest (read_only=true).
	guestCtx := auth.WithPrincipal(context.Background(), &auth.Principal{Role: "guest", UserID: 9})
	resGuest, err := pm.RenderMetaEditor(guestCtx, "test-editors", "plugin:test-editors:color-swatch", MetaEditorRenderContext{
		Value: "#00ff00",
	})
	if err != nil {
		t.Fatalf("RenderMetaEditor as guest: %v", err)
	}
	if !strings.Contains(resGuest.HTML, `data-ro="ro"`) {
		t.Errorf("expected guest render to receive read_only=true, got: %s", resGuest.HTML)
	}

	// Render table return with dynamic UI override.
	dynRes, err := pm.RenderMetaEditor(context.Background(), "test-editors", "plugin:test-editors:dynamic-ui", MetaEditorRenderContext{})
	if err != nil {
		t.Fatalf("RenderMetaEditor dynamic-ui: %v", err)
	}
	if dynRes.HTML != "<span>dynamic</span>" || dynRes.UI.Layout != "full" || !dynRes.UI.HideLabel || dynRes.UI.AccentColor != "#0f766e" || dynRes.UI.MinHeight != "8rem" || !dynRes.UI.AllowRawToggle {
		t.Fatalf("unexpected dynamic render result: %+v", dynRes)
	}

	// Missing editor returns ErrMetaEditorNotFound.
	_, err = pm.RenderMetaEditor(context.Background(), "test-editors", "plugin:test-editors:missing", MetaEditorRenderContext{})
	if !errors.Is(err, ErrMetaEditorNotFound) {
		t.Fatalf("expected ErrMetaEditorNotFound, got %v", err)
	}

	// Disable tears down registrations cleanly.
	if err := pm.DisablePlugin("test-editors"); err != nil {
		t.Fatalf("DisablePlugin: %v", err)
	}
	if len(pm.GetMetaEditors()) != 0 {
		t.Fatalf("expected 0 meta editors after disable, got %d", len(pm.GetMetaEditors()))
	}
}

func TestMetaEditorRegistrationValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "invalid type name",
			body: `mah.meta_editor({ type = "Bad_Name", label = "X", render = function() return "" end })`,
			want: "invalid type name",
		},
		{
			name: "empty label",
			body: `mah.meta_editor({ type = "ok", label = "   ", render = function() return "" end })`,
			want: "must not be empty",
		},
		{
			name: "missing render",
			body: `mah.meta_editor({ type = "ok", label = "OK" })`,
			want: "missing required field 'render'",
		},
		{
			name: "duplicate type",
			body: `mah.meta_editor({ type = "dup", label = "A", render = function() return "" end })
mah.meta_editor({ type = "dup", label = "B", render = function() return "" end })`,
			want: "duplicate meta editor",
		},
		{
			name: "fractional priority",
			body: `mah.meta_editor({ type = "ok", label = "OK", priority = 1.5, render = function() return "" end })`,
			want: "finite integer",
		},
		{
			name: "out of range priority",
			body: `mah.meta_editor({ type = "ok", label = "OK", priority = 5000, render = function() return "" end })`,
			want: "between -1000 and 1000",
		},
		{
			name: "script path traversal",
			body: `mah.meta_editor({ type = "ok", label = "OK", scripts = { "../evil.js" }, render = function() return "" end })`,
			want: "invalid scripts entry",
		},
		{
			name: "remote script url",
			body: `mah.meta_editor({ type = "ok", label = "OK", scripts = { "https://evil.example/x.js" }, render = function() return "" end })`,
			want: "invalid scripts entry",
		},
		{
			name: "style wrong extension",
			body: `mah.meta_editor({ type = "ok", label = "OK", styles = { "evil.js" }, render = function() return "" end })`,
			want: "invalid styles entry",
		},
		{
			name: "bad layout",
			body: `mah.meta_editor({ type = "ok", label = "OK", ui = { layout = "modal" }, render = function() return "" end })`,
			want: "invalid ui.layout",
		},
		{
			name: "bad accent color",
			body: `mah.meta_editor({ type = "ok", label = "OK", ui = { accent_color = "red; background:url(x)" }, render = function() return "" end })`,
			want: "invalid ui.accent_color",
		},
		{
			name: "min_height too large",
			body: `mah.meta_editor({ type = "ok", label = "OK", ui = { min_height = "900px" }, render = function() return "" end })`,
			want: "px value must be <= 600",
		},
		{
			name: "non-portable mid-pattern (?i)",
			body: `mah.meta_editor({ type = "ok", label = "OK", match = { path_regex = "foo(?i)bar" }, render = function() return "" end })`,
			want: "unsupported group syntax",
		},
		{
			name: "non-portable (?m)",
			body: `mah.meta_editor({ type = "ok", label = "OK", match = { path_regex = "(?m)^foo$" }, render = function() return "" end })`,
			want: "unsupported group syntax",
		},
		{
			name: "non-portable Go named capture",
			body: `mah.meta_editor({ type = "ok", label = "OK", match = { path_regex = "(?P<k>foo)" }, render = function() return "" end })`,
			want: "unsupported group syntax",
		},
		{
			name: "non-portable POSIX class",
			body: `mah.meta_editor({ type = "ok", label = "OK", match = { path_regex = "[[:alpha:]]+" }, render = function() return "" end })`,
			want: "POSIX character classes",
		},
		{
			name: "non-portable \\A anchor",
			body: `mah.meta_editor({ type = "ok", label = "OK", match = { path_regex = "\\Afoo" }, render = function() return "" end })`,
			want: "anchor \\A is not supported",
		},
		{
			name: "invalid entity type",
			body: `mah.meta_editor({ type = "ok", label = "OK", match = { entity_types = { "tag" } }, render = function() return "" end })`,
			want: "unsupported value",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pdir := filepath.Join(dir, "bad")
			if err := os.MkdirAll(pdir, 0o755); err != nil {
				t.Fatal(err)
			}
			src := "plugin = { api_version = 1, name = \"bad\", version = \"1.0\", capabilities = { \"render\" } }\nfunction init()\n" + tc.body + "\nend\n"
			if err := os.WriteFile(filepath.Join(pdir, "plugin.lua"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			pm, err := NewPluginManager(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer pm.Close()
			err = pm.EnablePlugin("bad")
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestMetaEditorInvalidDynamicUIRejected(t *testing.T) {
	pm := setupMetaEditorPlugin(t, "dyn-bad", `
plugin = { api_version = 1, name = "dyn-bad", version = "1.0", capabilities = { "render" } }
function init()
    mah.meta_editor({
        type = "bad",
        label = "Bad",
        render = function(ctx)
            return { html = "<div>ok</div>", ui = { accent_color = "javascript:alert(1)" } }
        end,
    })
end
`)
	_, err := pm.RenderMetaEditor(context.Background(), "dyn-bad", "plugin:dyn-bad:bad", MetaEditorRenderContext{})
	if err == nil || !strings.Contains(err.Error(), "invalid dynamic ui override") {
		t.Fatalf("expected invalid dynamic ui override error, got %v", err)
	}
}
