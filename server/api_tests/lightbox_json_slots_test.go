package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mahresources/models"
)

// The lightbox fetches /resource.json for the image on screen and, with a panel
// open, for the next five too. Rendering every Custom* slot there ran the
// category's DetailFooter, Header and Summary queries on each keypress although
// the lightbox shows only CustomLightbox (or CustomSidebar when that is empty).
// slots=lightbox renders just what the lightbox shows.

func getResourceJSON(t *testing.T, tc *TestContext, url string) map[string]any {
	t.Helper()
	rr := doReq(tc, http.MethodGet, url, map[string]string{"Accept": "application/json"}, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", url, rr.Code, rr.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func resourceCategoryOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	res, _ := body["resource"].(map[string]any)
	rc, _ := res["resourceCategory"].(map[string]any)
	if rc == nil {
		t.Fatalf("no resource.resourceCategory in %v", body)
	}
	return rc
}

func TestResourceJSON_LightboxSlotsRenderOnlyWhatTheLightboxShows(t *testing.T) {
	tc := SetupTestEnv(t)
	rc := &models.ResourceCategory{
		Name:               "lightbox-slots",
		CustomLightbox:     `<p>lb [property path="Name"]</p>[lazy]<i>lazy-lb-marker</i>[/lazy]`,
		CustomSidebar:      `<p>sidebar [property path="Name"]</p>`,
		CustomDetailFooter: `<p>footer [property path="Name"]</p>`,
		CustomHeader:       `<p>header [property path="Name"]</p>`,
		CustomSummary:      `<p>summary [property path="Name"]</p>`,
		CustomCSS:          `.lb-slot-css { color: red; }`,

		CustomDetailTitle:       `[autorefresh]detail [property path="Name"][/autorefresh]`,
		CustomDetailDescription: `detail description [property path="Name"]`,
		CustomCardTitle:         `card [property path="Name"]`,
		CustomCardDescription:   `card description [property path="Name"]`,
		CustomDetailPreview:     `detail preview [property path="Name"]`,
		CustomCardPreview:       `card preview [property path="Name"]`,
	}
	mkSim(t, tc, rc)
	r := &models.Resource{Name: "lbslot-res", ResourceCategoryId: rc.ID, Hash: "h-lbslot", Location: "lbslot.jpg"}
	mkSim(t, tc, r)

	// Without the parameter every slot renders, [lazy] inline, as before.
	full := resourceCategoryOf(t, getResourceJSON(t, tc, fmt.Sprintf("/resource.json?id=%d", r.ID)))
	if got := full["CustomDetailFooter"]; got != "<p>footer lbslot-res</p>" {
		t.Errorf("default response CustomDetailFooter = %q", got)
	}
	if got, _ := full["CustomLightbox"].(string); !strings.Contains(got, "lazy-lb-marker") {
		t.Errorf("default response renders [lazy] inline: %q", got)
	}

	body := getResourceJSON(t, tc, fmt.Sprintf("/resource.json?id=%d&slots=lightbox", r.ID))
	lb := resourceCategoryOf(t, body)
	got, _ := lb["CustomLightbox"].(string)
	if !strings.Contains(got, "<p>lb lbslot-res</p>") {
		t.Errorf("CustomLightbox not expanded: %q", got)
	}
	// [lazy] defers as it does on the display page: the lightbox panel hydrates
	// <lazy-shortcode> through the same custom element.
	if !strings.Contains(got, "<lazy-shortcode") || strings.Contains(got, "lazy-lb-marker") {
		t.Errorf("[lazy] in the lightbox slot should defer: %q", got)
	}
	for _, slot := range []string{"CustomDetailTitle", "CustomDetailDescription", "CustomCardTitle", "CustomCardDescription", "CustomDetailPreview", "CustomCardPreview"} {
		if got, _ := full[slot].(string); !strings.Contains(got, "lbslot-res") {
			t.Errorf("%s not expanded: %q", slot, got)
		}
		if v := lb[slot]; v != "" {
			t.Errorf("%s should be empty for slots=lightbox, got %q", slot, v)
		}
	}
	for _, slot := range []string{"CustomSidebar", "CustomDetailFooter", "CustomHeader", "CustomSummary"} {
		if v := lb[slot]; v != "" {
			t.Errorf("%s should be empty for slots=lightbox, got %q", slot, v)
		}
	}
	if css, _ := lb["CustomCSS"].(string); !strings.Contains(css, ".lb-slot-css") {
		t.Errorf("CustomCSS missing: %q", css)
	}
	// The response carries the resource once: mainEntity duplicated it.
	for _, key := range []string{"mainEntity", "seriesSiblings"} {
		if _, ok := body[key]; ok {
			t.Errorf("slots=lightbox should not send %s", key)
		}
	}
	if _, ok := body["versions"]; !ok {
		t.Errorf("slots=lightbox must keep versions, which the version panel reads")
	}

	// Consumers of the expanded JSON also need fallback when markup would
	// insert another control into a link.
	if err := tc.DB.Model(rc).Update("custom_card_title", `<a href="/">Nested</a>`).Error; err != nil {
		t.Fatal(err)
	}
	full = resourceCategoryOf(t, getResourceJSON(t, tc, fmt.Sprintf("/resource.json?id=%d", r.ID)))
	if got := full["CustomCardTitle"]; got != "" {
		t.Errorf("invalid replacement title should be empty, got %q", got)
	}

	// With no CustomLightbox, or one that renders nothing, the sidebar is what
	// the lightbox shows: the panel tests the rendered value.
	for _, lightbox := range []string{"", `[conditional field="Name" eq="never-this-name"]<b>x</b>[/conditional]`} {
		if err := tc.DB.Model(rc).Update("custom_lightbox", lightbox).Error; err != nil {
			t.Fatal(err)
		}
		lb = resourceCategoryOf(t, getResourceJSON(t, tc, fmt.Sprintf("/resource.json?id=%d&slots=lightbox", r.ID)))
		if got := lb["CustomLightbox"]; got != "" {
			t.Errorf("fixture: CustomLightbox %q should render empty, got %q", lightbox, got)
		}
		if got := lb["CustomSidebar"]; got != "<p>sidebar lbslot-res</p>" {
			t.Errorf("CustomLightbox %q: CustomSidebar fallback = %q (CustomLightbox %q)", lightbox, got, lb["CustomLightbox"])
		}
	}
	if v := lb["CustomDetailFooter"]; v != "" {
		t.Errorf("CustomDetailFooter should be empty, got %q", v)
	}
}

// The lightbox shows a guest the custom slots without edit controls, as the
// page does.
func TestLightboxSlotsAreReadOnlyForGuests(t *testing.T) {
	tc := setupAuthEnv(t)
	root := &models.Group{Name: "lb-guest-root"}
	mkSim(t, tc, root)
	const slot = `[meta path="due" editable="true"]`
	rc := &models.ResourceCategory{Name: "lb-guest", CustomLightbox: slot, CustomSidebar: slot}
	mkSim(t, tc, rc)
	r := &models.Resource{Name: "lb-guest-res", ResourceCategoryId: rc.ID, OwnerId: &root.ID, Hash: "h-lbguest", Location: "lbguest.jpg"}
	mkSim(t, tc, r)
	guest := &models.User{Username: "lb-guest", Role: models.RoleGuest, ScopeGroupId: &root.ID}
	mkSim(t, tc, guest)
	raw, _, err := tc.AppCtx.CreateApiToken(guest.ID, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	for bearer, editable := range map[string]bool{"Bearer " + raw: false, roleBearer(t, tc, models.RoleAdmin): true} {
		for path, field := range map[string]string{"&slots=lightbox": "CustomLightbox", "": "CustomSidebar"} {
			rr := doReq(tc, http.MethodGet, fmt.Sprintf("/resource.json?id=%d%s", r.ID, path), map[string]string{"Authorization": bearer}, nil, nil)
			if rr.Code != http.StatusOK {
				t.Fatalf("%d %s", rr.Code, rr.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			got, _ := resourceCategoryOf(t, body)[field].(string)
			if !strings.Contains(got, "<meta-shortcode") || strings.Contains(got, `data-editable="true"`) != editable {
				t.Errorf("%s for editable %t: %s", field, editable, got)
			}
		}
	}
}
