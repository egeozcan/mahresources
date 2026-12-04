package api_tests

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"

	"mahresources/models"
)

// A shared Spreadsheet block reaches the page only as an escaped attribute
// (ADR 0013, plan D7): markup in a cell can neither break out of the attribute
// nor change it, and the attribute decodes back to the stored workbook exactly.
func TestShareSpreadsheetBlock_WorkbookIsAnEscapedAttribute(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	note := tc.CreateDummyNote("shared-spreadsheet")
	token := shareNote(t, tc, note.ID)

	raw := `"><script>window.x=1</script> &amp; <b>'`
	content, err := json.Marshal(map[string]any{
		"format":  "y11n-workbook",
		"version": 1,
		"sheets": []any{map[string]any{
			"id": "s1", "name": "Sheet1", "rows": 3, "cols": 3,
			"cells": map[string]any{"0:0": map[string]any{"rawValue": raw}},
		}},
	})
	require.NoError(t, err)
	block := &models.NoteBlock{NoteID: note.ID, Type: "spreadsheet", Position: "a", Content: content, State: []byte("{}")}
	require.NoError(t, tc.DB.Create(block).Error)

	page := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, page.Code, page.Body.String())
	body := page.Body.String()
	assert.NotContains(t, body, "<script>window.x=1</script>")

	doc, err := html.Parse(strings.NewReader(body))
	require.NoError(t, err)
	var found []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for _, a := range n.Attr {
				if a.Key == "data-spreadsheet-workbook" {
					found = append(found, a.Val)
				}
			}
			if n.Data == "script" && n.FirstChild != nil && strings.Contains(n.FirstChild.Data, "window.x") {
				t.Errorf("a cell's text became a script element")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	require.Len(t, found, 1)
	assert.JSONEq(t, string(content), found[0])

	var decoded struct {
		Sheets []struct {
			Cells map[string]struct {
				RawValue string `json:"rawValue"`
			} `json:"cells"`
		} `json:"sheets"`
	}
	require.NoError(t, json.Unmarshal([]byte(found[0]), &decoded))
	assert.Equal(t, raw, decoded.Sheets[0].Cells["0:0"].RawValue)
}
