//go:build postgres

package api_tests

import (
	"net/http"
	"testing"
)

// Postgres half of the scanned-names runner proofs: a CAST parameter next to a
// plain `::` cast binds with exactly the scanned names, and a parameter directly
// followed by `::` fails, as the docs say.
func TestPG_ScannedParameterNamesBindAtTheRunner(t *testing.T) {
	tc := SetupPostgresTestEnv(t)

	code, row, body := runSavedQueryWithScannedNames(t, tc, "pg scan bind", "SELECT CAST(:id AS int) AS v, 1::int AS w", 5)
	if code != http.StatusOK {
		t.Fatalf("run = %d, want 200: %s", code, body)
	}
	if row[0] != float64(5) || row[1] != float64(1) {
		t.Fatalf("row = %#v, want [5 1]", row)
	}

	code, _, body = runSavedQueryWithScannedNames(t, tc, "pg cast after param", "SELECT :id::int AS v", 5)
	if code == http.StatusOK {
		t.Fatalf("SELECT :id::int ran (%s); the docs say it cannot", body)
	}
}
