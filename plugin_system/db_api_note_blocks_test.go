package plugin_system

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// blockWriter records what reached the host as JSON, which is how the adapter
// stores it.
type blockWriter struct {
	mockWriterQuerier
	calls []string
}

func (w *blockWriter) record(call string, id uint, opts map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(opts)
	if err != nil {
		return nil, err
	}
	w.calls = append(w.calls, fmt.Sprintf("%s %d %s", call, id, raw))
	if id == 99 {
		return nil, fmt.Errorf("record not found")
	}
	return map[string]any{"id": float64(5), "note_id": float64(7), "type": "todos", "content": opts["content"], "state": opts["state"]}, nil
}

func (w *blockWriter) CreateNoteBlock(noteID uint, opts map[string]any) (map[string]any, error) {
	return w.record("create", noteID, opts)
}

func (w *blockWriter) UpdateNoteBlock(id uint, opts map[string]any) (map[string]any, error) {
	return w.record("update", id, opts)
}

func (w *blockWriter) DeleteNoteBlock(id uint) error {
	_, err := w.record("delete", id, nil)
	return err
}

func (w *blockWriter) GetNoteData(id uint) (map[string]any, error) {
	return map[string]any{"id": float64(id), "blocks": []any{map[string]any{
		"id": float64(5), "content": DecodeJSONForLua([]byte(`{"items":[],"deep":[{"ids":[]}]}`)), "state": DecodeJSONForLua([]byte(`{"checked":["a"]}`)),
	}}}, nil
}

func TestDbApi_NoteBlockWriters(t *testing.T) {
	w := &blockWriter{}
	got := renderWithQuerier(t, w, `
        local b, err = mah.db.create_note_block(7, { type = "todos",
            content = { items = { { id = "a", label = "A" } } }, state = { checked = mah.json.array({}) } })
        if err then return "create err:" .. err end
        local u, uerr = mah.db.update_note_block(b.id, { state = { checked = { "a" } } })
        if uerr then return "update err:" .. uerr end
        local ok, derr = mah.db.delete_note_block(b.id)
        if derr then return "delete err:" .. derr end
        return tostring(b.note_id) .. "|" .. b.content.items[1].label .. "|" .. u.state.checked[1] .. "|" .. tostring(ok)
`)
	if got != "7|A|a|true" {
		t.Errorf("got %q", got)
	}
	want := []string{
		`create 7 {"content":{"items":[{"id":"a","label":"A"}]},"state":{"checked":[]},"type":"todos"}`,
		`update 5 {"state":{"checked":["a"]}}`,
		`delete 5 null`,
	}
	if strings.Join(w.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("host saw:\n%s\nwant:\n%s", strings.Join(w.calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestDbApi_NoteBlockWriteErrorsSurfaceAsValueAndError(t *testing.T) {
	got := renderWithQuerier(t, &blockWriter{}, `
        local c, cerr = mah.db.create_note_block(99, { type = "todos" })
        local u, uerr = mah.db.update_note_block(99, { state = {} })
        local d, derr = mah.db.delete_note_block(99)
        return tostring(c) .. tostring(u) .. tostring(d) .. "|" .. cerr .. "|" .. uerr .. "|" .. derr
`)
	if want := "nilnilnil|record not found|record not found|record not found"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDbApi_NoteBlockWritersRejectBadArguments(t *testing.T) {
	for _, call := range []string{
		`mah.db.create_note_block(1.5, { type = "todos" })`,
		`mah.db.create_note_block({ type = "todos" })`,
		`mah.db.create_note_block(1)`,
		`mah.db.update_note_block(0, { state = {} })`,
		`mah.db.update_note_block(1, "x")`,
		`mah.db.delete_note_block(2.9)`,
		`mah.db.delete_note_block()`,
	} {
		w := &blockWriter{}
		got := renderWithQuerier(t, w, `
        local ok = pcall(function() `+call+` end)
        return "raised:" .. tostring(not ok)
`)
		if got != "raised:true" || len(w.calls) != 0 {
			t.Errorf("%s: got %q, host calls %v", call, got, w.calls)
		}
	}
}

// An array a reader decoded from JSON stays an array when it is handed back,
// even when it is empty or the plugin emptied it.
func TestDbApi_NoteBlockReadersArraysKeepTheirShape(t *testing.T) {
	w := &blockWriter{}
	got := renderWithQuerier(t, w, `
        local b = mah.db.get_note(1).blocks[1]
        table.remove(b.state.checked)
        local r, err = mah.db.update_note_block(b.id, { content = b.content, state = b.state })
        return err or "ok"
`)
	if got != "ok" || len(w.calls) != 1 || w.calls[0] != `update 5 {"content":{"deep":[{"ids":[]}],"items":[]},"state":{"checked":[]}}` {
		t.Errorf("got %q, host saw %v", got, w.calls)
	}
}

// The table conversion truncates past its budget. A truncated table must not
// be stored over the whole one.
func TestDbApi_NoteBlockWriterRefusesATruncatedTable(t *testing.T) {
	w := &blockWriter{}
	got := renderWithQuerier(t, w, fmt.Sprintf(`
        local rows = {}
        for i = 1, %d do rows[i] = i end
        local r, err = mah.db.update_note_block(5, { content = { rows = rows } })
        return tostring(r) .. "|" .. tostring(err)
`, maxLuaConversionNodes))
	if !strings.HasPrefix(got, "nil|") || !strings.Contains(got, "too large") || len(w.calls) != 0 {
		t.Errorf("got %q, host calls %d", got, len(w.calls))
	}
}
