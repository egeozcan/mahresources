package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// tableQueryFirstRow runs a saved query through a table block's query endpoint
// and returns the first row, keyed by column id.
func tableQueryFirstRow(t *testing.T, tc *TestContext, sql string) map[string]any {
	t.Helper()
	note := tc.CreateDummyNote("non-finite " + sql)
	q := createSavedQuery(t, tc, "non-finite "+sql, sql)
	block := tc.CreateDummyBlock(note.ID, "table", fmt.Sprintf(`{"queryId": %d, "queryParams": {}}`, q.ID), "a")
	resp := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/note/block/table/query?blockId=%d", block.ID), nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	var body struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("the endpoint's body is not JSON (%v): %q", err, resp.Body.String())
	}
	if len(body.Rows) != 1 {
		t.Fatalf("want one row, got %d: %s", len(body.Rows), resp.Body.String())
	}
	return body.Rows[0]
}

// JSON cannot encode an infinite float. SQLite returns 1e999 as +Inf, and the
// encoder's error used to leave a 200 with an empty body: the table showed
// nothing, not even its finite values. It now reads as JavaScript prints it.
func TestTableBlockQueryEndpointEncodesInfinity(t *testing.T) {
	tc := SetupTestEnv(t)
	row := tableQueryFirstRow(t, tc, "SELECT 1e999 AS a, 42 AS b, -1e999 AS c")
	if row["col_1"] != float64(42) {
		t.Errorf("b = %#v, want 42", row["col_1"])
	}
	if row["col_0"] != "Infinity" {
		t.Errorf("a = %#v, want \"Infinity\"", row["col_0"])
	}
	if row["col_2"] != "-Infinity" {
		t.Errorf("c = %#v, want \"-Infinity\"", row["col_2"])
	}
}
