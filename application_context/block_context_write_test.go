package application_context

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// injectBeforeBlockUpdate runs fn once, inside the write's own transaction just
// before its UPDATE on note_blocks: a write that committed after the save read
// the row (the interleave is injected, not raced).
func injectBeforeBlockUpdate(t *testing.T, ctx *MahresourcesContext, name string, fn func(tx *gorm.DB) error) {
	t.Helper()
	fired := false
	require.NoError(t, ctx.db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if fired || tx.Statement.Table != "note_blocks" {
			return
		}
		fired = true
		if err := fn(tx.Session(&gorm.Session{NewDB: true})); err != nil {
			tx.AddError(err)
		}
	}))
	t.Cleanup(func() { _ = ctx.db.Callback().Update().Remove(name) })
}

// A content save writes the content column only. A state PATCH that landed
// after the save read the row (ticking a to-do while its label's debounced
// save is in flight) must survive it, and so must the block's other columns.
func testBlockContentSaveKeepsConcurrentState(t *testing.T, ctx *MahresourcesContext) {
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	block, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "todos", Position: "b",
		Content: json.RawMessage(`{"items":[{"id":"t1","label":"milk"}]}`),
	})
	require.NoError(t, err)
	before := block.UpdatedAt
	time.Sleep(5 * time.Millisecond)

	injectBeforeBlockUpdate(t, ctx, "test:state_between_read_and_content_write", func(tx *gorm.DB) error {
		return tx.Exec("UPDATE note_blocks SET state = ? WHERE id = ?", `{"checked":["t1"]}`, block.ID).Error
	})
	saved, err := ctx.UpdateBlockContent(block.ID, json.RawMessage(`{"items":[{"id":"t1","label":"oat milk"}]}`))
	require.NoError(t, err)

	var got models.NoteBlock
	require.NoError(t, ctx.db.First(&got, block.ID).Error)
	assert.JSONEq(t, `{"items":[{"id":"t1","label":"oat milk"}]}`, string(got.Content))
	assert.JSONEq(t, `{"checked":["t1"]}`, string(got.State), "the state that landed meanwhile survives the content save")
	assert.JSONEq(t, `{"checked":["t1"]}`, string(saved.State), "the response carries the stored state")
	assert.True(t, got.UpdatedAt.After(before), "updated_at advances")
	assert.Equal(t, "b", got.Position)
	assert.Equal(t, note.ID, got.NoteID)
	assert.Equal(t, block.CreatedByUserId, got.CreatedByUserId)
}

// The same for a state PATCH racing a content save.
func testBlockStateSaveKeepsConcurrentContent(t *testing.T, ctx *MahresourcesContext) {
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	block, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "todos", Position: "b",
		Content: json.RawMessage(`{"items":[{"id":"t1","label":"milk"}]}`),
	})
	require.NoError(t, err)
	before := block.UpdatedAt
	time.Sleep(5 * time.Millisecond)

	injectBeforeBlockUpdate(t, ctx, "test:content_between_read_and_state_write", func(tx *gorm.DB) error {
		return tx.Exec("UPDATE note_blocks SET content = ? WHERE id = ?", `{"items":[{"id":"t1","label":"oat milk"}]}`, block.ID).Error
	})
	saved, err := ctx.UpdateBlockState(block.ID, json.RawMessage(`{"checked":["t1"]}`))
	require.NoError(t, err)

	var got models.NoteBlock
	require.NoError(t, ctx.db.First(&got, block.ID).Error)
	assert.JSONEq(t, `{"checked":["t1"]}`, string(got.State))
	assert.JSONEq(t, `{"items":[{"id":"t1","label":"oat milk"}]}`, string(got.Content), "the content that landed meanwhile survives the state save")
	assert.JSONEq(t, `{"items":[{"id":"t1","label":"oat milk"}]}`, string(saved.Content), "the response carries the stored content")
	assert.True(t, got.UpdatedAt.After(before), "updated_at advances")
	assert.Equal(t, "b", got.Position)
	assert.Equal(t, note.ID, got.NoteID)
	assert.Equal(t, block.CreatedByUserId, got.CreatedByUserId)
}

func TestUpdateBlockContent_KeepsConcurrentState(t *testing.T) {
	testBlockContentSaveKeepsConcurrentState(t, createBlockTestContext(t))
}

func TestUpdateBlockState_KeepsConcurrentContent(t *testing.T) {
	testBlockStateSaveKeepsConcurrentContent(t, createBlockTestContext(t))
}

