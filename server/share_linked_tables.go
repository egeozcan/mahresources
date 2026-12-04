package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
)

// Linked sheets on share pages (ADR 0014). A shared Spreadsheet block's linked
// sheets get their cells from the Table blocks of the same Note, which the
// share page already shows. The page embeds those tables next to the workbook,
// projected to what the table renders: the column labels, and each row as the
// values of those columns in order. Column ids, row keys no column declares, a
// value another column of the same id hides, and the rows of a table with no
// columns are never sent. The browser turns the tables into cells with the
// note page's rules (src/components/linkedTables.js).

// The caps of src/components/linkedTables.js: y11n's sheet maxima and its
// stored cells per sheet.
const (
	linkedMaxColumns = 16384
	linkedMaxRows    = 1048575
	linkedMaxCells   = 250000
)

type linkedTable struct {
	Kind string `json:"kind"`
	// Columns are the labels; the browser reads a string column as its label
	Columns      []string `json:"columns"`
	Rows         [][]any  `json:"rows"`
	TotalRows    int      `json:"totalRows"`
	TotalColumns int      `json:"totalColumns"`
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

// linkedManualTable reads a manual table as linkedTables.js reads it on the
// note page: keys by exact name; a string column is its label with the id
// col_<i>, an object column keeps its text id and text label; an object row
// is read by column id, an array row as the table renders it, as an object of
// the columns' ids (a later column of the same id wins). A cell no table
// renderer shows (an object or array) is sent as null. Numbers keep their
// text, so one past float64 reads as the note page reads it.
func linkedManualTable(raw []byte) linkedTable {
	// Content the share page cannot decode (a number past float64) renders no
	// table there, so it publishes nothing here either
	var probe map[string]any
	if json.Unmarshal(raw, &probe) != nil {
		return linkedTable{Kind: "manual", Columns: []string{}, Rows: [][]any{}}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var c map[string]any
	_ = dec.Decode(&c)
	rawColumns, _ := c["columns"].([]any)
	rawRows, _ := c["rows"].([]any)
	ids := make([]string, 0, len(rawColumns))
	labels := make([]string, 0, len(rawColumns))
	for i, col := range rawColumns {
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
		ids = append(ids, id)
		labels = append(labels, label)
	}
	t := linkedTable{Kind: "manual", Columns: labels[:min(len(labels), linkedMaxColumns)], Rows: [][]any{}, TotalColumns: len(labels)}
	if len(labels) == 0 {
		// The table renders nothing: not even how many rows it has
		return t
	}
	t.TotalRows = len(rawRows)
	// Over every column, as the table renders it, before the cap
	last := make(map[string]int, len(ids))
	for j, id := range ids {
		last[id] = j
	}
	ids = ids[:len(t.Columns)]
	for _, row := range rawRows[:min(len(rawRows), linkedRowCap(len(ids)))] {
		values := make([]any, len(ids))
		for j, id := range ids {
			var v any
			switch r := row.(type) {
			case []any:
				if k := last[id]; k < len(r) {
					v = r[k]
				}
			case map[string]any:
				v = r[id]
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
	t := linkedTable{Kind: "query", Columns: []string{}, Rows: [][]any{}}
	columns, _ := data["columns"].([]map[string]string)
	rows, _ := data["rows"].([]map[string]any)
	if len(columns) == 0 {
		return t
	}
	t.TotalRows, t.TotalColumns = len(rows), len(columns)
	columns = columns[:min(len(columns), linkedMaxColumns)]
	for _, col := range columns {
		t.Columns = append(t.Columns, col["label"])
	}
	for _, row := range rows[:min(len(rows), linkedRowCap(len(columns)))] {
		values := make([]any, len(columns))
		for j, col := range columns {
			values[j] = row[col["id"]]
		}
		t.Rows = append(t.Rows, values)
	}
	return t
}
