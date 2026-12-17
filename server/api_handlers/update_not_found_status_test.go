package api_handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"gorm.io/gorm"

	"mahresources/application_context"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/query_models"
)

// Stubs whose update fails with err. Each embeds the contract it stands in
// for, so a method the handler is not expected to reach panics.

type tagUpdateRefusal struct {
	contracts.TagsWriter
	err error
}

func (s tagUpdateRefusal) UpdateTag(*query_models.TagCreator) (*models.Tag, error) {
	return nil, s.err
}
func (s tagUpdateRefusal) GetTagByID(uint) (*models.Tag, error) { return nil, s.err }

type categoryUpdateRefusal struct {
	contracts.CategoryCRUDReader
	err error
}

func (s categoryUpdateRefusal) UpdateCategory(*query_models.CategoryEditor) (*models.Category, error) {
	return nil, s.err
}
func (s categoryUpdateRefusal) GetCategory(uint) (*models.Category, error) { return nil, s.err }

type resourceCategoryUpdateRefusal struct {
	contracts.ResourceCategoryWriter
	err error
}

func (s resourceCategoryUpdateRefusal) UpdateResourceCategory(*query_models.ResourceCategoryEditor) (*models.ResourceCategory, error) {
	return nil, s.err
}
func (s resourceCategoryUpdateRefusal) GetResourceCategory(uint) (*models.ResourceCategory, error) {
	return nil, s.err
}

type queryUpdateRefusal struct {
	contracts.QueryWriter
	contracts.QueryReader
	err error
}

func (s queryUpdateRefusal) UpdateQuery(*query_models.QueryEditor) (*models.Query, error) {
	return nil, s.err
}
func (s queryUpdateRefusal) GetQuery(uint) (*models.Query, error) { return nil, s.err }

type templatePartialUpdateRefusal struct {
	contracts.TemplatePartialWriter
	err error
}

func (s templatePartialUpdateRefusal) CreateOrUpdateTemplatePartial(*query_models.TemplatePartialEditor) (*models.TemplatePartial, error) {
	return nil, s.err
}
func (s templatePartialUpdateRefusal) GetTemplatePartial(uint) (*models.TemplatePartial, error) {
	return nil, s.err
}

type noteTypeUpdateRefusal struct {
	contracts.NoteTypeWriter
	err error
}

func (s noteTypeUpdateRefusal) CreateOrUpdateNoteType(*query_models.NoteTypeEditor) (*models.NoteType, error) {
	return nil, s.err
}
func (s noteTypeUpdateRefusal) GetNoteType(uint) (*models.NoteType, error) { return nil, s.err }

type noteUpdateRefusal struct {
	contracts.NoteWriteReader
	err error
}

func (s noteUpdateRefusal) CreateOrUpdateNote(*query_models.NoteEditor) (*models.Note, error) {
	return nil, s.err
}
func (s noteUpdateRefusal) GetNote(uint) (*models.Note, error) { return nil, s.err }

// The block stubs find the block (on note 1) and fail its write, which is the
// window the sentinel covers: read, then deleted before the update.
type blockContentUpdateRefusal struct {
	contracts.BlockWriter
	err error
}

func (s blockContentUpdateRefusal) GetBlock(id uint) (*models.NoteBlock, error) {
	return &models.NoteBlock{ID: id, NoteID: 1}, nil
}
func (s blockContentUpdateRefusal) UpdateBlockContent(uint, json.RawMessage) (*models.NoteBlock, error) {
	return nil, s.err
}

type blockStateUpdateRefusal struct {
	contracts.BlockStateWriter
	err error
}

func (s blockStateUpdateRefusal) GetBlock(id uint) (*models.NoteBlock, error) {
	return &models.NoteBlock{ID: id, NoteID: 1}, nil
}
func (s blockStateUpdateRefusal) UpdateBlockState(uint, json.RawMessage) (*models.NoteBlock, error) {
	return nil, s.err
}

type relationUpdateRefusal struct {
	contracts.RelationshipWriter
	err error
}

func (s relationUpdateRefusal) EditRelationWithOptions(query_models.GroupRelationshipQuery, query_models.RelationEditOptions) (*models.GroupRelation, error) {
	return nil, s.err
}
func (s relationUpdateRefusal) EditRelationTypeWithOptions(*query_models.RelationshipTypeEditorQuery, query_models.RelationEditOptions) (*models.GroupRelationType, error) {
	return nil, s.err
}

type seriesUpdateRefusal struct {
	contracts.SeriesWriter
	err error
}

func (s seriesUpdateRefusal) UpdateSeries(*query_models.SeriesEditor) (*models.Series, error) {
	return nil, s.err
}

