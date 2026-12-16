//go:build postgres

package api_tests

import "testing"

// Postgres compares text case-sensitively, so ExactName must lower both sides
// to keep MRQL's case-insensitive name equality.
func TestExactNameLookupFindsTheNameBeyondAPageOfSubstringMatchesPostgres(t *testing.T) {
	assertExactNameLookup(t, SetupPostgresTestEnv(t))
}
