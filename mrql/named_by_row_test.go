package mrql

import (
	"regexp"
	"strings"
	"testing"
)

// Conditions on the rows that name a row: SQLite reads them once as a list,
// PostgreSQL looks them up through EXISTS, which it can turn into a join.
func TestRowsNamingARowSQL(t *testing.T) {
	list := regexp.MustCompile(`(groups|resources)\.id( NOT)? IN \(SELECT (o|l|jt)\.\w+ FROM`)
	for _, query := range []string{
		`type = group AND ownResources = "Untitled"`,
		`type = group AND ownResources != "Untitled"`,
		`type = group AND ownNotes ~ "Untitled*"`,
		`type = group AND ownNotes NOT IN ("Untitled", 7)`,
		`type = group AND ownResources.contentType !~ "image/*"`,
		`type = group AND NOT ownResources.fileSize > 5`,
		`type = group AND ownResources.fileSize IS NULL`,
		`type = group AND ownResources.fileSize NOT BETWEEN 5 AND 9`,
		`type = group AND children.created NOT BETWEEN "2020-01-01" AND "2021-01-01"`,
		`type = resource AND notes.name != "Untitled"`,
	} {
		sqlite := dryRunWithOptions(t, renderDB(t, false), query, TranslateOptions{})
		if strings.Contains(sqlite, "EXISTS") || !list.MatchString(sqlite) {
			t.Errorf("SQLite, %s: %s", query, sqlite)
		}
		postgres := dryRunWithOptions(t, renderDB(t, true), query, TranslateOptions{})
		if !strings.Contains(postgres, "EXISTS (SELECT 1 FROM") || list.MatchString(postgres) {
			t.Errorf("PostgreSQL, %s: %s", query, postgres)
		}
	}
	if got := dryRunWithOptions(t, renderDB(t, true), `type = resource AND owner.children.created NOT BETWEEN "2020-01-01" AND "2021-01-01"`, TranslateOptions{}); !strings.Contains(got, "NOT (EXISTS (SELECT 1 FROM groups l WHERE l.id = resources.owner_id AND ") {
		t.Errorf("PostgreSQL, owner.children: %s", got)
	}
	// One subquery inside another needs its own alias, or it would compare its
	// row with itself.
	got := dryRunWithOptions(t, renderDB(t, true), `type = group AND children.children.created BETWEEN "2020-01-01" AND "2021-01-01"`, TranslateOptions{})
	if !strings.Contains(got, "ll.owner_id = l.id") || !strings.Contains(got, "l.owner_id = groups.id") {
		t.Errorf("nested: %s", got)
	}
}

// PostgreSQL tests the condition of COUNT_IF on the row itself. A list of the
// matching IDs can hold most of the table, and is read again for every row when
// it outgrows work_mem.
func TestCountIfSQL(t *testing.T) {
	yes := true
	sql := func(postgres bool, query string) string {
		q := parseValidated(t, query)
		q.EntityType = ExtractEntityType(q)
		built, err := BuildAggregatedGroupBy(q, renderDB(t, postgres), TranslateOptions{FTSAvailable: &yes})
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return built.Find(&[]map[string]any{}).Statement.SQL.String()
	}
	const ids = "resources.id IN (SELECT resources.id FROM"
	for _, query := range []string{
		`type = resource COUNT_IF(fileSize > 5 OR name = "x") AS n`,
		`type = resource PERCENT_IF(notes.name != "Untitled") AS n`,
	} {
		if got := sql(true, query); strings.Contains(got, ids) || !strings.Contains(got, "CASE WHEN (") {
			t.Errorf("PostgreSQL, %s: %s", query, got)
		}
		if got := strings.ReplaceAll(sql(false, query), "`", ""); !strings.Contains(got, ids) {
			t.Errorf("SQLite, %s: %s", query, got)
		}
	}
	// Per row, only the index of the link is right, whatever the values are.
	if got := sql(true, `type = group COUNT_IF(ownResources != "Untitled") AS n`); !strings.Contains(got, ")) IS TRUE)") {
		t.Errorf("a link: %s", got)
	}
	// Without its index a text search reads every text.
	if got := strings.ReplaceAll(sql(true, `type = resource COUNT_IF(TEXT ~ "invoice" AND fileSize > 5) AS n`), `"`, ""); !strings.Contains(got, ids) {
		t.Errorf("a text search: %s", got)
	}
}
