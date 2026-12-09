//go:build postgres && json1 && fts5

package application_context

import "testing"

// Postgres parity for relation_links_template_context_test.go: the junction
// joins, the far-entity scope and the carrier check bound as one JSON array.

func TestLinkedEntitiesForTemplateListing_Postgres(t *testing.T) {
	runLinkedEntitiesForTemplateListing(t, newMassEditPGContext(t))
}

func TestLinkedEntitiesForTemplateScope_Postgres(t *testing.T) {
	runLinkedEntitiesForTemplateScope(t, newMassEditPGContext(t))
}

func TestLinkedEntitiesForTemplateLargeAllowList_Postgres(t *testing.T) {
	runLinkedEntitiesForTemplateLargeAllowList(t, newMassEditPGContext(t), 70000)
}
