package shortcodes

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"mahresources/models/sqlitestats"
	"mahresources/mrql"
)

// A query over meta.<key> and a [conditional] on the same value agree about
// days, now and offsets, except where dateRuleCases says why not.
func TestConditionalDatesAgreeWithMRQL(t *testing.T) {
	db, err := gorm.Open(&sqlite.Dialector{DriverName: sqlitestats.TestDriverName, DSN: ":memory:"}, &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY, meta TEXT)`).Error)
	now, err := time.ParseInLocation("2006-01-02T15:04:05", dateRuleClock, mustZone(t, dateRuleZone))
	require.NoError(t, err)

	for _, tc := range dateRuleCases {
		require.NoError(t, db.Exec(`DELETE FROM notes`).Error)
		require.NoError(t, db.Exec(`INSERT INTO notes VALUES (1, json_object('v', ?))`, tc.value).Error)
		var differs []string
		for condition, want := range map[string]bool{
			`< TODAY()`: tc.beforeToday, `> TODAY()`: tc.afterToday, `= TODAY()`: tc.onToday,
			`< NOW()`: tc.beforeNow, `> NOW()`: tc.afterNow,
			`< +7d`: tc.beforePlus7, `> +7d`: tc.afterPlus7, `= +7d`: tc.onPlus7,
			`< -7d`: tc.beforeLess7, `> -7d`: tc.afterLess7, `= -7d`: tc.onLess7,
		} {
			q, err := mrql.Parse(`type = note AND meta.v ` + condition)
			require.NoError(t, err)
			require.NoError(t, mrql.Validate(q))
			tx, err := mrql.TranslateWithOptions(q, db, mrql.TranslateOptions{Now: now})
			require.NoError(t, err)
			var ids []int
			require.NoError(t, tx.Table("notes").Pluck("notes.id", &ids).Error)
			if got := len(ids) == 1; got != want {
				differs = append(differs, fmt.Sprintf("%s is %t", condition, got))
			}
		}
		if tc.mrql == "" {
			assert.Empty(t, differs, "meta.v = %q, MRQL %s", tc.value, strings.Join(differs, ", "))
		} else {
			assert.NotEmpty(t, differs, "meta.v = %q no longer differs from [conditional]; drop its note", tc.value)
		}
	}
}
