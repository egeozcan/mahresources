package application_context

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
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
// (the dedicated group's before_group_create, the note's after_note_create)
// can move groups through mah.db, at once. When those hooks ran while the
// creation's transaction held the group tree lock, the hook's move waited on
// its own caller (#226): on PostgreSQL until groupTreeLockWait ran out (a
// delete or merge would wait out the hook's timeout), on SQLite on the
// transaction's writer lock until busy_timeout. Now the before-hooks run before
// the transaction opens and the after-hooks after it commits.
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
// "Carrier" and every group, note type and tag named "doomed" through mah.db.
// The hook runs before the creation's transaction opens, so its deletes
// commit on their own. It finds the rows by name, so it needs no
// fresh-database ids, and it counts what it deleted (page_top) so a test can
// tell the hook really ran.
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

// requireGrantRefusal fails unless refusal is the grant validation's 422 with
// an error at path saying message.
func requireGrantRefusal(t *testing.T, refusal *NoteAppOwnerError, path, message string) {
	t.Helper()
	require.NotNil(t, refusal)
	require.Equal(t, http.StatusUnprocessableEntity, refusal.Status, "refusal: %v", refusal)
	require.Equal(t, "invalid", refusal.Err, "refusal: %v", refusal)
	errs, ok := refusal.Extra["errors"].([]AppGrantError)
	require.True(t, ok, "the refusal carries no grant errors: %v", refusal.Extra)
	require.Contains(t, errs, AppGrantError{Path: path, Message: message, Code: "invalid"})
}

// testNoteAppCreateRefusesRowsAHookRemoved (R2-1, R3-1): a creation's
// before-hooks run before its transaction, and their mah.db writes commit on
// their own. When the dedicated group's before_group_create deletes the
// existing note the app is added to, a group an existing-group grant names, a
// query grant's scope group, or a collection grant's note type or tag, the
// transaction must not write a block or grants that point at the missing row:
// it re-reads the note under the fresh scope (404) and validates the grants
// again (422), and commits nothing. The hook's delete is not undone: it ran
// outside the transaction, as any other create's before-hook does.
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

	// A new note does not exist yet when before_group_create runs, so the
	// carrier is an existing note the app is added to.
	t.Run("the carrier note", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		ownerID := owner.ID
		carrier := &models.Note{Name: "Carrier", OwnerId: &ownerID}
		require.NoError(t, ctx.db.Create(carrier).Error)
		before := count(t, ctx)

		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: carrier.ID, Title: "Party", HTML: "<p>hi</p>", Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the carrier note")
		require.Nil(t, res, "the creation reported success for a note its hook deleted")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusNotFound, refusal.Status, "refusal: %v", refusal)

		require.ErrorIs(t, ctx.db.First(&models.Note{}, carrier.ID).Error, gorm.ErrRecordNotFound, "the carrier note is back")
		require.Equal(t, counts{notes: before.notes - 1, blocks: before.blocks, grants: before.grants, groups: before.groups}, count(t, ctx),
			"a block, grant or dedicated group was written for a note the hook deleted")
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
		requireGrantRefusal(t, refusal, "grants[1].config.groupId", fmt.Sprintf("group %d does not exist", doomed.ID))

		require.ErrorIs(t, ctx.db.First(&models.Group{}, doomed.ID).Error, gorm.ErrRecordNotFound, "the granted group is back")
		require.Equal(t, counts{notes: before.notes, blocks: before.blocks, grants: before.grants, groups: before.groups - 1}, count(t, ctx),
			"a note, block, grant or dedicated group survived the refusal")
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
		requireGrantRefusal(t, refusal, "grants[1].config.scopeGroupId", fmt.Sprintf("group %d does not exist", doomed.ID))

		require.ErrorIs(t, ctx.db.First(&models.Group{}, doomed.ID).Error, gorm.ErrRecordNotFound, "the scope group is back")
		require.Equal(t, counts{notes: before.notes, blocks: before.blocks, grants: before.grants, groups: before.groups - 1}, count(t, ctx),
			"a note, block, grant or dedicated group survived the refusal")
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
		requireGrantRefusal(t, refusal, "grants[1].config.noteTypeId", fmt.Sprintf("note type %d does not exist", nt.ID))

		require.ErrorIs(t, ctx.db.First(&models.NoteType{}, nt.ID).Error, gorm.ErrRecordNotFound, "the note type is back")
		require.Equal(t, before, count(t, ctx), "a note, block, grant or dedicated group survived the refusal")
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
		requireGrantRefusal(t, refusal, "grants[1].config.tags", fmt.Sprintf("tag %d does not exist", tag.ID))

		require.ErrorIs(t, ctx.db.First(&models.Tag{}, tag.ID).Error, gorm.ErrRecordNotFound, "the tag is back")
		require.Equal(t, before, count(t, ctx), "a note, block, grant or dedicated group survived the refusal")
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

