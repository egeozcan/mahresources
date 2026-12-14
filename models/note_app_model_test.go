package models

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func noteAppTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, _, err := CreateDatabaseConnection("SQLITE", filepath.Join(t.TempDir(), "app.db"), "", 0)
	require.NoError(t, err)
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&Group{}, &Category{}, &NoteType{}, &Note{}, &NoteBlock{},
		&NoteAppGrant{}, &NoteAppPublished{}, &NoteAppControl{}, &NoteAppHealth{}, &NoteAppCheck{}, &AppEntry{}))
	require.NoError(t, EnsureNoteAppIndexes(db))
	return db
}

func TestNoteAppTables_AreCreatedAndNamed(t *testing.T) {
	db := noteAppTestDB(t)
	for _, table := range NoteAppTables {
		assert.True(t, db.Migrator().HasTable(table), table)
	}
}

func TestNoteAppGrant_NameIsUniquePerBlock(t *testing.T) {
	db := noteAppTestDB(t)
	note := Note{Name: "n"}
	require.NoError(t, db.Create(&note).Error)
	b1 := NoteBlock{NoteID: note.ID, Type: "app", Position: "a", Content: []byte(`{}`), State: []byte(`{}`)}
	b2 := NoteBlock{NoteID: note.ID, Type: "app", Position: "b", Content: []byte(`{}`), State: []byte(`{}`)}
	require.NoError(t, db.Create(&b1).Error)
	require.NoError(t, db.Create(&b2).Error)

	g := func(block uint, name string) NoteAppGrant {
		return NoteAppGrant{BlockID: block, Name: name, Kind: NoteAppGrantKindCollection, Config: []byte(`{}`)}
	}
	first := g(b1.ID, "rsvps")
	require.NoError(t, db.Create(&first).Error)
	assert.Equal(t, NoteAppGrantPending, first.State, "a new grant is pending")
	assert.EqualValues(t, 1, first.Version)

	dup := g(b1.ID, "rsvps")
	assert.Error(t, db.Create(&dup).Error, "the same name twice in one block")
	other := g(b2.ID, "rsvps")
	assert.NoError(t, db.Create(&other).Error, "the same name in another block")
}

func TestEnsureNoteAppIndexes_UpgradesATableMissingTheUniqueIndex(t *testing.T) {
	db := noteAppTestDB(t)
	// A table created before the explicit index existed has no uniqueness.
	require.NoError(t, db.Exec("DROP INDEX idx_note_app_grants_block_name").Error)
	require.NoError(t, db.Exec("DROP INDEX idx_app_entries_grant_note").Error)
	require.NoError(t, db.Exec("DROP INDEX idx_app_entries_public_id").Error)
	require.NoError(t, EnsureNoteAppIndexes(db))
	require.NoError(t, EnsureNoteAppIndexes(db), "idempotent")

	var unique int
	require.NoError(t, db.Raw(`SELECT count(*) FROM sqlite_master WHERE type='index' AND sql LIKE 'CREATE UNIQUE%' AND name IN
		('idx_note_app_grants_block_name','idx_app_entries_grant_note','idx_app_entries_public_id','idx_note_app_checks_block_hash')`).Scan(&unique).Error)
	assert.Equal(t, 4, unique)
}

func TestAppEntry_UniquenessAndReservations(t *testing.T) {
	db := noteAppTestDB(t)
	note := Note{Name: "n"}
	require.NoError(t, db.Create(&note).Error)
	blk := NoteBlock{NoteID: note.ID, Type: "app", Position: "a", Content: []byte(`{}`), State: []byte(`{}`)}
	require.NoError(t, db.Create(&blk).Error)
	grant := NoteAppGrant{BlockID: blk.ID, Name: "g", Kind: NoteAppGrantKindCollection, Config: []byte(`{}`)}
	require.NoError(t, db.Create(&grant).Error)

	newID := func() string {
		id, err := NewAppEntryPublicID()
		require.NoError(t, err)
		return id
	}
	// Reservations have no note yet; several can exist at once.
	for i := 0; i < 3; i++ {
		e := AppEntry{GrantID: grant.ID, PublicID: newID()}
		require.NoError(t, db.Create(&e).Error, "reservation %d", i)
	}

	entryNote := Note{Name: "entry"}
	require.NoError(t, db.Create(&entryNote).Error)
	e := AppEntry{GrantID: grant.ID, NoteID: &entryNote.ID, PublicID: newID()}
	require.NoError(t, db.Create(&e).Error)
	assert.Equal(t, AppEntrySourceVisitor, e.Source)

	again := AppEntry{GrantID: grant.ID, NoteID: &entryNote.ID, PublicID: newID()}
	assert.Error(t, db.Create(&again).Error, "a note belongs to a grant once")
	samePublic := AppEntry{GrantID: grant.ID, PublicID: e.PublicID}
	assert.Error(t, db.Create(&samePublic).Error, "public ids are unique")
}

func TestNewAppEntryPublicID_Shape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		id, err := NewAppEntryPublicID()
		require.NoError(t, err)
		assert.Len(t, id, 26)
		assert.Equal(t, strings.ToLower(id), id)
		assert.True(t, IsAppEntryPublicID(id), id)
		assert.False(t, seen[id])
		seen[id] = true
	}
	for _, bad := range []string{"", "12", strings.Repeat("a", 25), strings.Repeat("A", 26), strings.Repeat("1", 26), strings.Repeat("a", 27), strings.Repeat("a", 25) + "-"} {
		assert.False(t, IsAppEntryPublicID(bad), bad)
	}
}
