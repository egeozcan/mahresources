//go:build postgres

package mrql

import "testing"

func TestLinkedFieldsPostgres(t *testing.T) {
	runLinkedFieldCases(t, setupPostgresTestDB(t))
}
