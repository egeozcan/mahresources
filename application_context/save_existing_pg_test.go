//go:build postgres && json1 && fts5

package application_context

import "testing"

func TestUpdateTagDoesNotRecreateADeletedTag_Postgres(t *testing.T) {
	testUpdateTagDoesNotRecreateADeletedTag(t, newMassEditPGContext(t))
}
