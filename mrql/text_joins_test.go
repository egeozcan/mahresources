package mrql

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func aggregateRows(t *testing.T, db *gorm.DB, query string, opts TranslateOptions) string {
	t.Helper()
	q := parseValidated(t, query)
	q.EntityType = ExtractEntityType(q)
	result, err := TranslateGroupBy(q, db.Session(&gorm.Session{NewDB: true}), opts)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	text, err := json.Marshal(result.Rows)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// COUNT_IF counts the rows that the same condition finds as a filter.
func runTextInCountIfCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, sql := range []string{
		`INSERT INTO resource_tags (resource_id, tag_id) SELECT id, 1 FROM resources WHERE id > 200`,
		`INSERT INTO resource_tags (resource_id, tag_id) SELECT id, 2 FROM resources WHERE id > 200 AND LOWER(name) LIKE '%invoi%'`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, condition := range []string{
		`TEXT ~ "invoice"`, `TEXT ~ "invoi*"`, `TEXT ~ "zzz*"`, `NOT TEXT ~ "invoi*"`, `TEXT ~ "invoi*" OR id > 205`,
		`TEXT ~ "invoi*" AND id > 201`, `TEXT ~ "invoi*" OR TEXT ~ "rep*"`, `NOT (TEXT ~ "invoi*" OR TEXT ~ "invoi*")`, `TEXT ~ " "`,
	} {
		var n []int64
		q := parseValidated(t, `type = resource AND (`+condition+`)`)
		tx, err := Translate(q, db)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Pluck("id", &n).Error; err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf(`[{"n":%d}]`, len(n))
		if got := aggregateRows(t, db, `type = resource COUNT_IF(`+condition+`) AS n`, TranslateOptions{}); got != want {
			t.Errorf("COUNT_IF(%s): got %s, want %s", condition, got, want)
		}
	}
	// The rows of a scope are counted, whatever else the search finds.
	if err := db.Exec(`UPDATE resources SET owner_id = 1 WHERE hash IN ('ts-tokyo', 'ts-invoice')`).Error; err != nil {
		t.Fatal(err)
	}
	scoped := TranslateOptions{ScopeGroupID: 1, VisibleRootID: 1}
	inside := aggregateRows(t, db, `type = resource AND TEXT ~ "invoi*" COUNT() AS n`, scoped)
	if got := aggregateRows(t, db, `type = resource COUNT_IF(TEXT ~ "invoi*") AS n`, scoped); got != inside || got != `[{"n":1}]` {
		t.Errorf("in a scope: got %s, want %s", got, inside)
	}
	// Beside the joins of a relation key, in PERCENT_IF and in HAVING.
	all := aggregateRows(t, db, `type = resource AND id > 200 AND TEXT ~ "invoi*" GROUP BY tags COUNT() AS n ORDER BY tags`, TranslateOptions{})
	some := aggregateRows(t, db, `type = resource AND id > 200 GROUP BY tags COUNT_IF(TEXT ~ "invoi*") AS n HAVING PERCENT_IF(TEXT ~ "invoi*") > 0.5 AND COUNT_IF(TEXT ~ "repo*") >= 0 ORDER BY tags`, TranslateOptions{})
	if all != some || !strings.Contains(all, "photo") || !strings.Contains(all, "video") {
		t.Errorf("by tag: got %s, want %s", some, all)
	}
}

func TestTextInCountIf(t *testing.T) { runTextInCountIfCases(t, setupTextSearchSQLite(t)) }

// A word start is joined once however often it is tested, and not at all when
// its rows are read first.
func TestTextJoinSQL(t *testing.T) {
	yes := true
	sql := func(query string, find IDFinder) string {
		q := parseValidated(t, query)
		q.EntityType = ExtractEntityType(q)
		built, err := BuildAggregatedGroupBy(q, renderDB(t, true), TranslateOptions{FTSAvailable: &yes, FindIDs: find})
		if err != nil {
			t.Fatal(err)
		}
		return built.Find(&[]map[string]any{}).Statement.SQL.String()
	}
	const query = `type = resource COUNT_IF(TEXT ~ "inv*") AS a PERCENT_IF(TEXT ~ "inv*" OR fileSize > 5) AS b COUNT_IF(TEXT ~ "rep*") AS c HAVING COUNT_IF(TEXT ~ "inv*") > 0`
	got := sql(query, nil)
	if n := strings.Count(got, "LEFT JOIN (SELECT resources.id AS text_match_id FROM resources WHERE"); n != 2 {
		t.Errorf("%d joins: %s", n, got)
	}
	if n := strings.Count(got, "_mrql_text0.text_match_id IS NOT NULL"); n != 3 {
		t.Errorf("%d tests of the first join: %s", n, got)
	}
	found := func(_ context.Context, _ string, _ ...interface{}) ([]uint, bool) { return []uint{3}, true }
	if got := sql(query, found); strings.Contains(got, "JOIN") || !strings.Contains(got, "resources.id IN (3)") {
		t.Errorf("with a finder: %s", got)
	}
	if got := sql(`type = resource COUNT_IF(TEXT ~ "invoice") AS a`, nil); strings.Contains(got, "JOIN") {
		t.Errorf("a whole word: %s", got)
	}
}
