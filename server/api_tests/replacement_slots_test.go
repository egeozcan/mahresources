package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

func TestReplacementSlotsPartialSaveAndRestore(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, c := range []struct {
		kind, path, revisions string
		row                   any
	}{
		{models.TemplateCarrierCategory, "/v1/category", "/v1/category/revisions", &models.Category{}},
		{models.TemplateCarrierResourceCategory, "/v1/resourceCategory", "/v1/resourceCategory/revisions", &models.ResourceCategory{}},
		{models.TemplateCarrierNoteType, "/v1/note/noteType", "/v1/noteType/revisions", &models.NoteType{}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			slots := []string{"CustomDetailTitle", "CustomDetailDescription", "CustomCardTitle", "CustomCardDescription"}
			if c.kind == models.TemplateCarrierResourceCategory {
				slots = append(slots, "CustomDetailPreview", "CustomCardPreview")
			}
			fields := map[string]any{"Name": "Replacements"}
			for _, slot := range slots {
				fields[slot] = "<span>" + slot + "</span>"
				fields[slot+"CSS"] = "." + slot + " { color: red }"
			}
			resp := tc.MakeRequest(http.MethodPost, c.path, fields)
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			var created struct{ ID uint }
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &created))
			require.NotZero(t, created.ID)

			check := func(title, css string) {
				t.Helper()
				require.NoError(t, tc.DB.First(c.row, created.ID).Error)
				got := models.NewTemplateSnapshot(c.kind, c.row)
				for key, value := range fields {
					switch key {
					case "Name":
						continue
					case "CustomCardTitle":
						value = title
					case "CustomCardTitleCSS":
						value = css
					}
					require.Equal(t, value, got[key], key)
				}
			}
			title := fields["CustomCardTitle"].(string)
			css := fields["CustomCardTitleCSS"].(string)
			check(title, css)

			resp = tc.MakeRequest(http.MethodPost, c.path, map[string]any{"ID": created.ID, "CustomCardTitle": ""})
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check("", css)
			resp = tc.MakeFormRequest(http.MethodPost, c.path, url.Values{
				"ID": {fmt.Sprint(created.ID)}, "CustomCardTitleCSS": {""}, "CustomCardTitle": {"changed"},
			})
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check("changed", "")

			resp = tc.MakeRequest(http.MethodPost, fmt.Sprintf("%s/1/restore?id=%d", c.revisions, created.ID), map[string]any{})
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			check(title, css)
		})
	}
}
