package application_context

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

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

// A draft title is the owner's unreviewed text. The share page names an app by
// its title, so until a person has approved a published copy the visitors see a
// fixed label, never the draft's words.
func TestSharedApps_UnpublishedDraftTitleDoesNotReachVisitors(t *testing.T) {
	ctx := newNoteAppWALContext(t)
	note, err := createTestNote(ctx, "app note")
	require.NoError(t, err)
	draft := `{"title":"Secret launch plan","html":"<p>x</p>"}`
	for i := 0; i < 2; i++ {
		require.NoError(t, ctx.db.Create(&models.NoteBlock{NoteID: note.ID, Type: "app", Position: fmt.Sprintf("n%d", i), Content: []byte(draft)}).Error)
	}
	apps, err := ctx.SharedApps(note.ID)
	require.NoError(t, err)
	require.Len(t, apps, 2)
	for _, a := range apps {
		require.Equal(t, "unpublished", a.State)
		require.NotContains(t, a.Title, "Secret")
		require.NotContains(t, a.Label, "Secret")
	}
	require.Equal(t, "App", apps[0].Label)
	require.Equal(t, "App (2)", apps[1].Label, "two unpublished apps still get distinct names")
}

// A takeover withdraws the previous sharer's approvals like a disable does, so
// the grant's version goes up: an approval someone prepared before the takeover
// pins the old version and must fail instead of turning the grant back on.
func TestResetNoteAppGrantsNotApprovedBy_RaisesTheVersionOfWhatItTurnsOff(t *testing.T) {
	ctx := newNoteAppWALContext(t)
	group := naGroup(t, ctx, "g", nil)
	f := newNAFixture(t, ctx, naForm(group.ID))
	mine, theirs := uint(11), uint(12)
	before := f.grantRow("rsvp")
	require.NoError(t, ctx.db.Model(&models.NoteAppGrant{}).Where("id = ?", before.ID).Update("approved_by_user_id", theirs).Error)

	// The grant its approver keeps is untouched.
	require.NoError(t, ResetNoteAppGrantsNotApprovedBy(ctx.db, f.note.ID, &theirs))
	kept := f.grantRow("rsvp")
	require.Equal(t, models.NoteAppGrantEnabled, kept.State)
	require.Equal(t, before.Version, kept.Version)

	require.NoError(t, ResetNoteAppGrantsNotApprovedBy(ctx.db, f.note.ID, &mine))
	reset := f.grantRow("rsvp")
	require.Equal(t, models.NoteAppGrantPending, reset.State)
	require.Equal(t, before.Version+1, reset.Version)

	// So the approval prepared against the old version is stale.
	err := ApproveNoteAppGrantRows(ctx.db, f.block.ID, "h1", &theirs, []NoteAppGrantRef{{ID: before.ID, Version: before.Version}})
	require.ErrorIs(t, err, ErrNoteAppGrantStale)
}

// The demote of a query grant in another block runs without that block's lock,
// so it must write only if the grant is still the version it judged. An
// unconditional "version + 1 from the version I read" collides with a save that
// landed in between: the grant ends at the very version that save wrote, and an
// approval prepared against that version would turn it back on.
func runNoteAppDemoteIsConditionalOnTheVersionItJudged(t *testing.T, newCtx naNewCtx) {
	ctx := newCtx(t)
	home := naGroup(t, ctx, "home", nil)
	form := naForm(home.ID)
	for i := range form.Collection.Fields {
		form.Collection.Fields[i].Private = false
	}
	dash := newNAFixture(t, ctx, naQuery("peek", `type = note`, home.ID, []string{"name", "meta.diet"}))
	forms := newNAFixture(t, ctx, form)
	judged := dash.grantRow("peek").Version

	// The other block's owner relabels the query between the read and the write.
	var bumped uint
	noteAppDemoteInterleave = func(db *gorm.DB, grantID uint) {
		if bumped == 0 {
			require.NoError(t, db.Model(&models.NoteAppGrant{}).Where("id = ?", grantID).
				Updates(map[string]any{"label": "Renamed", "version": judged + 1}).Error)
			bumped = judged + 1
		}
	}
	t.Cleanup(func() { noteAppDemoteInterleave = nil })

	private := form
	private.Collection = &AppCollectionConfig{}
	*private.Collection = *form.Collection
	private.Collection.Fields = append([]AppField(nil), form.Collection.Fields...)
	for i := range private.Collection.Fields {
		if private.Collection.Fields[i].Name == "diet" {
			private.Collection.Fields[i].Private = true
		}
	}
	naPutGrants(t, ctx, forms, private)

	require.NotZero(t, bumped, "the interleave ran")
	got := dash.grantRow("peek")
	require.Equal(t, models.NoteAppGrantPending, got.State, "it still projects the key that became private")
	require.Equal(t, bumped+1, got.Version, "the demote raised the version it found, not the one it first read")
}

func TestNoteAppPrivate_DemoteIsConditionalOnTheVersionItJudged(t *testing.T) {
	runNoteAppDemoteIsConditionalOnTheVersionItJudged(t, newNoteAppWALContext)
}

