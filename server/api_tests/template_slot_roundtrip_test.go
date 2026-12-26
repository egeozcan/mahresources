package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

// TestEveryTemplateSlotRoundTrips gives every tracked Custom* field its own
// value, so a slot copied from another slot, dropped on one path or cleared by a
// save that does not mention it fails here for every carrier. The field list
// comes from models.TemplateFields, so a new slot is covered without an edit.
func TestEveryTemplateSlotRoundTrips(t *testing.T) {
	everyTemplateSlotRoundTrips(t, SetupTestEnv(t))
}

func everyTemplateSlotRoundTrips(t *testing.T, tc *TestContext) {
	t.Helper()
	for _, c := range []struct {
		kind, path, revisions string
		row                   func() any
	}{
		{models.TemplateCarrierCategory, "/v1/category", "/v1/category/revisions", func() any { return &models.Category{} }},
		{models.TemplateCarrierResourceCategory, "/v1/resourceCategory", "/v1/resourceCategory/revisions", func() any { return &models.ResourceCategory{} }},
		{models.TemplateCarrierNoteType, "/v1/note/noteType", "/v1/noteType/revisions", func() any { return &models.NoteType{} }},
	} {
		t.Run(c.kind, func(t *testing.T) {
			fields := []string{}
			for _, f := range models.TemplateFields(c.kind) {
				if strings.HasPrefix(f.Name, "Custom") {
					fields = append(fields, f.Name)
				}
			}
			require.NotEmpty(t, fields)
			var id uint
			check := func(step string, want map[string]string) {
				t.Helper()
				row := c.row()
				require.NoError(t, tc.DB.First(row, id).Error)
				got := models.NewTemplateSnapshot(c.kind, row)
				for _, name := range fields {
					require.Equal(t, want[name], got[name], "%s: %s", step, name)
				}
			}
			values := func(prefix string) map[string]string {
				out := map[string]string{}
				for _, name := range fields {
					out[name] = prefix + " " + name
				}
				return out
			}
			body := func(values map[string]string) map[string]any {
				out := map[string]any{"Name": "Round trip " + c.kind}
				for k, v := range values {
					out[k] = v
				}
				return out
			}

			first := values("created")
			resp := tc.MakeRequest(http.MethodPost, c.path, body(first))
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			var created struct{ ID uint }
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &created))
			id = created.ID
			require.NotZero(t, id)
			check("JSON create", first)

			resp = tc.MakeRequest(http.MethodPost, c.path, map[string]any{"ID": id, "Description": "json"})
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check("JSON update without slots", first)

			resp = tc.MakeFormRequest(http.MethodPost, c.path, url.Values{"ID": {fmt.Sprint(id)}, "Description": {"form"}})
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check("form update without slots", first)

			second := values("edited")
			form := url.Values{"ID": {fmt.Sprint(id)}}
			for k, v := range second {
				form.Set(k, v)
			}
			resp = tc.MakeFormRequest(http.MethodPost, c.path, form)
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check("form update", second)

			cleared := map[string]any{"ID": id}
			clearedForm := url.Values{"ID": {fmt.Sprint(id)}}
			half := map[string]string{}
			for i, name := range fields {
				half[name] = second[name]
				if i%2 == 0 {
					cleared[name] = ""
					half[name] = ""
				} else {
					clearedForm.Set(name, "")
				}
			}
			resp = tc.MakeRequest(http.MethodPost, c.path, cleared)
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check("JSON clear", half)
			resp = tc.MakeFormRequest(http.MethodPost, c.path, clearedForm)
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check("form clear", map[string]string{})

			resp = tc.MakeRequest(http.MethodPost, fmt.Sprintf("%s/1/restore?id=%d", c.revisions, id), map[string]any{})
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check("restore", first)
		})
	}
}
