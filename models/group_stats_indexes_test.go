package models

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"mahresources/constants"
)

func TestGroupStatsIndexLockKeyMatchesResourceTableLock(t *testing.T) {
	if groupStatsIndexLockKey != constants.ResourceTableIndexBuildLockKey {
		t.Fatalf("groupStatsIndexLockKey = %d, want ResourceTableIndexBuildLockKey (%d)",
			groupStatsIndexLockKey, constants.ResourceTableIndexBuildLockKey)
	}
}

func TestEnsureGroupStatsIndexesSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Tag{}, &Group{}, &ResourceCategory{}, &Resource{}))

	require.NoError(t, EnsureGroupStatsIndexes(db))
	// Idempotent second pass.
	require.NoError(t, EnsureGroupStatsIndexes(db))

	var count int64
	require.NoError(t, db.Raw(`
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND name IN ('idx__group_tags__group_id_tag_id', 'idx__resources__owner_id_file_size')
	`).Scan(&count).Error)
	require.Equal(t, int64(2), count)
}
