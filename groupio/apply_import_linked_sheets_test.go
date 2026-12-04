package groupio

import (
	stdtar "archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"mahresources/archive"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/models/types"
)

// A Spreadsheet block links a Table block of its Note by the table's block id
// (ADR 0014). Import creates new block ids, so it must rewrite each link to the
// id its table got, and turn a link it cannot rewrite into a plain sheet: an
// old id could name an unrelated block on this instance.

const linkedTableContent = `{"columns":[{"id":"a","label":"A"}],"rows":[{"a":"1"},{"a":"2"}]}`

// linkedWorkbook is a workbook of Sheet1 and one linked sheet per id, named
// "Table N" in order.
func linkedWorkbook(ids ...uint) string {
	sheets := []string{`{"id":"s1","name":"Sheet1","rows":5,"cols":5,"cells":{"0:0":{"rawValue":"=SUM('Table 1'!A:A)"}}}`}
	for i, id := range ids {
		sheets = append(sheets, fmt.Sprintf(`{"id":"t%d","name":"Table %d","rows":1,"cols":1,"cells":{},"local":true,"protection":{"allowFilter":false},"meta":{"mahresources":{"tableBlockId":%d}}}`, i+1, i+1, id))
	}
	return `{"format":"y11n-workbook","version":1,"sheets":[` + strings.Join(sheets, ",") + `]}`
}

// linkedSheet is one sheet of a stored workbook, as the tests read it.
type linkedSheet struct {
	Name       string `json:"name"`
	Local      *bool  `json:"local"`
	Protection any    `json:"protection"`
	Meta       *struct {
		Mahresources *struct {
			TableBlockID uint `json:"tableBlockId"`
		} `json:"mahresources"`
	} `json:"meta"`
}

func sheetsOf(t *testing.T, content []byte) []linkedSheet {
	t.Helper()
	var wb struct {
		Sheets []linkedSheet `json:"sheets"`
	}
	if err := json.Unmarshal(content, &wb); err != nil {
		t.Fatal(err)
	}
	return wb.Sheets
}

// linkOf returns the table id the named sheet links, or 0 when it is a plain
// sheet (no local, no link meta, no protection).
func linkOf(t *testing.T, content []byte, name string) uint {
	t.Helper()
	for _, s := range sheetsOf(t, content) {
		if s.Name != name {
			continue
		}
		if s.Local == nil {
			if (s.Meta != nil && s.Meta.Mahresources != nil && s.Meta.Mahresources.TableBlockID != 0) || s.Protection != nil {
				t.Errorf("plain sheet %q kept its link or protection: %s", name, content)
			}
			return 0
		}
		if !*s.Local || s.Meta == nil || s.Meta.Mahresources == nil {
			t.Fatalf("sheet %q is local without a link: %s", name, content)
		}
		return s.Meta.Mahresources.TableBlockID
	}
	t.Fatalf("no sheet %q in %s", name, content)
	return 0
}

// linkedFixture exports a note whose blocks are made by build, which gets the
// ids of the blocks it created so far.
func linkedFixture(t *testing.T, name string, build func(add func(models.NoteBlock) uint)) blockFixture {
	t.Helper()
	ctx := createGUIDIsolatedContext(t, name)
	root := mustCreateGroup(t, ctx, "Root", nil)
	note := mustCreateNote(t, ctx, "Blocky", &root.ID)
	build(func(b models.NoteBlock) uint {
		b.NoteID = note.ID
		if b.State == nil {
			b.State = types.JSON(`{}`)
		}
		if err := ctx.db.Create(&b).Error; err != nil {
			t.Fatal(err)
		}
		return b.ID
	})
	var tarBuf bytes.Buffer
	if err := ctx.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true},
	}, &tarBuf, func(ProgressEvent) {}); err != nil {
		t.Fatalf("export: %v", err)
	}
	return blockFixture{ctx: ctx, note: note, tar: tarBuf.Bytes()}
}

