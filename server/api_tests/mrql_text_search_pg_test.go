//go:build postgres

package api_tests

import (
	"strings"
	"testing"

	"mahresources/fts"

	"gorm.io/gorm"
)

func TestMRQLTextSearchOverRealIndexPostgres(t *testing.T) {
	tc := SetupPostgresTestEnv(t)
	runMRQLTextSearch(t, tc, true)

	// Both halves of a prefix word can use an index.
	if err := fts.EnsureSimpleIndexes(tc.DB); err != nil {
		t.Fatal(err)
	}
	filter, args := fts.ParseTextSearch("the photogr*").PostgresFilter("notes")
	var plan []string
	if err := tc.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL enable_seqscan = off").Error; err != nil {
			return err
		}
		return tx.Raw("EXPLAIN SELECT id FROM notes WHERE "+filter, args...).Scan(&plan).Error
	}); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(plan, "\n")
	for _, name := range []string{"idx_notes_fts ", "idx_notes_fts_simple "} {
		if !strings.Contains(text+" ", name) {
			t.Errorf("the plan does not use %s:\n%s", name, text)
		}
	}
}

func TestMRQLTextSearchWithoutIndexPostgres(t *testing.T) {
	runMRQLTextSearch(t, SetupPostgresTestEnv(t), false)
}

func TestMRQLExplainHidesTextMatchesPostgres(t *testing.T) {
	runMRQLExplainHidesTextMatches(t, SetupPostgresTestEnv(t))
}
