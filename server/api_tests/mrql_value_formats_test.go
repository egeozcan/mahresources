package api_tests

import (
	"context"
	"regexp"
	"testing"

	"mahresources/models"
	"mahresources/models/types"
	"mahresources/server/template_handlers/template_filters"
	"mahresources/shortcodes"
)

// TestMRQLAggregateValueFormats: the value formats apply to the scalars a real
// aggregate returns, whose shapes differ by engine: SQLite returns MIN(created)
// as text in its own spelling, and Postgres an AVG over Meta as numeric.
func TestMRQLAggregateValueFormats(t *testing.T) {
	runMRQLAggregateValueFormats(t, SetupTestEnv(t))
}

func runMRQLAggregateValueFormats(t *testing.T, tc *TestContext) {
	group := &models.Group{Name: "Owner"}
	if err := tc.DB.Create(group).Error; err != nil {
		t.Fatal(err)
	}
	for _, meta := range []string{`{"score":1234.25}`, `{"score":1234.75}`} {
		if err := tc.DB.Create(&models.Note{Name: "fmt", OwnerId: &group.ID, Meta: types.JSON(meta)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	meta := template_filters.BuildMetaContextForEntity(group, tc.AppCtx)
	render := func(markup string) string {
		return shortcodes.Process(context.Background(), markup, *meta, nil, template_filters.BuildQueryExecutor(tc.AppCtx))
	}
	if got := render(`[mrql query='type = note AND name = "fmt" GROUP BY name AVG(meta.score)' scope="global" value="avg_meta.score" format="grouped"]`); got != "1,234.5" {
		t.Errorf("AVG(meta.score) grouped: %q", got)
	}
	if got := render(`[mrql query='type = note AND name = "fmt" GROUP BY name MIN(created)' scope="global" value="min_created" format="date"]`); !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(got) {
		t.Errorf("MIN(created) date: %q", got)
	}
	if got := render(`[mrql query='type = note AND name = "fmt" GROUP BY name MIN(created)' scope="global" value="min_created" format="relative"]`); got != "just now" {
		t.Errorf("MIN(created) relative: %q", got)
	}
	if got := render(`[mrql query='type = note AND name = "fmt"' scope="global" value="count" format="plural" one="note"]`); got != "2 notes" {
		t.Errorf("COUNT() plural: %q", got)
	}
}
