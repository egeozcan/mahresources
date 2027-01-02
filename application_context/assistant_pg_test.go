//go:build postgres && json1 && fts5

package application_context

import (
	"testing"

	"mahresources/models"
)

func newAssistantPGContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx := newPostgresUserJobContext(t)
	category := &models.ResourceCategory{Name: "Default"}
	category.ID = 1
	mustCreate(t, ctx, category)
	return ctx
}

func TestAssistantChatsBelongToOnePerson_Postgres(t *testing.T) {
	runAssistantChatsBelongToOnePerson(t, newAssistantPGContext)
}

func TestAssistantChatsGoWithTheAccount_Postgres(t *testing.T) {
	runAssistantChatsGoWithTheAccount(t, newAssistantPGContext)
}

func TestAssistantToolsStayInReach_Postgres(t *testing.T) {
	runAssistantToolsStayInReach(t, newAssistantPGContext)
}

func TestAssistantReadTools_Postgres(t *testing.T) {
	runAssistantReadTools(t, newAssistantPGContext)
}
