//go:build postgres

package api_tests

import "testing"

func TestTagUsageOrderStopsAtTheSubtreePostgres(t *testing.T) {
	runTagUsageOrderStopsAtTheSubtree(t, setupPostgresAuthEnv(t))
}
