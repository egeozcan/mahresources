package api_tests

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
	"mahresources/models/types"
)

func (tc *TestContext) slotPage(t *testing.T, url string) string {
	t.Helper()
	rr := tc.requestWithAccept(http.MethodGet, url, "text/html", "")
	require.Equal(t, http.StatusOK, rr.Code, "%s: %s", url, rr.Body.String())
	return entityJSON.ReplaceAllString(rr.Body.String(), "")
}

// entityJSON matches the serialized entities a page carries in x-data and
// data-entity. They hold every slot's source text, so a marker has to be looked
// for outside them.
var entityJSON = regexp.MustCompile(`x-data="\{ entity: \{[^"]*"|data-entity='[^']*'`)

// inOrder asserts that every marker is on the page exactly once, in this order.
func inOrder(t *testing.T, page string, markers ...string) {
	t.Helper()
	last := -1
	for _, m := range markers {
		require.Equal(t, 1, strings.Count(page, m), "count of %q", m)
		at := strings.Index(page, m)
		require.Greater(t, at, last, "%q is out of order", m)
		last = at
	}
}

const slotName = `[property path="Name"]`

func TestDetailSlotsRenderInPlace(t *testing.T) {
	tc := SetupTestEnv(t)
	mark := func(slot string) string { return `<p>` + slot + `:` + slotName + `</p>` }

	category := models.Category{Name: "Detail slots", CustomDetailBody: mark("body"), CustomRelatedEntities: mark("related"),
		CustomSidebarFooter: mark("sidefoot"), CustomDetailFooter: mark("footer"), CustomDetailBodyCSS: ".body-css{}"}
	mkSim(t, tc, &category)
	group := models.Group{Name: "G1", CategoryId: &category.ID}
	mkSim(t, tc, &group)
	noteType := models.NoteType{Name: "Detail slots", CustomDetailBody: mark("body"), CustomRelatedEntities: mark("related"),
		CustomSidebarFooter: mark("sidefoot"), CustomDetailFooter: mark("footer")}
	mkSim(t, tc, &noteType)
	note := models.Note{Name: "N1", Description: "note-description", NoteTypeId: &noteType.ID}
	mkSim(t, tc, &note)
	resourceCategory := models.ResourceCategory{Name: "Detail slots", CustomDetailBody: mark("body"), CustomRelatedEntities: mark("related"),
		CustomSidebarFooter: mark("sidefoot"), CustomDetailFooter: mark("footer")}
	mkSim(t, tc, &resourceCategory)
	resource := models.Resource{Name: "R1", ResourceCategoryId: resourceCategory.ID, Hash: "h-slot", Location: "slot.txt"}
	mkSim(t, tc, &resource)

	page := tc.slotPage(t, fmt.Sprintf("/group?id=%d", group.ID))
	inOrder(t, page, "<p>body:G1</p>", "<summary>Own Entities</summary>", "<summary>Related Entities</summary>", "<p>related:G1</p>", "<p>footer:G1</p>")
	inOrder(t, page, "GUID: ", "<p>sidefoot:G1</p>")
	require.NotContains(t, page, "Related Groups", "the slot replaces the built-in panels")
	require.Contains(t, page, ".body-css{}")

	page = tc.slotPage(t, fmt.Sprintf("/note?id=%d", note.ID))
	inOrder(t, page, "<p>body:N1</p>", "<p>related:N1</p>", "<p>footer:N1</p>")
	inOrder(t, page, "GUID: ", "<p>sidefoot:N1</p>")
	require.Greater(t, strings.Index(page, "<p>body:N1</p>"), strings.Index(page, "note-description"))
	require.NotContains(t, page, "No groups found")
	require.NotContains(t, page, "No resources found")

	page = tc.slotPage(t, fmt.Sprintf("/note/text?id=%d", note.ID))
	inOrder(t, page, "<p>body:N1</p>", "<p>footer:N1</p>")
	require.Equal(t, 1, strings.Count(page, "<p>sidefoot:N1</p>"))
	require.NotContains(t, page, "related:")

	page = tc.slotPage(t, fmt.Sprintf("/resource?id=%d", resource.ID))
	inOrder(t, page, "<p>body:R1</p>", `aria-label="Resource metadata"`, "<p>related:R1</p>", "<p>footer:R1</p>")
	inOrder(t, page, "GUID: ", "<p>sidefoot:R1</p>")
	require.NotContains(t, page, "No notes found")
	require.NotContains(t, page, "No groups found")
}

