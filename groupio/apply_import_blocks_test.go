package groupio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"mahresources/archive"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/models/types"
)

type strictBlockType struct{}

func (strictBlockType) Type() string { return "test:strict" }
func (strictBlockType) ValidateContent(c json.RawMessage) error {
	var v struct {
		N *int `json:"n"`
	}
	if err := json.Unmarshal(c, &v); err != nil || v.N == nil {
		return fmt.Errorf("n must be an integer")
	}
	return nil
}
func (strictBlockType) ValidateState(s json.RawMessage) error {
	var v map[string]any
	if err := json.Unmarshal(s, &v); err != nil || len(v) != 0 {
		return fmt.Errorf("state must be empty")
	}
	return nil
}
func (strictBlockType) DefaultContent() json.RawMessage { return json.RawMessage(`{"n":0}`) }
func (strictBlockType) DefaultState() json.RawMessage   { return json.RawMessage(`{}`) }

// blockFixture is a group Root with one note carrying rows, exported.
type blockFixture struct {
	ctx  *opCtx
	note *models.Note
	tar  []byte
}

func newBlockFixture(t *testing.T, name string, rows []models.NoteBlock) blockFixture {
	t.Helper()
	ctx := createGUIDIsolatedContext(t, name)
	root := mustCreateGroup(t, ctx, "Root", nil)
	note := mustCreateNote(t, ctx, "Blocky", &root.ID)
	for i := range rows {
		rows[i].NoteID = note.ID
		if err := ctx.db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	var tarBuf bytes.Buffer
	if err := ctx.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true},
	}, &tarBuf, func(ProgressEvent) {}); err != nil {
		t.Fatalf("export: %v", err)
	}
	return blockFixture{ctx: ctx, note: note, tar: tarBuf.Bytes()}
}

// importBlockArchive parses and applies tar into dst with policy ("" is the
// default merge).
func importBlockArchive(t *testing.T, dst *opCtx, tar []byte, policy, jobID string) (*ImportApplyResult, error) {
	t.Helper()
	dst.fs.MkdirAll("_imports", 0755)
	tarPath := filepath.Join("_imports", jobID+".tar")
	afero.WriteFile(dst.fs, tarPath, tar, 0644)
	plan, err := dst.ParseImport(context.Background(), jobID, tarPath)
	if err != nil {
		t.Fatalf("%s parse: %v", jobID, err)
	}
	decisions := buildDefaultDecisions(plan)
	if policy != "" {
		decisions.GUIDCollisionPolicy = policy
	}
	return dst.ApplyImport(context.Background(), jobID, importPlanPath(jobID), decisions, noopSink{})
}

func blocksOf(t *testing.T, ctx *opCtx) []models.NoteBlock {
	t.Helper()
	var got []models.NoteBlock
	if err := ctx.db.Order("position").Find(&got).Error; err != nil {
		t.Fatal(err)
	}
	return got
}

// A block whose state fails validation keeps its content and gets the type's
// default state: state is UI state, and the default is always valid.
func TestApplyImport_ResetsAnInvalidBlockState(t *testing.T) {
	block_types.RegisterBlockType(strictBlockType{})
	t.Cleanup(func() { block_types.UnregisterBlockType("test:strict") })

	f := newBlockFixture(t, "blocks_state_src", []models.NoteBlock{
		{Type: "text", Position: "a", Content: types.JSON(`{"text":"ok"}`), State: types.JSON(`{}`)},
		{Type: "test:strict", Position: "b", Content: types.JSON(`{"n":2}`), State: types.JSON(`{"x":1}`)},
	})

	check := func(label string, dst *opCtx, policy string) {
		result, err := importBlockArchive(t, dst, f.tar, policy, label)
		if err != nil {
			t.Fatalf("%s apply: %v", label, err)
		}
		got := blocksOf(t, dst)
		if len(got) != 2 || got[1].Type != "test:strict" {
			t.Fatalf("%s: want both blocks, got %+v", label, got)
		}
		if !strings.Contains(string(got[1].Content), `"n":2`) || string(got[1].State) != `{}` {
			t.Errorf("%s: want content kept and state reset, got content %s state %s", label, got[1].Content, got[1].State)
		}
		reset := 0
		for _, w := range result.Warnings {
			if strings.Contains(w, "reset the state of block") {
				reset++
			}
		}
		if reset != 1 {
			t.Errorf("%s: want 1 state reset warning, got %v", label, result.Warnings)
		}
	}
	check("blocks-state-create", createGUIDIsolatedContext(t, "blocks_state_dst"), "")
	check("blocks-state-replace", f.ctx, "replace")
}