// afterCreateCountPlugin reports how many times after_note_create and
// after_group_create fired, as "notes/groups". Each of the four hooks a note
// app's creation fires also writes a tag through mah.db, named after the hook
// and the time it ran ("after_note_create 1"), so a test can see every hook's
// write land.
const afterCreateCountPlugin = `plugin = { name = "aftercount", version = "1.0", description = "counts after_note_create and after_group_create" }
local notes, groups = 0, 0
local runs = {}
local function write(hook)
    runs[hook] = (runs[hook] or 0) + 1
    pcall(function() mah.db.create_tag({ name = hook .. " " .. runs[hook] }) end)
end
function init()
    mah.on("before_note_create", function(data) write("before_note_create"); return data end)
    mah.on("before_group_create", function(data) write("before_group_create"); return data end)
    mah.on("after_note_create", function(data) notes = notes + 1; write("after_note_create"); return data end)
    mah.on("after_group_create", function(data) groups = groups + 1; write("after_group_create"); return data end)
    mah.inject("page_top", function(ctx) return notes .. "/" .. groups end)
end
`

// hookTagsWritten counts the tags afterCreateCountPlugin's hook wrote.
func hookTagsWritten(t *testing.T, ctx *MahresourcesContext, hook string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, ctx.db.Model(&models.Tag{}).Where("name LIKE ?", hook+" %").Count(&n).Error)
	return n
}

// A failure inside the creation's transaction, after the note and its
// dedicated group were inserted (here the grant's INSERT fails), rolls both
// back, and their after_note_create and after_group_create, which wait for the
// commit, never fire: no plugin hears of a note or group that never existed.
// The same creation once it can commit fires each once.
func TestNoteAppOwner_CreateHoldsAfterHooksUntilTheCommit(t *testing.T) {
	runNoteAppCreateHoldsAfterHooksUntilTheCommit(t, newTwoPluginContext)
}

// R8-5: the same on the server's own SQLite driver, where a transaction holds
// the writer lock from its BEGIN, so a hook run inside it could not write.
func TestNoteAppOwner_CreateHoldsAfterHooksUntilTheCommit_ProductionSQLite(t *testing.T) {
	runNoteAppCreateHoldsAfterHooksUntilTheCommit(t, newProductionSQLitePluginContext)
}

func runNoteAppCreateHoldsAfterHooksUntilTheCommit(t *testing.T, newCtx func(t *testing.T, sources map[string]string) *MahresourcesContext) {
	ctx := newCtx(t, map[string]string{"aftercount": afterCreateCountPlugin})
	migrateNoteAppTables(t, ctx.db)
	owner := naGroup(t, ctx, "owner", nil)

	// Every INSERT into notes and groups is counted; the first INSERT into
	// note_app_grants fails.
	var mu sync.Mutex
	inserts := map[string]int{}
	failGrant := true
	require.NoError(t, ctx.db.Callback().Create().Before("gorm:create").Register("test:note_app_fail_grant_insert", func(db *gorm.DB) {
		mu.Lock()
		defer mu.Unlock()
		switch db.Statement.Table {
		case "notes", "groups":
			inserts[db.Statement.Table]++
		case "note_app_grants":
			if failGrant {
				failGrant = false
				db.AddError(errors.New("injected grant insert failure"))
			}
		}
	}))
	before := countNoteAppCreateRows(t, ctx)

	grants := []byte("[" + noteAppTestCollectionGrant("rsvps", `"new"`) + "]")
	in := CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants}
	res, refusal := ctx.CreateNoteApp(in)
	mu.Lock()
	require.False(t, failGrant, "the grant INSERT was never attempted")
	require.Equal(t, map[string]int{"notes": 1, "groups": 1}, inserts, "the note and the dedicated group were not inserted before the failure")
	mu.Unlock()
	require.Nil(t, res, "the creation reported success though its grant INSERT failed")
	require.NotNil(t, refusal)
	require.Equal(t, http.StatusInternalServerError, refusal.Status, "refusal: %v", refusal)
	require.Equal(t, before, countNoteAppCreateRows(t, ctx), "a note, block, grant or group survived the rollback")
	require.Equal(t, "0/0", runSlot(ctx, "page_top"), "an after-hook fired for a note or group that was rolled back")

	res, refusal = ctx.CreateNoteApp(in)
	require.Nil(t, refusal)
	require.NotNil(t, res)
	require.Equal(t, noteAppCreateCounts{notes: before.notes + 1, blocks: before.blocks + 1, grants: before.grants + 1, groups: before.groups + 1},
		countNoteAppCreateRows(t, ctx))
	require.Equal(t, "1/1", runSlot(ctx, "page_top"), "after_note_create and after_group_create fire once the creation commits")
	// The before-hooks ran for both attempts, before either transaction; the
	// after-hooks only for the one that committed. Each wrote through mah.db.
	for hook, want := range map[string]int64{"before_note_create": 2, "before_group_create": 2, "after_note_create": 1, "after_group_create": 1} {
		require.Equal(t, want, hookTagsWritten(t, ctx, hook), "the writes %s made through mah.db", hook)
	}
}
