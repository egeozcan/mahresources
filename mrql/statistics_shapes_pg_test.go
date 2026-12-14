//go:build postgres

package mrql

import (
	"testing"

	"gorm.io/gorm"
)

// setupPostgresStatsDB is setupPostgresTestDB with meta as jsonb, the column
// type production uses (the shared harness declares plain json, which keeps the
// original number text instead of normalizing it).
func setupPostgresStatsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupPostgresTestDB(t)
	for _, table := range []string{"resources", "notes", "groups"} {
		if err := db.Exec(`ALTER TABLE ` + table + ` ALTER COLUMN meta TYPE jsonb USING meta::jsonb`).Error; err != nil {
			t.Fatalf("meta to jsonb on %s: %v", table, err)
		}
	}
	return db
}

func TestStatisticsShapes_PG(t *testing.T) {
	for name, fn := range map[string]func(*testing.T, *gorm.DB){
		"percent denominator and .count key under scope": runShapePercentCountKeyScoped,
		"count key groups by ordinal":                    runShapeCountKeyGroupsByOrdinal,
		"count inside aggregates":                        runShapeCountInsideAggregate,
		"numeric meta rule table":                        runShapeNumericMetaRule,
		"numeric meta rule fuzz":                         runShapeNumericMetaRuleFuzz,
	} {
		t.Run(name, func(t *testing.T) { fn(t, setupPostgresStatsDB(t)) })
	}
}

func TestSumIntegerColumnIsInt64_PG(t *testing.T) {
	runSumIntegerColumnIsInt64(t, setupPostgresStatsDB(t))
}

func TestSumAvgMetaFollowNumericRule_PG(t *testing.T) {
	runSumAvgMetaFollowNumericRule(t, setupPostgresStatsDB(t))
}

func TestDateBucketsAreUTC_PG(t *testing.T) {
	db := setupPostgresStatsDB(t)
	runDateBucketsAreUTC(t, db, func(fn func(*gorm.DB)) {
		if err := db.Connection(func(tx *gorm.DB) error {
			if err := tx.Exec(`SET TIME ZONE 'America/Sao_Paulo'`).Error; err != nil {
				return err
			}
			fn(tx)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
}
