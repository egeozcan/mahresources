//go:build postgres

package api_tests

import "testing"

func TestMixedOrderPostgres(t *testing.T) { runMixedOrder(t, SetupPostgresTestEnv(t)) }

// The database of the test image sorts by bytes. Most installations sort as a
// dictionary does: apples, Budget, Zebra.
func TestMixedOrderLinguisticCollationPostgres(t *testing.T) {
	tc := SetupPostgresTestEnv(t)
	for _, table := range []string{"resources", "notes", "groups"} {
		for _, column := range []string{"name", "description"} {
			if err := tc.DB.Exec(`ALTER TABLE ` + table + ` ALTER COLUMN ` + column + ` TYPE text COLLATE "en-x-icu"`).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	var first string
	if err := tc.DB.Raw(`SELECT v FROM (VALUES ('Zebra'), ('apples')) t(v) ORDER BY v COLLATE "en-x-icu" LIMIT 1`).Scan(&first).Error; err != nil || first != "apples" {
		t.Fatalf("not a linguistic collation: %q, %v", first, err)
	}
	runMixedOrder(t, tc)
}
