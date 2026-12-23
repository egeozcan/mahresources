package application_context

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

// TestPluginDBAdapter_EveryTemplateSlot writes a different value to every
// tracked Custom* field through the plugin API and reads all of them back, so a
// key that is missing, misspelled or wired to another slot fails.
func TestPluginDBAdapter_EveryTemplateSlot(t *testing.T) {
	ctx := createTestContext(t)
	a := &pluginDBAdapter{ctx: ctx}
	for _, tc := range []struct {
		kind          string
		create        func(map[string]any) (map[string]any, error)
		update, patch func(uint, map[string]any) (map[string]any, error)
	}{
		{models.TemplateCarrierCategory, a.CreateCategory, a.UpdateCategory, a.PatchCategory},
		{models.TemplateCarrierNoteType, a.CreateNoteType, a.UpdateNoteType, a.PatchNoteType},
		{models.TemplateCarrierResourceCategory, a.CreateResourceCategory, a.UpdateResourceCategory, a.PatchResourceCategory},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			// GORM's column names are the plugin API's keys.
			keys := []string{}
			for _, f := range models.TemplateFields(tc.kind) {
				if strings.HasPrefix(f.Name, "Custom") {
					keys = append(keys, ctx.db.NamingStrategy.ColumnName("", f.Name))
				}
			}
			values := func(prefix string) map[string]any {
				out := map[string]any{"name": "slots " + tc.kind}
				for _, key := range keys {
					out[key] = prefix + " " + key
				}
				return out
			}
			check := func(step string, got, want map[string]any) {
				t.Helper()
				for key, value := range want {
					require.Equal(t, value, got[key], "%s: %s", step, key)
				}
			}
			want := values("created")
			created, err := tc.create(want)
			require.NoError(t, err)
			check("create", created, want)
			id := uint(created["id"].(float64))

			want = values("updated")
			updated, err := tc.update(id, want)
			require.NoError(t, err)
			check("update", updated, want)

			for _, key := range keys {
				patched, err := tc.patch(id, map[string]any{key: "patched " + key})
				require.NoError(t, err)
				want[key] = "patched " + key
				check("patch "+key, patched, want)
			}
		})
	}
}
