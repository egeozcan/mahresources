package mrql

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// dbFinder answers from db and records every query it runs.
func dbFinder(db *gorm.DB, ran *[]string) IDFinder {
	return func(ctx context.Context, query string, args ...interface{}) ([]uint, bool) {
		if ran != nil {
			*ran = append(*ran, query)
		}
		var ids []uint
		err := db.WithContext(ctx).Raw(query, args...).Scan(&ids).Error
		return ids, err == nil
	}
}

// renderDialector writes SQL for a dialect it only names, with bare identifiers
// and a "?" for every value.
type renderDialector struct{ staticDialector }

func (d renderDialector) Initialize(db *gorm.DB) error {
	callbacks.RegisterDefaultCallbacks(db, &callbacks.Config{})
	return nil
}
func (renderDialector) BindVarTo(w clause.Writer, _ *gorm.Statement, _ interface{}) { w.WriteByte('?') }
func (renderDialector) QuoteTo(w clause.Writer, s string)                           { w.WriteString(s) }

// renderDB renders the SQL of either dialect without a database.
func renderDB(t *testing.T, postgres bool) *gorm.DB {
	t.Helper()
	name := "sqlite"
	if postgres {
		name = "postgres"
	}
	db, err := gorm.Open(renderDialector{staticDialector{name}}, &gorm.Config{DryRun: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func dryRunWithOptions(t *testing.T, db *gorm.DB, query string, opts TranslateOptions) string {
	t.Helper()
	built, err := TranslateWithOptions(parseValidated(t, query), db.Session(&gorm.Session{DryRun: true}), opts)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return built.Find(&[]map[string]any{}).Statement.SQL.String()
}

// The planner takes a category named by a subquery for one of average size, and
// walks every row in created_at order for a small one. The query names the ID.
func TestCategoryNameBecomesItsID(t *testing.T) {
	db := setupTestDB(t)
	seedCategoryNames(t, db)
	for query, want := range map[string]string{
		`type = resource AND category = "photos"`:               "(resources.resource_category_id IS NOT NULL AND (resources.resource_category_id IN (5)))",
		`type = resource AND category != "photos"`:              "(resources.resource_category_id IS NULL OR NOT (resources.resource_category_id IN (5)))",
		`type = resource AND category = "nothing"`:              "(resources.resource_category_id IS NOT NULL AND (1 = 0))",
		`type = resource AND category != "nothing"`:             "(resources.resource_category_id IS NULL OR NOT (1 = 0))",
		`type = resource AND category IN ("Photos", "6", 7)`:    "(resources.resource_category_id IN (5,6) OR resources.resource_category_id IN (?))",
		`type = resource AND category ~ "*s"`:                   "resources.resource_category_id IN (5,6)",
		`type = group AND category = "2"`:                       "groups.category_id IN (9,2)",
		`type = resource AND owner.category = "Projects"`:       "category_id IN (1)",
		`type = resource AND groups.category = "Projects"`:      "category_id IN (1)",
		`type = resource AND ancestors.category = "Projects"`:   "category_id IN (1)",
		`type = resource AND notes.noteType NOT IN ("meeting")`: "note_type_id IN (1,3)",
	} {
		var ran []string
		got := dryRunWithOptions(t, db, query, TranslateOptions{FindIDs: dbFinder(db, &ran)})
		if !strings.Contains(got, want) {
			t.Errorf("%s\n want %s\n   in %s", query, want, got)
		}
		if len(ran) != 1 {
			t.Errorf("%s ran %q first, want one query", query, ran)
		}
	}
}

// A finder that declines, and translating without a database, leave the lookup
// in the query.
func TestCategoryNameWithoutAFinder(t *testing.T) {
	declines := func(context.Context, string, ...interface{}) ([]uint, bool) { return nil, false }
	for _, postgres := range []bool{false, true} {
		for _, finder := range []IDFinder{nil, declines} {
			got := dryRunWithOptions(t, renderDB(t, postgres), `type = resource AND category IN ("photos", "6")`, TranslateOptions{FindIDs: finder})
			want := "(resources.resource_category_id IN (SELECT ln.id FROM resource_categories ln WHERE LOWER(ln.name) IN (LOWER("
			if !strings.Contains(got, want) || !strings.Contains(got, "OR resources.resource_category_id IN (6))") {
				t.Errorf("postgres=%v: %s", postgres, got)
			}
		}
	}
}

func TestFinderGetsTheContextOfTheQuery(t *testing.T) {
	db := setupTestDB(t)
	type key struct{}
	var seen any
	finder := func(ctx context.Context, _ string, _ ...interface{}) ([]uint, bool) {
		seen = ctx.Value(key{})
		return []uint{1}, true
	}
	if _, err := TranslateWithOptions(parseValidated(t, `type = resource AND notes.noteType = "x"`),
		db.WithContext(context.WithValue(context.Background(), key{}, "query")), TranslateOptions{FindIDs: finder}); err != nil {
		t.Fatal(err)
	}
	if seen != "query" {
		t.Errorf("the finder ran under another context: %v", seen)
	}
}

// PostgreSQL estimates at least 1 row in 200 for the start of a word, so the
// rows are read first. A search without a star stays as it is.
func TestTextPrefixBecomesIDs(t *testing.T) {
	yes := true
	var asked []string
	finds := func(ids []uint, ok bool) TranslateOptions {
		return TranslateOptions{FTSAvailable: &yes, FindIDs: func(_ context.Context, query string, args ...interface{}) ([]uint, bool) {
			if strings.Count(query, "?") != len(args) {
				t.Errorf("%d values for %s", len(args), query)
			}
			asked = append(asked, query)
			return ids, ok
		}}
	}
	pg := renderDB(t, true)
	if got := dryRunWithOptions(t, pg, `type = resource AND TEXT ~ "the inv*"`, finds([]uint{4, 9}, true)); !strings.Contains(got, "resources.id IN (4,9)") || strings.Contains(got, "@@") {
		t.Errorf("two matches: %s", got)
	}
	if got := dryRunWithOptions(t, pg, `type = resource AND TEXT ~ "the inv*"`, finds(nil, true)); !strings.Contains(got, "1 = 0") || strings.Contains(got, "@@") {
		t.Errorf("no match: %s", got)
	}
	if got := dryRunWithOptions(t, pg, `type = resource AND TEXT ~ "the inv*"`, finds(nil, false)); !strings.Contains(got, "@@") {
		t.Errorf("too many matches: %s", got)
	}
	if len(asked) != 3 || !strings.HasPrefix(asked[0], "SELECT resources.id FROM resources WHERE (") {
		t.Errorf("asked %q", asked)
	}
	asked = nil
	for _, db := range []*gorm.DB{pg, renderDB(t, false)} {
		dryRunWithOptions(t, db, `type = resource AND TEXT ~ "invoice"`, finds(nil, true))
	}
	dryRunWithOptions(t, renderDB(t, false), `type = resource AND TEXT ~ "inv*"`, finds(nil, true))
	if len(asked) != 0 {
		t.Errorf("asked %q for a search that needs no list", asked)
	}
}
