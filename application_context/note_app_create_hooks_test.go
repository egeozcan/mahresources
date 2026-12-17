package application_context

import (
	"fmt"
	"net/http"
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

// noteAppMoverGroupIDs are the ids a fresh database gives the groups
// testNoteAppCreateHooksCanMoveGroups creates, which the plugin names.
var noteAppMoverGroupIDs = map[string]uint{"owner": 1, "target": 2, "moved": 3, "also-moved": 4}

func noteAppMoverPluginSources() map[string]string {
	ids := noteAppMoverGroupIDs
	return map[string]string{"mover": noteAppGroupMoverPlugin(ids["moved"], ids["also-moved"], ids["target"])}
}

// testNoteAppCreateHooksCanMoveGroups: the hooks a note app's creation fires
// (the dedicated group's before_group_create while its transaction is open,
// the note's after_note_create) can move groups through mah.db, at once.
// Before, the hook's write went through a second connection: on PostgreSQL it
// waited on the group tree lock the note's placement had taken (#226) until
// groupTreeLockWait ran out (a delete or merge would wait out the hook's
// timeout), and on SQLite on the transaction's writer lock until busy_timeout.
// Now a hook's writes join the creation's transaction, as in a plugin's
// mah.db.transaction, and after-hooks run once it commits.
func testNoteAppCreateHooksCanMoveGroups(t *testing.T, ctx *MahresourcesContext) {
	previous := groupTreeLockWait
	groupTreeLockWait = 3 * time.Second
	t.Cleanup(func() { groupTreeLockWait = previous })
	ids := noteAppMoverGroupIDs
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

func TestNoteAppCreateHooksCanMoveGroups(t *testing.T) {
	testNoteAppCreateHooksCanMoveGroups(t, newTwoPluginContext(t, noteAppMoverPluginSources()))
}

// noteAppRowRemoverPlugin deletes, from before_group_create, every note named
// "Carrier" and every group, note type and tag named "doomed" through mah.db,
// inside the creation's transaction. It finds them by name, so it needs no fresh-database ids, and it
// counts what it deleted (page_top) so a test can tell the hook really ran.
const noteAppRowRemoverPlugin = `plugin = { name = "remover", version = "1.0", description = "deletes the carrier note or a granted group from before_group_create" }
local deleted = 0
function init()
    mah.on("before_group_create", function(data)
        for _, n in ipairs(mah.db.query_notes({ name = "Carrier" }) or {}) do
            local ok = mah.db.delete_note(n.id)
            if ok then deleted = deleted + 1 end
        end
        for _, g in ipairs(mah.db.query_groups({ name = "doomed" }) or {}) do
            local ok = mah.db.delete_group(g.id)
            if ok then deleted = deleted + 1 end
        end
        for _, nt in ipairs(mah.db.list_note_types({ name = "doomed" }) or {}) do
            local ok = mah.db.delete_note_type(nt.id)
            if ok then deleted = deleted + 1 end
        end
        for _, tg in ipairs(mah.db.list_tags({ name = "doomed" }) or {}) do
            local ok = mah.db.delete_tag(tg.id)
            if ok then deleted = deleted + 1 end
        end
        return data
    end)
    mah.inject("page_top", function(ctx) return tostring(deleted) end)
end
`

func noteAppRowRemoverPluginSources() map[string]string {
	return map[string]string{"remover": noteAppRowRemoverPlugin}
}

// noteAppTestCollectionGrant is one collection grant's JSON, naming groupID
// (a number, or "new" for a dedicated group).
func noteAppTestCollectionGrant(name, groupID string) string {
	return fmt.Sprintf(`{"name": %q, "kind": "collection", "label": %q, "config": {
		"groupId": %s, "titleField": "name", "permissions": ["list", "create"],
		"fields": [{"name": "name", "type": "string", "required": true, "maxLength": 80}], "maxEntries": 5}}`, name, name, groupID)
}

// testNoteAppCreateRefusesRowsAHookRemoved (R2-1, R3-1): a before_group_create
// hook runs inside the creation's transaction, and its mah.db writes with it.
// When the hook deletes the carrier note (and its app block with it), a group
// an existing-group grant names, a query grant's scope group, or a collection
// grant's note type or tag, the creation must refuse with 409 and commit
// nothing. Before noteAppCreatedRowsGone it went on to write grants for a block
// (or group) that no longer existed, committed and reported success.
func testNoteAppCreateRefusesRowsAHookRemoved(t *testing.T, newCtx func(t *testing.T) *MahresourcesContext) {
	type counts struct{ notes, blocks, grants, groups int64 }
	count := func(t *testing.T, ctx *MahresourcesContext) counts {
		t.Helper()
		var c counts
		require.NoError(t, ctx.db.Model(&models.Note{}).Count(&c.notes).Error)
		require.NoError(t, ctx.db.Model(&models.NoteBlock{}).Count(&c.blocks).Error)
		require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Count(&c.grants).Error)
		require.NoError(t, ctx.db.Model(&models.Group{}).Count(&c.groups).Error)
		return c
	}

	t.Run("the carrier note", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		before := count(t, ctx)

		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Carrier", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the carrier note")
		require.Nil(t, res, "the creation reported success for a note its hook deleted")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusConflict, refusal.Status, "refusal: %v", refusal)

		require.Equal(t, before, count(t, ctx), "a note, block, grant or dedicated group survived the refusal")
	})

	t.Run("a group an existing-group grant names", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		doomed := naGroup(t, ctx, "doomed", nil)
		before := count(t, ctx)

		// The "new" grant's dedicated group is what fires before_group_create.
		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "," +
			noteAppTestCollectionGrant("existing", fmt.Sprint(doomed.ID)) + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Keeper", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the granted group")
		require.Nil(t, res, "the creation reported success with a grant naming a group its hook deleted")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusConflict, refusal.Status, "refusal: %v", refusal)

		require.Equal(t, before, count(t, ctx), "a note, block, grant or dedicated group survived the refusal")
		var g models.Group
		require.NoError(t, ctx.db.First(&g, doomed.ID).Error, "the hook's delete of the granted group was not rolled back")
	})

	t.Run("a query grant's scope group", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		doomed := naGroup(t, ctx, "doomed", nil)
		before := count(t, ctx)

		query := fmt.Sprintf(`{"name": "scoped", "kind": "query", "label": "Scoped", "config": {
			"mrql": "type = note", "fields": ["id", "name"], "scopeGroupId": %d, "limit": 10}}`, doomed.ID)
		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "," + query + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Keeper", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the scope group")
		require.Nil(t, res, "the creation reported success with a query grant scoped to a group its hook deleted")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusConflict, refusal.Status, "refusal: %v", refusal)
		require.Contains(t, refusal.Err, "the group of grant \"scoped\"")

		require.Equal(t, before, count(t, ctx), "a note, block, grant or dedicated group survived the refusal")
		var g models.Group
		require.NoError(t, ctx.db.First(&g, doomed.ID).Error, "the hook's delete of the scope group was not rolled back")
	})

	t.Run("a collection grant's note type", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		kept := naGroup(t, ctx, "kept", nil)
		nt := &models.NoteType{Name: "doomed"}
		require.NoError(t, ctx.db.Create(nt).Error)
		before := count(t, ctx)

		typed := fmt.Sprintf(`{"name": "typed", "kind": "collection", "label": "Typed", "config": {
			"groupId": %d, "noteTypeId": %d, "titleField": "name", "permissions": ["list", "create"],
			"fields": [{"name": "name", "type": "string", "required": true, "maxLength": 80}], "maxEntries": 5}}`, kept.ID, nt.ID)
		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "," + typed + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Keeper", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the note type")
		require.Nil(t, res, "the creation reported success with a grant naming a note type its hook deleted")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusConflict, refusal.Status, "refusal: %v", refusal)
		require.Contains(t, refusal.Err, "the note type of grant \"typed\"")

		require.Equal(t, before, count(t, ctx), "a note, block, grant or dedicated group survived the refusal")
		var got models.NoteType
		require.NoError(t, ctx.db.First(&got, nt.ID).Error, "the hook's delete of the note type was not rolled back")
	})

	t.Run("a collection grant's tag", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		kept := naGroup(t, ctx, "kept", nil)
		tag := &models.Tag{Name: "doomed"}
		require.NoError(t, ctx.db.Create(tag).Error)
		before := count(t, ctx)

		tagged := fmt.Sprintf(`{"name": "tagged", "kind": "collection", "label": "Tagged", "config": {
			"groupId": %d, "tags": [%d], "titleField": "name", "permissions": ["list", "create"],
			"fields": [{"name": "name", "type": "string", "required": true, "maxLength": 80}], "maxEntries": 5}}`, kept.ID, tag.ID)
		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "," + tagged + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Keeper", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the tag")
		require.Nil(t, res, "the creation reported success with a grant naming a tag its hook deleted")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusConflict, refusal.Status, "refusal: %v", refusal)
		require.Contains(t, refusal.Err, "a tag of grant \"tagged\"")

		require.Equal(t, before, count(t, ctx), "a note, block, grant or dedicated group survived the refusal")
		var got models.Tag
		require.NoError(t, ctx.db.First(&got, tag.ID).Error, "the hook's delete of the tag was not rolled back")
	})
}