// Section visibility decides whether a panel shows; the slot only replaces what
// is in it.
func TestRelatedEntitiesSlotFollowsSectionVisibility(t *testing.T) {
	tc := SetupTestEnv(t)
	groupPage := func(config string) string {
		category := models.Category{Name: "related " + config, CustomRelatedEntities: "<p>related</p>", SectionConfig: types.JSON(config)}
		mkSim(t, tc, &category)
		owner := models.Group{Name: "owner", CategoryId: &category.ID}
		mkSim(t, tc, &owner)
		mkSim(t, tc, &models.Group{Name: "child", OwnerId: &owner.ID})
		return tc.slotPage(t, fmt.Sprintf("/group?id=%d", owner.ID))
	}
	details := regexp.MustCompile(`<details class="detail-collapsible mb-6" (\w*)>\s*<summary>Related Entities</summary>`)
	require.NotContains(t, groupPage(`{"relatedEntities":{"state":"off"}}`), "<p>related</p>")
	for config, want := range map[string]string{
		`{}`:                                   "open",
		`{"relatedEntities":{"state":"open"}}`: "open",
		`{"relatedEntities":{"state":"collapsed"}}`:                        "",
		`{"relatedEntities":{"relatedGroups":false,"relatedNotes":false}}`: "open",
	} {
		page := groupPage(config)
		require.Equal(t, 1, strings.Count(page, "<p>related</p>"), config)
		m := details.FindStringSubmatch(page)
		require.NotNil(t, m, config)
		require.Equal(t, want, m[1], config)
	}

	for config, want := range map[string]int{
		`{}`:                                 1,
		`{"groups":false}`:                   1,
		`{"resources":false}`:                1,
		`{"groups":false,"resources":false}`: 0,
	} {
		noteType := models.NoteType{Name: "related " + config, CustomRelatedEntities: "<p>related</p>", SectionConfig: types.JSON(config)}
		mkSim(t, tc, &noteType)
		note := models.Note{Name: "n", NoteTypeId: &noteType.ID}
		mkSim(t, tc, &note)
		page := tc.slotPage(t, fmt.Sprintf("/note?id=%d", note.ID))
		require.Equal(t, want, strings.Count(page, "<p>related</p>"), config)
		require.NotContains(t, page, "No groups found", config)
	}
	for config, want := range map[string]int{
		`{}`:                             1,
		`{"notes":false}`:                1,
		`{"notes":false,"groups":false}`: 0,
	} {
		category := models.ResourceCategory{Name: "related " + config, CustomRelatedEntities: "<p>related</p>", SectionConfig: types.JSON(config)}
		mkSim(t, tc, &category)
		resource := models.Resource{Name: "r", ResourceCategoryId: category.ID, Hash: config, Location: config}
		mkSim(t, tc, &resource)
		page := tc.slotPage(t, fmt.Sprintf("/resource?id=%d", resource.ID))
		require.Equal(t, want, strings.Count(page, "<p>related</p>"), config)
		require.NotContains(t, page, "No notes found", config)
	}
}

// A slot that is unset, or holds only spaces, adds no element and leaves the
// built-in content alone; an entity without a carrier has no slots at all.
func TestUnsetSlotsLeaveThePageAlone(t *testing.T) {
	tc := SetupTestEnv(t)
	blank := models.Category{Name: "blank", CustomDetailBody: " \n ", CustomRelatedEntities: "\t", CustomSidebarFooter: " ", CustomCardFooter: "  ", CustomListEmpty: " "}
	mkSim(t, tc, &blank)
	a, b := models.Group{Name: "blank-a", CategoryId: &blank.ID}, models.Group{Name: "blank-b"}
	mkSim(t, tc, &a)
	mkSim(t, tc, &b)
	note := models.Note{Name: "blank-n"}
	mkSim(t, tc, &note)
	for _, url := range []string{
		fmt.Sprintf("/group?id=%d", a.ID), fmt.Sprintf("/group?id=%d", b.ID), fmt.Sprintf("/note?id=%d", note.ID),
		fmt.Sprintf("/note/text?id=%d", note.ID), "/groups", "/notes", "/groups/text", fmt.Sprintf("/groups?categories=%d&Name=nothing", blank.ID),
	} {
		page := tc.slotPage(t, url)
		for _, class := range []string{"custom-detail-body", "custom-related-entities", "custom-sidebar-footer", "custom-card-footer", "custom-list-empty"} {
			require.NotContains(t, page, class, url)
		}
	}
	require.Contains(t, tc.slotPage(t, fmt.Sprintf("/group?id=%d", a.ID)), "Related Groups")
	require.Contains(t, tc.slotPage(t, fmt.Sprintf("/groups?categories=%d&Name=nothing", blank.ID)), "No groups match these filters.")
}

