//go:build postgres

package mrql

import (
	"strings"
	"testing"

	"mahresources/fts"
)

// The plan of a prefix search holds its tsquery as a constant, which the
// planner can look up in the statistics of the text.
func TestPG_TextPrefixIsAConstant(t *testing.T) {
	db := setupTextSearchPG(t)
	for word, want := range map[string]string{
		`photogr*`:   `'photogr':* | 'photogr':*`,
		`Covid-19*`:  `'-19':* & 'covid':* | 'covid-19':*`,
		`img_0*`:     `'0':* & 'img':* | 'img_0':*`,
		`o'brien*`:   `'brien':* & 'o':* | 'o''brien':*`,
		`back\slas*`: `'back':* & 'slas':* | 'back slas':*`,
		`x.org/a&b*`: `'/a&b':* & 'x.org':* & 'x.org/a&b':* | 'x.org/a&b':*`,
		`<br>ab*`:    `'ab':* | '<br>ab':*`,
	} {
		filter, args := fts.ParseTextSearch(word).PostgresFilter("resources")
		var plan []string
		if err := db.Raw("EXPLAIN SELECT id FROM resources WHERE "+filter, args...).Scan(&plan).Error; err != nil {
			t.Fatalf("%s: %v", word, err)
		}
		text := strings.Join(plan, "\n")
		if constant := "'" + strings.ReplaceAll(want, "'", "''") + "'::tsquery"; !strings.Contains(text, constant) || strings.Contains(text, "Plan 1") {
			t.Errorf("%s: want the constant %s in\n%s", word, constant, text)
		}
	}
}
