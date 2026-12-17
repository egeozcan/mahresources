package application_context

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// noteAppGroupMoverPlugin moves a group of its own under targetID from each
// of the four hooks a note app's creation fires, through mah.db: a plugin that
// re-parents groups from those hooks. Each move is a real write and takes the
// group tree lock exclusively. hooks maps a hook name to the group it moves.
func noteAppGroupMoverPlugin(hooks map[string]uint, targetID uint) string {
	var handlers strings.Builder
	for _, hook := range noteAppMoverHooks {
		fmt.Fprintf(&handlers, `    mah.on(%q, function(data)
        pcall(function() mah.db.update_group(%d, { name = "moved-%s", owner_id = %d }) end)
        return data
    end)
`, hook, hooks[hook], hook, targetID)
	}
	return `plugin = { name = "mover", version = "1.0", description = "moves groups from note app hooks" }
function init()
` + handlers.String() + `end
`
}

// noteAppMoverHooks are the hooks a note app's creation with a new note and a
// "groupId": "new" grant fires: two before its transaction, two after it
// commits.
var noteAppMoverHooks = []string{"before_note_create", "before_group_create", "after_note_create", "after_group_create"}

// noteAppMoverGroups are the groups testNoteAppCreateHooksCanMoveGroups
// creates, in order, and noteAppMoverGroupIDs the ids a fresh database gives
// them, which the plugin names. The moved groups are named after the hook
// that moves them.
var noteAppMoverGroups = append([]string{"owner", "target"}, noteAppMoverHooks...)

var noteAppMoverGroupIDs = func() map[string]uint {
	ids := map[string]uint{}
	for i, name := range noteAppMoverGroups {
		ids[name] = uint(i + 1)
	}
	return ids
}()

func noteAppMoverPluginSources() map[string]string {
	ids := noteAppMoverGroupIDs
	return map[string]string{"mover": noteAppGroupMoverPlugin(ids, ids["target"])}
}

// testNoteAppCreateHooksCanMoveGroups: the hooks a note app's creation fires
// (before_note_create and the dedicated group's before_group_create, then
// after_note_create and after_group_create) can each move a group through
// mah.db, at once. When those hooks ran while the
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
	for _, name := range noteAppMoverGroups {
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
	for _, hook := range noteAppMoverHooks {
		var g models.Group
		require.NoError(t, ctx.db.First(&g, ids[hook]).Error)
		require.NotNil(t, g.OwnerId, "%s did not move its group", hook)
		require.Equal(t, ids["target"], *g.OwnerId, "%s", hook)
		require.Equal(t, "moved-"+hook, g.Name, "%s", hook)
	}
	var note models.Note
	require.NoError(t, ctx.db.First(&note, res.NoteID).Error)
	require.NotNil(t, note.OwnerId)
	require.Equal(t, ids["owner"], *note.OwnerId)
}

func TestNoteAppCreateHooksCanMoveGroups(t *testing.T) {
	testNoteAppCreateHooksCanMoveGroups(t, newTwoPluginContext(t, noteAppMoverPluginSources()))
}

