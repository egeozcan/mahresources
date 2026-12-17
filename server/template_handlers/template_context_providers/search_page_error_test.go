package template_context_providers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahresources/models/query_models"
)

type failingPageSearcher struct{}

func (failingPageSearcher) GlobalSearch(*query_models.GlobalSearchQuery) (*query_models.GlobalSearchResponse, error) {
	return nil, errors.New(`relation "notes_fts" does not exist`)
}

// A failed search on the full page is a server error with a generic message:
// not the driver's text, and not a "does not exist" read as a bad sort column.
func TestSearchPageFailureIsAGenericServerError(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/search?q=x", nil)
	ctx := SearchPageContextProvider(failingPageSearcher{})(req)
	if code, _ := ctx["_statusCode"].(int); code != http.StatusInternalServerError {
		t.Fatalf("status = %v, want 500", ctx["_statusCode"])
	}
	msg, _ := ctx["errorMessage"].(string)
	if strings.Contains(msg, "notes_fts") || msg != "search failed" {
		t.Fatalf("errorMessage = %q, want the generic search error", msg)
	}
}
