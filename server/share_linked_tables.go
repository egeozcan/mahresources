package server

import (
	"encoding/json"
	"fmt"
	"log"
)

// Linked sheets on share pages (ADR 0014). A shared Spreadsheet block's linked
// sheets get their cells from the Table blocks of the same Note, which the
// share page already shows. The page embeds those tables next to the workbook,
// projected to what the table renders: declared columns as {id, label}, each
// row as the values of those columns in order. The browser turns them into
// cells with the note page's rules (src/components/linkedTables.js).

// The caps of src/components/linkedTables.js: y11n's sheet maxima and its
// stored cells per sheet.
const (
	linkedMaxColumns = 16384
	linkedMaxRows    = 1048575
	linkedMaxCells   = 250000
)

type linkedColumn struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type linkedTable struct {
	Kind         string         `json:"kind"`
	Columns      []linkedColumn `json:"columns"`
	Rows         [][]any        `json:"rows"`
	TotalRows    int            `json:"totalRows"`
	TotalColumns int            `json:"totalColumns"`
}

// sharedTableSource is what a Table block of the shared Note gives its linked
// sheets: its raw content for a manual table, its query's rows for a query
// table.
type sharedTableSource struct {
	raw       []byte
	query     bool
	queryData map[string]any
}

// linkedTableIDs reads the table block ids a workbook links, by exact key as
// the validator and y11n read them.
func linkedTableIDs(content map[string]any) []uint {
	sheets, _ := content["sheets"].([]any)
	var ids []uint
	for _, raw := range sheets {
		sheet, _ := raw.(map[string]any)
		if sheet == nil || sheet["local"] != true {
			continue
		}
		meta, _ := sheet["meta"].(map[string]any)
		mah, _ := meta["mahresources"].(map[string]any)
		if f, ok := mah["tableBlockId"].(float64); ok && f >= 1 && f < 1<<53 && f == float64(uint64(f)) {
			ids = append(ids, uint(f))
		}
	}
	return ids
}

// linkedTablesJSON is the data-spreadsheet-tables payload of one shared
// spreadsheet: an entry for each id it links that is a table of this Note, and
// none for any other id.
func linkedTablesJSON(content map[string]any, tables map[uint]sharedTableSource) string {
	out := map[string]linkedTable{}
	for _, id := range linkedTableIDs(content) {
		src, ok := tables[id]
		if !ok {
			continue
		}
		if src.query {
			out[fmt.Sprint(id)] = linkedQueryTable(src.queryData)
		} else {
			out[fmt.Sprint(id)] = linkedManualTable(src.raw)
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		log.Printf("Error encoding a shared spreadsheet's linked tables: %v", err)
		return "{}"
	}
	return string(b)
}

// linkedRowCap is how many rows fit with cols columns and the header row.
func linkedRowCap(cols int) int {
	return min(linkedMaxRows, linkedMaxCells/max(1, cols)-1)
}

// linkedManualTable reads a manual table as linkedTables.js readColumns and
// rowValue read it: a string column is its label with the id col_<i>; an
// object column keeps its text id and text label; an array row is read by
// column index, an object row by column id. A cell no table renderer shows
// (an object or array) is sent as null.
func linkedManualTable(raw []byte) linkedTable {
	var c struct {
		Columns []any `json:"columns"`
		Rows    []any `json:"rows"`
	}
	_ = json.Unmarshal(raw, &c)
	columns := make([]linkedColumn, 0, len(c.Columns))
	for i, col := range c.Columns {
		id, label := fmt.Sprintf("col_%d", i), ""
		switch v := col.(type) {
		case string:
			label = v
		case map[string]any:
			if s, ok := v["id"].(string); ok && s != "" {
				id = s
			}
			if s, ok := v["label"].(string); ok {
				label = s
			}
		}
		columns = append(columns, linkedColumn{ID: id, Label: label})
	}
	t := linkedTable{Kind: "manual", TotalRows: len(c.Rows), TotalColumns: len(columns)}
	t.Columns = columns[:min(len(columns), linkedMaxColumns)]
	n := min(len(c.Rows), linkedRowCap(len(t.Columns)))
	t.Rows = make([][]any, 0, max(n, 0))
	for _, row := range c.Rows[:max(n, 0)] {
		values := make([]any, len(t.Columns))
		for j, col := range t.Columns {
			var v any
			switch r := row.(type) {
			case []any:
				if j < len(r) {
					v = r[j]
				}
			case map[string]any:
				v = r[col.ID]
			}
			switch v.(type) {
			case map[string]any, []any:
				v = nil
			}
			values[j] = v
		}
		t.Rows = append(t.Rows, values)
	}
	return t
}

// linkedQueryTable projects the query data the share page renders (already in
// display form, tableBlockDisplayValue) to its declared columns. A query the
// share could not run has no data and gives an empty sheet, as its table shows
// no rows.
func linkedQueryTable(data map[string]any) linkedTable {
	t := linkedTable{Kind: "query", Columns: []linkedColumn{}, Rows: [][]any{}}
	columns, _ := data["columns"].([]map[string]string)
	rows, _ := data["rows"].([]map[string]any)
	t.TotalRows, t.TotalColumns = len(rows), len(columns)
	for _, col := range columns[:min(len(columns), linkedMaxColumns)] {
		t.Columns = append(t.Columns, linkedColumn{ID: col["id"], Label: col["label"]})
	}
	for _, row := range rows[:min(len(rows), linkedRowCap(len(t.Columns)))] {
		values := make([]any, len(t.Columns))
		for j, col := range t.Columns {
			values[j] = row[col.ID]
		}
		t.Rows = append(t.Rows, values)
	}
	return t
}
