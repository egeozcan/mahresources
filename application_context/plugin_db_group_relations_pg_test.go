//go:build postgres && json1 && fts5

package application_context

import "testing"

func TestPluginDBAdapter_ListGroupRelationsFiltersOnPostgres(t *testing.T) {
	assertRelationListFilters(t, newPostgresUserJobContext(t))
}

func TestPluginDBAdapter_ListGroupRelationsCountsTypesWithTheSubtreeOnPostgres(t *testing.T) {
	assertRelationListCountsTypesWithTheSubtree(t, newPostgresUserJobContext(t))
}

func TestPluginDBAdapter_ListGroupRelationsStaysInTheSubtreeOnPostgres(t *testing.T) {
	assertRelationListStaysInTheSubtree(t, newPostgresUserJobContext(t))
}
