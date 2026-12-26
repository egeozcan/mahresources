//go:build postgres

package api_tests

import "testing"

func TestGroupNameFilterLoneQuoteIsASubstringSearchPostgres(t *testing.T) {
	assertGroupNameLoneQuote(t, SetupPostgresTestEnv(t))
}
