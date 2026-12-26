package api_tests

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mahresources/models"
)

func TestMRQLTotalShortcode(t *testing.T) { runMRQLTotalShortcode(t, SetupTestEnv(t)) }

// runMRQLTotalShortcode checks value="total" and aggregate="total" against rows
// past the limit, and that a confined viewer's total counts only what they see.
func runMRQLTotalShortcode(t *testing.T, tc *TestContext) {
	inside, outside := &models.Group{Name: "mt-inside"}, &models.Group{Name: "mt-outside"}
	mkSim(t, tc, inside)
	mkSim(t, tc, outside)
	for i := 0; i < 23; i++ {
		mkSim(t, tc, &models.Note{Name: fmt.Sprintf("mt-in-%02d", i), OwnerId: &inside.ID})
	}
	for i := 0; i < 4; i++ {
		mkSim(t, tc, &models.Note{Name: fmt.Sprintf("mt-out-%02d", i), OwnerId: &outside.ID})
	}
	mkSim(t, tc, &models.SavedMRQLQuery{Name: "mt-saved", Query: `type = note AND name ~ "mt-*" LIMIT 5`})
	guest := accountCtx(t, tc, models.RoleGuest, &inside.ID)

	const all = `scope="global" query='type = note AND name ~ "mt-*"`
	for _, c := range []struct{ markup, admin, guest string }{
		{`[mrql ` + all + `' value="total"]`, "27", "23"},
		{`[mrql ` + all + ` LIMIT 5 OFFSET 3' value="total" limit="2"]`, "27", "23"},
		{`[mrql ` + all + `' value="count"]`, "20", "20"},
		{`[mrql saved="mt-saved" scope="global" value="total"]`, "27", "23"},
		{`[mrql query='type = note' value="total"]`, "23", "23"},
		{`[mrql scope="global" query='type = note AND name = "none"' value="total"]`, "0", "0"},
		{`[mrql scope="global" query='name ~ "mt-*"' value="total"]`, "29", "24"},
		{`[mrql scope="global" query='type = note AND name ~ "mt-*" COUNT() AS total' value="total"]`, "27", "23"},
		{`[conditional scope="global" mrql='type = note AND name ~ "mt-*"' aggregate="total" gt="23"]more[else]not[/conditional]`, "more", "not"},
	} {
		if got := renderFor(tc.AppCtx, inside, c.markup); got != c.admin {
			t.Errorf("%s\ngot %q, want %q", c.markup, got, c.admin)
		}
		if got := renderFor(guest, inside, c.markup); got != c.guest {
			t.Errorf("confined: %s\ngot %q, want %q", c.markup, got, c.guest)
		}
	}
}

// The editor's lint reads the saved query a tag names.
func TestShortcodeLintReadsSavedQueryLimit(t *testing.T) {
	tc := SetupTestEnv(t)
	mkSim(t, tc, &models.SavedMRQLQuery{Name: "mt-lint", Query: `type = note LIMIT 5`})
	issues := lintContent(t, tc, `[mrql saved="mt-lint"][mrql saved="mt-none"]`).Issues
	var limits []lintIssue
	for _, i := range issues {
		if strings.Contains(i.Message, `LIMIT 5 is ignored here; write limit="5"`) {
			limits = append(limits, i)
		}
	}
	if len(limits) != 1 || limits[0].Severity != "warning" {
		t.Errorf("lint issues: %+v", issues)
	}
}

// The link of a block opens what the block shows a part of: without the LIMIT
// the block's own limit replaced, and from a block that says how many matches
// there are, all of them.
func TestViewAllShowsEveryMatchOfACountedQuery(t *testing.T) {
	tc := SetupTestEnv(t)
	root := &models.Group{Name: "va-root"}
	mkSim(t, tc, root)
	for range 3 {
		mkSim(t, tc, &models.Note{Name: "va-note", OwnerId: &root.ID})
	}
	saved := &models.SavedMRQLQuery{Name: "va-saved", Query: `type = note ORDER BY name LIMIT 5 OFFSET 1`}
	mkSim(t, tc, saved)
	plain := &models.SavedMRQLQuery{Name: "va-plain", Query: `type = note ORDER BY name`}
	mkSim(t, tc, plain)
	const text = `type = note ORDER BY name`
	for _, c := range []struct{ markup, want string }{
		{`[mrql scope="global" query='` + text + ` LIMIT 5 OFFSET 1' pager="true" link-all="true"]`, text},
		{`[mrql query='type = note AND owner = $this.id ORDER BY name LIMIT 5' pager="true" link-all="true"]`, fmt.Sprintf(`type = note AND owner = %d SCOPE %d ORDER BY name`, root.ID, root.ID)},
		{`[mrql scope="global" query='` + text + ` LIMIT 5' link-all="true"][footer]{total}[/footer][/mrql]`, text},
		{`[mrql scope="global" query='` + text + ` LIMIT 1' link-all="true"]`, text},
		{`[mrql scope="global" query='` + text + ` LIMIT 1 OFFSET 2' link-all="true"]`, text + ` OFFSET 2`},
		{`[mrql scope="global" query='type = note GROUP BY owner COUNT() LIMIT 1' link-all="true"]`, `type = note GROUP BY owner COUNT()`},
		{`[mrql scope="global" query='type = note COUNT() LIMIT 1' link-all="true"]`, `type = note COUNT() LIMIT 1`},
		{`[mrql scope="global" saved="va-saved" pager="true" link-all="true"]`, text},
	} {
		out := renderFor(tc.AppCtx, root, c.markup)
		link := viewAllHref.FindStringSubmatch(out)
		if link == nil {
			t.Errorf("%s: no link in %s", c.markup, out)
			continue
		}
		u, err := url.Parse(html.UnescapeString(link[1]))
		if err != nil {
			t.Fatal(err)
		}
		if got := u.Query().Get("q"); got != c.want {
			t.Errorf("%s\nlinks to %s\nwant     %s", c.markup, got, c.want)
		}
	}
	// Nothing to drop, so the saved query stays named.
	for _, attrs := range []string{``, ` pager="true"`} {
		if out := renderFor(tc.AppCtx, root, `[mrql scope="global" saved="va-plain" link-all="true"`+attrs+`]`); !strings.Contains(out, fmt.Sprintf(`href="/mrql?saved=%d"`, plain.ID)) {
			t.Errorf("va-plain%s: %s", attrs, out)
		}
	}
}

// The editor names the field it lints: a list header has no current entity.
func TestShortcodeLintKnowsTheSlot(t *testing.T) {
	tc := SetupTestEnv(t)
	for slot, bad := range map[string]bool{"CustomListHeader": true, "CustomListFooter": true, "CustomHeader": false, "": false} {
		rr := tc.MakeRequest(http.MethodPost, "/v1/shortcodes/lint", map[string]any{"content": `[mrql query="type = note AND owner = $this.id"]`, "mode": "html", "slot": slot})
		if got := strings.Contains(rr.Body.String(), "$this.id: there is no current entity here"); got != bad || rr.Code != http.StatusOK {
			t.Errorf("%q: %d %s", slot, rr.Code, rr.Body.String())
		}
	}
}
