package application_context

import (
	"encoding/json"
	"fmt"
	"net/http"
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

// vetoGroupCreatePlugin counts after_note_create and vetoes every group create.
const vetoGroupCreatePlugin = `plugin = { name = "vetogroups", version = "1.0", description = "counts note creates, vetoes group creates" }
local fired = 0
function init()
    mah.on("after_note_create", function(data)
        fired = fired + 1
        return data
    end)
    mah.on("before_group_create", function(data)
        mah.abort("no groups here")
    end)
    mah.inject("page_top", function(ctx) return tostring(fired) end)
end
`

// A refusal found after the note exists (here the dedicated group's
// before_group_create veto) rolls the note back, and the note's
// after_note_create, which waits for the commit, never fires: no plugin hears
// of a note that never existed. A creation that commits fires it once.
func TestNoteAppOwner_CreateHoldsAfterHooksUntilTheCommit(t *testing.T) {
	ctx := newTwoPluginContext(t, map[string]string{"vetogroups": vetoGroupCreatePlugin})
	migrateNoteAppTables(t, ctx.db)
	owner := naGroup(t, ctx, "owner", nil)
	var notes0 int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Count(&notes0).Error)

	grants := []byte(`[{"name": "rsvps", "kind": "collection", "label": "RSVPs", "config": {
		"groupId": "new", "titleField": "name", "permissions": ["list", "create"],
		"fields": [{"name": "name", "type": "string", "required": true, "maxLength": 80}], "maxEntries": 5}}]`)
	res, refusal := ctx.CreateNoteApp(CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID, Grants: grants})
	require.Nil(t, res)
	require.NotNil(t, refusal, "the group veto refuses the creation")
	var notes1 int64
	require.NoError(t, ctx.db.Model(&models.Note{}).Count(&notes1).Error)
	require.Equal(t, notes0, notes1, "the note was rolled back")
	require.Equal(t, "0", runSlot(ctx, "page_top"), "after_note_create fired for a note that was rolled back")

	res, refusal = ctx.CreateNoteApp(CreateNoteAppInput{Title: "Party", HTML: "<p>hi</p>", OwnerID: owner.ID})
	require.Nil(t, refusal)
	require.NotNil(t, res)
	require.Equal(t, "1", runSlot(ctx, "page_top"), "after_note_create fires once the creation commits")
}
