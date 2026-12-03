package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/models"
	template_context_providers "mahresources/server/template_handlers/template_context_providers"
)

// A Version Comparison of three to six images (CONTEXT.md) lives on the same
// /resource/compare page as a pair, addressed by r1…r6 / v1…v6. These tests pin
// the multi-slot path: its URL grammar, the order it validates in, the JSON it
// hands out, and that a scoped reader gets nothing from a slot outside its subtree.

// newSlotImage creates a resource whose only version is an image, numbered 1.
func newSlotImage(t *testing.T, tc *TestContext, name string, ownerID *uint) *models.Resource {
	t.Helper()
	resource := &models.Resource{Name: name, ContentType: "image/png", OwnerId: ownerID, Location: "/fake/" + name}
	require.NoError(t, tc.DB.Create(resource).Error)
	addCompareVersion(t, tc, resource.ID, 1, "image/png", "")
	require.NoError(t, tc.DB.First(resource, resource.ID).Error)
	return resource
}

func compareCtx(tc *TestContext, target string) pongo2.Context {
	provider := template_context_providers.CompareContextProvider(tc.AppCtx)
	return provider(httptest.NewRequest("GET", target, nil))
}

func slotsOf(t *testing.T, ctx pongo2.Context) []template_context_providers.CompareSlot {
	t.Helper()
	slots, ok := ctx["slots"].([]template_context_providers.CompareSlot)
	require.True(t, ok, "slots missing; errorMessage=%v", ctx["errorMessage"])
	return slots
}

func TestCompareSlots_RendersThreeImagesInURLOrder(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Slot A", nil)
	b := newSlotImage(t, tc, "Slot B", nil)
	c := newSlotImage(t, tc, "Slot C", nil)

	ctx := compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&v1=1&r2=%d&v2=1&r3=%d&v3=1", c.ID, a.ID, b.ID))
	assert.Nil(t, ctx["errorMessage"])
	assert.Equal(t, true, ctx["multiCompare"])
	slots := slotsOf(t, ctx)
	require.Len(t, slots, 3)
	assert.Equal(t, []uint{c.ID, a.ID, b.ID}, []uint{slots[0].ResourceID, slots[1].ResourceID, slots[2].ResourceID})
	assert.Equal(t, []string{"Slot C", "Slot A", "Slot B"}, []string{slots[0].Label, slots[1].Label, slots[2].Label})
	assert.Equal(t, *c.CurrentVersionID, slots[0].VersionID, "the persisted version id, not the number")
	assert.Equal(t, "Image comparison: Slot C, Slot A and Slot B", ctx["pageTitle"])
	for _, key := range []string{"resource1", "resource2", "comparison", "query", "versions1", "versions2", "label1", "label2"} {
		_, present := ctx[key]
		assert.False(t, present, "pairwise key %q must stay unset on the multi-slot path", key)
	}
}

func TestCompareSlots_FillsMissingVersionsWithOneRedirect(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Fill A", nil)
	b := newSlotImage(t, tc, "Fill B", nil)
	c := newSlotImage(t, tc, "Fill C", nil)
	addCompareVersion(t, tc, c.ID, 2, "image/png", "newer")

	ctx := compareCtx(tc, fmt.Sprintf("/resource/compare.json?r1=%d&r2=%d&v2=1&r3=%d&from=x", a.ID, b.ID, c.ID))
	target, ok := ctx["_redirect"].(string)
	require.True(t, ok, "expected a redirect; errorMessage=%v", ctx["errorMessage"])
	assert.True(t, strings.HasPrefix(target, "/resource/compare.json?"), target)
	for _, want := range []string{"v1=1", "v2=1", "v3=2", "from=x", fmt.Sprintf("r3=%d", c.ID)} {
		assert.Contains(t, target, want)
	}
}

