package models

import (
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"
	"mahresources/constants"
)

const medianOfOneAndTwo = `SELECT mrql_percentile(x, 50) FROM (SELECT column1 AS x FROM (VALUES (1),(2)))`

// The production driver (PRAGMAs, the BEGIN IMMEDIATE wrapper and the
// statistics functions) answers MEDIAN on every connection of the pool and
// inside a read-only transaction, which runs under PRAGMA query_only.
func TestProductionSQLiteDriverHasStatisticsFunctions(t *testing.T) {
	db, _, err := CreateDatabaseConnection(constants.DbTypeSqlite, filepath.Join(t.TempDir(), "stats.db"), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { sqlDB.Close() })

	var median float64
	if err := db.Raw(medianOfOneAndTwo).Scan(&median).Error; err != nil || median != 1.5 {
		t.Fatalf("median on the pool = %v, %v", median, err)
	}

	err = db.Transaction(func(tx *gorm.DB) error {
		median = 0
		if err := tx.Raw(medianOfOneAndTwo).Scan(&median).Error; err != nil {
			return err
		}
		// While that transaction holds one connection, this runs on a second one.
		var other float64
		if err := db.Raw(medianOfOneAndTwo).Scan(&other).Error; err != nil || other != 1.5 {
			t.Errorf("median on a second connection = %v, %v", other, err)
		}
		return nil
	}, ReadOnlyTxOptions(db)...)
	if err != nil || median != 1.5 {
		t.Fatalf("median in a read-only transaction = %v, %v", median, err)
	}
}

// Saved raw SQL is written by users; the mrql_* helpers are not an API it gets.
func TestSavedSQLDriverHasNoStatisticsFunctions(t *testing.T) {
	db, err := CreateReadOnlyDatabaseConnection("sqlite", filepath.Join(t.TempDir(), "ro.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var median float64
	err = db.Get(&median, medianOfOneAndTwo)
	if err == nil {
		t.Fatalf("the saved-SQL handle answered %v; it must not have the statistics functions", median)
	}
	if !strings.Contains(err.Error(), "mrql_percentile") && !strings.Contains(err.Error(), "not authorized") {
		t.Logf("refused with: %v", err)
	}
}