// noteAppMoveAOut is the admin's re-parent of A (the fixture note's owner) to
// Out, which takes the note out of the scoped account's subtree.
func noteAppMoveAOut(txc *MahresourcesContext, f *ownerLockFixture) error {
	ed := query_models.GroupEditor{}
	ed.ID, ed.Name, ed.OwnerId = f.a.ID, "A", f.out.ID
	_, err := txc.UpdateGroup(&ed)
	return err
}

// noteAppBlocksOn counts the app blocks of a note.
func noteAppBlocksOn(t *testing.T, ctx *MahresourcesContext, noteID uint) int64 {
	t.Helper()
	var n int64
	require.NoError(t, ctx.db.Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", noteID, "app").Count(&n).Error)
	return n
}

// runNoteAppCreateOnANoteMovedOutOfScope (R4-1): a group-limited account's
// request is bound while the note it adds an app to sits in its subtree; an
// admin then moves the note's owner group out. The binding's allow-list still
// has the group, so only the creation's transaction, which re-derives the
// scope (rescopeTx) under the tree lock, can see the move: it must refuse the
// note as one the account cannot see (404) and add no block. The positive
// control, a note in B that stays in the subtree, shows that the stale binding
// itself still works.
func runNoteAppCreateOnANoteMovedOutOfScope(t *testing.T, newCtx func(t *testing.T) *MahresourcesContext) {
	ctx := newCtx(t)
	migrateNoteAppTables(t, ctx.db)
	f := newOwnerLockFixture(t, ctx)
	bID := f.b.ID
	inB := &models.Note{Name: "note in B", OwnerId: &bID}
	require.NoError(t, ctx.db.Create(inB).Error)
	stale := requestHandle(t, ctx, f.p) // bound while A was in S

	require.NoError(t, ctx.WithTransaction(func(txc *MahresourcesContext) error { return noteAppMoveAOut(txc, f) }))

	res, refusal := stale.CreateNoteApp(CreateNoteAppInput{NoteID: inB.ID, Title: "Party", HTML: "<p>hi</p>"})
	require.Nil(t, refusal, "the stale binding could not add an app to a note still in its subtree")
	require.NotNil(t, res)
	require.Equal(t, int64(1), noteAppBlocksOn(t, ctx, inB.ID))

	res, refusal = stale.CreateNoteApp(CreateNoteAppInput{NoteID: f.note.ID, Title: "Party", HTML: "<p>hi</p>"})
	require.Nil(t, res, "a stale binding added an app to a note moved out of its subtree")
	require.NotNil(t, refusal)
	require.Equal(t, http.StatusNotFound, refusal.Status, "refusal: %v", refusal)
	require.Equal(t, int64(0), noteAppBlocksOn(t, ctx, f.note.ID), "a block was added to a note outside the account's subtree")
}

func TestNoteAppCreateOnANoteMovedOutOfScope(t *testing.T) {
	runNoteAppCreateOnANoteMovedOutOfScope(t, newOwnerLockSQLiteContext)
}
