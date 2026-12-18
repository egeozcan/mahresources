package api_tests

import (
	"fmt"
	"strings"
	"testing"
)

// Widget blocks show their view in edit mode until they are worked on
// (docs/plans/2026-12-17-note-editing-ux.md, section 1). The editor's own
// `editMode` keeps its meaning; what changes is the closure each widget
// component is handed. This renders the note page, whose block editor partial
// ships every card's markup verbatim inside <template>, and pins the closure of
// each widget: a table, calendar, gallery, references or plugin block, and the
// note app block's isEditing, read blockEditing(block.id), and the to-do list
// still reads editMode (its edit inputs are metric-matched to its view and show
// from the moment edit mode starts).
func TestBlockEditor_WidgetClosuresFollowBlockEditing(t *testing.T) {
	tc := SetupTestEnv(t)
	note := tc.createNoteWithBlocks(t)

	_, body := tc.getHTML(t, fmt.Sprintf("/note?id=%d", note.ID))
	page := whitespaceRe.ReplaceAllString(body, " ")
	if !strings.Contains(page, "block-editor") {
		t.Fatal("the block editor is not on the page, so this test measured nothing")
	}

	widgets := []struct{ name, component string }{
		{"gallery", `blockGallery(block, (id, content) => updateBlockContent(id, content), () => `},
		{"references", `blockReferences(block, (id, content) => updateBlockContent(id, content), () => `},
		{"table", `blockTable(block, (id, content) => updateBlockContent(id, content), (id, state) => updateBlockState(id, state), () => `},
		{"calendar", `blockCalendar(block, (id, content) => updateBlockContent(id, content), (id, state) => updateBlockState(id, state), () => `},
		{"plugin", `blockPlugin(() => block, () => `},
		{"note app", `isEditing: () => `},
	}
	for _, w := range widgets {
		i := strings.Index(page, w.component)
		if i < 0 {
			t.Errorf("%s: its component is not on the page (%q)", w.name, w.component)
			continue
		}
		closure := page[i+len(w.component):]
		if !strings.HasPrefix(closure, "blockEditing(block.id)") {
			t.Errorf("%s: its edit-mode closure must read blockEditing(block.id); it reads %q", w.name, closure[:40])
		}
	}

	todos := `blockTodos(block, (id, content) => updateBlockContent(id, content), (id, state) => updateBlockState(id, state), () => `
	i := strings.Index(page, todos)
	if i < 0 {
		t.Fatal("the to-do component is not on the page")
	}
	if !strings.HasPrefix(page[i+len(todos):], "editMode") {
		t.Errorf("the to-do list's closure must keep reading editMode; it reads %q", page[i+len(todos):][:40])
	}

	// The spreadsheet's grid keeps following the editor-wide edit mode; only its toolbar
	// follows the block being worked on.
	if !strings.Contains(page, `setEditMode(editMode); setToolbarShown(blockEditing(block.id))`) {
		t.Error("the spreadsheet card must call setEditMode(editMode) and setToolbarShown(blockEditing(block.id))")
	}

	// No other component is handed the bare editor-wide closure any more.
	if n := strings.Count(page, "() => editMode"); n != 1 {
		t.Errorf("only the to-do list may be handed () => editMode; found %d", n)
	}
}
