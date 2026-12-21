package plugin_system

import (
	"encoding/json"
	"strings"
	"testing"
)

func enableInlineOptionGroupPlugin(t *testing.T, name, src string) (*PluginManager, error) {
	t.Helper()
	dir := t.TempDir()
	writePlugin(t, dir, name, src)
	pm, err := NewPluginManager(dir)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { pm.Close() })
	if err := pm.EnablePlugin(name); err != nil {
		return nil, err
	}
	return pm, nil
}

func TestActionSelectOptionLabelsAndGroups(t *testing.T) {
	t.Run("valid labels and groups load and serialize", func(t *testing.T) {
		pm, err := enableInlineOptionGroupPlugin(t, "opt-groups", `
plugin = { name = "opt-groups", version = "1.0.0", api_version = 1, capabilities = {"actions"} }
function init()
	mah.action({
		id = "pick",
		label = "Pick",
		entity = "resource",
		params = {
			{
				name = "model",
				type = "select",
				label = "Model",
				default = "a",
				options = {"a", "b", "c"},
				option_labels = { a = "Alpha", b = "Beta", c = "Gamma" },
				option_groups = {
					{ label = "Primary", options = {"a", "b"} },
					{ label = "Other", options = {"c"} },
				},
			},
		},
		handler = function() return { success = true } end,
	})
end
`)
		if err != nil {
			t.Fatalf("EnablePlugin failed: %v", err)
		}
		actions := pm.GetActions("resource", nil)
		if len(actions) != 1 {
			t.Fatalf("got %d actions, want 1", len(actions))
		}
		p := actions[0].Params[0]
		if p.OptionLabels["a"] != "Alpha" || p.OptionLabels["c"] != "Gamma" {
			t.Fatalf("unexpected OptionLabels: %v", p.OptionLabels)
		}
		if len(p.OptionGroups) != 2 || p.OptionGroups[0].Label != "Primary" || len(p.OptionGroups[0].Options) != 2 {
			t.Fatalf("unexpected OptionGroups: %+v", p.OptionGroups)
		}
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if !strings.Contains(s, `"option_labels":{"a":"Alpha"`) || !strings.Contains(s, `"option_groups":[{"label":"Primary"`) {
			t.Fatalf("unexpected JSON: %s", s)
		}
	})

	for _, tc := range []struct {
		name, paramSrc, wantErr string
	}{
		{
			name:     "unknown option in option_labels",
			paramSrc: `{ name = "m", type = "select", label = "M", options = {"a"}, option_labels = { z = "Zed" } }`,
			wantErr:  "not in options",
		},
		{
			name:     "unknown option in option_groups",
			paramSrc: `{ name = "m", type = "select", label = "M", options = {"a"}, option_groups = { { label = "G", options = {"a", "z"} } } }`,
			wantErr:  "not in options",
		},
		{
			name:     "duplicate option across option_groups",
			paramSrc: `{ name = "m", type = "select", label = "M", options = {"a", "b"}, option_groups = { { label = "G1", options = {"a"} }, { label = "G2", options = {"a", "b"} } } }`,
			wantErr:  "more than once",
		},
		{
			name:     "missing option from option_groups",
			paramSrc: `{ name = "m", type = "select", label = "M", options = {"a", "b"}, option_groups = { { label = "G1", options = {"a"} } } }`,
			wantErr:  "missing from option_groups",
		},
		{
			name:     "option_labels on non-select param",
			paramSrc: `{ name = "m", type = "text", label = "M", option_labels = { a = "Alpha" } }`,
			wantErr:  "only valid on 'select'",
		},
		{
			name:     "option_groups on non-select param",
			paramSrc: `{ name = "m", type = "text", label = "M", option_groups = { { label = "G", options = {"a"} } } }`,
			wantErr:  "only valid on 'select'",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := enableInlineOptionGroupPlugin(t, "bad-opts", `
plugin = { name = "bad-opts", version = "1.0.0", api_version = 1, capabilities = {"actions"} }
function init()
	mah.action({
		id = "pick",
		label = "Pick",
		entity = "resource",
		params = { `+tc.paramSrc+` },
		handler = function() return { success = true } end,
	})
end
`)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}
