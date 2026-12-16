package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

func TestReplacementPreviewDiagnostics(t *testing.T) {
	tc := SetupTestEnv(t)
	group := &models.Group{Name: "Sampler"}
	require.NoError(t, tc.DB.Create(group).Error)
	for _, tt := range []struct {
		slot, source string
		fallback     bool
	}{
		{"CustomDetailTitle", `[autorefresh]<em>Draft</em>[/autorefresh]`, false},
		{"CustomCardPreview", `[lazy]Cover[/lazy]`, false},
		{"CustomDetailPreview", `<svg><path d="[meta path='wave' inline='true']"/></svg>`, true},
		{"CustomCardTitle", `[inspect]<em>[property path="Name"]</em>`, false},
		{"CustomDetailPreview", `[inspect]`, true},
		{"CustomCardTitle", `Draft [action plugin="example" name="publish"]`, true},
		{"CustomCardTitle", `<em>[property path="Name"]</em>`, false},
		{"CustomDetailTitle", `[meta path="unknown" inline="true" default="Title"]`, false},
		{"CustomDetailTitle", `[meta path="unknown" inline="true" hide-empty="true" default="Title"]`, true},
		{"CustomCardTitle", `[meta path="artist" editable="true"]`, true},
		{"CustomCardTitle", `<a href="/">Nested</a>`, true},
		{"CustomCardDescription", `<a href="/">Allowed</a>`, false},
		{"CustomSummary", `<button>Allowed</button>`, false},
	} {
		rr := tc.MakeRequest(http.MethodPost, "/v1/category/previewTemplate", map[string]any{
			"entityId": group.ID, "slot": tt.slot, "content": tt.source,
		})
		require.Equal(t, http.StatusOK, rr.Code)
		var resp previewResponse
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
		require.Equal(t, tt.fallback, countPreviewIssues(resp.Issues, "built-in") > 0, "%s %s: %+v", tt.slot, tt.source, resp)
	}
}

func TestReplacementNoteTypeSummary(t *testing.T) {
	tc := SetupTestEnv(t)
	nt := &models.NoteType{Name: "Recording", CustomCardTitle: "Track"}
	require.NoError(t, tc.DB.Create(nt).Error)
	page := getHTML(t, tc, "", fmt.Sprintf("/noteType?id=%d", nt.ID))
	require.Contains(t, page, "Custom templates")
	require.Contains(t, page, "Card title")
}

func TestReplacementPages(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildAdjacentFixture(t, tc)
	guest := scopedRoleBearer(t, tc, models.RoleGuest, f.s.ID, "replacement-guest")
	for _, item := range []struct {
		kind    string
		id      uint
		carrier any
	}{
		{"group", f.s.ID, &models.Category{ID: *f.s.CategoryId}},
		{"note", f.notes[0].ID, f.noteType},
		{"resource", f.series[0].ID, &models.ResourceCategory{ID: f.series[0].ResourceCategoryId}},
	} {
		fields := map[string]any{
			"custom_detail_title":       `[autorefresh]<em>Heading [property path="Name"]</em>[/autorefresh]`,
			"custom_card_title":         `<strong>Card [property path="Name"]</strong>`,
			"custom_detail_description": `<p>About [property path="Name"]</p>`,
			"custom_card_description":   `<i>Brief [property path="Name"]</i>`,
		}
		if item.kind == "resource" {
			fields["custom_detail_preview"] = "<b>Full preview</b>"
			fields["custom_card_preview"] = "[lazy]<b>Small preview</b>[/lazy]"
			fields["custom_preview"] = "<i>Legacy extra</i>"
		}
		require.NoError(t, tc.DB.Model(item.carrier).Updates(fields).Error)
		path := fmt.Sprintf("/%s?id=%d", item.kind, item.id)
		detail := getHTML(t, tc, guest, path)
		list := getHTML(t, tc, guest, "/"+item.kind+"s")
		require.Contains(t, detail, "<em>Heading adj-")
		require.Contains(t, detail, "<p>About adj-")
		require.Contains(t, list, "<strong>Card adj-")
		require.Contains(t, list, "<i>Brief adj-")
		require.NotContains(t, list, "-secret")
		if item.kind == "note" {
			wide := getHTML(t, tc, guest, fmt.Sprintf("/note/text?id=%d", item.id))
			require.Contains(t, wide, "<em>Heading adj-n1</em>")
			require.Contains(t, wide, "<p>About adj-n1</p>")
		}
		if item.kind == "resource" {
			require.Contains(t, detail, "<b>Full preview</b>")
			require.Contains(t, detail, "<i>Legacy extra</i>")
			require.Contains(t, list, "<b>Small preview</b>")
			require.NotContains(t, list, `<img height="300"`)
		}
	}
}

