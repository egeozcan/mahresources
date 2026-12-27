package application_context

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"mahresources/models"
)

func migrateNoteAppTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&models.NoteAppGrant{}, &models.NoteAppPublished{},
		&models.NoteAppControl{}, &models.NoteAppHealth{}, &models.NoteAppCheck{}, &models.AppEntry{}))
	require.NoError(t, models.EnsureNoteAppIndexes(db))
}

func collGrant(name string, group uint, fields ...AppField) AppGrant {
	return AppGrant{Name: name, Kind: AppKindCollection, Label: name, Collection: &AppCollectionConfig{
		GroupID: group, Fields: fields, Permissions: []string{AppPermCreate}, ListScope: AppScopeOwn, EditScope: AppScopeOwn, MaxEntries: 10,
	}}
}

func TestNoteAppStore_ReplaceAndListGrants(t *testing.T) {
	ctx := createBlockTestContext(t)
	migrateNoteAppTables(t, ctx.db)

	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 7, []AppGrant{collGrant("rsvp", 1), collGrant("other", 2)}))
	got, err := ListNoteAppGrants(ctx.db, 7)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, models.NoteAppGrantPending, got[0].Row.State)
	require.Equal(t, uint(1), got[0].Row.Version)
	require.Equal(t, "rsvp", got[0].Grant.Name)
	require.Equal(t, uint(1), got[0].Grant.Collection.GroupID)

	// Unchanged grant keeps its row (id, version, state); a changed one bumps
	// the version and goes pending; a removed one is deleted.
	require.NoError(t, SetNoteAppGrantState(ctx.db, got[0].Row.ID, models.NoteAppGrantEnabled))
	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 7, []AppGrant{collGrant("rsvp", 1), collGrant("third", 3)}))
	got2, err := ListNoteAppGrants(ctx.db, 7)
	require.NoError(t, err)
	require.Len(t, got2, 2)
	require.Equal(t, got[0].Row.ID, got2[0].Row.ID)
	require.Equal(t, models.NoteAppGrantEnabled, got2[0].Row.State)
	require.Equal(t, "third", got2[1].Grant.Name)

	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 7, []AppGrant{collGrant("rsvp", 9)}))
	got3, _ := ListNoteAppGrants(ctx.db, 7)
	require.Len(t, got3, 1)
	require.Equal(t, uint(2), got3[0].Row.Version)
	require.Equal(t, models.NoteAppGrantPending, got3[0].Row.State)
}

func TestNoteAppStore_PublishControlsAndCleanup(t *testing.T) {
	ctx := createBlockTestContext(t)
	migrateNoteAppTables(t, ctx.db)

	require.NoError(t, UpsertNoteAppPublished(ctx.db, 5, "h1", json.RawMessage(`{"title":"a"}`), nil))
	require.NoError(t, UpsertNoteAppPublished(ctx.db, 5, "h2", json.RawMessage(`{"title":"b"}`), nil))
	p, err := GetNoteAppPublished(ctx.db, 5)
	require.NoError(t, err)
	require.Equal(t, "h2", p.ContentHash)
	none, err := GetNoteAppPublished(ctx.db, 6)
	require.NoError(t, err)
	require.Nil(t, none)

	paused, err := NoteAppPaused(ctx.db, 5)
	require.NoError(t, err)
	require.False(t, paused)
	require.NoError(t, SetNoteAppPaused(ctx.db, 5, true, nil))
	paused, _ = NoteAppPaused(ctx.db, 5)
	require.True(t, paused)
	require.NoError(t, SetNoteAppPaused(ctx.db, 5, false, nil))
	paused, _ = NoteAppPaused(ctx.db, 5)
	require.False(t, paused)

	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 5, []AppGrant{collGrant("rsvp", 1)}))
	gs, _ := ListNoteAppGrants(ctx.db, 5)
	nid := uint(1)
	pid, err := models.NewAppEntryPublicID()
	require.NoError(t, err)
	require.NoError(t, ctx.db.Create(&models.AppEntry{GrantID: gs[0].Row.ID, NoteID: &nid, PublicID: pid, VisitorHash: "v"}).Error)
	n, err := CountNoteAppEntries(ctx.db, gs[0].Row.ID)
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	_, err = DeleteNoteAppRowsForBlock(ctx.db, 5)
	require.NoError(t, err)
	for _, m := range []any{&models.NoteAppGrant{}, &models.NoteAppPublished{}, &models.NoteAppControl{}, &models.AppEntry{}} {
		var c int64
		require.NoError(t, ctx.db.Model(m).Count(&c).Error)
		require.Zero(t, c, "%T", m)
	}
}

