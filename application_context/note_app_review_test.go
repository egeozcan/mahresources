package application_context

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// hookCountPlugin reports how many times after_note_create fired.
const hookCountPlugin = `plugin = { name = "hookcount", version = "1.0", description = "counts after_note_create" }
local fired = 0
function init()
    mah.on("after_note_create", function(data)
        fired = fired + 1
        return data
    end)
    mah.inject("page_top", function(ctx) return tostring(fired) end)
end
`

// CreateNoteApp without a noteId creates the note first. CreateOrUpdateNote logs
// and fires after_note_create as soon as its own transaction commits, so a
// refusal found later rolls back a note whose hook already ran. The refusals
// that can be known up front (grants, lint) must come before the note exists.
func TestNoteAppOwner_CreateRefusalsLeaveNoNote(t *testing.T) {
	ctx := newTwoPluginContext(t, map[string]string{"hookcount": hookCountPlugin})
	group := naGroup(t, ctx, "g", nil)
	require.Equal(t, "0", runSlot(ctx, "page_top"))
	var notes0, logs0 int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Count(&notes0).Error)
	require.NoError(t, ctx.db.Model(&models.LogEntry{}).Where("entity_type = ? AND action = ?", "note", models.LogActionCreate).Count(&logs0).Error)

	badGrant := AppGrant{Name: "rsvp", Kind: AppKindCollection, Label: "RSVP", Collection: &AppCollectionConfig{
		GroupID: group.ID, TitleField: "missing", Permissions: []string{AppPermList, AppPermCreate},
		ListScope: AppScopeOwn, EditScope: AppScopeOwn, MaxEntries: 5,
		Fields: []AppField{{Name: "name", Type: AppFieldString, MaxLength: naIntPtr(10)}}}}
	grantsJSON, err := json.Marshal([]AppGrant{badGrant})
	require.NoError(t, err)

	for name, in := range map[string]CreateNoteAppInput{
		"an invalid grant": {Title: "T", HTML: "<p>ok</p>", Grants: grantsJSON},
		"a lint error":     {Title: "T", HTML: "<input id=x>"},
	} {
		res, e := ctx.CreateNoteApp(in)
		require.Nil(t, res, name)
		require.NotNil(t, e, name)
		require.Contains(t, []int{http.StatusUnprocessableEntity, http.StatusBadRequest}, e.Status, name)
	}

	var notes1, logs1 int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Count(&notes1).Error)
	require.NoError(t, ctx.db.Model(&models.LogEntry{}).Where("entity_type = ? AND action = ?", "note", models.LogActionCreate).Count(&logs1).Error)
	require.Equal(t, notes0, notes1, "no note row was created")
	require.Equal(t, logs0, logs1, "no create audit entry for a note that never existed")
	require.Equal(t, "0", runSlot(ctx, "page_top"), "after_note_create never fired for a note that never existed")
}
