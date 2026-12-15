package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"

	"mahresources/models"
)

// sharedTablesAttr returns the data-spreadsheet-tables attribute of each shared
// spreadsheet on the page, decoded.
func sharedTablesAttr(t *testing.T, body string) []map[string]json.RawMessage {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	require.NoError(t, err)
	var found []map[string]json.RawMessage
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for _, a := range n.Attr {
				if a.Key == "data-spreadsheet-tables" {
					var m map[string]json.RawMessage
					require.NoError(t, json.Unmarshal([]byte(a.Val), &m), a.Val)
					found = append(found, m)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

func linkedWorkbookJSON(ids ...uint) []byte {
	sheets := []any{map[string]any{"id": "s1", "name": "Sheet1", "rows": 3, "cols": 3, "cells": map[string]any{}}}
	for i, id := range ids {
		sheets = append(sheets, map[string]any{
			"id": fmt.Sprintf("l%d", i), "name": fmt.Sprintf("T%d", i), "rows": 1, "cols": 1, "cells": map[string]any{},
			"local": true, "protection": map[string]any{"allowFilter": false},
			"meta": map[string]any{"mahresources": map[string]any{"tableBlockId": id}},
		})
	}
	b, _ := json.Marshal(map[string]any{"format": "y11n-workbook", "version": 1, "sheets": sheets})
	return b
}

func createBlock(t *testing.T, tc *TestContext, noteID uint, typ, pos string, content []byte) *models.NoteBlock {
	t.Helper()
	b := &models.NoteBlock{NoteID: noteID, Type: typ, Position: pos, Content: content, State: []byte("{}")}
	require.NoError(t, tc.DB.Create(b).Error)
	return b
}

type sharedTable struct {
	Kind         string   `json:"kind"`
	Columns      []string `json:"columns"`
	Rows         [][]any  `json:"rows"`
	TotalRows    int      `json:"totalRows"`
	TotalColumns int      `json:"totalColumns"`
}

// A shared spreadsheet's linked tables (ADR 0014) are embedded beside its
// workbook: only tables of the same Note, only their declared columns, as
// {id, label}, and only values the page's table already shows.
func TestShareSpreadsheet_LinkedTablesPayload(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	other := tc.CreateDummyNote("other-note")
	foreign := createBlock(t, tc, other.ID, "table", "a", []byte(`{"columns":[{"id":"a","label":"Secret"}],"rows":[{"a":"other-note-value"}]}`))

	note := tc.CreateDummyNote("shared-linked")
	token := shareNote(t, tc, note.ID)
	escaped := `"><script>window.x=1</script>`
	manual, _ := json.Marshal(map[string]any{
		"columns": []any{
			map[string]any{"id": "a", "label": "Item", "privateNote": "column-secret"},
			map[string]any{"id": "b", "label": 7},
			map[string]any{"id": "nolabel"},
		},
		"rows": []any{
			map[string]any{"a": escaped, "b": "00123", "hidden": "row-secret"},
			[]any{"arr", 5},
			map[string]any{"a": map[string]any{"deep": "object-secret"}, "b": true},
		},
	})
	table := createBlock(t, tc, note.ID, "table", "a", manual)
	unlinked := createBlock(t, tc, note.ID, "table", "aa", []byte(`{"columns":["U"],"rows":[["unlinked"]]}`))
	text := createBlock(t, tc, note.ID, "text", "b", []byte(`{"text":"x"}`))
	createBlock(t, tc, note.ID, "spreadsheet", "c", linkedWorkbookJSON(table.ID, foreign.ID, text.ID, 999999))

	page := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, page.Code, page.Body.String())
	body := page.Body.String()
	assert.NotContains(t, body, "<script>window.x=1</script>")
	for _, secret := range []string{"other-note-value", "column-secret", "row-secret", "object-secret"} {
		assert.NotContains(t, body, secret)
	}

	attrs := sharedTablesAttr(t, body)
	require.Len(t, attrs, 1)
	require.Len(t, attrs[0], 1, "only the same note's linked table: %v", attrs[0])
	assert.NotContains(t, attrs[0], fmt.Sprint(unlinked.ID))
	var got sharedTable
	require.NoError(t, json.Unmarshal(attrs[0][fmt.Sprint(table.ID)], &got))
	assert.Equal(t, "manual", got.Kind)
	// A column without a label shows its id, as the share table's header does
	assert.Equal(t, []string{"Item", "", "nolabel"}, got.Columns)
	assert.Equal(t, [][]any{{escaped, "00123", nil}, {"arr", float64(5), nil}, {nil, true, nil}}, got.Rows)
	assert.Equal(t, 3, got.TotalRows)
	assert.Equal(t, 3, got.TotalColumns)
}

func TestShareSpreadsheet_LinkedQueryTableAndCap(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	note := tc.CreateDummyNote("shared-linked-query")
	token := shareNote(t, tc, note.ID)
	q := createSavedQuery(t, tc, "shared linked query", "SELECT '00123' AS code, 42 AS n")
	query := createBlock(t, tc, note.ID, "table", "a", []byte(fmt.Sprintf(`{"queryId":%d}`, q.ID)))

	// 300,000 cells: 30,000 rows of 10 columns
	cols := make([]any, 10)
	for i := range cols {
		cols[i] = map[string]any{"id": fmt.Sprintf("c%d", i), "label": fmt.Sprintf("C%d", i)}
	}
	rows := make([]any, 30000)
	for i := range rows {
		rows[i] = []any{"1", "1", "1", "1", "1", "1", "1", "1", "1", "1"}
	}
	big, _ := json.Marshal(map[string]any{"columns": cols, "rows": rows})
	large := createBlock(t, tc, note.ID, "table", "b", big)
	createBlock(t, tc, note.ID, "spreadsheet", "c", linkedWorkbookJSON(query.ID, large.ID))

	page := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, page.Code)
	attrs := sharedTablesAttr(t, page.Body.String())
	require.Len(t, attrs, 1)

	var q1 sharedTable
	require.NoError(t, json.Unmarshal(attrs[0][fmt.Sprint(query.ID)], &q1))
	assert.Equal(t, "query", q1.Kind)
	assert.Equal(t, []string{"code", "n"}, q1.Columns)
	assert.Equal(t, [][]any{{"00123", float64(42)}}, q1.Rows)

	var l sharedTable
	require.NoError(t, json.Unmarshal(attrs[0][fmt.Sprint(large.ID)], &l))
	assert.Len(t, l.Rows, 250000/10-1)
	assert.Equal(t, 30000, l.TotalRows)
	assert.Equal(t, 10, l.TotalColumns)
}

// Only what the share page's table renders is published: a "Rows" key the
// renderers do not read, a value a later column of the same id hides, the rows
// of a table with no columns, and column ids stay out.
func TestShareSpreadsheet_LinkedTablesPublishOnlyWhatTheTableShows(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)
	note := tc.CreateDummyNote("shared-linked-hidden")
	token := shareNote(t, tc, note.ID)

	upper := createBlock(t, tc, note.ID, "table", "a", []byte(`{"columns":["Public"],"Rows":[["upper-rows-secret"]]}`))
	dup := createBlock(t, tc, note.ID, "table", "b", []byte(`{"columns":[{"id":"a","label":"A"},{"id":"a","label":"B"}],"rows":[["hidden-by-dup","public"]]}`))
	empty := createBlock(t, tc, note.ID, "table", "c", []byte(`{"columns":[],"rows":[["no-columns-secret"],["x"]]}`))
	ids := createBlock(t, tc, note.ID, "table", "d", []byte(`{"columns":[{"id":"internal-key","label":"Shown"}],"rows":[{"internal-key":"v"},[1e309]]}`))
	createBlock(t, tc, note.ID, "spreadsheet", "e", linkedWorkbookJSON(upper.ID, dup.ID, empty.ID, ids.ID))

	page := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, page.Code, page.Body.String())
	body := page.Body.String()
	for _, secret := range []string{"upper-rows-secret", "hidden-by-dup", "no-columns-secret", "internal-key"} {
		assert.NotContains(t, body, secret)
	}
	attrs := sharedTablesAttr(t, body)
	require.Len(t, attrs, 1)
	read := func(id uint) sharedTable {
		var st sharedTable
		require.NoError(t, json.Unmarshal(attrs[0][fmt.Sprint(id)], &st))
		return st
	}
	assert.Equal(t, sharedTable{Kind: "manual", Columns: []string{"Public"}, Rows: [][]any{}, TotalColumns: 1}, read(upper.ID))
	assert.Equal(t, [][]any{{"public", "public"}}, read(dup.ID).Rows)
	assert.Equal(t, sharedTable{Kind: "manual", Columns: []string{}, Rows: [][]any{}}, read(empty.ID))
	// A number past float64 is null, as the share page's own decode leaves it for its table
	assert.Equal(t, [][]any{{"v"}, {nil}}, read(ids.ID).Rows)
}

