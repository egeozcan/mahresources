package block_types

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The workbooks under testdata/ were each run through parseWorkbook from
// y11n-spreadsheet's dist/engine.js (2.1.0, the y11n repo's own parser) with a
// Node script, and its clean copy was written out, so every fixture is a
// workbook the component itself accepts. workbook-rich.json is the round-trip
// fixture of y11n's src/__tests__/workbook.test.ts without its local sheet (the
// block rejects a local sheet that links no table), and workbook-rich-local-sheet.json is that fixture
// with the local sheet kept.

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return string(b)
}

// sheetJSON is one valid sheet with the given id and name.
func sheetJSON(id, name string) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"rows":5,"cols":5,"cells":{}}`, id, name)
}

// wbJSON wraps sheets (raw JSON objects) in a valid envelope.
func wbJSON(sheets ...string) string {
	return `{"format":"y11n-workbook","version":1,"sheets":[` + strings.Join(sheets, ",") + `]}`
}

// oneSheet is a workbook of one sheet whose members are the given JSON text
// (without braces) after id and name.
func oneSheet(rest string) string {
	if rest != "" {
		rest = "," + rest
	}
	return wbJSON(`{"id":"s1","name":"Sheet1"` + rest + `}`)
}

// linkedMeta is a workbook of Sheet1 and a 1 x 1 local sheet carrying meta.
func linkedMeta(meta string) string {
	return wbJSON(sheetJSON("s1", "Sheet1"), `{"id":"t","name":"Table 1","rows":1,"cols":1,"local":true,"meta":`+meta+`}`)
}

// linked is a workbook of Sheet1 and a sheet linking table block 3, with the
// given members (JSON text without braces) added.
func linked(rest string) string {
	if rest != "" {
		rest = "," + rest
	}
	return wbJSON(sheetJSON("s1", "Sheet1"), `{"id":"t","name":"Table 1","rows":1,"cols":1,"local":true,"meta":{"mahresources":{"tableBlockId":3}}`+rest+`}`)
}

func TestSpreadsheetBlockType_Registered(t *testing.T) {
	bt := GetBlockType("spreadsheet")
	require.NotNil(t, bt)
	assert.Equal(t, "spreadsheet", bt.Type())
	assert.JSONEq(t, `{}`, string(bt.DefaultState()))
}

func TestSpreadsheetDefaultContent(t *testing.T) {
	bt := SpreadsheetBlockType{}
	def := bt.DefaultContent()
	assert.NoError(t, bt.ValidateContent(def))
	assert.JSONEq(t, readFixture(t, "workbook-default.json"), string(def))
}

func TestSpreadsheetValidateContent_Fixtures(t *testing.T) {
	bt := SpreadsheetBlockType{}
	assert.NoError(t, bt.ValidateContent(json.RawMessage(readFixture(t, "workbook-default.json"))))
	assert.NoError(t, bt.ValidateContent(json.RawMessage(readFixture(t, "workbook-rich.json"))))

	err := bt.ValidateContent(json.RawMessage(readFixture(t, "workbook-rich-local-sheet.json")))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "local")
}

func TestSpreadsheetValidateContent(t *testing.T) {
	sheets65 := make([]string, 65)
	sheets64 := make([]string, 64)
	for i := range sheets65 {
		s := sheetJSON(fmt.Sprintf("s%d", i), fmt.Sprintf("Sheet%d", i))
		sheets65[i] = s
		if i < 64 {
			sheets64[i] = s
		}
	}

	tests := []struct {
		name    string
		content string
		wantErr string // substring; empty means valid
	}{
		// envelope
		{"minimal valid", wbJSON(sheetJSON("a", "A")), ""},
		{"not JSON", `{"format":`, "not valid JSON"},
		{"not an object", `[]`, "object"},
		{"null", `null`, "object"},
		{"wrong format", strings.Replace(wbJSON(sheetJSON("a", "A")), `y11n-workbook`, `other`, 1), "format"},
		{"missing format", `{"version":1,"sheets":[` + sheetJSON("a", "A") + `]}`, "format"},
		{"format only under another case", `{"Format":"y11n-workbook","version":1,"sheets":[` + sheetJSON("a", "A") + `]}`, "format"},
		{"version 2", `{"format":"y11n-workbook","version":2,"sheets":[` + sheetJSON("a", "A") + `]}`, "version"},
		{"version 1.0 is still 1", `{"format":"y11n-workbook","version":1.0,"sheets":[` + sheetJSON("a", "A") + `]}`, ""},
		{"version as string", `{"format":"y11n-workbook","version":"1","sheets":[` + sheetJSON("a", "A") + `]}`, "version"},
		{"version only under another case", `{"format":"y11n-workbook","Version":1,"sheets":[` + sheetJSON("a", "A") + `]}`, "version"},
		{"sheets only under another case", `{"format":"y11n-workbook","version":1,"Sheets":[` + sheetJSON("a", "A") + `]}`, "sheets"},
		{"no sheets", wbJSON(), "sheets"},
		{"sheets null", `{"format":"y11n-workbook","version":1,"sheets":null}`, "sheets"},
		{"64 sheets", wbJSON(sheets64...), ""},
		{"65 sheets", wbJSON(sheets65...), "sheets"},
		{"sheet not an object", wbJSON(`5`), "object"},

		// ids and names
		{"duplicate id", wbJSON(sheetJSON("a", "A"), sheetJSON("a", "B")), "id"},
		{"empty id", wbJSON(sheetJSON("", "A")), "id"},
		{"id of the wrong type", wbJSON(`{"id":1,"name":"A","rows":5,"cols":5,"cells":{}}`), "id"},
		{"id with a space", wbJSON(sheetJSON("a b", "A")), "id"},
		{"id with a slash", wbJSON(sheetJSON("a/b", "A")), "id"},
		{"id of 64 characters", wbJSON(sheetJSON(strings.Repeat("a", 64), "A")), ""},
		{"id of 65 characters", wbJSON(sheetJSON(strings.Repeat("a", 65), "A")), "id"},
		{"id with underscore and hyphen", wbJSON(sheetJSON("Orders_1-b", "A")), ""},
		{"id only under another case", wbJSON(`{"Id":"a","name":"A","rows":5,"cols":5}`), "id"},
		{"names A and a", wbJSON(sheetJSON("a", "A"), sheetJSON("b", "a")), "already a sheet"},
		{"names istanbul and Turkish capital I with dot", wbJSON(sheetJSON("a", "İstanbul"), sheetJSON("b", "istanbul")), "already a sheet"},
		{"names with dotless i stay apart", wbJSON(sheetJSON("a", "İstanbul"), sheetJSON("b", "ıstanbul")), ""},
		{"names differing in final sigma are the same", wbJSON(sheetJSON("a", "ΑΣ"), sheetJSON("b", "ας")), "already a sheet"},
		// Each expectation below is JavaScript's: s.toLowerCase().replace(/i\u0307/g, "i") compared in node
		{"a sigma after a combining mark is final", wbJSON(sheetJSON("a", "\u0391\u0301\u03A3"), sheetJSON("b", "\u03B1\u0301\u03C3")), ""},
		{"a final sigma before a combining mark", wbJSON(sheetJSON("a", "\u0391\u03A3\u0301"), sheetJSON("b", "\u03B1\u03C2\u0301")), "already a sheet"},
		{"a sigma alone is not final", wbJSON(sheetJSON("a", "\u03A3"), sheetJSON("b", "\u03C3")), "already a sheet"},
		{"a sigma between letters is not final", wbJSON(sheetJSON("a", "A\u03A3B"), sheetJSON("b", "a\u03C3b")), "already a sheet"},
		{"i with a combining dot equals i", wbJSON(sheetJSON("a", "i"), sheetJSON("b", "i\u0307")), "already a sheet"},
		{"capital I with dot and a combining dot is not i", wbJSON(sheetJSON("a", "i"), sheetJSON("b", "\u0130\u0307")), ""},
		{"a circled capital is cased, so the sigma after it is final", wbJSON(sheetJSON("a", "\u24B6\u03A3"), sheetJSON("b", "\u24D0\u03C3")), ""},
		{"name missing", wbJSON(`{"id":"a","rows":5,"cols":5}`), "name"},
		{"name of the wrong type", wbJSON(`{"id":"a","name":3,"rows":5,"cols":5}`), "name"},
		{"empty name", wbJSON(sheetJSON("a", "")), "empty"},
		{"blank name", wbJSON(sheetJSON("a", "   ")), "empty"},
		{"name with leading space", wbJSON(sheetJSON("a", " A")), "start or end with a space"},
		{"name with trailing no-break space", wbJSON(sheetJSON("a", "A ")), "start or end with a space"},
		{"name with trailing U+0085 is not JS whitespace", wbJSON(sheetJSON("a", "A\u0085")), ""},
		{"name of 31 characters", wbJSON(sheetJSON("a", strings.Repeat("x", 31))), ""},
		{"name of 32 characters", wbJSON(sheetJSON("a", strings.Repeat("x", 32))), "longer than 31"},
		{"name of 16 astral characters is 32 UTF-16 units", wbJSON(sheetJSON("a", strings.Repeat("\U0001F600", 16))), "longer than 31"},
		{"name of 15 astral characters is 30 UTF-16 units", wbJSON(sheetJSON("a", strings.Repeat("\U0001F600", 15))), ""},
		{"name with colon", wbJSON(sheetJSON("a", "a:b")), "cannot contain"},
		{"name with backslash", wbJSON(sheetJSON("a", `a\b`)), "cannot contain"},
		{"name with slash", wbJSON(sheetJSON("a", "a/b")), "cannot contain"},
		{"name with question mark", wbJSON(sheetJSON("a", "a?")), "cannot contain"},
		{"name with star", wbJSON(sheetJSON("a", "a*")), "cannot contain"},
		{"name with open bracket", wbJSON(sheetJSON("a", "a[")), "cannot contain"},
		{"name with close bracket", wbJSON(sheetJSON("a", "a]")), "cannot contain"},
		{"name starting with apostrophe", wbJSON(sheetJSON("a", "'a")), "apostrophe"},
		{"name ending with apostrophe", wbJSON(sheetJSON("a", "a'")), "apostrophe"},
		{"name with inner apostrophe and spaces", wbJSON(sheetJSON("a", "Bob's sheet")), ""},
		{"name with Unicode letters", wbJSON(sheetJSON("a", "Özet Şube")), ""},

		// size
		{"rows 0", oneSheet(`"rows":0,"cols":5`), "rows"},
		{"rows 1", oneSheet(`"rows":1,"cols":5`), ""},
		{"rows 1048576", oneSheet(`"rows":1048576,"cols":5`), ""},
		{"rows 1048577", oneSheet(`"rows":1048577,"cols":5`), "rows"},
		{"rows fractional", oneSheet(`"rows":5.5,"cols":5`), "rows"},
		{"rows as string", oneSheet(`"rows":"5","cols":5`), "rows"},
		{"rows missing", oneSheet(`"cols":5`), "rows"},
		{"rows 5.0 is an integer", oneSheet(`"rows":5.0,"cols":5`), ""},
		{"cols 0", oneSheet(`"rows":5,"cols":0`), "cols"},
		{"cols 16384", oneSheet(`"rows":5,"cols":16384`), ""},
		{"cols 16385", oneSheet(`"rows":5,"cols":16385`), "cols"},
		{"cols missing", oneSheet(`"rows":5`), "cols"},

		// cells
		{"cells absent", oneSheet(`"rows":5,"cols":5`), ""},
		{"cells null", oneSheet(`"rows":5,"cols":5,"cells":null`), "cells"},
		{"cells an array", oneSheet(`"rows":5,"cols":5,"cells":[]`), "cells"},
		{"cell in bounds", oneSheet(`"rows":5,"cols":5,"cells":{"4:4":{"rawValue":"x"}}`), ""},
		{"cell row out of bounds", oneSheet(`"rows":5,"cols":5,"cells":{"5:0":{"rawValue":"x"}}`), "5:0"},
		{"cell col out of bounds", oneSheet(`"rows":5,"cols":5,"cells":{"0:5":{"rawValue":"x"}}`), "0:5"},
		{"cell key not numbers", oneSheet(`"rows":5,"cols":5,"cells":{"a:b":{"rawValue":"x"}}`), "a:b"},
		{"cell key with one part", oneSheet(`"rows":5,"cols":5,"cells":{"3":{"rawValue":"x"}}`), "3"},
		{"cell key with three parts", oneSheet(`"rows":5,"cols":5,"cells":{"1:1:1":{"rawValue":"x"}}`), "1:1:1"},
		{"cell key negative", oneSheet(`"rows":5,"cols":5,"cells":{"-1:0":{"rawValue":"x"}}`), "-1:0"},
		{"cell key with plus sign", oneSheet(`"rows":5,"cols":5,"cells":{"+1:0":{"rawValue":"x"}}`), "+1:0"},
		{"cell key with a space", oneSheet(`"rows":5,"cols":5,"cells":{" 1:0":{"rawValue":"x"}}`), " 1:0"},
		{"cell key with a leading zero", oneSheet(`"rows":5,"cols":5,"cells":{"01:0":{"rawValue":"x"}}`), "01:0"},
		{"cell key 0:0", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":"x"}}`), ""},
		{"cell key with exponent", oneSheet(`"rows":5,"cols":5,"cells":{"1e0:0":{"rawValue":"x"}}`), "1e0:0"},
		{"cell key with a huge row", oneSheet(`"rows":5,"cols":5,"cells":{"99999999999999999999999:0":{"rawValue":"x"}}`), "99999999999999999999999:0"},
		{"cell not an object", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":"x"}`), "0:0"},
		{"cell null", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":null}`), "0:0"},
		{"cell without rawValue", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"format":{"bold":true}}}`), "rawValue"},
		{"rawValue numeric", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":12}}`), "rawValue"},
		{"rawValue null", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":null}}`), "rawValue"},
		{"rawValue empty string", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":"","format":{"bold":true}}}`), ""},
		{"rawValue only under another case", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawvalue":"x"}}`), "rawValue"},
		{"rawValue twice under different case", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":"x","RawValue":null}}`), ""},
		{"rawValue a long numeric-looking string", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":"12345678901234567890"}}`), ""},

		// local
		{"local true", oneSheet(`"rows":5,"cols":5,"local":true`), "local"},
		{"local false", oneSheet(`"rows":5,"cols":5,"local":false`), ""},
		{"local true beside Local false", oneSheet(`"rows":5,"cols":5,"local":true,"Local":false`), "local"},
		{"Local true alone is an unknown key", oneSheet(`"rows":5,"cols":5,"Local":true`), ""},

		// linked sheets: a local sheet that links a table block (ADR 0014)
		{"linked sheet with empty cells", linked(`"cells":{}`), ""},
		{"linked sheet without cells", linked(``), ""},
		{"linked sheet with protection", linked(`"protection":{"allowFilter":false}`), ""},
		{"linked sheet id written as 3.0", linkedMeta(`{"mahresources":{"tableBlockId":3.0}}`), ""},
		{"linked sheet id 2^53-1", linkedMeta(`{"mahresources":{"tableBlockId":9007199254740991}}`), ""},
		{"local sheet without meta", oneSheet(`"rows":1,"cols":1,"local":true`), "tableBlockId"},
		{"local sheet with other meta", linkedMeta(`{"source":"per-viewer"}`), "tableBlockId"},
		{"local sheet with meta null", linkedMeta(`null`), "tableBlockId"},
		{"tableBlockId 0", linkedMeta(`{"mahresources":{"tableBlockId":0}}`), "tableBlockId"},
		{"tableBlockId -1", linkedMeta(`{"mahresources":{"tableBlockId":-1}}`), "tableBlockId"},
		{"tableBlockId 1.5", linkedMeta(`{"mahresources":{"tableBlockId":1.5}}`), "tableBlockId"},
		{"tableBlockId as text", linkedMeta(`{"mahresources":{"tableBlockId":"3"}}`), "tableBlockId"},
		{"tableBlockId 2^53", linkedMeta(`{"mahresources":{"tableBlockId":9007199254740992}}`), "tableBlockId"},
		{"tableBlockId only under another case", linkedMeta(`{"mahresources":{"TableBlockId":3}}`), "tableBlockId"},
		{"mahresources only under another case", linkedMeta(`{"Mahresources":{"tableBlockId":3}}`), "tableBlockId"},
		{"linked sheet with a cell", linked(`"cells":{"0:0":{"rawValue":"x"}}`), "cells"},
		{"linked sheet with cells null", linked(`"cells":null`), "cells"},
		{"linked sheet with 2 rows", wbJSON(`{"id":"t","name":"T","rows":2,"cols":1,"local":true,"meta":{"mahresources":{"tableBlockId":3}}}`), "rows: 1"},
		{"linked sheet with 2 cols", wbJSON(`{"id":"t","name":"T","rows":1,"cols":2,"local":true,"meta":{"mahresources":{"tableBlockId":3}}}`), "cols: 1"},
		{"linked sheet with a filter", linked(`"filter":{"range":"A1:A1","columns":{}}`), "filter"},
		{"linked sheet with frozen rows", linked(`"frozenRows":1`), "frozenRows"},
		{"linked sheet with frozen cols", linked(`"frozenCols":1`), "frozenCols"},
		{"linked sheet with column widths", linked(`"colWidths":{"0":120}`), "colWidths"},
		{"linked sheet with conditional formats", linked(`"conditionalFormats":[]`), "conditionalFormats"},
		{"a sheet that is not local may carry link meta", oneSheet(`"rows":5,"cols":5,"meta":{"mahresources":{"tableBlockId":3}},"cells":{"0:0":{"rawValue":"x"}}`), ""},

		// unknown keys pass untouched
		{"unknown workbook key", `{"format":"y11n-workbook","version":1,"zzz":{"a":1},"sheets":[` + sheetJSON("a", "A") + `]}`, ""},
		{"unknown sheet key", oneSheet(`"rows":5,"cols":5,"zzz":[1,2]`), ""},
		{"unknown cell key", oneSheet(`"rows":5,"cols":5,"cells":{"0:0":{"rawValue":"x","zzz":1}}`), ""},
	}

	bt := SpreadsheetBlockType{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := bt.ValidateContent(json.RawMessage(tt.content))
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// padded returns a valid one-sheet workbook whose compact encoding is exactly
// size bytes, by padding one cell's rawValue with filler.
func padded(t *testing.T, size int, filler string) string {
	t.Helper()
	build := func(n int) string {
		return `{"format":"y11n-workbook","version":1,"sheets":[{"id":"s","name":"S","rows":5,"cols":5,"cells":{"0:0":{"rawValue":"` + strings.Repeat(filler, n) + `"}}}]}`
	}
	overhead := len(build(0))
	require.Zero(t, (size-overhead)%len(filler), "filler must divide the padding")
	return build((size - overhead) / len(filler))
}

func TestSpreadsheetValidateContent_SizeCap(t *testing.T) {
	bt := SpreadsheetBlockType{}

	t.Run("exactly 1 MiB passes", func(t *testing.T) {
		c := padded(t, spreadsheetMaxBytes, "x")
		require.Len(t, c, spreadsheetMaxBytes)
		assert.NoError(t, bt.ValidateContent(json.RawMessage(c)))
	})
	t.Run("1 MiB plus one byte fails", func(t *testing.T) {
		c := padded(t, spreadsheetMaxBytes+1, "x")
		err := bt.ValidateContent(json.RawMessage(c))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "1 MiB")
	})
	t.Run("a number a float64 client would write longer counts at its longer length", func(t *testing.T) {
		meta := `,"meta":{"n":1e10}`
		c := padded(t, spreadsheetMaxBytes-len(meta), "x")
		c = c[:len(c)-1] + meta + "}"
		require.Len(t, c, spreadsheetMaxBytes)
		// A float64 client (the browser editor) writes it back as 10000000000, seven bytes over
		err := bt.ValidateContent(json.RawMessage(c))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "1 MiB")
	})
	t.Run("whitespace outside the strings does not count", func(t *testing.T) {
		c := padded(t, spreadsheetMaxBytes, "x")
		spaced := strings.Replace(c, `"sheets":`, "\n   \"sheets\": ", 1)
		require.Greater(t, len(spaced), spreadsheetMaxBytes)
		assert.NoError(t, bt.ValidateContent(json.RawMessage(spaced)))
	})
	t.Run("a workbook full of angle brackets is measured the same before and after json.Marshal", func(t *testing.T) {
		c := padded(t, spreadsheetMaxBytes, "<")
		require.NoError(t, bt.ValidateContent(json.RawMessage(c)))

		var doc map[string]any
		require.NoError(t, json.Unmarshal([]byte(c), &doc))
		escaped, err := json.Marshal(doc) // what the mr client sends and what import re-marshals
		require.NoError(t, err)
		assert.Greater(t, len(escaped), 5*spreadsheetMaxBytes, "each < is six bytes once escaped")
		assert.NoError(t, bt.ValidateContent(escaped))

		over := padded(t, spreadsheetMaxBytes+1, "<")
		require.NoError(t, json.Unmarshal([]byte(over), &doc))
		escapedOver, err := json.Marshal(doc)
		require.NoError(t, err)
		assert.Error(t, bt.ValidateContent(escapedOver))
		assert.Error(t, bt.ValidateContent(json.RawMessage(over)))
	})
	t.Run("measures the same with ampersand and greater-than", func(t *testing.T) {
		for _, f := range []string{"&", ">"} {
			c := padded(t, spreadsheetMaxBytes, f)
			var doc map[string]any
			require.NoError(t, json.Unmarshal([]byte(c), &doc))
			escaped, err := json.Marshal(doc)
			require.NoError(t, err)
			assert.NoError(t, bt.ValidateContent(escaped), f)
		}
	})
	t.Run("measureCompact agrees with the bytes of an unescaped encoding", func(t *testing.T) {
		c := padded(t, 4096, "<")
		var doc map[string]any
		require.NoError(t, json.Unmarshal([]byte(c), &doc))
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		require.NoError(t, enc.Encode(doc))
		n, err := compactSizeNoHTMLEscape([]byte(c))
		require.NoError(t, err)
		assert.Equal(t, buf.Len()-1, n)
	})
}

func TestSpreadsheetValidateState(t *testing.T) {
	bt := SpreadsheetBlockType{}
	assert.NoError(t, bt.ValidateState(json.RawMessage(`{}`)))
	assert.NoError(t, bt.ValidateState(json.RawMessage(` { } `)))
	assert.Error(t, bt.ValidateState(json.RawMessage(`{"x":1}`)))
	assert.Error(t, bt.ValidateState(json.RawMessage(`null`)))
	assert.Error(t, bt.ValidateState(json.RawMessage(`[]`)))
	assert.Error(t, bt.ValidateState(json.RawMessage(`{`)))
}
