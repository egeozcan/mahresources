package api_tests

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"mahresources/models"
	"mahresources/models/types"
	"mahresources/server/template_handlers/template_filters"
	"mahresources/shortcodes"
)

func TestConditionalDatesOnStoredValues(t *testing.T) {
	runConditionalDatesOnStoredValues(t, SetupTestEnv(t))
}

// runConditionalDatesOnStoredValues checks before, after and on against a
// timestamp column and an aggregate as the database hands them back.
func runConditionalDatesOnStoredValues(t *testing.T, tc *TestContext) {
	group := &models.Group{Name: "Conditional dates", Meta: types.JSON(`{"due":"2026-12-22T15:00"}`)}
	created := time.Date(2026, 12, 15, 12, 0, 0, 0, time.Local)
	group.CreatedAt = created
	if err := tc.DB.Create(group).Error; err != nil {
		t.Fatal(err)
	}
	note := &models.Note{Name: "conditional-dates", OwnerId: &group.ID, Meta: types.JSON(`{}`)}
	note.CreatedAt = created
	if err := tc.DB.Create(note).Error; err != nil {
		t.Fatal(err)
	}
	var loaded models.Group
	if err := tc.DB.First(&loaded, group.ID).Error; err != nil {
		t.Fatal(err)
	}
	meta := template_filters.BuildMetaContextForEntity(&loaded, tc.AppCtx)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.Local)
	const newest = `mrql='type = note AND name = "conditional-dates" MAX(created)' scope="global" aggregate="max_created"`
	for src, want := range map[string]string{
		`[conditional field="CreatedAt" on="-7d"]yes[else]no[/conditional]`:                     "yes",
		`[conditional field="CreatedAt" after="-7d"]yes[else]no[/conditional]`:                  "no",
		`[conditional field="CreatedAt" before="2026-12-15T12:00:01"]yes[else]no[/conditional]`: "yes",
		`[conditional path="due" on="today" after="now"]yes[else]no[/conditional]`:              "yes",
		`[conditional ` + newest + ` on="-7d"]yes[else]no[/conditional]`:                        "yes",
		`[conditional ` + newest + ` after="-7d"]yes[else]no[/conditional]`:                     "no",
	} {
		got := shortcodes.Process(shortcodes.WithRenderTime(context.Background(), now), src, *meta, nil, template_filters.BuildQueryExecutor(tc.AppCtx))
		if got != want {
			t.Errorf("%s: got %q, want %q", src, got, want)
		}
	}
}

// The preview tells the author why a date condition is false; the page and the
// preview's own HTML do not.
func TestPreviewTemplateReportsUnreadableDates(t *testing.T) {
	tc := SetupTestEnv(t)
	g := &models.Group{Name: "Group", Meta: types.JSON(`{"due":"31.12.2026","days":["a","b","c","d","e","f","g","a"]}`)}
	if err := tc.DB.Create(g).Error; err != nil {
		t.Fatal(err)
	}
	preview := func(content string) previewResponse {
		rr := tc.MakeRequest(http.MethodPost, "/v1/category/previewTemplate", map[string]any{"entityId": g.ID, "content": content, "css": content})
		if rr.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
		}
		var resp previewResponse
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := preview(`[conditional path="due" before="today"]Overdue[else]Open[/conditional]`)
	if resp.HTML != "Open" {
		t.Errorf("html = %q", resp.HTML)
	}
	if n := countPreviewIssues(resp.allIssues(), `due is "31.12.2026", which is not a date`); n != 1 {
		t.Errorf("want one note about the date, got %d in %+v", n, resp.allIssues())
	}
	if resp = preview(`[conditional path="due" not-empty="true"]Set[/conditional]`); len(resp.allIssues()) != 0 {
		t.Errorf("no date is tested: %+v", resp.allIssues())
	}
	if strings.Contains(resp.HTML, "31.12.2026") {
		t.Errorf("html = %q", resp.HTML)
	}
}