func TestCompareSlots_GrammarErrorsAre400(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Grammar A", nil)
	b := newSlotImage(t, tc, "Grammar B", nil)
	c := newSlotImage(t, tc, "Grammar C", nil)
	base := fmt.Sprintf("r1=%d&r2=%d", a.ID, b.ID)
	ids := []uint{a.ID, b.ID, c.ID, a.ID, b.ID, c.ID, a.ID}
	seven := ""
	for i, id := range ids {
		seven += fmt.Sprintf("&r%d=%d&v%d=1", i+1, id, i+1)
	}

	cases := map[string]struct{ query, wants string }{
		"gap":                {fmt.Sprintf("%s&r4=%d", base, c.ID), "r3"},
		"version without id": {fmt.Sprintf("%s&r3=%d&v4=1", base, c.ID), "r4"},
		"seven":              {seven[1:], "at most 6"},
		"repeated key":       {fmt.Sprintf("%s&r3=%d&r3=%d", base, c.ID, c.ID), "more than once"},
		"zero id":            {base + "&r3=0", "r3"},
		"negative id":        {base + "&r3=-1", "r3"},
		"empty id":           {base + "&r3=", "r3"},
		"undecodable id":     {base + "&r3=%ZZ", "r3"},
		"blank version":      {fmt.Sprintf("%s&r3=%d&v3=", base, c.ID), "v3"},
		"zero version":       {fmt.Sprintf("%s&r3=%d&v3=0", base, c.ID), "v3"},
		"negative version":   {fmt.Sprintf("%s&r3=%d&v3=-1", base, c.ID), "v3"},
		"overflow version":   {fmt.Sprintf("%s&r3=%d&v3=99999999999999999999", base, c.ID), "v3"},
		"slot zero":          {fmt.Sprintf("r0=%d&%s&r3=%d", a.ID, base, c.ID), "r0"},
		// The redirect and the pickers write v3, so v03 could never round-trip
		"leading zero version": {fmt.Sprintf("%s&r3=%d&v03=1", base, c.ID), "v03"},
		"leading zero id":      {fmt.Sprintf("%s&r03=%d", base, c.ID), "r03"},
	}
	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := compareCtx(tc, "/resource/compare?"+tt.query)
			assert.Equal(t, http.StatusBadRequest, ctx["_statusCode"], "errorMessage=%v", ctx["errorMessage"])
			msg, _ := ctx["errorMessage"].(string)
			assert.Contains(t, msg, tt.wants)
			_, redirects := ctx["_redirect"]
			assert.False(t, redirects)
		})
	}
}

// Through the router: HTML and .json carry the message, .body only the status
// (bodyOnly.tpl has no place for it, as for every error on this page).
func TestCompareSlots_GrammarErrorOverEachSuffix(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Suffix A", nil)
	b := newSlotImage(t, tc, "Suffix B", nil)
	for _, suffix := range []string{"", ".json", ".body"} {
		rr := doReq(tc, http.MethodGet, fmt.Sprintf("/resource/compare%s?r1=%d&r2=%d&r4=%d", suffix, a.ID, b.ID, a.ID),
			map[string]string{"Accept": "text/html"}, nil, nil)
		assert.Equal(t, http.StatusBadRequest, rr.Code, suffix)
		if suffix != ".body" {
			assert.Contains(t, rr.Body.String(), "r3 is missing", suffix)
		}
	}
}

func TestCompareSlots_RejectsANonImageByName(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Image One", nil)
	b := newSlotImage(t, tc, "Image Two", nil)
	text := newCompareResource(t, tc, "Plain Notes", "plain-notes-body")
	addCompareVersion(t, tc, text.ID, 2, "text/plain", "")

	ctx := compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d", a.ID, b.ID, text.ID))
	assert.Equal(t, http.StatusBadRequest, ctx["_statusCode"])
	assert.Contains(t, ctx["errorMessage"], "Slot 3")
	assert.Contains(t, ctx["errorMessage"], "Plain Notes")
	assert.Contains(t, ctx["errorMessage"], "Only images can be compared more than two at a time")

	svg := &models.Resource{Name: "Vector Logo", ContentType: "image/svg+xml", Location: "/fake/svg"}
	require.NoError(t, tc.DB.Create(svg).Error)
	addCompareVersion(t, tc, svg.ID, 1, "image/svg+xml", "")
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d", a.ID, b.ID, svg.ID))
	assert.Equal(t, http.StatusBadRequest, ctx["_statusCode"], "SVG is not an image to the comparator")
}

