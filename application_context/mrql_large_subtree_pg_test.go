//go:build postgres

package application_context

import "testing"

func TestMRQLGroupNamesInLargeSubtreePostgres(t *testing.T) {
	checkMRQLGroupNamesInLargeSubtree(t, newPostgresPluginContext(t, nil))
}

func TestMRQLNameHintsInLargeSubtreePostgres(t *testing.T) {
	checkMRQLNameHintsInLargeSubtree(t, newPostgresPluginContext(t, nil))
}
