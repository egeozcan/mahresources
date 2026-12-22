//go:build postgres

package mrql

import "testing"

func TestOwnContentsPostgres(t *testing.T) {
	runOwnContentsCases(t, setupPostgresTestDB(t))
}
