//go:build postgres

package api_tests

import "testing"

func TestScopedGroupUpdateSparesUnseenRelatedGroups_PG(t *testing.T) {
	checkScopedGroupUpdateSparesUnseen(t, setupPostgresAuthEnv(t))
}

func TestScopedOwnerClearOverHTTP_PG(t *testing.T) {
	checkScopedOwnerClearOverHTTP(t, setupPostgresAuthEnv(t))
}