// A replace that cannot store an archive block (an unknown type, or content its
// type rejects) fails rather than dropping it: the note's existing blocks are
// deleted first, so a self-restore would destroy them for good.
func TestApplyImport_ReplaceRefusesABlockItCannotStore(t *testing.T) {
	block_types.RegisterBlockType(strictBlockType{})
	t.Cleanup(func() { block_types.UnregisterBlockType("test:strict") })

	cases := map[string]struct {
		bad  models.NoteBlock
		want string
	}{
		"invalid content": {models.NoteBlock{Type: "test:strict", Position: "b", Content: types.JSON(`{"n":"<img>"}`), State: types.JSON(`{}`)}, "invalid content"},
		"unknown type":    {models.NoteBlock{Type: "plugin:missing:thing", Position: "b", Content: types.JSON(`{}`), State: types.JSON(`{}`)}, "unknown block type"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			src := strings.ReplaceAll(name, " ", "_")
			f := newBlockFixture(t, "blocks_refuse_"+src, []models.NoteBlock{
				{Type: "text", Position: "a", Content: types.JSON(`{"text":"keep"}`), State: types.JSON(`{}`)},
				c.bad,
			})
			before := blocksOf(t, f.ctx)

			if _, err := importBlockArchive(t, f.ctx, f.tar, "replace", "refuse-replace-"+src); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("replace: want an error mentioning %q, got %v", c.want, err)
			}
			after := blocksOf(t, f.ctx)
			if len(after) != len(before) {
				t.Fatalf("replace lost blocks: before %d, after %d (%+v)", len(before), len(after), after)
			}
			for i := range before {
				if after[i].ID != before[i].ID || string(after[i].Content) != string(before[i].Content) {
					t.Fatalf("replace changed block %d: before %+v, after %+v", i, before[i], after[i])
				}
			}
		})
	}
}

// Creating a note has no existing blocks to protect, so an archive block the
// destination cannot store (its plugin is not enabled there, or it was saved
// under older content rules) is skipped with a warning. The note, its other
// blocks, the other notes and the rest of the archive still import. Refusing
// here stopped the apply after groups and resources were committed and rolled
// back the whole note batch, for an archive that is ordinary manifest v1
// traffic between instances with different plugin sets.
func TestApplyImport_CreateSkipsABlockItCannotStore(t *testing.T) {
	block_types.RegisterBlockType(strictBlockType{})
	t.Cleanup(func() { block_types.UnregisterBlockType("test:strict") })

	cases := map[string]models.NoteBlock{
		"invalid content": {Type: "test:strict", Position: "b", Content: types.JSON(`{"n":"<img>"}`), State: types.JSON(`{}`)},
		"unknown type":    {Type: "plugin:project-management:subtasks", Position: "b", Content: types.JSON(`{}`), State: types.JSON(`{}`)},
		"legacy calendar": {Type: "calendar", Position: "b", Content: types.JSON(`{"calendars":[{"id":"c1","name":"Work","source":{"type":"url","url":"webcal://example.com/x.ics"}}]}`), State: types.JSON(`{}`)},
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			src := strings.ReplaceAll(name, " ", "_")
			// A plain note beside the blocky one: it shares the note batch.
			srcCtx := createGUIDIsolatedContext(t, "blocks_skip_"+src)
			root := mustCreateGroup(t, srcCtx, "Root", nil)
			mustCreateNote(t, srcCtx, "Plain", &root.ID)
			blocky := mustCreateNote(t, srcCtx, "Blocky", &root.ID)
			for _, b := range []models.NoteBlock{
				{Type: "text", Position: "a", Content: types.JSON(`{"text":"keep"}`), State: types.JSON(`{}`)},
				bad,
			} {
				b.NoteID = blocky.ID
				if err := srcCtx.db.Create(&b).Error; err != nil {
					t.Fatal(err)
				}
			}
			var tarBuf bytes.Buffer
			if err := srcCtx.StreamExport(context.Background(), &ExportRequest{
				RootGroupIDs: []uint{root.ID},
				Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true},
			}, &tarBuf, func(ProgressEvent) {}); err != nil {
				t.Fatalf("export: %v", err)
			}

			dst := createGUIDIsolatedContext(t, "blocks_skip_dst_"+src)
			result, err := importBlockArchive(t, dst, tarBuf.Bytes(), "", "skip-create-"+src)
			if err != nil {
				t.Fatalf("create: want the import to succeed, got %v", err)
			}
			var notes []models.Note
			if err := dst.db.Order("name").Find(&notes).Error; err != nil {
				t.Fatal(err)
			}
			if len(notes) != 2 || notes[0].Name != "Blocky" || notes[1].Name != "Plain" {
				t.Fatalf("create: want both notes imported, got %+v", notes)
			}
			got := blocksOf(t, dst)
			if len(got) != 1 || got[0].Type != "text" || got[0].NoteID != notes[0].ID || !strings.Contains(string(got[0].Content), "keep") {
				t.Fatalf("create: want only the storable block, got %+v", got)
			}
			skipped := 0
			for _, w := range result.Warnings {
				// merge never rewrites an existing note's blocks, so the
				// warning must point at a replace re-import.
				if strings.Contains(w, "skipped block") && strings.Contains(w, bad.Type) && strings.Contains(w, "replace GUID collision policy") {
					skipped++
				}
			}
			if skipped != 1 {
				t.Errorf("create: want 1 skipped-block warning for %s, got %v", bad.Type, result.Warnings)
			}
		})
	}
}

