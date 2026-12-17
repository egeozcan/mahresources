package api_handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/query_models"
)

// resourceEditRefusal is a ResourceEditReader whose every edit fails with err.
type resourceEditRefusal struct{ err error }

func (r resourceEditRefusal) EditResource(*query_models.ResourceEditor) (*models.Resource, error) {
	return nil, r.err
}

func (r resourceEditRefusal) GetResource(id uint) (*models.Resource, error) {
	return &models.Resource{ID: id, Name: "r"}, nil
}

// The resource edit form answers a refused save the way the group and note
// forms do (HandleFormErrorWithStatus): a browser is sent back to the form with
// the reason in its error banner, and any other client gets the error's own
// status. An owner change that gave up waiting for the group tree lock is 503
// (nothing was written, retry), also for a .json request that happens to
// accept HTML, which used to get 400.
func TestResourceEditFormAnswersGroupTreeBusy(t *testing.T) {
	busy := fmt.Errorf("%w (waited 5s)", application_context.ErrGroupTreeBusy)
	handler := GetResourceEditHandler(resourceEditRefusal{err: busy})

	post := func(path, accept string) *httptest.ResponseRecorder {
		form := url.Values{"ID": {"7"}, "Name": {"r"}, "OwnerId": {"3"}}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	t.Run("browser form", func(t *testing.T) {
		rec := post("/v1/resource/edit", "text/html,application/xhtml+xml")
		if rec.Code != http.StatusFound {
			t.Fatalf("status = %d, want %d (back to the form)", rec.Code, http.StatusFound)
		}
		loc, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatalf("Location: %v", err)
		}
		if loc.Path != "/resource/edit" || loc.Query().Get("id") != "7" {
			t.Errorf("redirected to %s, want the resource's edit form", loc)
		}
		if got := loc.Query().Get("error"); got != busy.Error() {
			t.Errorf("error banner = %q, want %q", got, busy.Error())
		}
		if loc.Query().Get("OwnerId") != "3" {
			t.Errorf("the form's input was not kept: %s", loc.RawQuery)
		}
	})
	for _, c := range []struct{ name, path, accept string }{
		{"json client", "/v1/resource/edit", "application/json"},
		{"no Accept header", "/v1/resource/edit", ""},
		{".json path that accepts HTML", "/v1/resource/edit.json", "text/html, application/json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if rec := post(c.path, c.accept); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("status = %d, want %d; body %s", rec.Code, http.StatusServiceUnavailable, rec.Body)
			}
		})
	}
}
