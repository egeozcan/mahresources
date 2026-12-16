package application_context

import (
	"testing"

	"gorm.io/gorm"

	"mahresources/models"
)

// runScopedSubqueriesStayUnderTheCeiling builds one statement over a subtree
// at the engine's inline budget that applies the scope six times: the outer
// notes query and five scoped subqueries. Each would inline the whole set if
// it judged itself alone, binding six budgets, past SQLite's 32766 and
// Postgres's 65535 parameters. The read must succeed and stay under the ceiling.
func runScopedSubqueriesStayUnderTheCeiling(t *testing.T, ctx *MahresourcesContext, budget, ceiling int) {
	t.Helper()
	f := buildLargeScopeFixture(t, ctx, budget-1) // root + children = budget ids
	if n := len(scopeFromContext(f.scoped.db.Statement.Context).allowed); n != budget {
		t.Fatalf("fixture subtree has %d ids, want the inline budget %d", n, budget)
	}
	q := f.scoped.db.Model(&models.Note{})
	for i := 0; i < 5; i++ {
		q = q.Where("notes.id IN (?)", f.scoped.db.Model(&models.Note{}).Select("id"))
	}
	stmt := q.Session(&gorm.Session{DryRun: true}).Find(&[]models.Note{}).Statement
	if got := len(stmt.Vars); got > ceiling {
		t.Fatalf("one statement binds %d parameters, past the %d ceiling", got, ceiling)
	}
	var notes []models.Note
	if err := q.Find(&notes).Error; err != nil {
		t.Fatalf("scoped read with five scoped subqueries: %v", err)
	}
	if len(notes) != 1 || notes[0].ID != f.inNote.ID {
		t.Fatalf("read %d notes, want only the inside note", len(notes))
	}
}

func TestScopedSubqueriesStayUnderTheCeiling(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	runScopedSubqueriesStayUnderTheCeiling(t, ctx, sqliteInlineIDBudget, sqliteMaxVariables)
}
