package api_tests

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/shortcodes"
)

var (
	pagerNextToken = regexp.MustCompile(`<mrql-pager [^>]*data-next-token="([^"]*)"`)
	pagerPrevToken = regexp.MustCompile(`<mrql-pager [^>]*data-prev-token="([^"]*)"`)
	pagerStatus    = regexp.MustCompile(`<mrql-pager [^>]*data-status="([^"]*)"`)
	pagerRow       = regexp.MustCompile(`<i>([^<]*)</i>`)
)

func submatch(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return html.UnescapeString(m[1])
	}
	return ""
}

func pagerRowNames(out string) []string {
	var names []string
	for _, m := range pagerRow.FindAllStringSubmatch(out, -1) {
		names = append(names, m[1])
	}
	return names
}

// walkPager follows the Next tokens from markup's first page as the browser
// does, and returns the rows and the ranges it was shown.
func walkPager(t *testing.T, tc *TestContext, bearer string, groupID uint, markup string) (rows []string, ranges string) {
	t.Helper()
	out := postDeferredToken(t, tc, bearer, signToken(tc, "group", groupID, markup), http.StatusOK)
	var seen []string
	for page := 0; page < 20; page++ {
		rows = append(rows, pagerRowNames(out)...)
		seen = append(seen, submatch(pagerStatus, out))
		next := submatch(pagerNextToken, out)
		if next == "" {
			return rows, strings.Join(seen, "; ")
		}
		out = postDeferredToken(t, tc, bearer, next, http.StatusOK)
	}
	t.Fatalf("the pages never end: %v", seen)
	return nil, ""
}

type pagerFixture struct{ inside, outside *models.Group }

// buildPagerFixture seeds notes that all have one name, so nothing but the
// tie-breaker orders them, with outside's between inside's.
func buildPagerFixture(t *testing.T, tc *TestContext) pagerFixture {
	t.Helper()
	f := pagerFixture{&models.Group{Name: "pg-inside"}, &models.Group{Name: "pg-outside"}}
	mkSim(t, tc, f.inside)
	mkSim(t, tc, f.outside)
	for i := 0; i < 7; i++ {
		mkSim(t, tc, &models.Note{Name: "pg-tie", Description: fmt.Sprintf("in%d", i), OwnerId: &f.inside.ID})
		if i%2 == 0 {
			mkSim(t, tc, &models.Note{Name: "pg-tie", Description: fmt.Sprintf("out%d", i), OwnerId: &f.outside.ID})
		}
	}
	return f
}

const pagerTie = `[mrql scope="global" query='type = note AND name = "pg-tie" ORDER BY name LIMIT 3 OFFSET 1' limit="3" pager="true"]<i>[property path="Description"]</i>[/mrql]`

func checkPagerWalk(t *testing.T, tc *TestContext, f pagerFixture) {
	t.Helper()
	rows, ranges := walkPager(t, tc, "", f.inside.ID, pagerTie)
	if got, want := strings.Join(rows, " "), "in0 out0 in1 in2 out2 in3 in4 out4 in5 in6 out6"; got != want {
		t.Errorf("rows: %s\nwant: %s", got, want)
	}
	if want := "Showing 1-3 of 11; Showing 4-6 of 11; Showing 7-9 of 11; Showing 10-11 of 11"; ranges != want {
		t.Errorf("ranges: %s", ranges)
	}

	// Several entity types merged in memory page the same way: each row once,
	// and the two groups, first by name, on the first page.
	rows, ranges = walkPager(t, tc, "", f.inside.ID, `[mrql scope="global" query='name ~ "pg-*" ORDER BY name' limit="4" pager="true"]<i>[property path="Name"] [link]</i>[/mrql]`)
	distinct := map[string]bool{}
	for _, row := range rows {
		distinct[row] = true
	}
	first := strings.Join(rows[:4], " ")
	if len(rows) != 13 || len(distinct) != 13 || !strings.Contains(first, "pg-inside") || !strings.Contains(first, "pg-outside") {
		t.Errorf("mixed rows: %v", rows)
	}
	if !strings.HasSuffix(ranges, "Showing 13 of 13") {
		t.Errorf("mixed ranges: %s", ranges)
	}

	// $this keeps meaning the entity on every page.
	rows, _ = walkPager(t, tc, "", f.inside.ID, `[mrql scope="global" query='type = note AND owner = $this.id' limit="5" pager="true"]<i>[property path="Description"]</i>[/mrql]`)
	if got := strings.Join(rows, " "); got != "in0 in1 in2 in3 in4 in5 in6" {
		t.Errorf("$this rows: %s", got)
	}
}

func TestMRQLPager(t *testing.T) {
	tc := SetupTestEnv(t)
	checkPagerWalk(t, tc, buildPagerFixture(t, tc))
}

func TestMRQLPagerScopedPrincipal(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildPagerFixture(t, tc)
	scoped, admin := scopedUserBearer(t, tc, f.inside.ID), roleBearer(t, tc, models.RoleAdmin)

	rows, ranges := walkPager(t, tc, scoped, f.inside.ID, pagerTie)
	if got := strings.Join(rows, " "); got != "in0 in1 in2 in3 in4 in5 in6" {
		t.Errorf("confined rows: %s", got)
	}
	if want := "Showing 1-3 of 7; Showing 4-6 of 7; Showing 7 of 7"; ranges != want {
		t.Errorf("confined ranges: %s", ranges)
	}

	// A token taken from an unconfined viewer's page is rendered for whoever
	// sends it. The page past their end is their last one.
	out := postDeferredToken(t, tc, admin, signToken(tc, "group", f.inside.ID, pagerTie), http.StatusOK)
	for submatch(pagerNextToken, out) != "" {
		last := submatch(pagerNextToken, out)
		if out = postDeferredToken(t, tc, admin, last, http.StatusOK); submatch(pagerNextToken, out) == "" {
			got := postDeferredToken(t, tc, scoped, last, http.StatusOK)
			if strings.Join(pagerRowNames(got), " ") != "in6" || submatch(pagerStatus, got) != "Showing 7 of 7" {
				t.Errorf("the admin's last page for the confined user: %s", got)
			}
			if submatch(pagerPrevToken, got) == "" {
				t.Error("the last page has no way back")
			}
		}
	}
}

