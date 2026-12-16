package mrql

import (
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// runNoteMRQLUnvalidated is runNoteMRQL minus Validate: it feeds the parsed AST
// straight to the translator, so a fallback that passes an unknown field's raw
// name through as a column shows up as a result row instead of a rejection.
func runNoteMRQLUnvalidated(db *gorm.DB, input string) ([]map[string]any, error) {
	q, err := Parse(input)
	if err != nil {
		return nil, err
	}
	q.EntityType = EntityNote
	if q.GroupBy != nil && len(q.GroupBy.Aggregates) > 0 {
		res, err := TranslateGroupBy(q, db, TranslateOptions{})
		if err != nil {
			return nil, err
		}
		return res.Rows, nil
	}
	if q.GroupBy != nil {
		return TranslateGroupByKeys(q, db, TranslateOptions{})
	}
	built, err := Translate(q, db)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := built.Select("notes.id").Order("notes.id").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// TestUnknownShareTokenFieldNeverReachesSQL (#167): share_token is not an MRQL
// field (only the derived `shared` is). Spelled as the raw column in any
// aggregate, GROUP BY, ORDER BY, HAVING, statistic or WHERE position, a query
// must be rejected by Validate, and the translator on its own (no Validate)
// must either refuse it or, if it runs, return no token.
func TestUnknownShareTokenFieldNeverReachesSQL(t *testing.T) {
	db := setupSharedTokenDB(t)
	const second = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"
	if err := db.Exec("UPDATE notes SET share_token = ? WHERE id = 2", second).Error; err != nil {
		t.Fatal(err)
	}

	templates := []string{
		`type = note %s = "x"`,
		`type = note %s != "x"`,
		`type = note %s ~ "x"`,
		`type = note %s IS NULL`,
		`type = note %s IN ("x")`,
		`type = note %s BETWEEN "a" AND "z"`,
		`type = note ORDER BY %s`,
		`type = note ORDER BY %s DESC`,
		`type = note GROUP BY %s COUNT()`,
		`type = note GROUP BY %s`,
		`type = note GROUP BY name COUNT() ORDER BY %s`,
		`type = note GROUP BY name COUNT(%s)`,
		`type = note GROUP BY name COUNT(DISTINCT %s)`,
		`type = note GROUP BY name MIN(%s)`,
		`type = note GROUP BY name MAX(%s)`,
		`type = note GROUP BY name SUM(%s)`,
		`type = note GROUP BY name AVG(%s)`,
		`type = note GROUP BY name COUNT() HAVING MAX(%s) >= "a"`,
		`type = note GROUP BY name COUNT() HAVING COUNT(%s) > 0`,
		`type = note GROUP BY name COUNT_IF(%s = "x")`,
		`type = note GROUP BY name COUNT() PERCENT_IF(%s = "x")`,
		`type = note GROUP BY name COUNT() PERCENT(%s)`,
		`type = note GROUP BY BIN(%s, 5) COUNT()`,
		`type = note COUNT(%s)`,
		`type = note COUNT(DISTINCT %s)`,
		`type = note MIN(%s)`,
		`type = note MAX(%s)`,
		`type = note SUM(%s)`,
		`type = note AVG(%s)`,
		`type = note MEDIAN(%s)`,
		`type = note STDDEV(%s)`,
		`type = note VARIANCE(%s)`,
		`type = note IQR(%s)`,
		`type = note PERCENTILE(%s, 90)`,
		`type = note PERCENT(%s)`,
		`type = note COUNT_IF(%s = "x")`,
		`type = note PERCENT_IF(%s = "x")`,
	}
	spellings := []string{`share_token`, `ShareToken`, `shareToken`, `notes.share_token`, `"share_token"`}

	noToken := func(label string, rows []map[string]any) {
		s := strings.ToLower(fmt.Sprint(rows))
		for _, tok := range []string{sharedTestToken, second} {
			if strings.Contains(s, strings.ToLower(tok)) {
				t.Errorf("%s returned the share token: %s", label, s)
			}
		}
	}

	for _, tmpl := range templates {
		for _, sp := range spellings {
			input := fmt.Sprintf(tmpl, sp)

			rows, err := runNoteMRQL(db, input)
			if err == nil {
				t.Errorf("Validate accepted %s (rows %v)", input, rows)
				noToken(input, rows)
			}

			rows, err = runNoteMRQLUnvalidated(db, input)
			if err == nil {
				// The translator ran it: it must not have read the token column.
				t.Errorf("translator without Validate accepted %s (rows %v)", input, rows)
				noToken(input+" (no Validate)", rows)
			}
		}
	}
}