// R8-5: on the server's own SQLite driver a transaction holds the writer lock
// from its BEGIN, so a hook moved inside the creation's transaction, even
// ahead of its first statement, would wait busy_timeout on its own caller and
// its write would fail. The plain driver takes that lock only at the first
// write, and could not see that.
func TestNoteAppCreateHooksCanMoveGroups_ProductionSQLite(t *testing.T) {
	testNoteAppCreateHooksCanMoveGroups(t, newProductionSQLitePluginContext(t, noteAppMoverPluginSources()))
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
	// A new note does not exist yet when before_group_create runs, so the
	// carrier is an existing note the app is added to.
	t.Run("the carrier note", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		ownerID := owner.ID
		carrier := &models.Note{Name: "Carrier", OwnerId: &ownerID}
		require.NoError(t, ctx.db.Create(carrier).Error)
		before := countNoteAppCreateRows(t, ctx)

		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: carrier.ID, Title: "Party", HTML: "<p>hi</p>", Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the carrier note")
		require.Nil(t, res, "the creation reported success for a note its hook deleted")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusNotFound, refusal.Status, "refusal: %v", refusal)

		require.ErrorIs(t, ctx.db.First(&models.Note{}, carrier.ID).Error, gorm.ErrRecordNotFound, "the carrier note is back")
		require.Equal(t, noteAppCreateCounts{notes: before.notes - 1, blocks: before.blocks, grants: before.grants, groups: before.groups}, countNoteAppCreateRows(t, ctx),
			"a block, grant or dedicated group was written for a note the hook deleted")
	})

	t.Run("a group an existing-group grant names", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		doomed := naGroup(t, ctx, "doomed", nil)
		before := countNoteAppCreateRows(t, ctx)

		// The "new" grant's dedicated group is what fires before_group_create.
		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "," +
			noteAppTestCollectionGrant("existing", fmt.Sprint(doomed.ID)) + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Keeper", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the granted group")
		require.Nil(t, res, "the creation reported success with a grant naming a group its hook deleted")
		requireGrantRefusal(t, refusal, "grants[1].config.groupId", fmt.Sprintf("group %d does not exist", doomed.ID))

		require.ErrorIs(t, ctx.db.First(&models.Group{}, doomed.ID).Error, gorm.ErrRecordNotFound, "the granted group is back")
		require.Equal(t, noteAppCreateCounts{notes: before.notes, blocks: before.blocks, grants: before.grants, groups: before.groups - 1}, countNoteAppCreateRows(t, ctx),
			"a note, block, grant or dedicated group survived the refusal")
	})

	t.Run("a query grant's scope group", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		doomed := naGroup(t, ctx, "doomed", nil)
		before := countNoteAppCreateRows(t, ctx)

		query := fmt.Sprintf(`{"name": "scoped", "kind": "query", "label": "Scoped", "config": {
			"mrql": "type = note", "fields": ["id", "name"], "scopeGroupId": %d, "limit": 10}}`, doomed.ID)
		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "," + query + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Keeper", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the scope group")
		require.Nil(t, res, "the creation reported success with a query grant scoped to a group its hook deleted")
		requireGrantRefusal(t, refusal, "grants[1].config.scopeGroupId", fmt.Sprintf("group %d does not exist", doomed.ID))

		require.ErrorIs(t, ctx.db.First(&models.Group{}, doomed.ID).Error, gorm.ErrRecordNotFound, "the scope group is back")
		require.Equal(t, noteAppCreateCounts{notes: before.notes, blocks: before.blocks, grants: before.grants, groups: before.groups - 1}, countNoteAppCreateRows(t, ctx),
			"a note, block, grant or dedicated group survived the refusal")
	})

	t.Run("a collection grant's note type", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		kept := naGroup(t, ctx, "kept", nil)
		nt := &models.NoteType{Name: "doomed"}
		require.NoError(t, ctx.db.Create(nt).Error)
		before := countNoteAppCreateRows(t, ctx)

		typed := fmt.Sprintf(`{"name": "typed", "kind": "collection", "label": "Typed", "config": {
			"groupId": %d, "noteTypeId": %d, "titleField": "name", "permissions": ["list", "create"],
			"fields": [{"name": "name", "type": "string", "required": true, "maxLength": 80}], "maxEntries": 5}}`, kept.ID, nt.ID)
		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "," + typed + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Keeper", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the note type")
		require.Nil(t, res, "the creation reported success with a grant naming a note type its hook deleted")
		requireGrantRefusal(t, refusal, "grants[1].config.noteTypeId", fmt.Sprintf("note type %d does not exist", nt.ID))

		require.ErrorIs(t, ctx.db.First(&models.NoteType{}, nt.ID).Error, gorm.ErrRecordNotFound, "the note type is back")
		require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a note, block, grant or dedicated group survived the refusal")
	})

	t.Run("a collection grant's tag", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		kept := naGroup(t, ctx, "kept", nil)
		tag := &models.Tag{Name: "doomed"}
		require.NoError(t, ctx.db.Create(tag).Error)
		before := countNoteAppCreateRows(t, ctx)

		tagged := fmt.Sprintf(`{"name": "tagged", "kind": "collection", "label": "Tagged", "config": {
			"groupId": %d, "tags": [%d], "titleField": "name", "permissions": ["list", "create"],
			"fields": [{"name": "name", "type": "string", "required": true, "maxLength": 80}], "maxEntries": 5}}`, kept.ID, tag.ID)
		grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "," + tagged + "]")
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Keeper", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Equal(t, "1", runSlot(ctx, "page_top"), "the hook did not delete the tag")
		require.Nil(t, res, "the creation reported success with a grant naming a tag its hook deleted")
		requireGrantRefusal(t, refusal, "grants[1].config.tags", fmt.Sprintf("tag %d does not exist", tag.ID))

		require.ErrorIs(t, ctx.db.First(&models.Tag{}, tag.ID).Error, gorm.ErrRecordNotFound, "the tag is back")
		require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a note, block, grant or dedicated group survived the refusal")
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