// shiftedDestination is an empty instance whose next block id is past the
// source's, so a link that kept its old id would be caught.
func shiftedDestination(t *testing.T, name string, blocks int) *opCtx {
	t.Helper()
	dst := createGUIDIsolatedContext(t, name)
	filler := mustCreateNote(t, dst, "Filler", nil)
	for i := 0; i < blocks; i++ {
		if err := dst.db.Create(&models.NoteBlock{NoteID: filler.ID, Type: "text", Position: fmt.Sprintf("f%03d", i), Content: types.JSON(`{"text":""}`), State: types.JSON(`{}`)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// importedNoteBlocks returns the blocks of the imported note named Blocky.
func importedNoteBlocks(t *testing.T, ctx *opCtx) (table, sheet *models.NoteBlock, all []models.NoteBlock) {
	t.Helper()
	var note models.Note
	if err := ctx.db.Where("name = ?", "Blocky").First(&note).Error; err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Where("note_id = ?", note.ID).Order("position").Find(&all).Error; err != nil {
		t.Fatal(err)
	}
	for i := range all {
		switch all[i].Type {
		case "table":
			if table == nil {
				table = &all[i]
			}
		case "spreadsheet":
			sheet = &all[i]
		}
	}
	return table, sheet, all
}

func TestExport_WritesEachBlocksSourceID(t *testing.T) {
	var textID, tableID uint
	f := linkedFixture(t, "linked_export_src", func(add func(models.NoteBlock) uint) {
		textID = add(models.NoteBlock{Type: "text", Position: "a", Content: types.JSON(`{"text":""}`)})
		tableID = add(models.NoteBlock{Type: "table", Position: "b", Content: types.JSON(linkedTableContent)})
	})
	var notes []archive.NotePayload
	tr := stdtar.NewReader(bytes.NewReader(f.tar))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(h.Name, "notes/") && strings.HasSuffix(h.Name, ".json") {
			var np archive.NotePayload
			if err := json.NewDecoder(tr).Decode(&np); err != nil {
				t.Fatal(err)
			}
			notes = append(notes, np)
		}
	}
	if len(notes) != 1 || len(notes[0].Blocks) != 2 {
		t.Fatalf("want one note with two blocks in the archive, got %+v", notes)
	}
	got := []uint64{notes[0].Blocks[0].SourceID, notes[0].Blocks[1].SourceID}
	if got[0] != uint64(textID) || got[1] != uint64(tableID) {
		t.Errorf("source ids = %v, want [%d %d]", got, textID, tableID)
	}
}

func TestApplyImport_RewritesLinkedSheets(t *testing.T) {
	var srcTable uint
	f := linkedFixture(t, "linked_roundtrip_src", func(add func(models.NoteBlock) uint) {
		srcTable = add(models.NoteBlock{Type: "table", Position: "a", Content: types.JSON(linkedTableContent)})
		add(models.NoteBlock{Type: "spreadsheet", Position: "b", Content: types.JSON(linkedWorkbook(srcTable))})
	})

	t.Run("create", func(t *testing.T) {
		dst := shiftedDestination(t, "linked_roundtrip_dst", 5)
		result, err := importBlockArchive(t, dst, f.tar, "", "linked-create")
		if err != nil {
			t.Fatalf("apply: %v", err)
		}
		table, sheet, _ := importedNoteBlocks(t, dst)
		if table == nil || sheet == nil {
			t.Fatalf("want a table and a spreadsheet block, warnings %v", result.Warnings)
		}
		if table.ID == srcTable {
			t.Fatalf("setup: the imported table got the source id %d; the test proves nothing", srcTable)
		}
		if got := linkOf(t, sheet.Content, "Table 1"); got != table.ID {
			t.Errorf("link = %d, want the imported table's id %d", got, table.ID)
		}
		if err := block_types.GetBlockType("spreadsheet").ValidateContent(json.RawMessage(sheet.Content)); err != nil {
			t.Errorf("the rewritten workbook is invalid: %v", err)
		}
	})

	t.Run("replace", func(t *testing.T) {
		if _, err := importBlockArchive(t, f.ctx, f.tar, "replace", "linked-replace"); err != nil {
			t.Fatalf("apply: %v", err)
		}
		table, sheet, _ := importedNoteBlocks(t, f.ctx)
		if table == nil || sheet == nil {
			t.Fatal("want a table and a spreadsheet block after the replace")
		}
		if table.ID == srcTable {
			t.Fatalf("setup: the replace kept the table id %d", srcTable)
		}
		if got := linkOf(t, sheet.Content, "Table 1"); got != table.ID {
			t.Errorf("link = %d, want the replaced table's id %d", got, table.ID)
		}
	})
}

func TestApplyImport_TurnsUnresolvableLinksIntoPlainSheets(t *testing.T) {
	var textID, skippedID uint
	f := linkedFixture(t, "linked_plain_src", func(add func(models.NoteBlock) uint) {
		textID = add(models.NoteBlock{Type: "text", Position: "a", Content: types.JSON(`{"text":"not a table"}`)})
		// A table the destination skips on create: manual rows and a queryId.
		skippedID = add(models.NoteBlock{Type: "table", Position: "b", Content: types.JSON(`{"columns":[{"id":"a","label":"A"}],"queryId":1}`)})
		wb := linkedWorkbook(999999, textID, skippedID)
		// Host data beside the link survives the unlinking
		wb = strings.Replace(wb, `"meta":{"mahresources":{"tableBlockId":999999}}`, `"meta":{"mahresources":{"tableBlockId":999999,"caption":"keep me"},"other":1}`, 1)
		add(models.NoteBlock{Type: "spreadsheet", Position: "c", Content: types.JSON(wb)})
	})
	dst := shiftedDestination(t, "linked_plain_dst", 0)
	result, err := importBlockArchive(t, dst, f.tar, "", "linked-plain")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	_, sheet, _ := importedNoteBlocks(t, dst)
	if sheet == nil {
		t.Fatalf("want the spreadsheet block, warnings %v", result.Warnings)
	}
	for _, name := range []string{"Table 1", "Table 2", "Table 3"} {
		if got := linkOf(t, sheet.Content, name); got != 0 {
			t.Errorf("%s: link = %d, want a plain sheet", name, got)
		}
	}
	if err := block_types.GetBlockType("spreadsheet").ValidateContent(json.RawMessage(sheet.Content)); err != nil {
		t.Errorf("the rewritten workbook is invalid: %v", err)
	}
	if !strings.Contains(string(sheet.Content), `"meta":{"mahresources":{"caption":"keep me"},"other":1}`) {
		t.Errorf("the unlinked sheet lost host data beside the link: %s", sheet.Content)
	}
	if !strings.Contains(string(sheet.Content), `=SUM('Table 1'!A:A)`) {
		t.Errorf("Sheet1's formula changed: %s", sheet.Content)
	}
}

// The rules that decide which links survive, on archive payloads an export of
// this version cannot write: a duplicated source id, and an archive without
// source ids.
func TestLinkedTableIDs(t *testing.T) {
	table := func(src uint64) archive.NoteBlockPayload {
		return archive.NoteBlockPayload{Type: "table", SourceID: src}
	}
	text := func(src uint64) archive.NoteBlockPayload {
		return archive.NoteBlockPayload{Type: "text", SourceID: src}
	}
	cases := []struct {
		name     string
		payloads []archive.NoteBlockPayload
		inserted []int // index into payloads of each inserted block
		want     map[uint64]uint
	}{
		{"a table maps to its new id", []archive.NoteBlockPayload{table(7)}, []int{0}, map[uint64]uint{7: 100}},
		{"two blocks share a source id", []archive.NoteBlockPayload{table(7), table(7)}, []int{0, 1}, map[uint64]uint{}},
		{"a table and a text share a source id", []archive.NoteBlockPayload{table(7), text(7)}, []int{0, 1}, map[uint64]uint{}},
		{"a text block is not a table", []archive.NoteBlockPayload{text(7)}, []int{0}, map[uint64]uint{}},
		{"a skipped table", []archive.NoteBlockPayload{table(7), table(8)}, []int{1}, map[uint64]uint{8: 100}},
		{"no source ids", []archive.NoteBlockPayload{table(0)}, []int{0}, map[uint64]uint{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var rows []importedBlock
			for i, p := range c.inserted {
				rows = append(rows, importedBlock{payload: c.payloads[p], row: models.NoteBlock{ID: uint(100 + i), Type: c.payloads[p].Type}})
			}
			got := linkedTableIDs(c.payloads, rows)
			if fmt.Sprint(got) != fmt.Sprint(c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// A workbook at the 1 MiB cap whose remap lengthens an id would fail the cap.
// Its links turn into plain sheets, which only shortens it, and the import
// says so.
func TestApplyImport_LinksThatPushAWorkbookOverTheCapBecomePlainSheets(t *testing.T) {
	bt := block_types.GetBlockType("spreadsheet")
	atCap := func(tableID uint) string {
		build := func(n int) string {
			wb := linkedWorkbook(tableID)
			return strings.Replace(wb, `"cells":{"0:0":`, `"cells":{"1:0":{"rawValue":"`+strings.Repeat("x", n)+`"},"0:0":`, 1)
		}
		measure := func(s string) int {
			var v any
			if err := json.Unmarshal([]byte(s), &v); err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(v)
			return len(b)
		}
		base := measure(build(0))
		wb := build(1<<20 - base)
		if measure(wb) != 1<<20 {
			t.Fatalf("setup: workbook is %d bytes", measure(wb))
		}
		if err := bt.ValidateContent(json.RawMessage(wb)); err != nil {
			t.Fatalf("setup: %v", err)
		}
		return wb
	}

	var srcTable uint
	f := linkedFixture(t, "linked_cap_src", func(add func(models.NoteBlock) uint) {
		srcTable = add(models.NoteBlock{Type: "table", Position: "a", Content: types.JSON(linkedTableContent)})
		add(models.NoteBlock{Type: "spreadsheet", Position: "b", Content: types.JSON(atCap(srcTable))})
	})
	if srcTable > 9 {
		t.Fatalf("setup: the source table id %d has more than one digit", srcTable)
	}
	dst := shiftedDestination(t, "linked_cap_dst", 20)
	result, err := importBlockArchive(t, dst, f.tar, "", "linked-cap")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	table, sheet, _ := importedNoteBlocks(t, dst)
	if table == nil || sheet == nil {
		t.Fatalf("want both blocks, warnings %v", result.Warnings)
	}
	if table.ID < 10 {
		t.Fatalf("setup: the imported table id %d is not longer than the source's", table.ID)
	}
	if got := linkOf(t, sheet.Content, "Table 1"); got != 0 {
		t.Errorf("link = %d, want a plain sheet", got)
	}
	if err := bt.ValidateContent(json.RawMessage(sheet.Content)); err != nil {
		t.Errorf("stored workbook is invalid: %v", err)
	}
	warned := false
	for _, w := range result.Warnings {
		if strings.Contains(w, "plain sheet") && strings.Contains(w, "Blocky") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("want a warning about the plain sheets, got %v", result.Warnings)
	}
}
