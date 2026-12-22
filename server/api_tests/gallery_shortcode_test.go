package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahresources/application_context"
	"mahresources/deferredtoken"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/server/api_handlers"
)

// [gallery] shows an image only when the viewer may see it, on every surface
// that renders it. Each negative assertion has a positive control: the inside
// image for the confined viewer, and the outside one for an admin.

const (
	galleryUnavailable = "<!-- mr:gallery unavailable in this context -->"
	galSecret          = "gal-secret-outside"
)

type galleryFixture struct {
	cat             *models.Category
	rc              *models.ResourceCategory
	noteType        *models.NoteType
	root, outside   *models.Group
	inside, foreign *models.Resource
	note            *models.Note
}

// buildGalleryFixture links the scope root and a note of its to an image
// inside the subtree and to one outside it, whose name appears nowhere else
// on the pages: the built-in panels are off.
func buildGalleryFixture(t *testing.T, tc *TestContext, sidebar string) galleryFixture {
	t.Helper()
	groupSections := types.JSON(`{"ownEntities":{"state":"off"},"relatedEntities":{"state":"off"},"relations":{"state":"off"}}`)
	f := galleryFixture{
		cat:      &models.Category{Name: "Gal Cat", CustomSidebar: sidebar, SectionConfig: groupSections},
		rc:       &models.ResourceCategory{Name: "Gal Photos"},
		noteType: &models.NoteType{Name: "Gal Notes", CustomSidebar: sidebar, SectionConfig: types.JSON(`{"resources":false}`)},
	}
	mkSim(t, tc, f.cat)
	mkSim(t, tc, f.rc)
	mkSim(t, tc, f.noteType)
	f.root = &models.Group{Name: "gal-root", CategoryId: &f.cat.ID}
	mkSim(t, tc, f.root)
	f.outside = &models.Group{Name: "gal-outside"}
	mkSim(t, tc, f.outside)
	image := func(name string, owner *models.Group) *models.Resource {
		r := &models.Resource{Name: name, ContentType: "image/png", Hash: "h-" + name, Location: name, OwnerId: &owner.ID, ResourceCategoryId: f.rc.ID}
		mkSim(t, tc, r)
		return r
	}
	f.inside = image("gal-inside", f.root)
	f.foreign = image(galSecret, f.outside)
	f.note = &models.Note{Name: "gal-note", OwnerId: &f.root.ID, NoteTypeId: &f.noteType.ID}
	mkSim(t, tc, f.note)
	if err := tc.DB.Model(f.root).Association("RelatedResources").Append(f.inside, f.foreign); err != nil {
		t.Fatal(err)
	}
	if err := tc.DB.Model(f.note).Association("Resources").Append(f.inside, f.foreign); err != nil {
		t.Fatal(err)
	}
	return f
}

// galleryBlock cuts the first rendered gallery (or "") out of a page.
func galleryBlock(page string) string {
	start := strings.Index(page, `<div class="gallery-shortcode`)
	if start < 0 {
		return ""
	}
	end := strings.Index(page[start:], "</div>")
	return page[start : start+end+len("</div>")]
}

func (f galleryFixture) check(t *testing.T, where, guest, admin string) {
	t.Helper()
	tile := fmt.Sprintf("/v1/resource/preview?id=%d&amp;", f.inside.ID)
	if block := galleryBlock(guest); strings.Count(block, "<img ") != 1 || !strings.Contains(block, tile) {
		t.Errorf("%s: the confined viewer's gallery should be the inside image once: %q", where, block)
	}
	if strings.Contains(guest, galSecret) {
		t.Errorf("%s: the confined viewer's response names the outside image", where)
	}
	if block := galleryBlock(admin); strings.Count(block, "<img ") != 2 || !strings.Contains(block, galSecret) {
		t.Errorf("%s: control: the admin's gallery should have both images: %q", where, block)
	}
}

