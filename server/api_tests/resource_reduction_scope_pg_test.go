//go:build postgres

package api_tests

import "testing"

// The owner's binding is a scope predicate in SQL, so it is proved on Postgres too.
func TestAnAdministratorsRecomputeOfAConfinedOwnersReductionAddsNothingTheOwnerCannotSeePG(t *testing.T) {
	assertAdminRecomputeStaysInTheOwnersSubtree(t, SetupPostgresTestEnv(t))
}
