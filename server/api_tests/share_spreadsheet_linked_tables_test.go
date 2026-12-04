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
	Kind         string `json:"kind"`
	Columns      []map[string]any
	Rows         [][]any `json:"rows"`
	TotalRows    int     `json:"totalRows"`
	TotalColumns int     `json:"totalColumns"`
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
		},
		"rows": []any{
			map[string]any{"a": escaped, "b": "00123", "hidden": "row-secret"},
			[]any{"arr", 5},
			map[string]any{"a": map[string]any{"deep": "object-secret"}, "b": true},
		},
	})
	table := createBlock(t, tc, note.ID, "table", "a", manual)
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
	require.Len(t, attrs[0], 1, "only the same note's table: %v", attrs[0])
	var got sharedTable
	require.NoError(t, json.Unmarshal(attrs[0][fmt.Sprint(table.ID)], &got))
	assert.Equal(t, "manual", got.Kind)
	assert.Equal(t, []map[string]any{{"id": "a", "label": "Item"}, {"id": "b", "label": ""}}, got.Columns)
	assert.Equal(t, [][]any{{escaped, "00123"}, {"arr", float64(5)}, {nil, true}}, got.Rows)
	assert.Equal(t, 3, got.TotalRows)
	assert.Equal(t, 2, got.TotalColumns)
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
	assert.Equal(t, []map[string]any{{"id": "col_0", "label": "code"}, {"id": "col_1", "label": "n"}}, q1.Columns)
	assert.Equal(t, [][]any{{"00123", float64(42)}}, q1.Rows)

	var l sharedTable
	require.NoError(t, json.Unmarshal(attrs[0][fmt.Sprint(large.ID)], &l))
	assert.Len(t, l.Rows, 250000/10-1)
	assert.Equal(t, 30000, l.TotalRows)
	assert.Equal(t, 10, l.TotalColumns)
}