func TestGalleryShortcode_PagesAreScoped(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildGalleryFixture(t, tc, "[gallery]")
	guest := scopedRoleBearer(t, tc, models.RoleGuest, f.root.ID, "gal-guest")
	admin := roleBearer(t, tc, models.RoleAdmin)
	path := fmt.Sprintf("/group?id=%d", f.root.ID)
	f.check(t, path, getHTML(t, tc, guest, path), getHTML(t, tc, admin, path))

	// The body of a [lazy], rendered on demand.
	for typ, id := range map[string]uint{"group": f.root.ID, "note": f.note.ID} {
		f.check(t, "deferred "+typ, deferredHTML(t, tc, guest, typ, id, "[gallery]"), deferredHTML(t, tc, admin, typ, id, "[gallery]"))
		// With query= the default scope is the group and what is below it.
		out := deferredHTML(t, tc, admin, typ, id, `[gallery query="type = resource"]`)
		if strings.Count(galleryBlock(out), "<img ") != 1 || strings.Contains(out, galSecret) {
			t.Errorf("%s: a query gallery defaults to the owner's subtree: %s", typ, out)
		}
		all := `[gallery query='name ~ "gal-*"' scope="global"]`
		f.check(t, "query on "+typ, deferredHTML(t, tc, guest, typ, id, all), deferredHTML(t, tc, admin, typ, id, all))
	}
	preview := func(bearer string) string {
		return previewHTML(t, previewDescription(tc, bearer, "group", f.root.ID, "[gallery]"))
	}
	// Guests do not edit descriptions, so a confined user stands in here.
	user := scopedRoleBearer(t, tc, models.RoleUser, f.root.ID, "gal-user")
	f.check(t, "description preview", preview(user), preview(admin))
}

// A note page lists its resources by itself, so only the slot is compared.
func TestGalleryShortcode_NotePageIsScoped(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildGalleryFixture(t, tc, "[gallery]")
	guest := scopedRoleBearer(t, tc, models.RoleGuest, f.root.ID, "gal-guest")
	admin := roleBearer(t, tc, models.RoleAdmin)
	path := fmt.Sprintf("/note?id=%d", f.note.ID)
	f.check(t, path, galleryBlock(getHTML(t, tc, guest, path)), galleryBlock(getHTML(t, tc, admin, path)))
}