// The merge policy writes no blocks, so an archive block the destination
// could not store does not stop a merge into an existing note.
func TestApplyImport_MergeIgnoresBlocksItWouldNotWrite(t *testing.T) {
	f := newBlockFixture(t, "blocks_merge_src", []models.NoteBlock{
		{Type: "plugin:missing:thing", Position: "a", Content: types.JSON(`{}`), State: types.JSON(`{}`)},
	})
	if _, err := importBlockArchive(t, f.ctx, f.tar, "merge", "blocks-merge"); err != nil {
		t.Fatalf("merge apply: %v", err)
	}
	if got := blocksOf(t, f.ctx); len(got) != 1 {
		t.Fatalf("merge changed blocks: %+v", got)
	}
}

// The finding's case: calendar blocks saved before the http(s)-only URL rule
// and the month/agenda view rule. A self-restore with the replace policy must
// not destroy them.
func TestApplyImport_ReplaceKeepsLegacyCalendarBlocks(t *testing.T) {
	t.Run("webcal url", func(t *testing.T) {
		f := newBlockFixture(t, "blocks_webcal", []models.NoteBlock{
			{Type: "calendar", Position: "a", Content: types.JSON(`{"calendars":[{"id":"c1","name":"Work","source":{"type":"url","url":"webcal://example.com/x.ics"}}]}`), State: types.JSON(`{"view":"month"}`)},
			{Type: "text", Position: "b", Content: types.JSON(`{"text":"keep"}`), State: types.JSON(`{}`)},
		})
		if _, err := importBlockArchive(t, f.ctx, f.tar, "replace", "webcal-replace"); err == nil {
			t.Fatal("replace stored a calendar block its type rejects")
		}
		got := blocksOf(t, f.ctx)
		if len(got) != 2 || !strings.Contains(string(got[0].Content), "webcal://") {
			t.Fatalf("replace lost the legacy calendar block: %+v", got)
		}
	})
	t.Run("week view", func(t *testing.T) {
		f := newBlockFixture(t, "blocks_week", []models.NoteBlock{
			{Type: "calendar", Position: "a", Content: types.JSON(`{"calendars":[{"id":"c1","name":"Work","source":{"type":"url","url":"https://example.com/x.ics"}}]}`), State: types.JSON(`{"view":"week"}`)},
			{Type: "text", Position: "b", Content: types.JSON(`{"text":"keep"}`), State: types.JSON(`{}`)},
		})
		if _, err := importBlockArchive(t, f.ctx, f.tar, "replace", "week-replace"); err != nil {
			t.Fatalf("replace apply: %v", err)
		}
		got := blocksOf(t, f.ctx)
		if len(got) != 2 || !strings.Contains(string(got[0].Content), "https://example.com/x.ics") {
			t.Fatalf("replace lost the calendar block: %+v", got)
		}
		if string(got[0].State) != string(block_types.GetBlockType("calendar").DefaultState()) {
			t.Errorf("calendar state = %s, want the default", got[0].State)
		}
	})
}

