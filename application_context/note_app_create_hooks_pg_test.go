//go:build postgres && json1 && fts5

package application_context

import "testing"

func TestNoteAppCreateHooksCanMoveGroups_Postgres(t *testing.T) {
	testNoteAppCreateHooksCanMoveGroups(t, newPostgresPluginContext(t, noteAppMoverPluginSources()))
}
