//go:build postgres && json1 && fts5

package application_context

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// noteAppGroupMoverPlugin moves group movedID under targetID (before_group_create)
// and group alsoMovedID under targetID (after_note_create) through mah.db: a
// plugin that re-parents a group from the hooks a note app's creation fires.
// Each move takes the group tree lock exclusively.
func noteAppGroupMoverPlugin(movedID, alsoMovedID, targetID uint) string {
	return fmt.Sprintf(`plugin = { name = "mover", version = "1.0", description = "moves groups from note app hooks" }
function init()
    mah.on("before_group_create", function(data)
        pcall(function() mah.db.update_group(%d, { name = "moved-before-group-create", owner_id = %d }) end)
        return data
    end)
    mah.on("after_note_create", function(data)
        pcall(function() mah.db.update_group(%d, { name = "moved-after-note-create", owner_id = %d }) end)
        return data
    end)
end
`, movedID, targetID, alsoMovedID, targetID)
}

// Creating a note app with an owner places the note, which takes the group
// tree lock in shared mode (#226). The hooks the creation fires (the note's
// after_note_create, the dedicated group's before_group_create) used to run
// while that lock was held, so a hook that moves a group waited on its own
// caller's lock: the move gave up after groupTreeLockWait with ErrGroupTreeBusy
// (a delete or merge would wait out the hook's timeout), and the creation took
// that long. Now the creation takes the lock last, after every hook that runs
// inside it, and after-hooks wait for the commit: both moves land, at once.
func TestNoteAppCreateHooksCanMoveGroups_Postgres(t *testing.T) {
	previous := groupTreeLockWait
	groupTreeLockWait = 3 * time.Second
	t.Cleanup(func() { groupTreeLockWait = previous })

	// A fresh database: the groups get ids 1 to 4, which the plugin names.
	ids := map[string]uint{"owner": 1, "target": 2, "moved": 3, "also-moved": 4}
	ctx := newPostgresPluginContext(t, map[string]string{"mover": noteAppGroupMoverPlugin(ids["moved"], ids["also-moved"], ids["target"])})
	migrateNoteAppTables(t, ctx.db)
	for _, name := range []string{"owner", "target", "moved", "also-moved"} {
		g := naGroup(t, ctx, name, nil)
		require.Equal(t, ids[name], g.ID, "group %s", name)
	}

	grants := []byte(`[{"name": "rsvps", "kind": "collection", "label": "RSVPs", "config": {
		"groupId": "new", "titleField": "name", "permissions": ["list", "create"],
		"fields": [{"name": "name", "type": "string", "required": true, "maxLength": 80}], "maxEntries": 5}}]`)
	start := time.Now()
	res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", OwnerID: ids["owner"], Grants: grants})
	elapsed := time.Since(start)
	require.Nil(t, refusal)
	require.NotNil(t, res)

	require.Less(t, elapsed, groupTreeLockWait, "the creation waited on a hook that waited on the creation's own tree lock")
	for _, name := range []string{"moved", "also-moved"} {
		var g models.Group
		require.NoError(t, ctx.db.First(&g, ids[name]).Error)
		require.NotNil(t, g.OwnerId, "group %s was not moved by its hook", name)
		require.Equal(t, ids["target"], *g.OwnerId, "group %s", name)
	}
	var note models.Note
	require.NoError(t, ctx.db.First(&note, res.NoteID).Error)
	require.NotNil(t, note.OwnerId)
	require.Equal(t, ids["owner"], *note.OwnerId)
}
