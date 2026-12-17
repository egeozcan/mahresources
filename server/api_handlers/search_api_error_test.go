package api_handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahresources/models/query_models"
)

type failingSearcher struct{}

func (failingSearcher) GlobalSearch(*query_models.GlobalSearchQuery) (*query_models.GlobalSearchResponse, error) {
	return nil, errors.New("no such table: notes_fts")
}

// A failed search answers 500 without the database's own message, which names
// internal tables and indexes.
func TestGlobalSearchFailureHidesTheDatabaseError(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/v1/search?q=x", nil)
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	GetGlobalSearchHandler(failingSearcher{})(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if body := rec.Body.String(); strings.Contains(body, "notes_fts") || !strings.Contains(body, "search failed") {
		t.Fatalf("body = %q, want the generic search error only", body)
	}
}