func TestCompareSlots_DuplicateVersions(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Dup A", nil)
	b := newSlotImage(t, tc, "Dup B", nil)
	c := newSlotImage(t, tc, "Dup C", nil)

	// Two distinct resources both at v1 are two different versions
	ctx := compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&v1=1&r2=%d&v2=1&r3=%d&v3=1", a.ID, b.ID, c.ID))
	assert.Nil(t, ctx["errorMessage"])
	assert.Len(t, slotsOf(t, ctx), 3)

	// The same version twice is rejected
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&v1=1&r2=%d&v2=1&r3=%d&v3=1", a.ID, b.ID, a.ID))
	assert.Equal(t, http.StatusBadRequest, ctx["_statusCode"])
	assert.Contains(t, ctx["errorMessage"], "Slots 1 and 3")

	// One resource in three slots with no versions named: all default to current
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d", a.ID, a.ID, a.ID))
	assert.Equal(t, http.StatusBadRequest, ctx["_statusCode"])
	_, redirects := ctx["_redirect"]
	assert.False(t, redirects, "validation runs before the redirect")
}

func TestCompareSlots_UnaddressableVersions(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Addr A", nil)
	b := newSlotImage(t, tc, "Addr B", nil)

	noHistory := &models.Resource{Name: "No History", ContentType: "image/png", Location: "/fake/nohistory"}
	require.NoError(t, tc.DB.Create(noHistory).Error)
	ctx := compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d", a.ID, b.ID, noHistory.ID))
	assert.Equal(t, http.StatusBadRequest, ctx["_statusCode"])
	assert.Contains(t, ctx["errorMessage"], "No History")

	zero := &models.Resource{Name: "Numbered Zero", ContentType: "image/png", Location: "/fake/zero"}
	require.NoError(t, tc.DB.Create(zero).Error)
	addCompareVersion(t, tc, zero.ID, 0, "image/png", "")
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d", a.ID, b.ID, zero.ID))
	assert.Equal(t, http.StatusBadRequest, ctx["_statusCode"])
	assert.Contains(t, ctx["errorMessage"], "Numbered Zero")

	shared := newSlotImage(t, tc, "Shared Number", nil)
	addCompareVersion(t, tc, shared.ID, 1, "image/png", "same number again")
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d", a.ID, b.ID, shared.ID))
	assert.Equal(t, http.StatusBadRequest, ctx["_statusCode"])
	assert.Contains(t, ctx["errorMessage"], "Shared Number")

	// A version that does not exist is not found, naming the resource
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d&v3=9", a.ID, b.ID, a.ID))
	assert.Equal(t, http.StatusNotFound, ctx["_statusCode"])
	assert.Contains(t, ctx["errorMessage"], "Addr A")
}

func TestCompareSlots_LegacyPairShorthandsUnchanged(t *testing.T) {
	tc := SetupTestEnv(t)
	res := newCompareResource(t, tc, "Legacy Pair", "legacy-pair-body")
	addCompareVersion(t, tc, res.ID, 2, "text/plain", "second")

	ctx := compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&v1=1&v2=2", res.ID))
	_, multi := ctx["multiCompare"]
	assert.False(t, multi)
	assert.NotNil(t, ctx["comparison"])

	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d", res.ID))
	assert.Equal(t, true, ctx["needsResource2"])
}

