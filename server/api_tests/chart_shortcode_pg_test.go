//go:build postgres

package api_tests

import "testing"

func TestChartShortcode_Postgres(t *testing.T) {
	checkChartShortcode(t, setupPostgresAuthEnv(t))
}
