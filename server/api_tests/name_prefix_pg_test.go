//go:build postgres

package api_tests

import "testing"

func TestNamePrefixFilterAndPathLinks_Postgres(t *testing.T) {
	assertNamePrefixLookup(t, SetupPostgresTestEnv(t))
}