// Rows deleted while the reader was on a page: the token still leads somewhere.
func TestMRQLPagerAfterResultsDisappear(t *testing.T) {
	tc := SetupTestEnv(t)
	f := buildPagerFixture(t, tc)
	out := postDeferredToken(t, tc, "", signToken(tc, "group", f.inside.ID, pagerTie), http.StatusOK)
	next := submatch(pagerNextToken, out)
	if err := tc.DB.Where("description LIKE 'in%' AND description <> 'in0'").Delete(&models.Note{}).Error; err != nil {
		t.Fatal(err)
	}
	if out = postDeferredToken(t, tc, "", next, http.StatusOK); submatch(pagerStatus, out) != "Showing 4-5 of 5" {
		t.Errorf("after one delete: %s", out)
	}
	if err := tc.DB.Where("description <> 'in0'").Delete(&models.Note{}).Error; err != nil {
		t.Fatal(err)
	}
	out = postDeferredToken(t, tc, "", next, http.StatusOK)
	if submatch(pagerStatus, out) != "Showing 1 of 1" || strings.Contains(out, "<nav") || !strings.Contains(out, "<mrql-pager") {
		t.Errorf("one row left: %s", out)
	}
}

func TestMRQLPagerSurfaces(t *testing.T) {
	tc := SetupTestEnv(t)
	f := buildPagerFixture(t, tc)
	category := &models.Category{Name: "pg-cat", CustomHeader: pagerTie, CustomHoverCard: pagerTie, CustomListHeader: pagerTie}
	mkSim(t, tc, category)
	if err := tc.DB.Model(f.inside).Update("category_id", category.ID).Error; err != nil {
		t.Fatal(err)
	}
	page := getHTML(t, tc, "", fmt.Sprintf("/group?id=%d", f.inside.ID))
	if !strings.Contains(page, "<mrql-pager") || !strings.Contains(page, `data-mrql-page="next"`) || !strings.Contains(page, "<noscript><a class=\"mrql-pager-all\"") {
		t.Errorf("the group page has no pager")
	}
	card := getHTML(t, tc, "", fmt.Sprintf("/hovercard?type=group&id=%d", f.inside.ID))
	if !strings.Contains(card, `<p class="mrql-pager-static">Showing 3 of 11</p>`) || strings.Contains(card, "<mrql-pager") {
		t.Errorf("hover card: %s", card)
	}
	list := getHTML(t, tc, "", fmt.Sprintf("/groups?categories=%d", category.ID))
	if !strings.Contains(list, `<p class="mrql-pager-static">Showing 3 of 11 <a class="mrql-pager-all" href="/mrql?q=`) {
		t.Errorf("the list header does not say how many there are")
	}

	// A saved query is only known when it runs.
	mkSim(t, tc, &models.SavedMRQLQuery{Name: "pg-grouped", Query: `type = note GROUP BY name`})
	out := postDeferredToken(t, tc, "", signToken(tc, "group", f.inside.ID, `[mrql saved="pg-grouped" pager="true"]`), http.StatusOK)
	if !strings.Contains(out, `class="shortcode-error`) || !strings.Contains(out, "needs a list of entities") {
		t.Errorf("a grouped saved query: %s", out)
	}
}

func TestMRQLPagerStopsAtTheLargestOffset(t *testing.T) {
	if shortcodes.MaxPagerOffset != application_context.MaxMRQLInteractiveOffset {
		t.Errorf("MaxPagerOffset is %d, the largest interactive OFFSET %d", shortcodes.MaxPagerOffset, application_context.MaxMRQLInteractiveOffset)
	}
}

// What the deferred endpoint renders has the edit controls the page would have
// for the same reader: none for a guest.
func TestDeferredBodiesAreReadOnlyForGuests(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildPagerFixture(t, tc)
	guest := &models.User{Username: "pg-guest", Role: models.RoleGuest, ScopeGroupId: &f.inside.ID}
	mkSim(t, tc, guest)
	raw, _, err := tc.AppCtx.CreateApiToken(guest.ID, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	admin := roleBearer(t, tc, models.RoleAdmin)
	for name, markup := range map[string]string{
		"a [lazy] body": `[meta path="due" editable="true"]`,
		"a pager":       `[mrql scope="global" query='type = note' limit="3" pager="true"]<i>[property path="Name"]</i>[meta path="due" editable="true"][/mrql]`,
	} {
		for bearer, editable := range map[string]bool{"Bearer " + raw: false, admin: true} {
			out := postDeferredToken(t, tc, bearer, signToken(tc, "group", f.inside.ID, markup), http.StatusOK)
			if next := submatch(pagerNextToken, out); next != "" {
				out = postDeferredToken(t, tc, bearer, next, http.StatusOK)
			}
			if got := strings.Contains(out, `data-editable="true"`); got != editable || !strings.Contains(out, "<meta-shortcode") {
				t.Errorf("%s: editable %t, want %t: %s", name, got, editable, out)
			}
		}
	}
}