// noteAppCarrierChangerPlugin changes, from before_group_create and through
// mah.db, the existing note an app is being added to: a note named "Carrier"
// moves to the group named "elsewhere", a note named "Rename me" is renamed.
// The hook runs before the creation's transaction, so its write commits on its
// own. page_top reports "calls/changed".
const noteAppCarrierChangerPlugin = `plugin = { name = "carrierchanger", version = "1.0", description = "moves or renames the carrier note from before_group_create" }
local calls, changed = 0, 0
function init()
    mah.on("before_group_create", function(data)
        calls = calls + 1
        local dest = (mah.db.query_groups({ name = "elsewhere" }) or {})[1]
        for _, n in ipairs(mah.db.query_notes({ name = "Carrier" }) or {}) do
            mah.db.patch_note(n.id, { owner_id = dest.id })
            changed = changed + 1
        end
        for _, n in ipairs(mah.db.query_notes({ name = "Rename me" }) or {}) do
            mah.db.patch_note(n.id, { name = "Renamed" })
            changed = changed + 1
        end
        return data
    end)
    mah.inject("page_top", function(ctx) return calls .. "/" .. changed end)
end
`

func noteAppCarrierChangerPluginSources() map[string]string {
	return map[string]string{"carrierchanger": noteAppCarrierChangerPlugin}
}

// noteAppCreateCounts are the rows a note app's creation writes.
type noteAppCreateCounts struct{ notes, blocks, grants, groups int64 }

func countNoteAppCreateRows(t *testing.T, ctx *MahresourcesContext) noteAppCreateCounts {
	t.Helper()
	var c noteAppCreateCounts
	require.NoError(t, ctx.db.Model(&models.Note{}).Count(&c.notes).Error)
	require.NoError(t, ctx.db.Model(&models.NoteBlock{}).Count(&c.blocks).Error)
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Count(&c.grants).Error)
	require.NoError(t, ctx.db.Model(&models.Group{}).Count(&c.groups).Error)
	return c
}