func TestShareSpreadsheet_TableNumberOverflow(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)
	note := tc.CreateDummyNote("shared-table-numbers")
	token := shareNote(t, tc, note.ID)
	table := createBlock(t, tc, note.ID, "table", "a", []byte(`{
		"columns":[{"id":"n","label":"Number"}],
		"rows":[[1e309],{"n":-1e309},[0],{"n":2.5}]
	}`))
	createBlock(t, tc, note.ID, "spreadsheet", "b", linkedWorkbookJSON(table.ID))

	page := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, page.Code)
	body := page.Body.String()
	doc, err := html.Parse(strings.NewReader(body))
	require.NoError(t, err)
	var cells []string
	for node := range doc.Descendants() {
		if node.Type == html.ElementNode && node.Data == "td" {
			var text string
			for child := range node.Descendants() {
				if child.Type == html.TextNode {
					text += child.Data
				}
			}
			cells = append(cells, strings.TrimSpace(text))
		}
	}
	require.Len(t, cells, 4)
	assert.Empty(t, cells[0])
	assert.Empty(t, cells[1])
	assert.Regexp(t, `^0(\.0+)?$`, cells[2], "a real zero must remain visible")
	assert.Regexp(t, `^2\.50*$`, cells[3])

	attrs := sharedTablesAttr(t, body)
	require.Len(t, attrs, 1)
	var linked sharedTable
	require.NoError(t, json.Unmarshal(attrs[0][fmt.Sprint(table.ID)], &linked))
	assert.Equal(t, [][]any{{nil}, {nil}, {float64(0)}, {2.5}}, linked.Rows)
}

