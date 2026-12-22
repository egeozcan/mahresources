//go:build postgres

package api_tests

import "testing"

func TestConditionalDatesOnStoredValuesPostgres(t *testing.T) {
	runConditionalDatesOnStoredValues(t, SetupPostgresTestEnv(t))
}