// The MRQL render API has no ORM scope: a confined viewer gets the comment for
// the entity's own images, and the scoped executor's answer for a query.
func TestGalleryShortcode_MRQLResultCards(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildGalleryFixture(t, tc, "")
	guest := scopedRoleBearer(t, tc, models.RoleGuest, f.root.ID, "gal-guest")
	admin := roleBearer(t, tc, models.RoleAdmin)
	setCard := func(tpl string) {
		t.Helper()
		if err := tc.DB.Model(f.cat).Updates(map[string]any{"custom_mrql_result": tpl, "custom_summary": tpl}).Error; err != nil {
			t.Fatal(err)
		}
	}
	run := func(bearer, mode string) string {
		body, _ := json.Marshal(map[string]any{"query": `type = group AND name = "gal-root"`})
		rr := doReq(tc, http.MethodPost, "/v1/mrql?render="+mode,
			map[string]string{"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer}, nil, bytes.NewReader(body))
		if rr.Code != http.StatusOK {
			t.Fatalf("mrql: %d %s", rr.Code, rr.Body.String())
		}
		var resp struct{ Groups []models.Group }
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || len(resp.Groups) != 1 {
			t.Fatalf("expected one group: %v, %s", err, rr.Body.String())
		}
		return resp.Groups[0].RenderedHTML
	}
	setCard("<b>[gallery]</b>")
	if out := run(guest, "1"); !strings.Contains(out, galleryUnavailable) || galleryBlock(out) != "" {
		t.Errorf("render=1 as the confined user: %s", out)
	}
	if out := run(admin, "1"); strings.Count(galleryBlock(out), "<img ") != 2 {
		t.Errorf("control: render=1 as admin: %s", out)
	}
	f.check(t, "render=list", run(guest, "list"), run(admin, "list"))
	f.check(t, "/groups", getHTML(t, tc, guest, "/groups"), getHTML(t, tc, admin, "/groups"))
	setCard(`<b>[gallery query="type = resource" scope="global"]</b>`)
	f.check(t, "render=1 with query", run(guest, "1"), run(admin, "1"))
}

func TestGalleryShortcode_LightboxPanelGetsPlainLinks(t *testing.T) {
	tc := SetupTestEnv(t)
	f := buildGalleryFixture(t, tc, "")
	tpl := `[using rel="owner"][gallery][lazy][gallery limit="1"][/lazy][/using]`
	if err := tc.DB.Model(f.rc).Update("custom_lightbox", tpl).Error; err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Resource struct{ ResourceCategory models.ResourceCategory }
	}
	if err := json.Unmarshal([]byte(getResourceJSONRaw(t, tc, fmt.Sprintf("/resource.json?id=%d&slots=lightbox", f.inside.ID))), &resp); err != nil {
		t.Fatal(err)
	}
	panel := resp.Resource.ResourceCategory.CustomLightbox
	plain := func(where, block string) {
		t.Helper()
		if !strings.Contains(block, `<a class="gallery-shortcode__tile" href="/resource?id=`) || strings.Contains(block, "data-lightbox") {
			t.Errorf("%s should link to the resource pages: %q", where, block)
		}
	}
	plain("the panel", galleryBlock(panel))

	// The body of a [lazy] in the panel is fetched later and still knows.
	_, rest, ok := strings.Cut(panel, `data-token="`)
	if !ok {
		t.Fatalf("no deferred body in %s", panel)
	}
	token, _, _ := strings.Cut(rest, `"`)
	if _, _, _, rc, ok := deferredtoken.OpenWithContext(tc.AppCtx.DeferredSigningKey(), token); !ok || !rc.WithinLightbox {
		t.Fatalf("the token does not carry the lightbox flag: %+v", rc)
	}
	payload, _ := json.Marshal(map[string]any{"token": token})
	rr := doReq(tc, http.MethodPost, "/v1/shortcodes/deferred",
		map[string]string{"Accept": "application/json", "Content-Type": "application/json"}, nil, bytes.NewReader(payload))
	var body struct{ HTML string }
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	plain("the deferred body", galleryBlock(body.HTML))

	// The same slot asked for outside the lightbox keeps the lightbox tiles.
	if out := getResourceJSONRaw(t, tc, fmt.Sprintf("/resource.json?id=%d", f.inside.ID)); !strings.Contains(out, "data-lightbox-scope") {
		t.Error("control: other JSON consumers get tiles that open the lightbox")
	}
}

func getResourceJSONRaw(t *testing.T, tc *TestContext, path string) string {
	t.Helper()
	rr := doReq(tc, http.MethodGet, path, map[string]string{"Accept": "application/json"}, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, rr.Code, rr.Body.String())
	}
	return rr.Body.String()
}