func TestNoteAppGrantEnv(t *testing.T) {
	ctx := createBlockTestContext(t)
	migrateNoteAppTables(t, ctx.db)
	parent := &models.Group{Name: "p"}
	require.NoError(t, ctx.db.Create(parent).Error)
	child := &models.Group{Name: "c", OwnerId: &parent.ID}
	require.NoError(t, ctx.db.Create(child).Error)
	other := &models.Group{Name: "o"}
	require.NoError(t, ctx.db.Create(other).Error)
	tag := &models.Tag{Name: "t"}
	require.NoError(t, ctx.db.Create(tag).Error)
	nt := &models.NoteType{Name: "nt"}
	require.NoError(t, ctx.db.Create(nt).Error)

	env := ctx.NoteAppGrantEnv()
	ok, err := env.GroupExists(parent.ID)
	require.NoError(t, err)
	require.True(t, ok)
	ok, _ = env.GroupExists(9999)
	require.False(t, ok)
	ok, _ = env.NoteTypeExists(nt.ID)
	require.True(t, ok)
	missing, err := env.MissingTags([]uint{tag.ID, 777})
	require.NoError(t, err)
	require.Equal(t, []uint{777}, missing)
	require.True(t, env.Unconfined())
	in, err := env.GroupInSubtree(child.ID, parent.ID)
	require.NoError(t, err)
	require.True(t, in)
	in, _ = env.GroupInSubtree(other.ID, parent.ID)
	require.False(t, in)
	w, _ := env.CanWriteGroup(child.ID)
	s, _ := env.CanSeeGroup(child.ID)
	require.True(t, w && s)

	note := &models.Note{Name: "n"}
	require.NoError(t, ctx.db.Create(note).Error)
	for _, id := range []uint{50, 51} {
		require.NoError(t, ctx.db.Create(&models.NoteBlock{ID: id, NoteID: note.ID, Type: "app", Position: "a"}).Error)
	}
	secret := AppField{Name: "phone", Type: AppFieldString, Private: true}
	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 50, []AppGrant{collGrant("rsvp", child.ID, secret)}))
	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 51, []AppGrant{collGrant("far", other.ID, AppField{Name: "ssn", Type: AppFieldString, Private: true})}))

	// A query in block 99 of note 1 scoped to the parent subtree reaches the
	// child group's grant but not the unrelated one.
	got, err := env.PrivateFieldsElsewhere(999, 99, parent.ID, false)
	require.NoError(t, err)
	require.Equal(t, []AppPrivateField{{Grant: "rsvp", Field: "phone"}}, got)
	got, err = env.PrivateFieldsElsewhere(1, 99, 0, true)
	require.NoError(t, err)
	require.Len(t, got, 2)
	// The block's own grants are excluded.
	got, _ = env.PrivateFieldsElsewhere(999, 50, parent.ID, false)
	require.Empty(t, got)
}

// A label-only change is neutral: the version goes up (a pending approval
// prepared before it must see the new label) and the state is kept.
func TestNoteAppStore_LabelOnlyChangeKeepsState(t *testing.T) {
	ctx := createBlockTestContext(t)
	migrateNoteAppTables(t, ctx.db)

	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 7, []AppGrant{collGrant("rsvp", 1)}))
	got, err := ListNoteAppGrants(ctx.db, 7)
	require.NoError(t, err)
	require.NoError(t, SetNoteAppGrantState(ctx.db, got[0].Row.ID, models.NoteAppGrantEnabled))

	relabeled := collGrant("rsvp", 1)
	relabeled.Label = "Party RSVPs"
	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 7, []AppGrant{relabeled}))
	after, err := ListNoteAppGrants(ctx.db, 7)
	require.NoError(t, err)
	require.Equal(t, got[0].Row.ID, after[0].Row.ID)
	require.Equal(t, "Party RSVPs", after[0].Row.Label)
	require.Equal(t, uint(2), after[0].Row.Version)
	require.Equal(t, models.NoteAppGrantEnabled, after[0].Row.State)

	// A config change alongside the label is still a change that resets state.
	both := collGrant("rsvp", 2)
	both.Label = "Other"
	require.NoError(t, ReplaceNoteAppGrants(ctx.db, 7, []AppGrant{both}))
	after, _ = ListNoteAppGrants(ctx.db, 7)
	require.Equal(t, models.NoteAppGrantPending, after[0].Row.State)
	require.Equal(t, uint(3), after[0].Row.Version)
}