// testNoteAppCreateRefusesACarrierChangedByAHook (R5-1): for an existing note,
// a "groupId": "new" grant's dedicated group is prepared, and its
// before_group_create run, with the note's owner and name as they were read
// before the transaction. When that hook moves or renames the note, the group
// it vetted no longer matches the note: the transaction must refuse (409) and
// write no block, grant or dedicated group, rather than re-own the prepared
// group to the note's new owner. The hook's own write is not undone. The
// control, a hook that leaves the note alone, succeeds with the dedicated group
// owned by the note's owner.
func testNoteAppCreateRefusesACarrierChangedByAHook(t *testing.T, newCtx func(t *testing.T) *MahresourcesContext) {
	grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")

	t.Run("moved", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		elsewhere := naGroup(t, ctx, "elsewhere", nil)
		ownerID := owner.ID
		carrier := &models.Note{Name: "Carrier", OwnerId: &ownerID}
		require.NoError(t, ctx.db.Create(carrier).Error)
		before := countNoteAppCreateRows(t, ctx)

		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: carrier.ID, Title: "Party", HTML: "<p>hi</p>", Grants: grants})
		require.Equal(t, "1/1", runSlot(ctx, "page_top"), "the hook did not move the carrier note")
		require.Nil(t, res, "the creation succeeded on a note its hook moved")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusConflict, refusal.Status, "refusal: %v", refusal)

		var got models.Note
		require.NoError(t, ctx.db.First(&got, carrier.ID).Error)
		require.NotNil(t, got.OwnerId)
		require.Equal(t, elsewhere.ID, *got.OwnerId, "the hook's move was undone")
		require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a block, grant or dedicated group survived the refusal")
	})

	t.Run("renamed", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		naGroup(t, ctx, "elsewhere", nil)
		ownerID := owner.ID
		carrier := &models.Note{Name: "Rename me", OwnerId: &ownerID}
		require.NoError(t, ctx.db.Create(carrier).Error)
		before := countNoteAppCreateRows(t, ctx)

		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: carrier.ID, Title: "Party", HTML: "<p>hi</p>", Grants: grants})
		require.Equal(t, "1/1", runSlot(ctx, "page_top"), "the hook did not rename the carrier note")
		require.Nil(t, res, "the creation succeeded on a note its hook renamed")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusConflict, refusal.Status, "refusal: %v", refusal)

		var got models.Note
		require.NoError(t, ctx.db.First(&got, carrier.ID).Error)
		require.Equal(t, "Renamed", got.Name, "the hook's rename was undone")
		require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a block, grant or dedicated group survived the refusal")
	})

	t.Run("control: the hook leaves the note alone", func(t *testing.T) {
		ctx := newCtx(t)
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		naGroup(t, ctx, "elsewhere", nil)
		ownerID := owner.ID
		keeper := &models.Note{Name: "Keeper", OwnerId: &ownerID}
		require.NoError(t, ctx.db.Create(keeper).Error)
		before := countNoteAppCreateRows(t, ctx)

		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: keeper.ID, Title: "Party", HTML: "<p>hi</p>", Grants: grants})
		require.Equal(t, "1/0", runSlot(ctx, "page_top"), "want before_group_create run once and the note left alone")
		require.Nil(t, refusal)
		require.NotNil(t, res)
		require.Equal(t, keeper.ID, res.NoteID)
		require.Equal(t, noteAppCreateCounts{notes: before.notes, blocks: before.blocks + 1, grants: before.grants + 1, groups: before.groups + 1},
			countNoteAppCreateRows(t, ctx))

		stored, err := ListNoteAppGrants(ctx.db, res.BlockID)
		require.NoError(t, err)
		require.Len(t, stored, 1)
		require.NotNil(t, stored[0].Grant.Collection)
		var dedicated models.Group
		require.NoError(t, ctx.db.First(&dedicated, stored[0].Grant.Collection.GroupID).Error)
		require.NotNil(t, dedicated.OwnerId, "the dedicated group has no owner")
		require.Equal(t, owner.ID, *dedicated.OwnerId, "the dedicated group is not owned by the note's owner")
	})
}

func TestNoteAppCreateRefusesACarrierChangedByAHook(t *testing.T) {
	testNoteAppCreateRefusesACarrierChangedByAHook(t, func(t *testing.T) *MahresourcesContext {
		return newTwoPluginContext(t, noteAppCarrierChangerPluginSources())
	})
}

// noteAppGroupHookCounterPlugin counts before_group_create on page_top.
const noteAppGroupHookCounterPlugin = `plugin = { name = "grouphookcounter", version = "1.0", description = "counts before_group_create" }
local calls = 0
function init()
    mah.on("before_group_create", function(data) calls = calls + 1; return data end)
    mah.inject("page_top", function(ctx) return tostring(calls) end)
end
`

