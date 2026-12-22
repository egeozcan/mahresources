package api_tests

import (
	"context"
	"testing"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/mrql"
)

func TestMRQLTextSearchOverRealIndex(t *testing.T) {
	runMRQLTextSearch(t, SetupTestEnv(t), true)
}

func TestMRQLTextSearchWithoutIndex(t *testing.T) {
	runMRQLTextSearch(t, SetupTestEnv(t), false)
}

// runMRQLTextSearch: TEXT ~ over the application's own index finds what was
// written before and after it was built, in every entity type, and a confined
// principal only finds what is inside its subtree.
func runMRQLTextSearch(t *testing.T, tc *TestContext, index bool) {
	inside := &models.Group{Name: "Straße Archiv"}
	outside := &models.Group{Name: "outside", Description: "Straße"}
	create := func(row any) {
		t.Helper()
		if err := tc.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(inside)
	create(outside)
	create(&models.Note{Name: "before", Description: "東京タワー", OwnerId: &inside.ID})
	if index {
		if err := tc.AppCtx.InitFTS(); err != nil {
			t.Fatalf("full-text search must initialise: %v", err)
		}
	}
	create(&models.Note{Name: "after", Description: "東京 photography", OwnerId: &inside.ID})
	create(&models.Note{Name: "hidden", Description: "東京 photography", OwnerId: &outside.ID})
	create(&models.Resource{Name: "annual_report.pdf", OwnerId: &inside.ID, Hash: "t1", Location: "t1"})
	create(&models.Resource{Name: "scan", Description: "a photograph", OriginalName: "IMG_001.jpg", OwnerId: &outside.ID, Hash: "t2", Location: "t2"})

	confined := tc.AppCtx.WithPrincipal(&auth.Principal{UserID: 1, Username: "guest", Role: models.RoleGuest, ScopeGroupID: &inside.ID})
	for query, want := range map[string]struct{ all, confined string }{
		`type = note AND TEXT ~ "東京*" ORDER BY name`:              {"after,before,hidden", "after,before"},
		`type = note AND TEXT ~ "photogr* 東京*" ORDER BY name`:     {"after,hidden", "after"},
		`type = note AND TEXT ~ "!!!"`:                            {"", ""},
		`type = note AND NOT TEXT ~ "photogr*"`:                   {"before", "before"},
		`type = resource AND TEXT ~ "annual_report.pdf"`:          {"annual_report.pdf", "annual_report.pdf"},
		`type = resource AND TEXT ~ "annual_rep*"`:                {"annual_report.pdf", "annual_report.pdf"},
		`type = group AND TEXT ~ "straße"`:                        {"Straße Archiv,outside", "Straße Archiv"},
		`TEXT ~ "photogr*" ORDER BY name`:                         {"order:after,hidden,scan", "order:after"},
		`type = resource AND NOT TEXT ~ "photogr*" ORDER BY name`: {"annual_report.pdf", "annual_report.pdf"},
	} {
		if got := runConfinedMRQL(t, tc.AppCtx, query); got != want.all {
			t.Errorf("%s = %q, want %q", query, got, want.all)
		}
		if got := runConfinedMRQL(t, confined, query); got != want.confined {
			t.Errorf("confined %s = %q, want %q", query, got, want.confined)
		}
	}
	if !index {
		return
	}
	// The index covers the original file name.
	if got := runConfinedMRQL(t, tc.AppCtx, `type = resource AND TEXT ~ "img_0*" ORDER BY RANK`); got != "scan" {
		t.Errorf("a prefix of the original file name = %q", got)
	}
}

func TestMRQLExplainHidesTextMatches(t *testing.T) {
	runMRQLExplainHidesTextMatches(t, SetupTestEnv(t))
}

// runMRQLExplainHidesTextMatches: the SQL a confined principal reads is the
// same whether or not rows outside its subtree match. On PostgreSQL the IDs a
// word start matches stand in that SQL.
func runMRQLExplainHidesTextMatches(t *testing.T, tc *TestContext) {
	create := func(row any) {
		t.Helper()
		if err := tc.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	inside, outside := &models.Group{Name: "inside zebra"}, &models.Group{Name: "outside"}
	create(inside)
	create(outside)
	create(&models.Note{Name: "zebra", OwnerId: &inside.ID})
	if err := tc.AppCtx.InitFTS(); err != nil {
		t.Fatal(err)
	}
	confined := tc.AppCtx.WithPrincipal(&auth.Principal{UserID: 1, Username: "guest", Role: models.RoleGuest, ScopeGroupID: &inside.ID})
	explain := func(query string) (out string) {
		t.Helper()
		parsed, err := mrql.Parse(query)
		if err == nil {
			err = mrql.Validate(parsed)
		}
		if err != nil {
			t.Fatal(err)
		}
		result, err := confined.ExplainMRQL(context.Background(), parsed)
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range result.Statements {
			out += statement.SQL + "\n"
		}
		return out
	}
	queries := []string{
		`type = resource AND TEXT ~ "zebr*"`, `type = note AND TEXT ~ "zebr*"`, `type = group AND TEXT ~ "zebr*"`, `TEXT ~ "zebr*"`,
		`type = resource COUNT_IF(TEXT ~ "zebr*") AS n`,
	}
	before := map[string]string{}
	for _, query := range queries {
		before[query] = explain(query)
	}
	create(&models.Resource{Name: "zebra", OwnerId: &outside.ID, Hash: "z1", Location: "z1"})
	create(&models.Note{Name: "zebra", OwnerId: &outside.ID})
	create(&models.Group{Name: "zebra", OwnerId: &outside.ID})
	for _, query := range queries {
		if got := explain(query); got != before[query] {
			t.Errorf("%s\nwithout hidden matches: %s\nwith hidden matches:    %s", query, before[query], got)
		}
	}
}
