package application_context

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"mahresources/models"
	"mahresources/models/query_models"
)

// B1: Adding the first text block to a note that already has a description must
// migrate the description into the block, not wipe it.
func TestCreateBlock_PreservesExistingDescription(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNoteWithDescription(ctx, "n", "Hello world")
	require.NoError(t, err)

	block, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID:  note.ID,
		Type:    "text",
		Content: json.RawMessage(`{"text":""}`),
	})
	require.NoError(t, err)

	var reloaded models.Note
	require.NoError(t, ctx.db.First(&reloaded, note.ID).Error)
	assert.Equal(t, "Hello world", reloaded.Description,
		"adding an empty first text block must not wipe the existing description")

	var content struct {
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(block.Content, &content))
	assert.Equal(t, "Hello world", content.Text,
		"the new first text block should be seeded from the existing description")
}

// A second empty text block must NOT overwrite the description that the first
// text block owns.
func TestCreateBlock_SecondEmptyTextBlockKeepsDescription(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)

	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "d",
		Content: json.RawMessage(`{"text":"first"}`),
	})
	require.NoError(t, err)
	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "h",
		Content: json.RawMessage(`{"text":""}`),
	})
	require.NoError(t, err)

	var reloaded models.Note
	require.NoError(t, ctx.db.First(&reloaded, note.ID).Error)
	assert.Equal(t, "first", reloaded.Description,
		"the first text block remains the description source after a second text block is added")
}

// B1 (review follow-up): inserting an EMPTY text block *before* the current
// first text block must not clear the description — the new first block inherits
// it. Counting only existing text blocks would miss this; we check position.
func TestCreateBlock_EmptyTextBlockInsertedBeforeFirstPreservesDescription(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)

	// First text block at position "h" becomes the description source.
	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "h", Content: json.RawMessage(`{"text":"Hello"}`),
	})
	require.NoError(t, err)
	var n1 models.Note
	require.NoError(t, ctx.db.First(&n1, note.ID).Error)
	require.Equal(t, "Hello", n1.Description)

	// Insert an EMPTY text block BEFORE it (position "d" < "h").
	inserted, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "d", Content: json.RawMessage(`{"text":""}`),
	})
	require.NoError(t, err)

	var n2 models.Note
	require.NoError(t, ctx.db.First(&n2, note.ID).Error)
	assert.Equal(t, "Hello", n2.Description,
		"inserting an empty text block before the first must not clear the description")

	var content struct {
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(inserted.Content, &content))
	assert.Equal(t, "", content.Text,
		"the new empty block must not be seeded: the text already lives in the next block, and a copy would duplicate it")

	// Typing into the new top block makes it the description source.
	_, err = ctx.UpdateBlockContent(inserted.ID, json.RawMessage(`{"text":"Intro"}`))
	require.NoError(t, err)
	var n3 models.Note
	require.NoError(t, ctx.db.First(&n3, note.ID).Error)
	assert.Equal(t, "Intro", n3.Description, "the first non-empty text block is the description source")
}

// Editing the note's description updates the block the description mirrors: the
// first non-empty text block, not an empty one inserted above it.
func TestUpdateNoteDescription_TargetsFirstNonEmptyTextBlock(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	filled, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "h", Content: json.RawMessage(`{"text":"Hello"}`),
	})
	require.NoError(t, err)
	empty, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "d", Content: json.RawMessage(`{"text":""}`),
	})
	require.NoError(t, err)

	_, err = ctx.CreateOrUpdateNote(&query_models.NoteEditor{
		ID:          note.ID,
		NoteCreator: query_models.NoteCreator{Name: "n", Description: "Changed"},
	})
	require.NoError(t, err)

	var got models.NoteBlock
	require.NoError(t, ctx.db.First(&got, filled.ID).Error)
	assert.JSONEq(t, `{"text":"Changed"}`, string(got.Content))
	var top models.NoteBlock
	require.NoError(t, ctx.db.First(&top, empty.ID).Error)
	assert.JSONEq(t, `{"text":""}`, string(top.Content), "the empty block above is left alone")
}