// R5-2: adding an app to an existing note refuses a lint error and a note at
// the app-block cap before any hook runs. They used to be found after the
// dedicated group's before_group_create had run, so an invalid request fired a
// hook whose writes survive the refusal. The control, a valid request, shows
// that the counter does see the hook.
func TestNoteAppCreateOnAnExistingNoteRefusesBeforeAnyHook(t *testing.T) {
	grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")
	newNote := func(t *testing.T) (*MahresourcesContext, *models.Note) {
		ctx := newTwoPluginContext(t, map[string]string{"grouphookcounter": noteAppGroupHookCounterPlugin})
		migrateNoteAppTables(t, ctx.db)
		owner := naGroup(t, ctx, "owner", nil)
		ownerID := owner.ID
		note := &models.Note{Name: "Carrier", OwnerId: &ownerID}
		require.NoError(t, ctx.db.Create(note).Error)
		return ctx, note
	}

	t.Run("a lint error", func(t *testing.T) {
		ctx, note := newNote(t)
		before := countNoteAppCreateRows(t, ctx)
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: note.ID, Title: "Party", HTML: "<input id=x>", Grants: grants})
		require.Nil(t, res)
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusUnprocessableEntity, refusal.Status, "refusal: %v", refusal)
		require.Equal(t, "lint", refusal.Err, "refusal: %v", refusal)
		require.Equal(t, "0", runSlot(ctx, "page_top"), "before_group_create ran for a request refused for lint")
		require.Equal(t, before, countNoteAppCreateRows(t, ctx))
	})

	t.Run("the app-block cap", func(t *testing.T) {
		ctx, note := newNote(t)
		for i := 0; i < AppMaxBlocksPerNote; i++ {
			require.NoError(t, ctx.db.Create(&models.NoteBlock{NoteID: note.ID, Type: "app", Position: fmt.Sprintf("n%02d", i),
				Content: []byte(`{"title":"App","html":"<p>x</p>"}`)}).Error)
		}
		before := countNoteAppCreateRows(t, ctx)
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: note.ID, Title: "Party", HTML: "<p>hi</p>", Grants: grants})
		require.Nil(t, res)
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusUnprocessableEntity, refusal.Status, "refusal: %v", refusal)
		require.Contains(t, refusal.Err, fmt.Sprintf("at most %d app blocks", AppMaxBlocksPerNote), "refusal: %v", refusal)
		require.Equal(t, "0", runSlot(ctx, "page_top"), "before_group_create ran for a note at the app-block cap")
		require.Equal(t, before, countNoteAppCreateRows(t, ctx))
	})

	t.Run("control: a valid request runs the hook", func(t *testing.T) {
		ctx, note := newNote(t)
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{NoteID: note.ID, Title: "Party", HTML: "<p>hi</p>", Grants: grants})
		require.Nil(t, refusal)
		require.NotNil(t, res)
		require.Equal(t, "1", runSlot(ctx, "page_top"))
	})
}

// noteAppBeforeHookCounterPlugin counts before_note_create and
// before_group_create and reports them on page_top as "notes/groups".
const noteAppBeforeHookCounterPlugin = `plugin = { name = "beforehookcounter", version = "1.0", description = "counts a note app creation's before-hooks" }
local notes, groups = 0, 0
function init()
    mah.on("before_note_create", function(data) notes = notes + 1; return data end)
    mah.on("before_group_create", function(data) groups = groups + 1; return data end)
    mah.inject("page_top", function(ctx) return notes .. "/" .. groups end)
end
`

// R6-1: a group-limited account creating a new note app without choosing the
// group the note goes in is refused (403) before any hook runs. The note's
// insert would be refused anyway (a scoped account places a new row inside its
// subtree), but that refusal came after before_note_create and the "new"
// grant's before_group_create had run, as a 500. The control, the same request
// with an owner inside the account's subtree, runs both hooks and succeeds.
func TestNoteAppCreateByAScopedAccountWithoutAnOwnerRefusesBeforeAnyHook(t *testing.T) {
	grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")
	newScoped := func(t *testing.T) (*MahresourcesContext, *MahresourcesContext, *ownerLockFixture) {
		ctx := newTwoPluginContext(t, map[string]string{"beforehookcounter": noteAppBeforeHookCounterPlugin})
		migrateNoteAppTables(t, ctx.db)
		f := newOwnerLockFixture(t, ctx)
		return ctx, requestHandle(t, ctx, f.p), f
	}

	t.Run("no owner", func(t *testing.T) {
		ctx, scoped, _ := newScoped(t)
		before := countNoteAppCreateRows(t, ctx)
		res, refusal := scoped.CreateNoteApp(CreateNoteAppInput{Name: "Unplaced", Title: "Party", HTML: "<p>hi</p>", Grants: grants})
		require.Nil(t, res, "a group-limited account created a note app with no owner")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusForbidden, refusal.Status, "refusal: %v", refusal)
		require.Equal(t, "0/0", runSlot(ctx, "page_top"), "want neither before_note_create nor before_group_create run for the refused request")
		require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a note, block, grant or group survived the refusal")
	})

	t.Run("control: an owner in the subtree", func(t *testing.T) {
		ctx, scoped, f := newScoped(t)
		before := countNoteAppCreateRows(t, ctx)
		res, refusal := scoped.CreateNoteApp(CreateNoteAppInput{Name: "Placed", Title: "Party", HTML: "<p>hi</p>", OwnerID: f.b.ID, Grants: grants})
		require.Nil(t, refusal)
		require.NotNil(t, res)
		require.Equal(t, "1/1", runSlot(ctx, "page_top"), "want before_note_create and before_group_create run once each")
		require.Equal(t, noteAppCreateCounts{notes: before.notes + 1, blocks: before.blocks + 1, grants: before.grants + 1, groups: before.groups + 1},
			countNoteAppCreateRows(t, ctx))
		var note models.Note
		require.NoError(t, ctx.db.First(&note, res.NoteID).Error)
		require.NotNil(t, note.OwnerId)
		require.Equal(t, f.b.ID, *note.OwnerId)
	})
}

