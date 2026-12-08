package template_context_providers

import (
	"net/http/httptest"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// relationListStub answers the five reads the list provider makes with empty
// results; every other RelationPageContext method would panic on the nil
// embedded interface, which is what a test of this provider should want.
type relationListStub struct {
	RelationPageContext
}

func (relationListStub) GetRelationTypesWithIds(*[]uint) ([]*models.GroupRelationType, error) {
	return nil, nil
}
func (relationListStub) GetGroupsWithIds(*[]uint) ([]*models.Group, error) { return nil, nil }
func (relationListStub) GetRelations(int, int, *query_models.GroupRelationshipQuery) ([]*models.GroupRelation, error) {
	return nil, nil
}
func (relationListStub) GetRelationsCount(*query_models.GroupRelationshipQuery) (int64, error) {
	return 0, nil
}
func (relationListStub) GetRelationReverses([]*models.GroupRelation) (map[uint]*models.GroupRelation, error) {
	return nil, nil
}

// An absolute-form request target ("GET http://host/relations?... HTTP/1.1")
// leaves the scheme and host in URL.String(); the return target a row's Edit and
// Delete carry must stay a local path with its filter.
func TestRelationListContextProvider_ReturnUrlIsLocalForAbsoluteForm(t *testing.T) {
	provider := RelationListContextProvider(relationListStub{})

	req := httptest.NewRequest("GET", "http://example.com/relations?FromGroupId=1&page=1", nil)
	if req.URL.Host == "" {
		t.Fatal("test setup: the request should be absolute-form")
	}
	got, _ := provider(req)["returnUrl"].(string)
	if want := "/relations?FromGroupId=1&page=1"; got != want {
		t.Errorf("returnUrl = %q, want %q", got, want)
	}

	origin := httptest.NewRequest("GET", "/relations?ToGroupId=2", nil)
	if got, _ := provider(origin)["returnUrl"].(string); got != "/relations?ToGroupId=2" {
		t.Errorf("origin-form returnUrl = %q", got)
	}
}

// The .body fragment and the .json variant are fetched by the list's own
// morph/refresh code, but the return target a row's Edit and Delete carry is
// where the user lands afterwards: the full /relations page, with the same
// filter, never the bare fragment.
func TestRelationListContextProvider_ReturnUrlIsCanonicalForFragmentRequests(t *testing.T) {
	provider := RelationListContextProvider(relationListStub{})

	for path, want := range map[string]string{
		"/relations.body?FromGroupId=1&page=2":                    "/relations?FromGroupId=1&page=2",
		"/relations.json?ToGroupId=2":                             "/relations?ToGroupId=2",
		"/relations.body":                                         "/relations",
		"http://example.com/relations.body?GroupRelationTypeId=3": "/relations?GroupRelationTypeId=3",
	} {
		req := httptest.NewRequest("GET", path, nil)
		if got, _ := provider(req)["returnUrl"].(string); got != want {
			t.Errorf("%s: returnUrl = %q, want %q", path, got, want)
		}
	}
}