func TestReplacementJSONForGuest(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildAdjacentFixture(t, tc)
	guest := scopedRoleBearer(t, tc, models.RoleGuest, f.s.ID, "replacement-json-guest")
	require.NoError(t, tc.DB.Model(f.noteType).Updates(map[string]any{
		"meta_schema":               `{"type":"object","properties":{"rating":{"type":"number","title":"Review score"}}}`,
		"custom_detail_description": `[meta path="rating" editable="true"]`,
	}).Error)
	path := fmt.Sprintf("/note.json?id=%d", f.notes[0].ID)
	rr := doReq(tc, http.MethodGet, path, map[string]string{"Accept": "application/json", "Authorization": guest}, nil, nil)
	require.Equal(t, http.StatusOK, rr.Code)
	var body struct {
		Note struct {
			NoteType struct{ CustomDetailDescription string }
		}
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	widget := body.Note.NoteType.CustomDetailDescription
	require.Contains(t, widget, `data-editable="false"`)
	require.Contains(t, widget, "Review score")
}

func TestReplacementShare(t *testing.T) {
	tc := SetupTestEnv(t)
	nt := &models.NoteType{Name: "Shared type", ApplyTemplatesToShares: true, CustomHeader: "Public header"}
	require.NoError(t, tc.DB.Create(nt).Error)
	require.NoError(t, tc.DB.Model(nt).Updates(map[string]any{
		"custom_detail_title": "Private title", "custom_detail_description": "Private description",
		"custom_detail_title_css": ".PrivateTitle {}", "custom_card_description_css": ".PrivateCard {}",
	}).Error)
	note := &models.Note{Name: "Public note", NoteTypeId: &nt.ID}
	require.NoError(t, tc.DB.Create(note).Error)
	share := renderShare(t, tc, note.ID)
	require.Contains(t, share, "Public header")
	require.False(t, strings.Contains(share, "Private"))
}

func TestReplacementPreviewFallbackAndSectionGates(t *testing.T) {
	tc := SetupTestEnv(t)
	const empty = `[conditional path="status" eq="published"]Published[/conditional]`
	category := &models.ResourceCategory{Name: "Drafts", CustomPreview: "<i>Extra</i>",
		CustomDetailTitle: empty, CustomCardTitle: empty,
		CustomDetailPreview: empty, CustomCardPreview: "<button>Invalid</button>",
		CustomDetailDescription: empty, CustomCardDescription: "   ",
	}
	require.NoError(t, tc.DB.Create(category).Error)
	r := &models.Resource{Name: "Unpublished recording", Description: "Native description", Location: "demo.jpg", ResourceCategoryId: category.ID}
	require.NoError(t, tc.DB.Create(r).Error)
	path := fmt.Sprintf("/resource?id=%d", r.ID)
	detail := getHTML(t, tc, "", path)
	list := getHTML(t, tc, "", "/resources")
	require.Contains(t, detail, `<span slot="display">Unpublished recording</span>`)
	require.Contains(t, list, `title="Unpublished recording">Unpublished recording</a>`)
	require.Contains(t, detail, `<img height="300"`)
	require.Contains(t, list, `<img height="300"`)
	require.NotContains(t, list, "<button>Invalid</button>")
	require.NotContains(t, detail, "data-description-display")
	require.Contains(t, list, "data-description-display")
	require.NoError(t, tc.DB.Model(category).Updates(map[string]any{
		"section_config":      `{"previewImage":false,"description":false}`,
		"custom_card_preview": "<b>Hidden image</b>", "custom_detail_preview": "<b>Hidden image</b>",
		"custom_card_description": "<b>Hidden text</b>", "custom_detail_description": "<b>Hidden text</b>",
	}).Error)
	detail = getHTML(t, tc, "", path)
	require.Contains(t, detail, "<i>Extra</i>")
	for _, page := range []string{detail, getHTML(t, tc, "", "/resources")} {
		require.NotContains(t, page, "<b>Hidden")
		require.NotContains(t, page, `<img height="300"`)
		require.NotContains(t, page, "data-description-display")
	}
}