// A plugin's block type is unregistered while the plugin is disabled. A
// self-restore with the replace policy in that window must not delete the
// plugin's blocks.
func TestApplyImport_ReplaceKeepsBlocksOfADisabledPlugin(t *testing.T) {
	block_types.RegisterBlockType(strictBlockType{})
	f := newBlockFixture(t, "blocks_disabled", []models.NoteBlock{
		{Type: "test:strict", Position: "a", Content: types.JSON(`{"n":1}`), State: types.JSON(`{}`)},
	})
	block_types.UnregisterBlockType("test:strict")

	if _, err := importBlockArchive(t, f.ctx, f.tar, "replace", "disabled-replace"); err == nil {
		t.Fatal("replace stored a block of an unregistered type")
	}
	if got := blocksOf(t, f.ctx); len(got) != 1 || got[0].Type != "test:strict" {
		t.Fatalf("replace deleted the disabled plugin's block: %+v", got)
	}
}

// A spreadsheet block's content is a y11n workbook stored as-is (ADR 0013), and
// export decodes it into a map while import marshals it again. It must come back
// equal after JSON normalization: a numeric-looking rawValue stays a string,
// numbers in meta survive, and a workbook near the 1 MiB cap made of "<" (six
// bytes each once json.Marshal escapes it) still passes the cap on import.
func TestApplyImport_SpreadsheetBlockRoundTrips(t *testing.T) {
	rich, err := os.ReadFile(filepath.Join("..", "models", "block_types", "testdata", "workbook-rich.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Numbers in meta, at every level the format has a meta slot.
	var withMeta map[string]any
	if err := json.Unmarshal(rich, &withMeta); err != nil {
		t.Fatal(err)
	}
	withMeta["meta"] = map[string]any{"count": 3, "ratio": 0.25, "big": 1234567890123, "nested": map[string]any{"n": -7}}
	sheets := withMeta["sheets"].([]any)
	sheets[0].(map[string]any)["meta"] = map[string]any{"binding": map[string]any{"table": "orders", "limit": 50}}
	withMetaJSON, err := json.Marshal(withMeta)
	if err != nil {
		t.Fatal(err)
	}

	// Compact size just under 1 MiB, almost all "<".
	nearCap := func() []byte {
		build := func(n int) []byte {
			b, _ := json.Marshal(map[string]any{
				"format": "y11n-workbook", "version": 1,
				"sheets": []any{map[string]any{
					"id": "s", "name": "S", "rows": 5, "cols": 5,
					"cells": map[string]any{"0:0": map[string]any{"rawValue": strings.Repeat("<", n)}},
				}},
			})
			return b
		}
		overhead := len(strings.ReplaceAll(string(build(0)), `<`, "<"))
		return build(1<<20 - overhead - 16)
	}()
	if len(nearCap) < 5<<20 {
		t.Fatalf("setup: the escaped workbook is %d bytes, want it far over the 1 MiB cap", len(nearCap))
	}

	workbooks := map[string]json.RawMessage{
		"default":                          json.RawMessage(block_types.GetBlockType("spreadsheet").DefaultContent()),
		"rich":                             rich,
		"numeric strings and meta numbers": withMetaJSON,
		"near the cap":                     nearCap,
	}
	var rows []models.NoteBlock
	order := []string{"default", "rich", "numeric strings and meta numbers", "near the cap"}
	for i, name := range order {
		if err := block_types.GetBlockType("spreadsheet").ValidateContent(workbooks[name]); err != nil {
			t.Fatalf("setup: %s is not a valid workbook: %v", name, err)
		}
		rows = append(rows, models.NoteBlock{Type: "spreadsheet", Position: string(rune('a' + i)), Content: types.JSON(workbooks[name]), State: types.JSON(`{}`)})
	}

	f := newBlockFixture(t, "blocks_spreadsheet_src", rows)
	dst := createGUIDIsolatedContext(t, "blocks_spreadsheet_dst")
	result, err := importBlockArchive(t, dst, f.tar, "", "blocks-spreadsheet")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	for _, w := range result.Warnings {
		if strings.Contains(w, "spreadsheet") {
			t.Errorf("unexpected warning: %s", w)
		}
	}

	got := blocksOf(t, dst)
	if len(got) != len(order) {
		t.Fatalf("want %d blocks after import, got %d (warnings %v)", len(order), len(got), result.Warnings)
	}
	normalize := func(raw []byte) any {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for i, name := range order {
		if got[i].Type != "spreadsheet" {
			t.Errorf("%s: type %q", name, got[i].Type)
		}
		if !reflect.DeepEqual(normalize(got[i].Content), normalize(workbooks[name])) {
			t.Errorf("%s: content differs after export and import", name)
		}
		if string(got[i].State) != `{}` {
			t.Errorf("%s: state %s, want {}", name, got[i].State)
		}
	}
	// A numeric-looking rawValue stays text.
	var rich2 struct {
		Sheets []struct {
			Cells map[string]struct {
				RawValue any `json:"rawValue"`
			} `json:"cells"`
		} `json:"sheets"`
	}
	if err := json.Unmarshal(got[1].Content, &rich2); err != nil {
		t.Fatal(err)
	}
	if v, ok := rich2.Sheets[0].Cells["6:0"].RawValue.(string); !ok || v != "12345678901234567890" {
		t.Errorf(`cell 6:0 rawValue = %#v, want the string "12345678901234567890"`, rich2.Sheets[0].Cells["6:0"].RawValue)
	}
}

type anyObjectBlockType struct{}

func (anyObjectBlockType) Type() string { return "test:any-object" }
func (anyObjectBlockType) ValidateContent(c json.RawMessage) error {
	var v map[string]any
	return json.Unmarshal(c, &v)
}
func (anyObjectBlockType) ValidateState(s json.RawMessage) error {
	var v map[string]any
	return json.Unmarshal(s, &v)
}
func (anyObjectBlockType) DefaultContent() json.RawMessage { return json.RawMessage(`{}`) }
func (anyObjectBlockType) DefaultState() json.RawMessage   { return json.RawMessage(`{}`) }

// decodeExact decodes JSON keeping every number as its literal text, so a
// comparison of two decodings never goes through float64.
func decodeExact(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

// A block's content and state cross export and import as the stored JSON:
// numbers a float64 cannot hold exactly come back unchanged (#194).
func TestApplyImport_BlockNumbersRoundTripExactly(t *testing.T) {
	block_types.RegisterBlockType(anyObjectBlockType{})
	t.Cleanup(func() { block_types.UnregisterBlockType("test:any-object") })

	content := `{"big":9007199254740993,"dec":0.1000000000000000055511151231257827,"nested":{"list":[12345678901234567890,-9007199254740995]}}`
	state := `{"cursor":9007199254740993,"ratio":3.14159265358979323846264338327950288}`
	f := newBlockFixture(t, "blocks_numbers_src", []models.NoteBlock{
		{Type: "test:any-object", Position: "a", Content: types.JSON(content), State: types.JSON(state)},
	})

	check := func(label string, dst *opCtx, policy string) {
		if _, err := importBlockArchive(t, dst, f.tar, policy, label); err != nil {
			t.Fatalf("%s apply: %v", label, err)
		}
		got := blocksOf(t, dst)
		if len(got) != 1 {
			t.Fatalf("%s: want 1 block, got %+v", label, got)
		}
		if !reflect.DeepEqual(decodeExact(t, got[0].Content), decodeExact(t, []byte(content))) {
			t.Errorf("%s: content changed:\n got %s\nwant %s", label, got[0].Content, content)
		}
		if !reflect.DeepEqual(decodeExact(t, got[0].State), decodeExact(t, []byte(state))) {
			t.Errorf("%s: state changed:\n got %s\nwant %s", label, got[0].State, state)
		}
	}
	check("blocks-numbers-create", createGUIDIsolatedContext(t, "blocks_numbers_dst"), "")
	check("blocks-numbers-replace", f.ctx, "replace")
}

// filteredBlockType admits only notes of the note types in noteTypeIDs and
// whose owner's category is in categoryIDs, as a plugin block type with
// filters.note_type_ids and filters.category_ids does: both must match, and an
// empty list admits everything.
type filteredBlockType struct {
	anyObjectBlockType
	noteTypeIDs []uint
	categoryIDs []uint
}

func (filteredBlockType) Type() string { return "test:filtered" }
func (f filteredBlockType) AllowsNote(noteTypeID, ownerCategoryID *uint) bool {
	in := func(ids []uint, id *uint) bool {
		if len(ids) == 0 {
			return true
		}
		if id == nil {
			return false
		}
		for _, candidate := range ids {
			if candidate == *id {
				return true
			}
		}
		return false
	}
	return in(f.noteTypeIDs, noteTypeID) && in(f.categoryIDs, ownerCategoryID)
}

// Issue #182. A block whose type's filters refuse the destination note is
// handled as CreateBlock would refuse it: a created note skips it with a
// warning. A replace keeps it with a warning, because the live app reaches the
// same state by retyping a note and a self-restore must not drop the block.
// A note the filter admits keeps the block without a warning.
func TestApplyImport_BlockTypeFiltersApplyToTheDestinationNote(t *testing.T) {
	src := createGUIDIsolatedContext(t, "blocks_filtered_src")
	srcType := models.NoteType{Name: "Task"}
	if err := src.db.Create(&srcType).Error; err != nil {
		t.Fatal(err)
	}
	root := mustCreateGroup(t, src, "Root", nil)
	typed := mustCreateNote(t, src, "Typed", &root.ID)
	if err := src.db.Model(typed).Update("note_type_id", srcType.ID).Error; err != nil {
		t.Fatal(err)
	}
	untyped := mustCreateNote(t, src, "Untyped", &root.ID)
	for _, n := range []*models.Note{typed, untyped} {
		if err := src.db.Create(&models.NoteBlock{NoteID: n.ID, Type: "test:filtered", Position: "a",
			Content: types.JSON(`{}`), State: types.JSON(`{}`)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var tarBuf bytes.Buffer
	if err := src.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true},
		SchemaDefs:   archive.ExportSchemaDefs{CategoriesAndTypes: true},
	}, &tarBuf, func(ProgressEvent) {}); err != nil {
		t.Fatalf("export: %v", err)
	}

	// The destination's Task has another id than the source's: filters name
	// destination-local ids.
	dst := createGUIDIsolatedContext(t, "blocks_filtered_dst")
	for _, name := range []string{"Other", "Task"} {
		if err := dst.db.Create(&models.NoteType{Name: name}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var dstType models.NoteType
	dst.db.Where("name = ?", "Task").Take(&dstType)
	if dstType.ID == srcType.ID {
		t.Fatalf("setup: want different Task ids, both %d", dstType.ID)
	}

	blocksByNote := func(ctx *opCtx) map[string]int {
		var rows []struct {
			Name  string
			Count int
		}
		ctx.db.Table("notes").Select("notes.name AS name, COUNT(note_blocks.id) AS count").
			Joins("LEFT JOIN note_blocks ON note_blocks.note_id = notes.id").Group("notes.name").Scan(&rows)
		got := map[string]int{}
		for _, r := range rows {
			got[r.Name] = r.Count
		}
		return got
	}
	warningsFor := func(warnings []string, note string) int {
		n := 0
		for _, w := range warnings {
			if strings.Contains(w, "test:filtered") && strings.Contains(w, fmt.Sprintf("%q", note)) {
				n++
			}
		}
		return n
	}

	block_types.RegisterBlockType(filteredBlockType{noteTypeIDs: []uint{dstType.ID}})
	result, err := importBlockArchive(t, dst, tarBuf.Bytes(), "", "blocks-filtered-create")
	if err != nil {
		t.Fatalf("create apply: %v", err)
	}
	if got := blocksByNote(dst); got["Typed"] != 1 || got["Untyped"] != 0 {
		t.Errorf("create: blocks per note = %v, want Typed 1 and Untyped 0", got)
	}
	if warningsFor(result.Warnings, "Untyped") != 1 || warningsFor(result.Warnings, "Typed") != 0 {
		t.Errorf("create: want one warning for Untyped and none for Typed, got %v", result.Warnings)
	}

	block_types.RegisterBlockType(filteredBlockType{noteTypeIDs: []uint{srcType.ID}})
	t.Cleanup(func() { block_types.UnregisterBlockType("test:filtered") })
	result, err = importBlockArchive(t, src, tarBuf.Bytes(), "replace", "blocks-filtered-replace")
	if err != nil {
		t.Fatalf("replace apply: %v", err)
	}
	if got := blocksByNote(src); got["Typed"] != 1 || got["Untyped"] != 1 {
		t.Errorf("replace: blocks per note = %v, want both kept", got)
	}
	if warningsFor(result.Warnings, "Untyped") != 1 || warningsFor(result.Warnings, "Typed") != 0 {
		t.Errorf("replace: want one warning for Untyped and none for Typed, got %v", result.Warnings)
	}
}

// A block type's category filter is checked against the category of the
// group that owns the destination note, as that group is stored here, not the
// archive's category id.
func TestApplyImport_BlockTypeCategoryFilterUsesTheDestinationOwnerCategory(t *testing.T) {
	src := createGUIDIsolatedContext(t, "blocks_catfilter_src")
	catA := models.Category{Name: "Admitted"}
	catB := models.Category{Name: "Rejected"}
	for _, c := range []*models.Category{&catA, &catB} {
		if err := src.db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	root := mustCreateGroup(t, src, "Root", nil)
	owners := map[string]*uint{"InCat": &catA.ID, "OtherCat": &catB.ID, "NoCat": nil}
	for _, name := range []string{"InCat", "OtherCat", "NoCat"} {
		g := mustCreateGroup(t, src, "Owner "+name, &root.ID)
		if owners[name] != nil {
			if err := src.db.Model(g).Update("category_id", *owners[name]).Error; err != nil {
				t.Fatal(err)
			}
		}
		n := mustCreateNote(t, src, name, &g.ID)
		if err := src.db.Create(&models.NoteBlock{NoteID: n.ID, Type: "test:filtered", Position: "a",
			Content: types.JSON(`{}`), State: types.JSON(`{}`)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var tarBuf bytes.Buffer
	if err := src.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true},
		SchemaDefs:   archive.ExportSchemaDefs{CategoriesAndTypes: true},
	}, &tarBuf, func(ProgressEvent) {}); err != nil {
		t.Fatalf("export: %v", err)
	}

	// Dummy categories first, so the destination's "Admitted" has another id
	// than the source's and the filter can only match through the join.
	dst := createGUIDIsolatedContext(t, "blocks_catfilter_dst")
	for _, name := range []string{"Dummy1", "Dummy2", "Dummy3", "Admitted"} {
		if err := dst.db.Create(&models.Category{Name: name}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var dstCat models.Category
	dst.db.Where("name = ?", "Admitted").Take(&dstCat)
	if dstCat.ID == catA.ID {
		t.Fatalf("setup: want different Admitted ids, both %d", dstCat.ID)
	}

	block_types.RegisterBlockType(filteredBlockType{categoryIDs: []uint{dstCat.ID}})
	t.Cleanup(func() { block_types.UnregisterBlockType("test:filtered") })
	result, err := importBlockArchive(t, dst, tarBuf.Bytes(), "", "blocks-catfilter-create")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	var rows []struct {
		Name  string
		Count int
	}
	dst.db.Table("notes").Select("notes.name AS name, COUNT(note_blocks.id) AS count").
		Joins("LEFT JOIN note_blocks ON note_blocks.note_id = notes.id").Group("notes.name").Scan(&rows)
	got := map[string]int{}
	for _, r := range rows {
		got[r.Name] = r.Count
	}
	if got["InCat"] != 1 || got["OtherCat"] != 0 || got["NoCat"] != 0 {
		t.Errorf("blocks per note = %v, want InCat 1, OtherCat 0, NoCat 0", got)
	}
	warned := func(note string) int {
		n := 0
		for _, w := range result.Warnings {
			if strings.Contains(w, "test:filtered") && strings.Contains(w, fmt.Sprintf("%q", note)) {
				n++
			}
		}
		return n
	}
	if warned("InCat") != 0 || warned("OtherCat") != 1 || warned("NoCat") != 1 {
		t.Errorf("want one warning each for OtherCat and NoCat and none for InCat, got %v", result.Warnings)
	}
}
