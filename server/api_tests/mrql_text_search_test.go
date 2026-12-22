package api_tests

import (
	"testing"

	"mahresources/auth"
	"mahresources/models"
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