func TestCardFooterSlotRendersOnEveryCard(t *testing.T) {
	tc := SetupTestEnv(t)
	category := models.Category{Name: "card foot", CustomCardFooter: `<p>gfoot:` + slotName + `</p>`, CustomCardFooterCSS: ".gfoot-css{}"}
	mkSim(t, tc, &category)
	noteType := models.NoteType{Name: "card foot", CustomCardFooter: `<p>nfoot:` + slotName + `</p>`}
	mkSim(t, tc, &noteType)
	resourceCategory := models.ResourceCategory{Name: "card foot", CustomCardFooter: `<p>rfoot:` + slotName + `</p>`}
	mkSim(t, tc, &resourceCategory)
	tag := models.Tag{Name: "card-foot-tag"}
	mkSim(t, tc, &tag)
	owner := models.Group{Name: "O", CategoryId: &category.ID, Tags: []*models.Tag{&tag}}
	mkSim(t, tc, &owner)
	mkSim(t, tc, &models.Note{Name: "N", NoteTypeId: &noteType.ID, OwnerId: &owner.ID, Tags: []*models.Tag{&tag}})
	mkSim(t, tc, &models.Resource{Name: "R", ResourceCategoryId: resourceCategory.ID, OwnerId: &owner.ID, Hash: "hf", Location: "f", Tags: []*models.Tag{&tag}})

	for url, marker := range map[string]string{
		"/groups": "<p>gfoot:O</p>", "/groups/text": "<p>gfoot:O</p>", "/notes": "<p>nfoot:N</p>",
		"/resources": "<p>rfoot:R</p>", "/resources/simple": "<p>rfoot:R</p>",
	} {
		page := tc.slotPage(t, url)
		require.Equal(t, 1, strings.Count(page, marker), url)
		card := page[strings.Index(page, `<article class="card`):]
		card = card[:strings.Index(card, "</article>")]
		require.Contains(t, card, marker, url)
		require.Greater(t, strings.Index(card, marker), strings.Index(card, "card-tags"), url)
	}
	require.Contains(t, tc.slotPage(t, "/groups"), ".gfoot-css{}")
	page := tc.slotPage(t, fmt.Sprintf("/group?id=%d", owner.ID))
	require.Contains(t, page, "<p>nfoot:N</p>")
	require.Contains(t, page, "<p>rfoot:R</p>")
	require.NotContains(t, page, "<p>gfoot:", "the group's own page is not a card")
}

func TestListEmptySlot(t *testing.T) {
	tc := SetupTestEnv(t)
	category := models.Category{Name: "Shelves", CustomListEmpty: `<p>No ` + slotName + ` yet</p>[lazy]<i>eager</i>[/lazy]`, CustomListEmptyCSS: ".empty-css{}"}
	mkSim(t, tc, &category)
	silent := models.Category{Name: "Silent", CustomListEmpty: `<!-- nothing --><style>.x{}</style>`}
	mkSim(t, tc, &silent)
	noteType := models.NoteType{Name: "Minutes", CustomListEmpty: `<p>No ` + slotName + `</p>`}
	mkSim(t, tc, &noteType)
	rc := models.ResourceCategory{Name: "Scans", CustomListEmpty: `<p>No ` + slotName + `</p>`, CustomListEmptyCSS: ".scan-css{}"}
	mkSim(t, tc, &rc)

	page := tc.slotPage(t, fmt.Sprintf("/groups?categories=%d", category.ID))
	inOrder(t, page, "<p>No Shelves yet</p>", "<i>eager</i>", "Clear filters")
	require.NotContains(t, page, "No groups match these filters")
	require.Contains(t, page, ".empty-css{}", "an empty list has no card to bring the CSS")

	for url, marker := range map[string]string{
		fmt.Sprintf("/groups/text?categories=%d", category.ID):         "<p>No Shelves yet</p>",
		fmt.Sprintf("/notes?NoteTypeIds=%d", noteType.ID):              "<p>No Minutes</p>",
		fmt.Sprintf("/resources?ResourceCategoryId=%d", rc.ID):         "<p>No Scans</p>",
		fmt.Sprintf("/resources/simple?ResourceCategoryId=%d", rc.ID):  "<p>No Scans</p>",
		fmt.Sprintf("/resources/details?ResourceCategoryId=%d", rc.ID): "<p>No Scans</p>",
	} {
		page := tc.slotPage(t, url)
		require.Equal(t, 1, strings.Count(page, marker), url)
		require.Contains(t, page, "Clear filters", url)
	}
	// Output that shows nothing, two carriers and no carrier keep the sentence.
	for _, url := range []string{
		fmt.Sprintf("/groups?categories=%d", silent.ID),
		fmt.Sprintf("/groups?categories=%d&categories=%d", category.ID, silent.ID),
		"/groups?Name=nothing-has-this-name",
	} {
		page := tc.slotPage(t, url)
		require.Contains(t, page, "No groups match these filters.", url)
		require.NotContains(t, page, "custom-list-empty", url)
	}
}

