//go:build postgres

package api_tests

import "testing"

func TestMRQLAggregatedValuesRenderAsValuesPostgres(t *testing.T) {
	runMRQLAggregatedValuesRenderAsValues(t, SetupPostgresTestEnv(t))
}

func TestMRQLAggregateValueFormatsPostgres(t *testing.T) {
	runMRQLAggregateValueFormats(t, SetupPostgresTestEnv(t))
}
