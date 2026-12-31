package models

import (
	"gorm.io/gorm"
	"mahresources/constants"
)

// groupStatsIndexes support single-query group statistics on large libraries:
//   - group_tags' primary key is (tag_id, group_id) because Tag AutoMigrates
//     before Group; (group_id, tag_id) turns tag counting and Group.Tags
//     preloads into covering/index-only scans.
//   - (owner_id, file_size) on resources turns COUNT(*) + SUM(file_size) over
//     a group's subtree into an index-only scan without random heap lookups.
var groupStatsIndexes = []plannedIndex{
	{"idx__group_tags__group_id_tag_id", "group_tags", "group_id, tag_id"},
	{"idx__resources__owner_id_file_size", "resources", "owner_id, file_size"},
}

// groupStatsIndexLockKey shares the resources-table Postgres advisory lock so
// multiple servers never run CREATE INDEX CONCURRENTLY ON resources at once.
const groupStatsIndexLockKey = constants.ResourceTableIndexBuildLockKey

// EnsureGroupStatsIndexes creates the missing group-statistics indexes:
// CONCURRENTLY on PostgreSQL (non-blocking), and synchronously on SQLite.
func EnsureGroupStatsIndexes(db *gorm.DB) error {
	return ensurePlannedIndexes(db, "group statistics indexes", groupStatsIndexLockKey, groupStatsIndexes)
}

// EnsureGroupStatsIndexesOnOwnConnection runs EnsureGroupStatsIndexes on
// PostgreSQL through a dedicated connection so startup is never blocked.
func EnsureGroupStatsIndexesOnOwnConnection(dsn string) error {
	return onOwnConnection(dsn, "group statistics index", EnsureGroupStatsIndexes)
}
