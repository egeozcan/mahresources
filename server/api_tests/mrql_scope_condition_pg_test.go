//go:build postgres

package api_tests

import "testing"

func TestMRQLScopeConditionOnEverySurfacePostgres(t *testing.T) {
	runMRQLScopeConditionOnEverySurface(t, SetupPostgresTestEnv(t))
}

func TestMRQLScopeConditionWithinScopePostgres(t *testing.T) {
	runMRQLScopeConditionWithinScope(t, SetupPostgresTestEnv(t))
}

func TestMRQLListFilterStopsInTimePostgres(t *testing.T) {
	runMRQLListFilterStopsInTime(t, setupPostgresAuthEnv(t))
}

func TestMRQLListRequestLooksUpScopeOncePostgres(t *testing.T) {
	runMRQLListRequestLooksUpScopeOnce(t, setupPostgresAuthEnv(t))
}
