//go:build postgres

package mrql

import "testing"

func TestCategoryNamesPostgres(t *testing.T) {
	runCategoryNameCases(t, setupPostgresTestDB(t))
}