func TestNoteAppCreateRefusesRowsAHookRemoved(t *testing.T) {
	testNoteAppCreateRefusesRowsAHookRemoved(t, func(t *testing.T) *MahresourcesContext {
		return newTwoPluginContext(t, noteAppRowRemoverPluginSources())
	})
}

// R3-3: a request bound to an account that was disabled after binding is
// refused when the note's creation re-reads the account (rescopeTx returns
// ErrAccountChanged). That error wraps gorm.ErrRecordNotFound, and
// ownerCreateError matched the not-found first, so the refusal was a 404.
func TestCreateNoteAppAccountChangedIsForbidden(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	migrateNoteAppTables(t, base.db)
	owner := naGroup(t, base, "owner", nil)
	p := accountPrincipal(t, base, "note-app-disabled", models.RoleEditor, nil)
	bound := requestHandle(t, base, p)
	require.NoError(t, base.db.Exec("UPDATE users SET disabled = ? WHERE id = ?", true, p.UserID).Error)

	var notesBefore int64
	require.NoError(t, base.db.Model(&models.Note{}).Count(&notesBefore).Error)
	res, refusal := bound.CreateNoteApp(CreateNoteAppInput{Name: "Disabled", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID})
	require.Nil(t, res)
	require.NotNil(t, refusal)
	require.Equal(t, http.StatusForbidden, refusal.Status, "refusal: %v", refusal)
	var notesAfter int64
	require.NoError(t, base.db.Model(&models.Note{}).Count(&notesAfter).Error)
	require.Equal(t, notesBefore, notesAfter, "a note survived the refusal")
}