// A note with a description and no text blocks still migrates the description
// into its first text block.
func TestCreateBlock_FirstTextBlockOfNoteIsSeededFromDescription(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	require.NoError(t, ctx.db.Model(&models.Note{}).Where("id = ?", note.ID).Update("description", "Legacy").Error)
	inserted, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "h", Content: json.RawMessage(`{"text":""}`),
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"text":"Legacy"}`, string(inserted.Content))
}

// B2: ReorderBlocks must reject empty-string positions (which sort first and can
// wipe the description via the first-text-block sync).
func TestReorderBlocks_RejectsEmptyPosition(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	b1, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "d",
		Content: json.RawMessage(`{"text":"Important"}`),
	})
	require.NoError(t, err)

	err = ctx.ReorderBlocks(note.ID, map[uint]string{b1.ID: ""})
	assert.Error(t, err, "reorder with an empty position must be rejected")

	var reloaded models.Note
	require.NoError(t, ctx.db.First(&reloaded, note.ID).Error)
	assert.Equal(t, "Important", reloaded.Description,
		"a rejected reorder must not wipe the description")

	var reloadedBlock models.NoteBlock
	require.NoError(t, ctx.db.First(&reloadedBlock, b1.ID).Error)
	assert.Equal(t, "d", reloadedBlock.Position, "rejected reorder must not change positions")
}

// B5: ReorderBlocks must reject a position that collides with a block not
// included in the submitted (partial) map.
func TestReorderBlocks_RejectsCollisionWithUnsubmittedBlock(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	a, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "divider", Position: "d", Content: json.RawMessage(`{}`)})
	require.NoError(t, err)
	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "divider", Position: "h", Content: json.RawMessage(`{}`)})
	require.NoError(t, err)
	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "divider", Position: "p", Content: json.RawMessage(`{}`)})
	require.NoError(t, err)

	// Move A onto C's position ("p") via a single-entry partial map.
	err = ctx.ReorderBlocks(note.ID, map[uint]string{a.ID: "p"})
	assert.Error(t, err, "reorder colliding with an unsubmitted block's position must be rejected")
}

// A legitimate full-permutation reorder must still succeed.
func TestReorderBlocks_AllowsValidSwap(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	a, _ := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "divider", Position: "d", Content: json.RawMessage(`{}`)})
	b, _ := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "divider", Position: "h", Content: json.RawMessage(`{}`)})

	err = ctx.ReorderBlocks(note.ID, map[uint]string{a.ID: "h", b.ID: "d"})
	assert.NoError(t, err, "a valid position swap must still be accepted")
}

// B3: UpdateBlockState must reject a literal JSON null (which would wipe state,
// including via the anonymous share-server path).
func TestUpdateBlockState_RejectsNull(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	b, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "todos", Position: "d",
		Content: json.RawMessage(`{"items":[{"id":"t1","label":"x"}]}`),
	})
	require.NoError(t, err)

	_, err = ctx.UpdateBlockState(b.ID, json.RawMessage(`{"checked":["t1"]}`))
	require.NoError(t, err)

	_, err = ctx.UpdateBlockState(b.ID, json.RawMessage(`null`))
	assert.Error(t, err, "null state must be rejected")

	var reloaded models.NoteBlock
	require.NoError(t, ctx.db.First(&reloaded, b.ID).Error)
	assert.JSONEq(t, `{"checked":["t1"]}`, string(reloaded.State),
		"a rejected null state write must not wipe the saved state")
}

// B4: UpdateBlockContent must reject a literal JSON null content.
func TestUpdateBlockContent_RejectsNull(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	b, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "references", Position: "d",
		Content: json.RawMessage(`{"groupIds":[]}`),
	})
	require.NoError(t, err)

	_, err = ctx.UpdateBlockContent(b.ID, json.RawMessage(`null`))
	assert.Error(t, err, "null content must be rejected")
}

// D3: creating a block whose note has an over-long position string triggers an
// automatic rebalance, so positions never grow unbounded toward the size:64 cap.
func TestCreateBlock_AutoRebalancesLongPositions(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)

	// Seed a block with an artificially long position (simulates accumulated
	// growth from many same-spot insertions). 12 > rebalanceThreshold (8).
	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "divider", Position: "aaaaaaaaaaaa", Content: json.RawMessage(`{}`),
	})
	require.NoError(t, err)

	var positions []string
	require.NoError(t, ctx.db.Model(&models.NoteBlock{}).
		Where("note_id = ?", note.ID).Pluck("position", &positions).Error)
	require.NotEmpty(t, positions)
	for _, p := range positions {
		assert.LessOrEqual(t, len(p), 8, "positions should be auto-rebalanced under the threshold")
	}
}

// Review #13: auto-rebalance triggered by a create must PRESERVE block order, not
// just shorten positions. Uses 3 ordered blocks so order is actually verifiable.
func TestCreateBlock_AutoRebalancePreservesOrder(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)

	a, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "divider", Position: "d", Content: json.RawMessage(`{}`)})
	require.NoError(t, err)
	b, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "divider", Position: "h", Content: json.RawMessage(`{}`)})
	require.NoError(t, err)
	// "zzzzzzzzzzzz" (12 chars) sorts last and exceeds the rebalance threshold,
	// so creating it triggers the auto-rebalance over all three blocks.
	c, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "divider", Position: "zzzzzzzzzzzz", Content: json.RawMessage(`{}`)})
	require.NoError(t, err)

	blocks, err := ctx.GetBlocksForNote(note.ID)
	require.NoError(t, err)
	require.Len(t, blocks, 3)
	assert.Equal(t, a.ID, blocks[0].ID, "order A,B,C must be preserved through auto-rebalance")
	assert.Equal(t, b.ID, blocks[1].ID)
	assert.Equal(t, c.ID, blocks[2].ID)
	for _, bl := range blocks {
		assert.LessOrEqual(t, len(bl.Position), 8, "positions must be rebalanced under the threshold")
	}
}

// Review #3: two text blocks at the SAME position must resolve the first text
// block deterministically (position ASC, id ASC), so the older non-empty block
// keeps owning the description instead of an empty later block wiping it.
func TestCreateBlock_TiedPositionKeepsDescriptionDeterministic(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)

	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "text", Position: "d", Content: json.RawMessage(`{"text":"Hello"}`)})
	require.NoError(t, err)
	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "text", Position: "d", Content: json.RawMessage(`{"text":""}`)})
	require.NoError(t, err)

	var n models.Note
	require.NoError(t, ctx.db.First(&n, note.ID).Error)
	assert.Equal(t, "Hello", n.Description,
		"with the id-ASC tiebreak the older 'Hello' block is first, so the description survives")
}

// Review #6: the ICS scheme allowlist accepts http(s) and rejects everything else.
func TestICS_AllowedScheme(t *testing.T) {
	for _, ok := range []string{"http://x/c.ics", "https://x/c.ics", "HTTPS://X/C.ics"} {
		assert.True(t, allowedICSScheme(ok), "scheme should be allowed: %s", ok)
	}
	for _, bad := range []string{"file:///etc/passwd", "gopher://x/", "ftp://x/c.ics", "", "javascript:alert(1)", "not a url"} {
		assert.False(t, allowedICSScheme(bad), "scheme should be rejected: %s", bad)
	}
}

// Review #6: the runtime fetch must re-validate redirect targets, so an http(s)
// URL that 302-redirects to a non-http(s) scheme is blocked (SSRF defense).
func TestFetchICS_RejectsRedirectToNonHttpScheme(t *testing.T) {
	ctx := createBlockTestContext(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
	}))
	defer srv.Close()

	_, _, err := ctx.fetchAndCacheICS(srv.URL, nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, errICSRedirectBlocked)
	// #164: the text a reader sees names no part of the feed URL.
	assert.Equal(t, "calendar feed unreachable", err.Error())
}

// B4: CreateBlock must also reject explicit null content (non-empty "null").
func TestCreateBlock_RejectsNullContent(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)

	_, err = ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "references", Position: "d",
		Content: json.RawMessage(`null`),
	})
	assert.Error(t, err, "explicit null content on create must be rejected")
}

// injectReorderBeforeBlockUpdate moves the block to newPos inside the write's
// own transaction, just before its UPDATE runs: a reorder that committed after
// the content or state save read the row.
func injectReorderBeforeBlockUpdate(t *testing.T, ctx *MahresourcesContext, blockID uint, newPos string) {
	t.Helper()
	const name = "test:reorder_between_read_and_write"
	fired := false
	require.NoError(t, ctx.db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if fired || tx.Statement.Table != "note_blocks" {
			return
		}
		fired = true
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE note_blocks SET position = ? WHERE id = ?", newPos, blockID).Error; err != nil {
			tx.AddError(err)
		}
	}))
	t.Cleanup(func() { _ = ctx.db.Callback().Update().Remove(name) })
}

// A content save writes only the content: it never puts back the position a
// reorder gave the block after the save read it (Alt+Arrow from a heading
// moves the block while the heading's field saves).
func TestUpdateBlockContent_KeepsAConcurrentReorder(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	block, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "heading", Position: "b", Content: json.RawMessage(`{"text":"Alpha","level":2}`),
	})
	require.NoError(t, err)

	injectReorderBeforeBlockUpdate(t, ctx, block.ID, "d")
	saved, err := ctx.UpdateBlockContent(block.ID, json.RawMessage(`{"text":"Alpha!","level":2}`))
	require.NoError(t, err)

	var got models.NoteBlock
	require.NoError(t, ctx.db.First(&got, block.ID).Error)
	assert.Equal(t, "d", got.Position, "the reorder survives the content save")
	assert.JSONEq(t, `{"text":"Alpha!","level":2}`, string(got.Content))
	assert.Equal(t, "d", saved.Position, "the response carries the stored position")
}

// The same for a state save (a to-do's checked items).
func TestUpdateBlockState_KeepsAConcurrentReorder(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	block, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "todos", Position: "b", Content: json.RawMessage(`{"items":[{"id":"t1","label":"Delta"}]}`),
	})
	require.NoError(t, err)

	injectReorderBeforeBlockUpdate(t, ctx, block.ID, "d")
	_, err = ctx.UpdateBlockState(block.ID, json.RawMessage(`{"checked":["t1"]}`))
	require.NoError(t, err)

	var got models.NoteBlock
	require.NoError(t, ctx.db.First(&got, block.ID).Error)
	assert.Equal(t, "d", got.Position, "the reorder survives the state save")
	assert.JSONEq(t, `{"checked":["t1"]}`, string(got.State))
}

// The inline description editor, the CLI and MCP write through UpdateDescription:
// it targets the same block as a note update, the first text block with text, not
// an empty one above it.
func TestEntityWriterUpdateDescription_TargetsFirstNonEmptyTextBlock(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	filled, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "h", Content: json.RawMessage(`{"text":"Hello"}`),
	})
	require.NoError(t, err)
	empty, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "d", Content: json.RawMessage(`{"text":""}`),
	})
	require.NoError(t, err)

	require.NoError(t, NewEntityWriter[models.Note](ctx).UpdateDescription(note.ID, "Changed"))

	var got models.NoteBlock
	require.NoError(t, ctx.db.First(&got, filled.ID).Error)
	assert.JSONEq(t, `{"text":"Changed"}`, string(got.Content))
	var top models.NoteBlock
	require.NoError(t, ctx.db.First(&top, empty.ID).Error)
	assert.JSONEq(t, `{"text":""}`, string(top.Content), "the empty block above is left alone")
}

// A note whose only text block's content does not parse keeps its description:
// there is no text to mirror, so the sync leaves it alone rather than blank it.
func TestDescriptionSync_UnparsableTextBlockKeepsDescription(t *testing.T) {
	ctx := createBlockTestContext(t)
	note, err := createTestNote(ctx, "n")
	require.NoError(t, err)
	block, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
		NoteID: note.ID, Type: "text", Position: "d", Content: json.RawMessage(`{"text":"Hello"}`),
	})
	require.NoError(t, err)
	require.NoError(t, ctx.db.Exec("UPDATE note_blocks SET content = ? WHERE id = ?", `"not an object"`, block.ID).Error)

	require.NoError(t, ctx.db.Transaction(func(tx *gorm.DB) error { return syncFirstTextBlockToDescriptionTx(tx, note.ID) }))

	var got models.Note
	require.NoError(t, ctx.db.First(&got, note.ID).Error)
	assert.Equal(t, "Hello", got.Description)
}

// Clearing the description empties the block it mirrors; the description then
// follows the next text block with text, so saving the note form again (which
// posts the description it shows) never blanks that block.
func TestClearingTheDescriptionNeverBlanksTheNextTextBlock(t *testing.T) {
	for _, via := range []string{"form", "endpoint"} {
		t.Run(via, func(t *testing.T) {
			ctx := createBlockTestContext(t)
			note, err := createTestNote(ctx, "n")
			require.NoError(t, err)
			a, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
				NoteID: note.ID, Type: "text", Position: "d", Content: json.RawMessage(`{"text":"x"}`),
			})
			require.NoError(t, err)
			b, err := ctx.CreateBlock(&query_models.NoteBlockEditor{
				NoteID: note.ID, Type: "text", Position: "h", Content: json.RawMessage(`{"text":"y"}`),
			})
			require.NoError(t, err)

			if via == "form" {
				_, err = ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: note.ID, NoteCreator: query_models.NoteCreator{Name: "n", Description: ""}})
			} else {
				err = NewEntityWriter[models.Note](ctx).UpdateDescription(note.ID, "")
			}
			require.NoError(t, err)

			var stored models.Note
			require.NoError(t, ctx.db.First(&stored, note.ID).Error)
			assert.Equal(t, "y", stored.Description, "the description follows the next text block with text")

			// The form saved again, with the description it now shows.
			_, err = ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: note.ID, NoteCreator: query_models.NoteCreator{Name: "renamed", Description: stored.Description}})
			require.NoError(t, err)

			var gotA, gotB models.NoteBlock
			require.NoError(t, ctx.db.First(&gotA, a.ID).Error)
			require.NoError(t, ctx.db.First(&gotB, b.ID).Error)
			assert.JSONEq(t, `{"text":""}`, string(gotA.Content))
			assert.JSONEq(t, `{"text":"y"}`, string(gotB.Content), "the second block keeps its text")
		})
	}
}
