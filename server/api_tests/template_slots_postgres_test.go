//go:build postgres

package api_tests

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

func TestEveryTemplateSlotRoundTripsPostgres(t *testing.T) {
	everyTemplateSlotRoundTrips(t, SetupPostgresTestEnv(t))
}

// A table from before a slot existed gains its columns at the next start, and
// the rows in it keep their values and read the new slots as empty.
func TestTemplateSlotColumnsAreAddedToAnOldTablePostgres(t *testing.T) {
	db := pgContainer.CreateTestDB(t)
	added := []string{
		"custom_detail_body", "custom_related_entities", "custom_sidebar_footer", "custom_card_footer", "custom_calendar_entry",
		"custom_list_empty", "custom_form_guide", "custom_cell_header", "custom_share_header", "custom_share_footer",
	}
	for kind, table := range map[string]struct {
		name  string
		model any
	}{
		models.TemplateCarrierCategory:         {"categories", &models.Category{}},
		models.TemplateCarrierResourceCategory: {"resource_categories", &models.ResourceCategory{}},
		models.TemplateCarrierNoteType:         {"note_types", &models.NoteType{}},
	} {
		require.NoError(t, db.AutoMigrate(table.model), kind)
		models.ApplyTemplateSnapshot(kind, table.model, models.TemplateSnapshot{"CustomHeader": "kept"})
		require.NoError(t, db.Create(table.model).Error, kind)
		dropped := 0
		for _, base := range added {
			for _, column := range []string{base, base + "_css"} {
				if db.Migrator().HasColumn(table.model, column) {
					require.NoError(t, db.Migrator().DropColumn(table.model, column), "%s %s", kind, column)
					dropped++
				}
			}
		}
		require.GreaterOrEqual(t, dropped, 12, kind)

		require.NoError(t, db.AutoMigrate(table.model), kind)
		row := map[string]any{}
		require.NoError(t, db.Table(table.name).Take(&row).Error)
		require.Equal(t, "kept", row["custom_header"], kind)
		found := 0
		for column := range row {
			for _, base := range added {
				if strings.TrimSuffix(column, "_css") == base {
					found++
				}
			}
		}
		require.Equal(t, dropped, found, "%s: columns missing after AutoMigrate", kind)
		// NULL in the new columns must load as an empty slot.
		require.NoError(t, db.First(table.model).Error)
	}
}
