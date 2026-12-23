package api_tests

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

func formGuideHTML(t *testing.T, tc *TestContext, path string) string {
	t.Helper()
	res := tc.MakeRequest(http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, res.Code, path)
	return res.Body.String()
}

func TestFormGuide_RendersAboveEachForm(t *testing.T) {
	tc := SetupTestEnv(t)
	guide := `GUIDE-FOR-[property path="Name"]`
	cat := &models.Category{Name: "Books & more", CustomFormGuide: guide, CustomFormGuideCSS: ".guide-css{}"}
	rc := &models.ResourceCategory{Name: "Scans", CustomFormGuide: guide, CustomFormGuideCSS: ".guide-css{}"}
	nt := &models.NoteType{Name: "Minutes", CustomFormGuide: guide, CustomFormGuideCSS: ".guide-css{}"}
	for _, v := range []any{cat, rc, nt} {
		require.NoError(t, tc.DB.Create(v).Error)
	}
	group := &models.Group{Name: "g", CategoryId: &cat.ID}
	note := &models.Note{Name: "n", NoteTypeId: &nt.ID}
	res := &models.Resource{Name: "r", ResourceCategoryId: rc.ID, Location: "x"}
	for _, v := range []any{group, note, res} {
		require.NoError(t, tc.DB.Create(v).Error)
	}
	for _, c := range []struct{ name, path string }{
		{"Books", fmt.Sprintf("/group/new?categoryId=%d", cat.ID)},
		{"Books", fmt.Sprintf("/group/edit?id=%d", group.ID)},
		{"Scans", fmt.Sprintf("/resource/new?ResourceCategoryId=%d", rc.ID)},
		{"Scans", fmt.Sprintf("/resource/edit?id=%d", res.ID)},
		{"Minutes", fmt.Sprintf("/note/new?NoteTypeId=%d", nt.ID)},
		{"Minutes", fmt.Sprintf("/note/edit?id=%d", note.ID)},
	} {
		t.Run(c.path, func(t *testing.T) {
			body := formGuideHTML(t, tc, c.path)
			mount := strings.Index(body, `data-testid="form-guide"`)
			text := strings.Index(body, "GUIDE-FOR-"+c.name)
			form := strings.Index(body, `id="entity-form"`)
			require.True(t, mount > 0 && text > mount && form > text, "mount %d, guide %d, form %d", mount, text, form)
			assert.NotContains(t, body[mount:text], " hidden>")
			assert.Regexp(t, `<div [^>]*id="form-guide" tabindex="-1" [^>]*role="region" aria-label="Guide for `+c.name, body[mount:text])
			// The group form has its selector right under the guide and no link to it.
			link := regexp.MustCompile(`<p data-form-guide-link class="[^"]*"><a href="#form-guide" [^>]*>Guide for <span>`+c.name+`</span>`).FindAllString(body, -1)
			assert.Len(t, link, map[bool]int{true: 0, false: 1}[c.name == "Books"])
			assert.Contains(t, body[mount:text], ".guide-css{}")
			assert.Equal(t, 1, strings.Count(body, `id="entity-form"`))
		})
	}
}

// Without a guide the mount is there, hidden and empty, for the category the
// reader may choose next.
func TestFormGuide_MountIsHiddenWithoutAGuide(t *testing.T) {
	tc := SetupTestEnv(t)
	blank := &models.Category{Name: "Blank", CustomFormGuide: " \n", CustomFormGuideCSS: ".unused{}"}
	require.NoError(t, tc.DB.Create(blank).Error)
	for _, path := range []string{"/group/new", "/note/new", "/resource/new", fmt.Sprintf("/group/new?categoryId=%d", blank.ID)} {
		body := formGuideHTML(t, tc, path)
		i := strings.Index(body, `data-testid="form-guide"`)
		require.Positive(t, i, path)
		assert.Regexp(t, `^data-testid="form-guide" hidden>\s*</div>`, body[i:], path)
		assert.Equal(t, strings.Count(body, "data-form-guide-link"), strings.Count(body, " hidden><a href=\"#form-guide\""), path)
	}
}