func TestCompareSlots_LabelsAreDistinct(t *testing.T) {
	tc := SetupTestEnv(t)
	a1 := newSlotImage(t, tc, "Same", nil)
	addCompareVersion(t, tc, a1.ID, 2, "image/png", "")
	a2 := newSlotImage(t, tc, "Same", nil)
	addCompareVersion(t, tc, a2.ID, 2, "image/png", "")

	ctx := compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&v1=1&r2=%d&v2=2&r3=%d&v3=1&r4=%d&v4=2", a1.ID, a1.ID, a2.ID, a2.ID))
	assertDistinctLabels(t, slotsOf(t, ctx), 4)

	// A literal name equal to a disambiguated one still ends up distinct
	b1 := newSlotImage(t, tc, "A", nil)
	b2 := newSlotImage(t, tc, "A", nil)
	lit := newSlotImage(t, tc, fmt.Sprintf("A (#%d)", b1.ID), nil)
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d&v1=1&v2=1&v3=1", b1.ID, b2.ID, lit.ID))
	assertDistinctLabels(t, slotsOf(t, ctx), 3)

	// Names that differ only in runs of whitespace render alike in the browser
	w1 := newSlotImage(t, tc, "Cover A", nil)
	w2 := newSlotImage(t, tc, "Cover   A", nil)
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d&v1=1&v2=1&v3=1", w1.ID, w2.ID, a1.ID))
	labels := slotsOf(t, ctx)
	assert.NotEqual(t, strings.Join(strings.Fields(labels[0].Label), " "), strings.Join(strings.Fields(labels[1].Label), " "))

	lit2 := newSlotImage(t, tc, fmt.Sprintf("A (#%d) · slot 1", b1.ID), nil)
	ctx = compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&r2=%d&r3=%d&r4=%d&v1=1&v2=1&v3=1&v4=1", lit.ID, b1.ID, b2.ID, lit2.ID))
	assertDistinctLabels(t, slotsOf(t, ctx), 4)
}

func assertDistinctLabels(t *testing.T, slots []template_context_providers.CompareSlot, n int) {
	t.Helper()
	seen := map[string]bool{}
	for _, s := range slots {
		assert.False(t, seen[s.Label], "duplicate label %q", s.Label)
		seen[s.Label] = true
	}
	assert.Len(t, seen, n)
}

func TestCompareSlots_VersionOptionsOfferOnlyFreeImageVersions(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Options A", nil)
	addCompareVersion(t, tc, a.ID, 2, "image/png", "")
	addCompareVersion(t, tc, a.ID, 3, "application/pdf", "")
	addCompareVersion(t, tc, a.ID, 4, "image/png", "")
	b := newSlotImage(t, tc, "Options B", nil)

	ctx := compareCtx(tc, fmt.Sprintf("/resource/compare?r1=%d&v1=1&r2=%d&v2=2&r3=%d&v3=1", a.ID, a.ID, b.ID))
	view, ok := ctx["compareSlotView"].(template_context_providers.CompareSlotView)
	require.True(t, ok, "errorMessage=%v", ctx["errorMessage"])
	numbers := func(i int) []int {
		var out []int
		for _, o := range view.Pickers[i].Options {
			out = append(out, o.VersionNumber)
		}
		return out
	}
	assert.ElementsMatch(t, []int{1, 4}, numbers(0), "slot 1: its own v1 and the free v4; v2 is slot 2's and v3 is a PDF")
	assert.ElementsMatch(t, []int{2, 4}, numbers(1))
	assert.ElementsMatch(t, []int{1}, numbers(2))
}

