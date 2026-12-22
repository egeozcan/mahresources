//go:build postgres

package mrql

import "testing"

func TestScopeConditionRowsPostgres(t *testing.T) {
	checkScopeConditionRows(t, setupPostgresTestDB(t))
}

func TestGroupsWithinAgreesWithSubtreePostgres(t *testing.T) {
	checkGroupsWithin(t, setupPostgresTestDB(t))
}

func TestScopeLookupReadsNamesTogetherPostgres(t *testing.T) {
	checkScopeLookup(t, setupPostgresTestDB(t))
}
