package models

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// previewIndexes give previews a resource_id-leading composite index
// (resource_id, width, height) matching both per-resource scans/deletes and
// exact (resource_id, width, height) thumbnail lookups. It supersedes the old
// idx_preview_lookup (width, height, resource_id) index.
var previewIndexes = []plannedIndex{
	{"idx_preview_resource_dims", "previews", "resource_id, width, height"},
}

// obsoletePreviewLookupIndex is the legacy (width, height, resource_id) index
// previously created via GORM struct tags on Preview. It is dropped only after
// idx_preview_resource_dims is built and verified valid.
const obsoletePreviewLookupIndex = "idx_preview_lookup"

// previewIndexLockKey is the PostgreSQL advisory lock one server holds while
// it builds idx_preview_resource_dims and drops idx_preview_lookup on previews.
// previews is separate from resources/notes/groups, so it uses its own lock.
const previewIndexLockKey = int64(0x4D52505256494458)

// EnsurePreviewIndexes creates idx_preview_resource_dims on previews and drops
// the superseded idx_preview_lookup once the new index is verified valid.
//
// Like EnsureJobFilterIndexes, this runs outside AutoMigrate so PostgreSQL
// builds the new index and drops the old one CONCURRENTLY without blocking
// writes on a large previews table. On SQLite it runs synchronously before
// serving.
func EnsurePreviewIndexes(db *gorm.DB) error {
	switch db.Dialector.Name() {
	case "postgres":
		return db.Connection(func(conn *gorm.DB) error {
			conn = conn.Session(&gorm.Session{})
			if err := pollAdvisoryLock(conn, previewIndexLockKey); err != nil {
				return fmt.Errorf("lock preview indexes: %w", err)
			}
			defer conn.Exec("SELECT pg_advisory_unlock(?)", previewIndexLockKey)
			plannedNames := make(map[string]bool, len(previewIndexes))
			for _, index := range previewIndexes {
				plannedNames[index.name] = true
			}
			verified := make(map[string]bool, len(previewIndexes))
			for _, index := range previewIndexes {
				if err := ensurePostgresPlannedIndex(conn, plannedIndexSpec{plannedIndex: index}, plannedNames, verified); err != nil {
					return err
				}
				verified[index.name] = true
			}
			return dropObsoletePostgresPreviewIndex(conn)
		})
	default:
		if err := ensurePlannedIndexes(db, "preview indexes", previewIndexLockKey, previewIndexes); err != nil {
			return err
		}
		return dropObsoleteSQLitePreviewIndex(db)
	}
}

// EnsurePreviewIndexesOnOwnConnection is EnsurePreviewIndexes on PostgreSQL
// through a one-connection handle of its own, for the reason
// EnsureJobFilterIndexesOnOwnConnection gives.
func EnsurePreviewIndexesOnOwnConnection(dsn string) error {
	return onOwnConnection(dsn, "preview index", EnsurePreviewIndexes)
}

func dropObsoletePostgresPreviewIndex(conn *gorm.DB) error {
	target := previewIndexes[0]
	var verified []struct {
		Valid bool
		Def   string
	}
	if err := conn.Raw(`SELECT i.indisvalid AS valid, pg_get_indexdef(i.indexrelid) AS def
		FROM pg_class c
		JOIN pg_index i ON i.indexrelid = c.oid
		WHERE c.relname = ? AND i.indrelid = ?::regclass`,
		target.name, target.table).Scan(&verified).Error; err != nil {
		return fmt.Errorf("verify %s: %w", target.name, err)
	}
	if len(verified) != 1 || !verified[0].Valid || strings.HasPrefix(verified[0].Def, "CREATE UNIQUE") || !target.definitionMatches(verified[0].Def) {
		return fmt.Errorf("verify %s: index is missing or invalid after build", target.name)
	}

	var obsolete []struct {
		Qualified string
	}
	if err := conn.Raw(`SELECT format('%I.%I', n.nspname, c.relname) AS qualified
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_index i ON i.indexrelid = c.oid
		WHERE c.relname = ? AND i.indrelid = ?::regclass`,
		obsoletePreviewLookupIndex, target.table).Scan(&obsolete).Error; err != nil {
		return fmt.Errorf("inspect %s: %w", obsoletePreviewLookupIndex, err)
	}
	for _, idx := range obsolete {
		if err := conn.Exec("DROP INDEX CONCURRENTLY IF EXISTS " + idx.Qualified).Error; err != nil {
			return fmt.Errorf("drop %s: %w", obsoletePreviewLookupIndex, err)
		}
	}
	return nil
}

func dropObsoleteSQLitePreviewIndex(db *gorm.DB) error {
	target := previewIndexes[0]
	ok, err := sqlitePlainIndexMatches(db, target)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("verify %s: index is missing or invalid after build", target.name)
	}

	var existing []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'index' AND name = ? AND tbl_name = ?",
		obsoletePreviewLookupIndex, target.table).Scan(&existing).Error; err != nil {
		return fmt.Errorf("inspect %s: %w", obsoletePreviewLookupIndex, err)
	}
	if len(existing) == 0 {
		return nil
	}
	if err := db.Exec("DROP INDEX IF EXISTS " + obsoletePreviewLookupIndex).Error; err != nil {
		return fmt.Errorf("drop %s: %w", obsoletePreviewLookupIndex, err)
	}
	return nil
}

func sqlitePlainIndexMatches(db *gorm.DB, index plannedIndex) (bool, error) {
	var table []string
	if err := db.Raw("SELECT tbl_name FROM sqlite_master WHERE type = 'index' AND name = ?", index.name).Scan(&table).Error; err != nil {
		return false, fmt.Errorf("inspect %s: %w", index.name, err)
	}
	if len(table) != 1 || table[0] != index.table {
		return false, nil
	}
	var columns []string
	if err := db.Raw("SELECT name FROM pragma_index_info(?) ORDER BY seqno", index.name).Scan(&columns).Error; err != nil {
		return false, fmt.Errorf("inspect %s: %w", index.name, err)
	}
	if strings.Join(columns, ", ") != index.columns {
		return false, nil
	}
	var plain []bool
	if err := db.Raw(`SELECT "unique" = 0 AND partial = 0 FROM pragma_index_list(?) WHERE name = ?`, table[0], index.name).Scan(&plain).Error; err != nil {
		return false, fmt.Errorf("inspect %s: %w", index.name, err)
	}
	return len(plain) == 1 && plain[0], nil
}