// Through the router, so the JSON renderer and its denylist are what is tested.
func TestCompareSlots_JSONKeys(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newSlotImage(t, tc, "Json A", nil)
	b := newSlotImage(t, tc, "Json B", nil)
	c := newSlotImage(t, tc, "Json C", nil)

	keysOf := func(target string) map[string]json.RawMessage {
		rr := doReq(tc, http.MethodGet, target, map[string]string{"Accept": "application/json"}, nil, nil)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var out map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
		return out
	}

	pair := keysOf(fmt.Sprintf("/resource/compare.json?r1=%d&v1=1&r2=%d&v2=1", a.ID, b.ID))
	var query map[string]any
	require.NoError(t, json.Unmarshal(pair["query"], &query))
	queryKeys := make([]string, 0, len(query))
	for k := range query {
		queryKeys = append(queryKeys, k)
	}
	assert.ElementsMatch(t, []string{"Resource1ID", "Version1", "Resource2ID", "Version2"}, queryKeys,
		"the two-slot query object keeps exactly its old shape")
	_, hasSlots := pair["slots"]
	assert.False(t, hasSlots)

	multi := keysOf(fmt.Sprintf("/resource/compare.json?r1=%d&v1=1&r2=%d&v2=1&r3=%d&v3=1", a.ID, b.ID, c.ID))
	added := []string{}
	for k := range multi {
		if _, inPair := pair[k]; !inPair {
			added = append(added, k)
		}
	}
	assert.ElementsMatch(t, []string{"slots", "multiCompare"}, added)
	for _, k := range []string{"resource1", "resource2", "comparison", "query", "versions1", "versions2", "compareSlotView"} {
		_, present := multi[k]
		assert.False(t, present, "multi-slot JSON must not carry %q", k)
	}

	var slots []map[string]any
	require.NoError(t, json.Unmarshal(multi["slots"], &slots))
	require.Len(t, slots, 3)
	slotKeys := make([]string, 0)
	for k := range slots[0] {
		slotKeys = append(slotKeys, k)
	}
	assert.ElementsMatch(t, []string{"resourceId", "resourceName", "versionId", "versionNumber", "contentType", "fileSize",
		"width", "height", "hash", "createdAt", "comment", "label"}, slotKeys)
}

func TestCompareSlots_ScopedReaderGetsNothingFromAnOutOfScopeSlot(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildScopingFixture(t, tc)
	in1 := newSlotImage(t, tc, "scoped-in-one", &f.childID)
	in2 := newSlotImage(t, tc, "scoped-in-two", &f.childID)
	out := newSlotImage(t, tc, "scoped-out-secret", &f.outsideID)
	guest := cmpBearer(t, tc, &application_context.UserInput{Username: "slotguest", Password: "password1", Role: models.RoleGuest, ScopeGroupId: &f.rootID})

	for name, bearer := range map[string]string{"scoped-user": f.bearer, "scoped-guest": guest} {
		for _, suffix := range []string{"", ".json", ".body"} {
			t.Run(name+suffix, func(t *testing.T) {
				h := map[string]string{"Authorization": bearer, "Accept": "text/html"}
				ok := doReq(tc, http.MethodGet, fmt.Sprintf("/resource/compare%s?r1=%d&v1=1&r2=%d&v2=1&r3=%d&v3=1", suffix, in1.ID, in2.ID, in1.ID), h, nil, nil)
				assert.Equal(t, http.StatusBadRequest, ok.Code, "positive control reaches validation (duplicate version)")

				hidden := doReq(tc, http.MethodGet, fmt.Sprintf("/resource/compare%s?r1=%d&v1=1&r2=%d&v2=1&r3=%d&v3=1", suffix, in1.ID, in2.ID, out.ID), h, nil, nil)
				missing := doReq(tc, http.MethodGet, fmt.Sprintf("/resource/compare%s?r1=%d&v1=1&r2=%d&v2=1&r3=%d&v3=1", suffix, in1.ID, in2.ID, 999999), h, nil, nil)
				assert.Equal(t, http.StatusNotFound, hidden.Code)
				assert.Equal(t, missing.Code, hidden.Code)
				body := hidden.Body.String()
				for _, leak := range []string{"scoped-out-secret", "scoped-in-one", "scoped-in-two", `"slots"`} {
					assert.NotContains(t, body, leak)
				}
				if suffix == ".json" {
					var hiddenOut, missingOut struct {
						ErrorMessage string `json:"errorMessage"`
					}
					require.NoError(t, json.Unmarshal(hidden.Body.Bytes(), &hiddenOut))
					require.NoError(t, json.Unmarshal(missing.Body.Bytes(), &missingOut))
					assert.NotEmpty(t, hiddenOut.ErrorMessage)
					assert.Equal(t, missingOut.ErrorMessage, hiddenOut.ErrorMessage, "a hidden slot and a missing one answer the same")
				}
			})
		}
	}
}