func TestCellHeaderSlot(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, c := range []struct{ cell, header, want string }{
		{"<i>c</i>", "", `<th scope="col">Custom</th>`},
		{"<i>c</i>", `<b>` + slotName + ` rating</b>`, `<b>%s rating</b></th>`},
		{"<i>c</i>", `<button>sort</button>`, `<th scope="col">Custom</th>`},
		{"", `<b>unused</b>`, ""},
	} {
		rc := models.ResourceCategory{Name: "cells " + c.cell + c.header, CustomCell: c.cell, CustomCellHeader: c.header, CustomCellHeaderCSS: ".cellhead-css{}"}
		mkSim(t, tc, &rc)
		page := tc.slotPage(t, fmt.Sprintf("/resources/details?ResourceCategoryId=%d", rc.ID))
		table := page[strings.Index(page, "<table"):strings.Index(page, "</thead>")]
		switch {
		case c.want == "":
			require.NotContains(t, table, "unused")
			require.NotContains(t, table, ">Custom<")
		case strings.Contains(c.want, "%s"):
			require.Contains(t, table, "rating</b></th>")
			require.Contains(t, page, ".cellhead-css{}")
		default:
			require.Contains(t, table, c.want)
		}
	}
}

func TestDetailJSONExpandsEntitySlotsOnly(t *testing.T) {
	tc := SetupTestEnv(t)
	entitySlots := []string{"CustomDetailBody", "CustomRelatedEntities", "CustomSidebarFooter", "CustomCardFooter", "CustomCalendarEntry"}
	raw := "<p>" + slotName + "</p>"
	rc := models.ResourceCategory{Name: "json", CustomDetailBody: raw, CustomRelatedEntities: raw, CustomSidebarFooter: raw, CustomCardFooter: raw, CustomCalendarEntry: raw, CustomListEmpty: raw, CustomFormGuide: raw, CustomCellHeader: raw}
	mkSim(t, tc, &rc)
	r := models.Resource{Name: "jr", ResourceCategoryId: rc.ID, Hash: "hj", Location: "j"}
	mkSim(t, tc, &r)
	full := resourceCategoryOf(t, getResourceJSON(t, tc, fmt.Sprintf("/resource.json?id=%d", r.ID)))
	lightbox := resourceCategoryOf(t, getResourceJSON(t, tc, fmt.Sprintf("/resource.json?id=%d&slots=lightbox", r.ID)))
	for _, slot := range entitySlots {
		require.Equal(t, "<p>jr</p>", full[slot], slot)
		require.Equal(t, "", lightbox[slot], slot)
	}
	for _, slot := range []string{"CustomListEmpty", "CustomFormGuide", "CustomCellHeader"} {
		require.Equal(t, raw, full[slot], slot)
	}

	category := models.Category{Name: "json", CustomDetailBody: raw, CustomRelatedEntities: raw, CustomSidebarFooter: raw, CustomCardFooter: raw, CustomCalendarEntry: raw}
	mkSim(t, tc, &category)
	g := models.Group{Name: "jg", CategoryId: &category.ID}
	mkSim(t, tc, &g)
	noteType := models.NoteType{Name: "json", CustomDetailBody: raw, CustomRelatedEntities: raw, CustomSidebarFooter: raw, CustomCardFooter: raw, CustomCalendarEntry: raw, CustomShareHeader: raw}
	mkSim(t, tc, &noteType)
	n := models.Note{Name: "jn", NoteTypeId: &noteType.ID}
	mkSim(t, tc, &n)
	groupBody := getResourceJSON(t, tc, fmt.Sprintf("/group.json?id=%d", g.ID))
	noteBody := getResourceJSON(t, tc, fmt.Sprintf("/note.json?id=%d", n.ID))
	groupCategory := groupBody["group"].(map[string]any)["Category"].(map[string]any)
	noteCarrier := noteBody["note"].(map[string]any)["NoteType"].(map[string]any)
	for _, slot := range entitySlots {
		require.Equal(t, "<p>jg</p>", groupCategory[slot], slot)
		require.Equal(t, "<p>jn</p>", noteCarrier[slot], slot)
	}
	require.Equal(t, raw, noteCarrier["CustomShareHeader"])
}
