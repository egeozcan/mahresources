//go:build postgres

package mrql

import "testing"

func TestRelationInPostgres(t *testing.T) {
	db := setupPostgresTestDB(t)
	seedOwnContents(t, db)
	runRelationInCases(t, db)
}
