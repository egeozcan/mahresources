package mrql

import (
	"testing"

	"gorm.io/gorm"
)

// EmptySummaryRow is what the database answers when nothing matches.
func TestEmptySummaryRow(t *testing.T) { runEmptySummaryRow(t, setupTestDB(t)) }

func runEmptySummaryRow(t *testing.T, db *gorm.DB) {
	for _, tail := range []string{
		`COUNT() AS n COUNT(name) AS o COUNT(DISTINCT contentType) AS d COUNT_IF(fileSize > 1) AS c SUM(fileSize) MIN(created) AVG(width) MEDIAN(width) STDDEV(width)`,
		`COUNT() LIMIT 0`, `COUNT() OFFSET 1`, `COUNT() LIMIT 1 OFFSET 0`,
		`COUNT() HAVING COUNT() = 0`, `COUNT() HAVING COUNT() > 0`, `COUNT() HAVING NOT COUNT() > 0`, `COUNT() HAVING COUNT() != 1`,
		`COUNT() HAVING SUM(fileSize) > 0`, `COUNT() HAVING NOT SUM(fileSize) > 0`, `COUNT() HAVING SUM(fileSize) > 0 OR COUNT() <= 0`,
		`COUNT() HAVING SUM(fileSize) > 0 AND COUNT() >= 0`, `COUNT() HAVING NOT (SUM(fileSize) > 0 AND COUNT() > 0)`, `COUNT() HAVING COUNT() < 1`,
	} {
		query := `type = resource AND name = "no such name" ` + tail
		q := mustParse(t, query)
		if err := Validate(q); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		row, ok := EmptySummaryRow(q)
		rows := dateRows(t, db, query, TranslateOptions{})
		if ok != (len(rows) == 1) {
			t.Errorf("%s: ok = %v, the database gives %v", tail, ok, rows)
			continue
		}
		if !ok {
			continue
		}
		if len(row) != len(rows[0]) {
			t.Errorf("%s: %v, the database gives %v", tail, row, rows[0])
		}
		for name, value := range rows[0] {
			got, has := row[name]
			if !has || (got == nil) != (value == nil) || value != nil && asFloat(t, value) != 0 {
				t.Errorf("%s: %s is %v, the database gives %v", tail, name, got, value)
			}
		}
	}
	if _, ok := EmptySummaryRow(mustParse(t, `type = resource GROUP BY name COUNT()`)); ok {
		t.Error("a GROUP BY has no row without matches")
	}
}
