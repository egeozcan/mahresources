package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"mahresources/models"
)

// runSavedQueryWithScannedNames creates a saved query and runs it through the
// real runner with a body holding exactly the names models.ScanQueryParameters
// lists (each set to value), the way the detail page sends them.
func runSavedQueryWithScannedNames(t *testing.T, tc *TestContext, name, sql string, value any) (int, []any, string) {
	t.Helper()
	q := createSavedQuery(t, tc, name, sql)
	body := map[string]any{}
	for _, n := range models.ScanQueryParameters(sql) {
		body[n] = value
	}
	resp := tc.MakeRequest(http.MethodPost, fmt.Sprintf("/v1/query/run?id=%d", q.ID), body)
	if resp.Code != http.StatusOK {
		return resp.Code, nil, resp.Body.String()
	}
	var out struct {
		Rows [][]any `json:"rows"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v: %s", err, resp.Body.String())
	}
	if len(out.Rows) != 1 {
		t.Fatalf("want one row, got %d: %s", len(out.Rows), resp.Body.String())
	}
	return resp.Code, out.Rows[0], resp.Body.String()
}

// The names the queries pages offer as inputs are the names the runner binds:
// each query runs with a body holding exactly the scanned names.
func TestScannedParameterNamesBindAtTheRunner(t *testing.T) {
	tc := SetupTestEnv(t)
	for i, sql := range []string{
		"SELECT :a AS a, :b_2 AS b",
		"SELECT :a.b AS v",
		"SELECT :ê AS v",
		"SELECT :a AS v, :a AS w",
	} {
		code, row, body := runSavedQueryWithScannedNames(t, tc, fmt.Sprintf("scan bind %d", i), sql, "7")
		if code != http.StatusOK {
			t.Errorf("%q: run = %d, want 200: %s", sql, code, body)
			continue
		}
		for j, v := range row {
			if v != "7" && v != float64(7) {
				t.Errorf("%q: column %d = %#v, want the bound value 7", sql, j, v)
			}
		}
	}
}

// The docs say a parameter directly followed by a cast cannot run. That is the
// runner's behaviour today (sqlx: "unexpected `:`"), and this PR does not change
// it; the scanner still lists `id` so the page labels the input.
func TestParameterFollowedByCastFailsAtTheRunner(t *testing.T) {
	tc := SetupTestEnv(t)
	sql := "SELECT :id::int AS v"
	if got := models.ScanQueryParameters(sql); len(got) != 1 || got[0] != "id" {
		t.Fatalf("ScanQueryParameters(%q) = %q, want [id]", sql, got)
	}
	code, _, body := runSavedQueryWithScannedNames(t, tc, "cast after param", sql, 1)
	if code == http.StatusOK {
		t.Fatalf("%q ran (%s); the docs say it cannot", sql, body)
	}
}
