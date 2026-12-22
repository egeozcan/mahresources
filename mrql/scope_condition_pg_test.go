//go:build postgres

package mrql

import "testing"

func TestScopeConditionRowsPostgres(t *testing.T) {
	checkScopeConditionRows(t, setupPostgresTestDB(t))
}
