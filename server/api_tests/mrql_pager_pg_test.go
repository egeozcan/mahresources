//go:build postgres

package api_tests

import "testing"

func TestMRQLPagerPostgres(t *testing.T) {
	tc := SetupPostgresTestEnv(t)
	checkPagerWalk(t, tc, buildPagerFixture(t, tc))
}