// noteAppAllHooksCounterPlugin counts the four hooks a note app's creation
// fires and reports them on page_top as
// "before_note/before_group/after_note/after_group".
const noteAppAllHooksCounterPlugin = `plugin = { name = "allhookcounter", version = "1.0", description = "counts a note app creation's hooks" }
local bn, bg, an, ag = 0, 0, 0, 0
function init()
    mah.on("before_note_create", function(data) bn = bn + 1; return data end)
    mah.on("before_group_create", function(data) bg = bg + 1; return data end)
    mah.on("after_note_create", function(data) an = an + 1; return data end)
    mah.on("after_group_create", function(data) ag = ag + 1; return data end)
    mah.inject("page_top", function(ctx) return bn .. "/" .. bg .. "/" .. an .. "/" .. ag end)
end
`

// R8-4: CreateNoteApp commits a transaction of its own and dispatches its
// after-hooks once that has committed. Called on a context bound to a
// caller's transaction (inside WithTransaction), it nested in that
// transaction, ran its before-hooks with it open, and drained its after-hooks
// when its own (nested) transaction returned, before the caller's commit: a
// plugin heard of a note the caller could still roll back. It now refuses a
// transaction-bound context before anything else, as an internal error (the
// caller is the server's own code), runs no hook and writes nothing. The
// control, the same request outside a transaction, runs all four hooks once.
func TestNoteAppCreateInsideATransactionIsRefused(t *testing.T) {
	grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")
	newCtx := func(t *testing.T) (*MahresourcesContext, *models.Group) {
		ctx := newTwoPluginContext(t, map[string]string{"allhookcounter": noteAppAllHooksCounterPlugin})
		migrateNoteAppTables(t, ctx.db)
		return ctx, naGroup(t, ctx, "owner", nil)
	}

	t.Run("inside WithTransaction", func(t *testing.T) {
		ctx, owner := newCtx(t)
		before := countNoteAppCreateRows(t, ctx)
		var logged bytes.Buffer
		log.SetOutput(&logged)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })

		var res *CreateNoteAppResult
		var refusal *NoteAppOwnerError
		require.NoError(t, ctx.WithTransaction(func(tx *MahresourcesContext) error {
			res, refusal = tx.CreateNoteApp(CreateNoteAppInput{Name: "Nested", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
			return nil
		}))
		require.Nil(t, res, "a note app was created inside a caller's transaction")
		require.NotNil(t, refusal)
		require.Equal(t, http.StatusInternalServerError, refusal.Status, "refusal: %v", refusal)
		require.Contains(t, logged.String(), errNoteAppCreateInTransaction.Error(), "the refusal was not the one for a transaction-bound context")
		require.Equal(t, "0/0/0/0", runSlot(ctx, "page_top"), "a hook ran for a creation refused inside a transaction")
		require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a note, block, grant or group was written")
	})

	t.Run("control: outside a transaction", func(t *testing.T) {
		ctx, owner := newCtx(t)
		before := countNoteAppCreateRows(t, ctx)
		res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Name: "Plain", Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
		require.Nil(t, refusal)
		require.NotNil(t, res)
		require.Equal(t, "1/1/1/1", runSlot(ctx, "page_top"))
		require.Equal(t, noteAppCreateCounts{notes: before.notes + 1, blocks: before.blocks + 1, grants: before.grants + 1, groups: before.groups + 1},
			countNoteAppCreateRows(t, ctx))
	})
}
