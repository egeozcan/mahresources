//go:build postgres

package mrql

import "testing"

func TestBetweenOnSeveralRowsPG(t *testing.T) {
	runBetweenOnSeveralRows(t, setupPostgresTestDB(t))
}
