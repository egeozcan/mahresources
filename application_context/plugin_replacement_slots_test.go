package application_context

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPluginDBAdapter_ReplacementSlots(t *testing.T) {
	a := &pluginDBAdapter{ctx: createTestContext(t)}
	for _, tc := range []struct {
		kind          string
		create        func(map[string]any) (map[string]any, error)
		update, patch func(uint, map[string]any) (map[string]any, error)
	}{
		{"category", a.CreateCategory, a.UpdateCategory, a.PatchCategory},
		{"note_type", a.CreateNoteType, a.UpdateNoteType, a.PatchNoteType},
		{"resource_category", a.CreateResourceCategory, a.UpdateResourceCategory, a.PatchResourceCategory},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			keys := []string{"custom_detail_title", "custom_detail_description", "custom_card_title", "custom_card_description"}
			if tc.kind == "resource_category" {
				keys = append(keys, "custom_card_preview", "custom_detail_preview")
			}
			fields := map[string]any{"name": tc.kind}
			for _, key := range keys {
				fields[key] = "<em>" + key + "</em>"
				fields[key+"_css"] = "." + key + "{}"
			}
			created, err := tc.create(fields)
			require.NoError(t, err)
			require.Subset(t, created, fields)
			id := uint(created["id"].(float64))

			for _, key := range keys {
				fields[key] = "update " + key
				fields[key+"_css"] = ".update-" + key + "{}"
			}
			updated, err := tc.update(id, fields)
			require.NoError(t, err)
			require.Subset(t, updated, fields)

			patched, err := tc.patch(id, map[string]any{"custom_detail_title": ""})
			require.NoError(t, err)
			fields["custom_detail_title"] = ""
			require.Subset(t, patched, fields)
		})
	}
}
