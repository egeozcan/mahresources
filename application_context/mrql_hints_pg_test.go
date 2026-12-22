//go:build postgres

package application_context

import "testing"

func TestMRQLNameHintsPostgres(t *testing.T) {
	checkMRQLNameHints(t, newPostgresPluginContext(t, nil))
}

func TestMRQLNameHintsWithinScopePostgres(t *testing.T) {
	checkMRQLNameHintsWithinScope(t, newPostgresPluginContext(t, nil))
}
