package api_tests

import (
	"fmt"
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