// A column id that a later column repeats shows that column's value in the
// share table, also when the later column is past the column cap.
func TestShareSpreadsheet_LinkedDuplicateIDPastTheCap(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)
	note := tc.CreateDummyNote("shared-linked-dup-cap")
	token := shareNote(t, tc, note.ID)
	const n = 16385
	cols := make([]any, n)
	row := make([]any, n)
	for i := range cols {
		id := fmt.Sprintf("c%d", i)
		if i == 0 || i == n-1 {
			id = "a"
		}
		cols[i] = map[string]any{"id": id, "label": "x"}
		row[i] = ""
	}
	row[0], row[n-1] = "dup-cap-hidden", "dup-cap-shown"
	content, _ := json.Marshal(map[string]any{"columns": cols, "rows": []any{row}})
	table := createBlock(t, tc, note.ID, "table", "a", content)
	createBlock(t, tc, note.ID, "spreadsheet", "b", linkedWorkbookJSON(table.ID))

	attrs := sharedTablesAttr(t, shareGet(t, shareRouter, "/s/"+token).Body.String())
	require.Len(t, attrs, 1)
	assert.NotContains(t, string(attrs[0][fmt.Sprint(table.ID)]), "dup-cap-hidden")
	assert.Contains(t, string(attrs[0][fmt.Sprint(table.ID)]), "dup-cap-shown")
}