func TestFormGuide_Fragment(t *testing.T) {
	tc := SetupTestEnv(t)
	cat := &models.Category{Name: "Books", CustomFormGuide: "CAT-GUIDE", CustomCSS: ".whole{}"}
	rc := &models.ResourceCategory{Name: "Scans", CustomFormGuide: "RES-GUIDE"}
	nt := &models.NoteType{Name: "Minutes", CustomFormGuide: "NOTE-GUIDE"}
	none := &models.Category{Name: "None", CustomCSS: ".none{}"}
	for _, v := range []any{cat, rc, nt, none} {
		require.NoError(t, tc.DB.Create(v).Error)
	}
	get := func(typ string, id any) string {
		return strings.TrimSpace(formGuideHTML(t, tc, fmt.Sprintf("/formGuide?type=%s&id=%v", typ, id)))
	}
	assert.Contains(t, get("group", cat.ID), "CAT-GUIDE")
	assert.Contains(t, get("group", cat.ID), ".whole{}")
	assert.Contains(t, get("resource", rc.ID), "RES-GUIDE")
	assert.Contains(t, get("note", nt.ID), "NOTE-GUIDE")
	assert.Empty(t, get("group", none.ID))
	assert.Empty(t, get("group", 99999))
	assert.Empty(t, get("tag", cat.ID))
	assert.Empty(t, get("group", "x"))
	assert.Empty(t, get("group", 0))
}

// A guide may hold a query, which reads only what the person filling in the
// form may see.
func TestFormGuide_QueriesStayInTheReadersScope(t *testing.T) {
	tc := setupAuthEnv(t)
	inside := &models.Group{Name: "INSIDE-ROOT"}
	require.NoError(t, tc.DB.Create(inside).Error)
	require.NoError(t, tc.DB.Create(&models.Group{Name: "INSIDE-CHILD", OwnerId: &inside.ID}).Error)
	require.NoError(t, tc.DB.Create(&models.Group{Name: "OUTSIDE"}).Error)
	cat := &models.Category{Name: "Books", CustomFormGuide: `LIST [mrql query="type = group"][property path="Name"];[/mrql]`}
	require.NoError(t, tc.DB.Create(cat).Error)
	bearer := scopedRoleBearer(t, tc, models.RoleUser, inside.ID, "guide_user")
	for _, path := range []string{fmt.Sprintf("/formGuide?type=group&id=%d", cat.ID), fmt.Sprintf("/group/new?categoryId=%d", cat.ID)} {
		res := doReq(tc, http.MethodGet, path, map[string]string{"Accept": "text/html", "Authorization": bearer}, nil, nil)
		require.Equal(t, http.StatusOK, res.Code, path)
		assert.Contains(t, res.Body.String(), "INSIDE-CHILD;", path)
		assert.NotContains(t, res.Body.String(), "OUTSIDE;", path)
	}
	res := doReq(tc, http.MethodGet, fmt.Sprintf("/formGuide?type=group&id=%d", cat.ID), map[string]string{"Accept": "text/html"}, nil, nil)
	assert.NotContains(t, res.Body.String(), "LIST ", "an anonymous reader gets no guide")
}

// Choosing a type must not read its members: a type can have a million notes.
func TestFormGuide_LoadsNoMembers(t *testing.T) {
	tc := SetupTestEnv(t)
	nt := &models.NoteType{Name: "Many", CustomFormGuide: "x"}
	require.NoError(t, tc.DB.Create(nt).Error)
	require.NoError(t, tc.DB.Create(&models.Note{Name: "MEMBER-NOTE", NoteTypeId: &nt.ID}).Error)
	res := doReq(tc, http.MethodGet, fmt.Sprintf("/formGuide?type=note&id=%d", nt.ID), map[string]string{"Accept": "application/json"}, nil, nil)
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), "Many", "the JSON form shows what was loaded")
	assert.NotContains(t, res.Body.String(), "MEMBER-NOTE")
}
