package template_context_providers

import (
	"net/http/httptest"
	"testing"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/contracts"
	"mahresources/models"
)

// ownerLookupContext serves one group whose owner row is gone.
type ownerLookupContext struct {
	GroupPageContext
}

func (ownerLookupContext) GetEntitySchemaConflict(string, uint) (*contracts.SchemaConflictRecord, error) {
	return nil, nil
}

func (ownerLookupContext) GetGroup(id uint) (*models.Group, error) {
	if id == 1 {
		owner := uint(99)
		return &models.Group{ID: 1, Name: "child", OwnerId: &owner}, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (ownerLookupContext) RelatedGroupIDs(uint) ([]uint, error) { return nil, nil }

func (ownerLookupContext) GetGroupsWithIds(*[]uint) ([]*models.Group, error) { return nil, nil }

func TestGroupEditOwnerPickerWhenOwnerUnreadable(t *testing.T) {
	scope := uint(1)
	cases := []struct {
		name       string
		principal  *auth.Principal
		wantHidden bool
	}{
		{"group-limited hides the picker", &auth.Principal{UserID: 2, Role: models.RoleEditor, ScopeGroupID: &scope}, true},
		{"unscoped admin keeps the picker", &auth.Principal{UserID: 3, Role: models.RoleAdmin}, false},
		{"no principal keeps the picker", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := GroupCreateContextProvider(ownerLookupContext{})
			req := httptest.NewRequest("GET", "http://example.com/group/new?id=1", nil)
			if tc.principal != nil {
				req = req.WithContext(auth.WithPrincipal(req.Context(), tc.principal))
			}
			ctx := provider(req)
			hidden, _ := ctx["ownerHidden"].(bool)
			if hidden != tc.wantHidden {
				t.Fatalf("ownerHidden = %v, want %v", hidden, tc.wantHidden)
			}
		})
	}
}
