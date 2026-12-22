//go:build json1 && fts5

package application_context

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/query_models"
)

func pluginBlockTestNote(t *testing.T, ctx *MahresourcesContext, description string, owner *uint) *models.Note {
	t.Helper()
	note := &models.Note{Name: "n", Description: description, OwnerId: owner}
	require.NoError(t, ctx.db.Create(note).Error)
	return note
}

func storedBlock(t *testing.T, ctx *MahresourcesContext, id float64) models.NoteBlock {
	t.Helper()
	var block models.NoteBlock
	require.NoError(t, ctx.db.First(&block, uint(id)).Error)
	return block
}

func todosContentOpt(ids ...string) map[string]any {
	items := []any{}
	for _, id := range ids {
		items = append(items, map[string]any{"id": id, "label": "do " + id})
	}
	return map[string]any{"items": items}
}

func TestPluginDBAdapter_NoteBlockCRUD(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}
	note := pluginBlockTestNote(t, ctx, "", nil)

	created, err := adapter.CreateNoteBlock(note.ID, map[string]any{
		"type":    "todos",
		"content": todosContentOpt("a", "b"),
		"state":   map[string]any{"checked": []any{"a"}},
	})
	require.NoError(t, err)
	assert.Equal(t, float64(note.ID), created["note_id"])
	id := created["id"].(float64)
	stored := storedBlock(t, ctx, id)
	assert.JSONEq(t, `{"items":[{"id":"a","label":"do a"},{"id":"b","label":"do b"}]}`, string(stored.Content))
	assert.JSONEq(t, `{"checked":["a"]}`, string(stored.State))

	// The reader's shape plus note_id.
	read, err := adapter.GetNoteData(note.ID)
	require.NoError(t, err)
	want := read["blocks"].([]any)[0].(map[string]any)
	want["note_id"] = float64(note.ID)
	assert.Equal(t, want, created)

	// A key left out keeps its stored value, in both directions.
	updated, err := adapter.UpdateNoteBlock(uint(id), map[string]any{"state": map[string]any{"checked": []any{"b"}}})
	require.NoError(t, err)
	assert.Equal(t, created["content"], updated["content"])
	assert.JSONEq(t, `{"checked":["b"]}`, string(storedBlock(t, ctx, id).State))

	updated, err = adapter.UpdateNoteBlock(uint(id), map[string]any{"content": todosContentOpt("b")})
	require.NoError(t, err)
	assert.Equal(t, float64(note.ID), updated["note_id"])
	stored = storedBlock(t, ctx, id)
	assert.JSONEq(t, `{"items":[{"id":"b","label":"do b"}]}`, string(stored.Content))
	assert.JSONEq(t, `{"checked":["b"]}`, string(stored.State))

	_, err = adapter.UpdateNoteBlock(uint(id), map[string]any{
		"content": todosContentOpt("c"), "state": map[string]any{"checked": []any{"c"}},
	})
	require.NoError(t, err)
	stored = storedBlock(t, ctx, id)
	assert.JSONEq(t, `{"items":[{"id":"c","label":"do c"}]}`, string(stored.Content))
	assert.JSONEq(t, `{"checked":["c"]}`, string(stored.State))

	require.NoError(t, adapter.DeleteNoteBlock(uint(id)))
	assert.Zero(t, countRows(t, ctx, &models.NoteBlock{}, ""))

	_, err = adapter.UpdateNoteBlock(uint(id), map[string]any{"content": todosContentOpt("c")})
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = adapter.UpdateNoteBlock(uint(id), map[string]any{
		"content": todosContentOpt("c"), "state": map[string]any{"checked": []any{}},
	})
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.ErrorIs(t, adapter.DeleteNoteBlock(uint(id)), gorm.ErrRecordNotFound)
	_, err = adapter.CreateNoteBlock(note.ID+100, map[string]any{"type": "todos"})
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestPluginDBAdapter_CreateNoteBlockDefaultsAndOrder(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}
	note := pluginBlockTestNote(t, ctx, "", nil)

	first, err := adapter.CreateNoteBlock(note.ID, map[string]any{"type": "todos"})
	require.NoError(t, err)
	stored := storedBlock(t, ctx, first["id"].(float64))
	assert.JSONEq(t, `{"items":[]}`, string(stored.Content))
	assert.JSONEq(t, `{"checked":[]}`, string(stored.State))

	second, err := adapter.CreateNoteBlock(note.ID, map[string]any{
		"type": "todos", "state": map[string]any{"checked": []any{"x"}},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"items":[]}`, string(storedBlock(t, ctx, second["id"].(float64)).Content))

	read, err := adapter.GetNoteData(note.ID)
	require.NoError(t, err)
	blocks := read["blocks"].([]any)
	require.Len(t, blocks, 2)
	assert.Equal(t, first["id"], blocks[0].(map[string]any)["id"], "a new block goes last")
}

func TestPluginDBAdapter_NoteBlockRefusals(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}
	note := pluginBlockTestNote(t, ctx, "", nil)

	for name, opts := range map[string]map[string]any{
		"no type":                {},
		"unknown type":           {"type": "nope"},
		"content not a table":    {"type": "todos", "content": "[]"},
		"content is an array":    {"type": "todos", "content": []any{}},
		"items is an object":     {"type": "todos", "content": map[string]any{"items": map[string]any{}}},
		"state not a table":      {"type": "todos", "state": true},
		"checked is an object":   {"type": "todos", "state": map[string]any{"checked": map[string]any{}}},
		"valid content, bad one": {"type": "todos", "content": todosContentOpt("a"), "state": map[string]any{"checked": "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			block, err := adapter.CreateNoteBlock(note.ID, opts)
			require.Error(t, err)
			assert.Nil(t, block)
			assert.Zero(t, countRows(t, ctx, &models.NoteBlock{}, ""), "a refused create stored a block")
		})
	}

	created, err := adapter.CreateNoteBlock(note.ID, map[string]any{
		"type": "todos", "content": todosContentOpt("a"), "state": map[string]any{"checked": []any{"a"}},
	})
	require.NoError(t, err)
	id := created["id"].(float64)

	for name, opts := range map[string]map[string]any{
		"neither key":                {},
		"only unknown keys":          {"contents": todosContentOpt("b")},
		"content not a table":        {"content": float64(3)},
		"checked is an object":       {"state": map[string]any{"checked": map[string]any{}}},
		"good content and bad state": {"content": todosContentOpt("b"), "state": map[string]any{"checked": map[string]any{}}},
		"bad content and good state": {"content": map[string]any{"items": map[string]any{}}, "state": map[string]any{"checked": []any{}}},
	} {
		t.Run("update "+name, func(t *testing.T) {
			block, err := adapter.UpdateNoteBlock(uint(id), opts)
			require.Error(t, err)
			assert.Nil(t, block)
			stored := storedBlock(t, ctx, id)
			assert.JSONEq(t, `{"items":[{"id":"a","label":"do a"}]}`, string(stored.Content))
			assert.JSONEq(t, `{"checked":["a"]}`, string(stored.State))
		})
	}
}

// The writers go through the operations the REST routes use, so a text block
// still drives the note's description.
func TestPluginDBAdapter_TextBlockWritesSyncTheDescription(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}
	note := pluginBlockTestNote(t, ctx, "", nil)
	description := func() string {
		var n models.Note
		require.NoError(t, ctx.db.First(&n, note.ID).Error)
		return n.Description
	}

	block, err := adapter.CreateNoteBlock(note.ID, map[string]any{"type": "text", "content": map[string]any{"text": "one"}})
	require.NoError(t, err)
	assert.Equal(t, "one", description())
	_, err = adapter.UpdateNoteBlock(uint(block["id"].(float64)), map[string]any{
		"content": map[string]any{"text": "two"}, "state": map[string]any{},
	})
	require.NoError(t, err)
	assert.Equal(t, "two", description())
}

func TestPluginDBAdapter_NoteBlockWritesFollowTheRole(t *testing.T) {
	ctx := createTestContext(t)
	note := pluginBlockTestNote(t, ctx, "", nil)
	seed, err := (&pluginDBAdapter{ctx: ctx}).CreateNoteBlock(note.ID, map[string]any{"type": "todos"})
	require.NoError(t, err)
	id := uint(seed["id"].(float64))

	for _, tc := range []struct {
		role    models.Role
		allowed bool
	}{{models.RoleGuest, false}, {models.RoleUser, true}, {models.RoleEditor, true}, {models.RoleAdmin, true}} {
		t.Run(string(tc.role), func(t *testing.T) {
			adapter := &pluginDBAdapter{ctx: ctx.WithPrincipal(&auth.Principal{UserID: 1, Role: tc.role})}
			made, createErr := adapter.CreateNoteBlock(note.ID, map[string]any{"type": "todos"})
			_, updateErr := adapter.UpdateNoteBlock(id, map[string]any{"content": todosContentOpt("a")})
			if !tc.allowed {
				assert.ErrorIs(t, createErr, ErrRoleCapability)
				assert.ErrorIs(t, updateErr, ErrRoleCapability)
				assert.ErrorIs(t, adapter.DeleteNoteBlock(id), ErrRoleCapability)
				return
			}
			require.NoError(t, createErr)
			require.NoError(t, updateErr)
			require.NoError(t, adapter.DeleteNoteBlock(uint(made["id"].(float64))))
		})
	}
	assert.EqualValues(t, 1, countRows(t, ctx, &models.NoteBlock{}, ""))
}

func TestPluginDBAdapter_NoteBlockWritesStayInTheSubtree(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	principal, inside := scopeProbeFixture(t, ctx)
	admin := &pluginDBAdapter{ctx: ctx}
	scoped := &pluginDBAdapter{ctx: ctx.WithPrincipal(principal)}

	var insideNote, outsideNote models.Note
	require.NoError(t, ctx.db.Where("name = ?", "inside-note").First(&insideNote).Error)
	require.NoError(t, ctx.db.Where("name = ?", "outside-note").First(&outsideNote).Error)
	require.Equal(t, inside.ID, *insideNote.OwnerId)
	foreign, err := admin.CreateNoteBlock(outsideNote.ID, map[string]any{"type": "todos", "content": todosContentOpt("keep")})
	require.NoError(t, err)
	foreignID := uint(foreign["id"].(float64))

	own, err := scoped.CreateNoteBlock(insideNote.ID, map[string]any{"type": "todos"})
	require.NoError(t, err, "a confined user may write blocks in its own subtree")
	_, err = scoped.UpdateNoteBlock(uint(own["id"].(float64)), map[string]any{"content": todosContentOpt("a")})
	require.NoError(t, err)

	// Outside answers as missing, with and without the transaction that content
	// and state together open.
	both := map[string]any{"type": "todos", "content": todosContentOpt("x"), "state": map[string]any{"checked": []any{}}}
	for _, opts := range []map[string]any{{"type": "todos", "content": todosContentOpt("x")}, both} {
		_, err = scoped.CreateNoteBlock(outsideNote.ID, opts)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
		_, err = scoped.UpdateNoteBlock(foreignID, opts)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	}
	_, err = scoped.UpdateNoteBlock(foreignID, map[string]any{"state": map[string]any{"checked": []any{}}})
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.ErrorIs(t, scoped.DeleteNoteBlock(foreignID), gorm.ErrRecordNotFound)

	assert.EqualValues(t, 1, countRows(t, ctx, &models.NoteBlock{}, "note_id = ?", outsideNote.ID))
	assert.JSONEq(t, `{"items":[{"id":"keep","label":"do keep"}]}`, string(storedBlock(t, ctx, float64(foreignID)).Content))

	// A reference outside the subtree is refused, as over REST.
	var outsideRes models.Resource
	require.NoError(t, ctx.db.Where("name = ?", "outside-res").First(&outsideRes).Error)
	_, err = scoped.CreateNoteBlock(insideNote.ID, map[string]any{
		"type": "gallery", "content": map[string]any{"resourceIds": []any{float64(outsideRes.ID)}},
	})
	assert.ErrorIs(t, err, ErrBlockReferenceOutOfScope)
}

func TestPluginDBAdapter_NoteBlockWritesLeaveTheShareAlone(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}
	note := pluginBlockTestNote(t, ctx, "", nil)
	token, err := ctx.ShareNote(note.ID)
	require.NoError(t, err)

	block, err := adapter.CreateNoteBlock(note.ID, map[string]any{"type": "todos", "content": todosContentOpt("a")})
	require.NoError(t, err)
	id := uint(block["id"].(float64))
	_, err = adapter.UpdateNoteBlock(id, map[string]any{"state": map[string]any{"checked": []any{"a"}}})
	require.NoError(t, err)
	require.NoError(t, adapter.DeleteNoteBlock(id))

	var after models.Note
	require.NoError(t, ctx.db.First(&after, note.ID).Error)
	require.NotNil(t, after.ShareToken)
	assert.Equal(t, token, *after.ShareToken)
}

// Through real Lua, on the server's SQLite driver: a write that left the
// transaction for a second connection would wait on the lock the transaction
// holds and fail.
func TestPluginTransaction_NoteBlockWritesJoinIt(t *testing.T) {
	const src = `plugin = { name = "blocks", version = "1.0", description = "writes note blocks" }
local function run(fail)
    local report = {}
    local ok, err = mah.db.transaction(function()
        local note = mah.db.query_notes({ name = "host" })[1]
        local made, e = mah.db.create_note_block(note.id, { type = "todos",
            content = { items = { { id = "n", label = "new" } } }, state = { checked = { "n" } } })
        if not made then error(e) end
        local old = mah.db.get_note(note.id).blocks[1]
        local _, e2 = mah.db.update_note_block(old.id, { content = { items = { { id = "z", label = "z" } } }, state = { checked = { "z" } } })
        if e2 then error(e2) end
        -- A refused inner write undoes itself and leaves the transaction usable.
        local bad, e3 = mah.db.update_note_block(old.id, { content = { items = {} }, state = { checked = {} } })
        if bad or not e3 then error("an object where an array belongs was accepted") end
        local done, e4 = mah.db.delete_note_block(mah.db.get_note(note.id).blocks[2].id)
        if not done then error(e4) end
        if fail then error("changed my mind") end
    end)
    return ok and "committed" or ("rolled back: " .. tostring(err))
end
function init()
    mah.inject("page_bottom", function(ctx) return run(false) end)
    mah.inject("page_top", function(ctx) return run(true) end)
end
`
	for _, tc := range []struct{ slot, want, content, state string }{
		{"page_top", "changed my mind", `{"items":[{"id":"old","label":"do old"}]}`, `{"checked":[]}`},
		{"page_bottom", "committed", `{"items":[{"id":"z","label":"z"}]}`, `{"checked":["z"]}`},
	} {
		t.Run(tc.slot, func(t *testing.T) {
			ctx := newProductionSQLitePluginContext(t, map[string]string{"blocks": src})
			adapter := &pluginDBAdapter{ctx: ctx}
			note := &models.Note{Name: "host"}
			require.NoError(t, ctx.db.Create(note).Error)
			for _, id := range []string{"old", "doomed"} {
				_, err := adapter.CreateNoteBlock(note.ID, map[string]any{"type": "todos", "content": todosContentOpt(id)})
				require.NoError(t, err)
			}

			got := runSlot(ctx, tc.slot)
			require.Contains(t, got, tc.want)

			blocks, err := ctx.GetBlocksForNote(note.ID)
			require.NoError(t, err)
			require.Len(t, blocks, 2)
			assert.JSONEq(t, tc.content, string(blocks[0].Content))
			assert.JSONEq(t, tc.state, string(blocks[0].State))
			if tc.slot == "page_bottom" {
				assert.True(t, strings.Contains(string(blocks[1].Content), `"new"`), "the created block replaced the deleted one")
			} else {
				assert.True(t, strings.Contains(string(blocks[1].Content), "doomed"))
			}
		})
	}
}

// What a reader returns can be handed back unchanged: an array that is empty in
// the database, or that the plugin emptied, is still an array.
func TestPluginNoteBlocks_ReadersValueRoundTrips(t *testing.T) {
	const src = `plugin = { name = "roundtrip", version = "1.0", description = "hands blocks back" }
function init()
    mah.inject("page_bottom", function(ctx)
        for _, note in ipairs(mah.db.query_notes({ include_blocks = true })) do
            for _, block in ipairs(note.blocks) do
                if block.state.checked then table.remove(block.state.checked) end
                local back, err = mah.db.update_note_block(block.id, { content = block.content, state = block.state })
                if not back then return "refused: " .. err end
                -- The writer's own result round-trips too.
                back, err = mah.db.update_note_block(back.id, { content = back.content, state = back.state })
                if not back then return "refused again: " .. err end
            end
        end
        return "ok"
    end)
end
`
	ctx := newTwoPluginContext(t, map[string]string{"roundtrip": src})
	note := &models.Note{Name: "host"}
	require.NoError(t, ctx.db.Create(note).Error)
	empty, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "todos"})
	require.NoError(t, err)
	oneChecked, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "todos", Content: []byte(`{"items":[{"id":"a","label":"A"}]}`)})
	require.NoError(t, err)
	_, err = ctx.UpdateBlockState(oneChecked.ID, []byte(`{"checked":["a"]}`))
	require.NoError(t, err)

	require.Contains(t, runSlot(ctx, "page_bottom"), "ok")

	stored := storedBlock(t, ctx, float64(empty.ID))
	assert.JSONEq(t, `{"items":[]}`, string(stored.Content))
	assert.JSONEq(t, `{"checked":[]}`, string(stored.State))
	stored = storedBlock(t, ctx, float64(oneChecked.ID))
	assert.JSONEq(t, `{"items":[{"id":"a","label":"A"}]}`, string(stored.Content))
	assert.JSONEq(t, `{"checked":[]}`, string(stored.State))
}