// An update whose row was deleted after it was read fails with
// gorm.ErrRecordNotFound (saveExisting), and the handler answers 404 for it,
// wrapped or bare. A browser that the handler sends back to its form on a
// refused save is still sent back. Any other error keeps the status the
// handler gave it before.
func TestUpdateHandlersAnswerDeletedRowNotFound(t *testing.T) {
	form := func(v url.Values) (string, string) {
		return "application/x-www-form-urlencoded", v.Encode()
	}
	jsonBody := func(s string) (string, string) { return "application/json", s }

	cases := []struct {
		name    string
		handler func(err error) http.HandlerFunc
		method  string
		target  string
		body    func() (contentType, body string)
		// otherStatus is the JSON status for an error that is not a not-found.
		otherStatus int
		// browserStatus and browserPath describe the redirect back to the form
		// a browser gets on any refused save; empty when there is none.
		browserStatus int
		browserPath   string
		browserID     string
	}{
		{
			name: "tag edit",
			handler: func(err error) http.HandlerFunc {
				return CreateTagHandler(tagUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/tag",
			body:          func() (string, string) { return form(url.Values{"ID": {"5"}, "Name": {"t"}}) },
			otherStatus:   http.StatusBadRequest,
			browserStatus: http.StatusFound, browserPath: "/tag/edit", browserID: "id=5",
		},
		{
			name: "category edit",
			handler: func(err error) http.HandlerFunc {
				return CreateCategoryHandler(categoryUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/category",
			body:          func() (string, string) { return form(url.Values{"ID": {"5"}, "Name": {"c"}}) },
			otherStatus:   http.StatusBadRequest,
			browserStatus: http.StatusFound, browserPath: "/category/edit", browserID: "id=5",
		},
		{
			name: "resource category edit",
			handler: func(err error) http.HandlerFunc {
				return CreateResourceCategoryHandler(resourceCategoryUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/resourceCategory",
			body:        func() (string, string) { return form(url.Values{"ID": {"5"}, "Name": {"rc"}}) },
			otherStatus: http.StatusBadRequest,
		},
		{
			name: "query edit",
			handler: func(err error) http.HandlerFunc {
				return CreateQueryHandler(queryUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/query",
			body: func() (string, string) {
				return form(url.Values{"ID": {"5"}, "Name": {"q"}, "Text": {"select 1"}})
			},
			otherStatus: http.StatusBadRequest,
		},
		{
			name: "template partial edit",
			handler: func(err error) http.HandlerFunc {
				return GetAddTemplatePartialHandler(templatePartialUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/templatePartial/edit",
			body:          func() (string, string) { return form(url.Values{"ID": {"5"}, "Name": {"p"}}) },
			otherStatus:   http.StatusBadRequest,
			browserStatus: http.StatusFound, browserPath: "/templatePartial/edit", browserID: "id=5",
		},
		{
			name: "note type edit",
			handler: func(err error) http.HandlerFunc {
				return GetAddNoteTypeHandler(noteTypeUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/note/noteType/edit",
			body:          func() (string, string) { return form(url.Values{"ID": {"5"}, "Name": {"nt"}}) },
			otherStatus:   http.StatusBadRequest,
			browserStatus: http.StatusFound, browserPath: "/noteType/edit", browserID: "id=5",
		},
		{
			name: "note edit",
			handler: func(err error) http.HandlerFunc {
				return GetAddNoteHandler(noteUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/note",
			body:          func() (string, string) { return form(url.Values{"ID": {"5"}, "Name": {"n"}}) },
			otherStatus:   http.StatusBadRequest,
			browserStatus: http.StatusFound, browserPath: "/note/edit", browserID: "id=5",
		},
		{
			name: "block content",
			handler: func(err error) http.HandlerFunc {
				return UpdateBlockContentHandler(blockContentUpdateRefusal{err: err})
			},
			method: http.MethodPut, target: "/v1/note/block?id=5&noteId=1",
			body:        func() (string, string) { return jsonBody(`{"content":{"text":"x"}}`) },
			otherStatus: http.StatusBadRequest,
		},
		{
			name: "block state",
			handler: func(err error) http.HandlerFunc {
				return UpdateBlockStateHandler(blockStateUpdateRefusal{err: err})
			},
			method: http.MethodPatch, target: "/v1/note/block/state?id=5&noteId=1",
			body:        func() (string, string) { return jsonBody(`{"state":{"open":true}}`) },
			otherStatus: http.StatusBadRequest,
		},
		{
			name: "relation type edit",
			handler: func(err error) http.HandlerFunc {
				return GetEditGroupRelationTypeHandler(relationUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/relationType/edit",
			body:        func() (string, string) { return form(url.Values{"Id": {"5"}, "Name": {"rt"}}) },
			otherStatus: http.StatusBadRequest,
		},
		{
			name: "relation edit",
			handler: func(err error) http.HandlerFunc {
				return GetAddRelationHandler(relationUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/relation",
			body:          func() (string, string) { return form(url.Values{"Id": {"5"}, "Name": {"r"}}) },
			otherStatus:   http.StatusBadRequest,
			browserStatus: http.StatusSeeOther, browserPath: "/relation/edit", browserID: "id=5",
		},
		{
			name: "series edit",
			handler: func(err error) http.HandlerFunc {
				return GetUpdateSeriesHandler(seriesUpdateRefusal{err: err})
			},
			method: http.MethodPost, target: "/v1/series",
			body:        func() (string, string) { return form(url.Values{"ID": {"5"}, "Name": {"s"}}) },
			otherStatus: http.StatusBadRequest,
		},
	}

	gone := map[string]error{
		"bare sentinel":    gorm.ErrRecordNotFound,
		"wrapped sentinel": fmt.Errorf("update row 5: %w", gorm.ErrRecordNotFound),
	}
	other := errors.New("the write was refused")

	serve := func(h http.HandlerFunc, method, target, contentType, body, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ct, body := c.body()
			for errName, err := range gone {
				for _, accept := range []string{"application/json", ""} {
					rec := serve(c.handler(err), c.method, c.target, ct, body, accept)
					if rec.Code != http.StatusNotFound {
						t.Errorf("%s, Accept %q: status = %d, want 404; body %s", errName, accept, rec.Code, rec.Body)
					}
				}
				if c.browserPath != "" {
					rec := serve(c.handler(err), c.method, c.target, ct, body, "text/html,application/xhtml+xml")
					if rec.Code != c.browserStatus {
						t.Fatalf("%s, browser: status = %d, want %d (back to the form)", errName, rec.Code, c.browserStatus)
					}
					loc := rec.Header().Get("Location")
					if !strings.HasPrefix(loc, c.browserPath+"?") || !strings.Contains(loc, c.browserID) {
						t.Errorf("%s, browser: redirected to %q, want %s?%s...", errName, loc, c.browserPath, c.browserID)
					}
					if !strings.Contains(loc, url.QueryEscape(err.Error())) {
						t.Errorf("%s, browser: redirect %q does not carry the error", errName, loc)
					}
				}
			}
			if rec := serve(c.handler(other), c.method, c.target, ct, body, "application/json"); rec.Code != c.otherStatus {
				t.Errorf("other error: status = %d, want %d (unchanged)", rec.Code, c.otherStatus)
			}
		})
	}
}

func (s relationUpdateRefusal) AddRelation(uint, uint, uint, string, string) (*models.GroupRelation, error) {
	return nil, s.err
}

// GetAddRelationHandler creates when no Id is sent. A create's missing group or
// relation type is the caller's input and stays 400; only the edit branch maps
// a missing row to 404.
func TestAddRelationHandlerCreateKeepsBadRequestForMissingReference(t *testing.T) {
	for _, err := range []error{gorm.ErrRecordNotFound, fmt.Errorf("group 9: %w", gorm.ErrRecordNotFound)} {
		for _, c := range []struct{ contentType, body string }{
			{"application/json", `{"FromGroupId":1,"ToGroupId":9,"GroupRelationTypeId":3}`},
			{"application/x-www-form-urlencoded", "FromGroupId=1&ToGroupId=9&GroupRelationTypeId=3"},
		} {
			req := httptest.NewRequest(http.MethodPost, "/v1/relation", strings.NewReader(c.body))
			req.Header.Set("Content-Type", c.contentType)
			req.Header.Set("Accept", "application/json")
			rec := httptest.NewRecorder()
			GetAddRelationHandler(relationUpdateRefusal{err: err})(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%v, %s create: status = %d, want 400; body %s", err, c.contentType, rec.Code, rec.Body)
			}
		}
	}

	// The same error on a JSON edit is the relation gone under the write.
	req := httptest.NewRequest(http.MethodPost, "/v1/relation", strings.NewReader(`{"Id":5,"Name":"r"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	GetAddRelationHandler(relationUpdateRefusal{err: gorm.ErrRecordNotFound})(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("JSON edit: status = %d, want 404; body %s", rec.Code, rec.Body)
	}
}

// ErrAccountChanged refuses a write whose account changed after the request
// was bound. It wraps gorm.ErrRecordNotFound, and the refusal is 403, not the
// 404 a row deleted under the write gets (R3-3).
func TestUpdateErrorStatusAccountChangedIsForbidden(t *testing.T) {
	for _, err := range []error{
		application_context.ErrAccountChanged,
		fmt.Errorf("update note 5: %w", application_context.ErrAccountChanged),
	} {
		if got := updateErrorStatus(err, http.StatusBadRequest); got != http.StatusForbidden {
			t.Errorf("updateErrorStatus(%v) = %d, want 403", err, got)
		}
	}

	for _, err := range []error{
		application_context.ErrAccountChanged,
		fmt.Errorf("update note 5: %w", application_context.ErrAccountChanged),
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/note", strings.NewReader(url.Values{"ID": {"5"}, "Name": {"n"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		GetAddNoteHandler(noteUpdateRefusal{err: err})(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("note edit, %v: status = %d, want 403; body %s", err, rec.Code, rec.Body)
		}
	}
}
