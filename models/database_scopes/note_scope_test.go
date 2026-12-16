package database_scopes

import (
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newNoteTestDB opens an isolated in-memory SQLite DB and migrates the
// minimal note_types and notes table schema needed for note scope tests.
func newNoteTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory DB: %v", err)
	}
	if err := db.AutoMigrate(&models.NoteType{}, &models.TemplateRevision{}, &models.Note{}); err != nil {
		t.Fatalf("failed to migrate NoteType/Note tables: %v", err)
	}
	return db
}

// seedNoteType inserts a minimal NoteType row with the given name and returns it.
func seedNoteType(t *testing.T, db *gorm.DB, name string) models.NoteType {
	t.Helper()
	nt := models.NoteType{Name: name}
	if err := db.Create(&nt).Error; err != nil {
		t.Fatalf("failed to seed note type %q: %v", name, err)
	}
	return nt
}

// seedNote inserts a minimal Note row with the given name and optional NoteTypeId.
func seedNote(t *testing.T, db *gorm.DB, name string, noteTypeId *uint) {
	t.Helper()
	n := models.Note{Name: name, NoteTypeId: noteTypeId}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("failed to seed note %q: %v", name, err)
	}
}

func TestNoteScope_NoteTypeIds_AllowsListedTypes(t *testing.T) {
	db := newNoteTestDB(t)
	nt1 := seedNoteType(t, db, "Type 1")
	nt2 := seedNoteType(t, db, "Type 2")
	nt3 := seedNoteType(t, db, "Type 3")
	seedNote(t, db, "n1", &nt1.ID)
	seedNote(t, db, "n2", &nt2.ID)
	seedNote(t, db, "n3", &nt3.ID)

	var got []models.Note
	err := db.Model(&models.Note{}).
		Scopes(NoteQuery(&query_models.NoteQuery{
			NoteTypeIds: []uint{nt1.ID, nt2.ID},
		}, true, db, Visibility{})).
		Find(&got).Error
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 results, got %d", len(got))
	}
	for _, n := range got {
		if n.NoteTypeId != nil && *n.NoteTypeId == nt3.ID {
			t.Errorf("note with type 3 should not be in results")
		}
	}
}

// #165: share_token is a bearer credential, so it is no sort key. The list
// keeps its default created_at desc order, as for any rejected sort string.
func TestNoteScope_SortByShareTokenIsIgnored(t *testing.T) {
	db := newNoteTestDB(t)
	// Tokens sort a < b < c; creation order (and so the default order) differs.
	for _, n := range []struct{ name, token string }{{"n-b", "bbbb"}, {"n-c", "cccc"}, {"n-a", "aaaa"}} {
		token := n.token
		if err := db.Create(&models.Note{Name: n.name, ShareToken: &token}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// SQLite's CURRENT_TIMESTAMP resolution can tie: order ties by id instead.
	db.Exec("UPDATE notes SET created_at = datetime('2026-01-01', '+' || id || ' minutes')")

	for _, sort := range []string{"share_token", "share_token desc", "share_token asc", "share_token\tdesc", "share_token\nasc"} {
		var got []models.Note
		stmt := db.Session(&gorm.Session{DryRun: true}).Model(&models.Note{}).
			Scopes(NoteQuery(&query_models.NoteQuery{SortBy: []string{sort}}, false, db, Visibility{})).
			Find(&got).Statement
		if sql := stmt.SQL.String(); strings.Contains(sql, "share_token") {
			t.Errorf("SortBy %q reached the SQL: %s", sort, sql)
		}
		if err := db.Model(&models.Note{}).
			Scopes(NoteQuery(&query_models.NoteQuery{SortBy: []string{sort}}, false, db, Visibility{})).
			Find(&got).Error; err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, n := range got {
			names = append(names, n.Name)
		}
		if strings.Join(names, ",") != "n-a,n-c,n-b" {
			t.Errorf("SortBy %q order = %v, want the default created_at desc", sort, names)
		}
	}
}