func TestGalleryShortcode_OtherSurfaces(t *testing.T) {
	tc := SetupTestEnv(t)
	f := buildGalleryFixture(t, tc, "")
	set := func(model any, column, tpl string) {
		t.Helper()
		if err := tc.DB.Model(model).Update(column, tpl).Error; err != nil {
			t.Fatal(err)
		}
	}

	set(f.cat, "custom_entity_picker_result", `<i>[gallery]</i>`)
	w := httptest.NewRecorder()
	api_handlers.GetEntityPickerHandler(tc.AppCtx)(w, httptest.NewRequest("GET", "/v1/entity-picker?entity=group", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "gallery unavailable in this context") || strings.Contains(w.Body.String(), "gallery-shortcode") {
		t.Errorf("entity picker: %d %s", w.Code, w.Body.String())
	}

	set(f.cat, "custom_hover_card", `[gallery][using type="resource" id="`+fmt.Sprint(f.inside.ID)+`"][thumbnail][/using]`)
	card := getHTML(t, tc, "", fmt.Sprintf("/hovercard?type=group&id=%d", f.root.ID))
	if block := galleryBlock(card); strings.Count(block, "<img ") != 2 || strings.Contains(block, "<a ") {
		t.Errorf("hover card: %q", block)
	}
	if !strings.Contains(card, `<img class="mr-thumbnail" src="/v1/resource/preview?id=`+fmt.Sprint(f.inside.ID)) {
		t.Errorf("hover card lacks the thumbnail: %s", card)
	}

	// A list header is rendered for the category, which has no images.
	set(f.cat, "custom_list_header", `<b>[gallery]</b>`)
	list := fmt.Sprintf("/groups?categories=%d", f.cat.ID)
	if page := getHTML(t, tc, "", list); !strings.Contains(page, "[gallery] needs query= here") {
		t.Error("a list header without query= should say what is missing")
	}
	set(f.cat, "custom_list_header", `<b>[gallery query="type = resource"]</b>`)
	if block := galleryBlock(getHTML(t, tc, "", list)); strings.Count(block, "data-lightbox-item") != 2 {
		t.Errorf("list header gallery: %q", block)
	}
}

// The card preview slot takes static markup only, which [thumbnail] is.
func TestThumbnailShortcode_InAPreviewReplacement(t *testing.T) {
	tc := SetupTestEnv(t)
	f := buildGalleryFixture(t, tc, "")
	if err := tc.DB.Model(f.rc).Update("custom_card_preview", `<figure>[thumbnail height="300"]</figure>`).Error; err != nil {
		t.Fatal(err)
	}
	page := getHTML(t, tc, "", "/resources")
	if !strings.Contains(page, fmt.Sprintf(`<figure><img class="mr-thumbnail" src="/v1/resource/preview?id=%d&amp;height=300`, f.inside.ID)) {
		t.Error("the card preview slot did not take [thumbnail]")
	}
}

func TestGalleryShortcode_SharesThePageBudget(t *testing.T) {
	tc := setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) { c.MRQLPageQueryBudget = 1 })
	f := buildGalleryFixture(t, tc, `[gallery][gallery default="No photos"]`)
	page := getHTML(t, tc, "", fmt.Sprintf("/group?id=%d", f.root.ID))
	if strings.Count(page, `<div class="gallery-shortcode`) != 1 {
		t.Error("the first [gallery] should render, and only it")
	}
	if strings.Contains(page, "gallery-shortcode__empty") || !strings.Contains(page, "inline query budget exceeded (1 per page)") {
		t.Error("the second [gallery] should say the budget is spent, not that it is empty")
	}
}

func TestGalleryShortcode_PublicShareIsUnavailable(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildGalleryFixture(t, tc, "")
	if err := tc.DB.Model(f.noteType).Updates(map[string]any{
		"apply_templates_to_shares": true,
		"custom_header":             `<p>A [gallery] B [gallery query="type = resource"] C [thumbnail]</p>`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	page := renderShare(t, tc, f.note.ID)
	if !strings.Contains(page, "A "+galleryUnavailable+" B "+galleryUnavailable+" C <!-- mr:thumbnail unavailable in this context -->") {
		t.Errorf("share page: %s", page)
	}
}

// The AI template run tools mask user data in what a query returns; an own
// gallery would bypass that.
func TestGalleryShortcode_TemplateRunToolPreviewIsUnavailable(t *testing.T) {
	f := newToolFixture(t, nil, nil)
	out := f.call(t, "preview", map[string]any{"field": "CustomHeader", "content": `<i>[gallery]</i>`})
	if out.IsError {
		t.Fatal(out.Text)
	}
	html := decode(t, payload(t, out))["html"].(string)
	if !strings.Contains(html, galleryUnavailable) {
		t.Errorf("run-tool preview rendered [gallery]: %s", html)
	}
}
