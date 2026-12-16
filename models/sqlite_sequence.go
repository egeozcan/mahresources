package models

import (
	"fmt"

	"gorm.io/gorm"
)

// PreserveSQLiteSequences runs migrate and then puts back any AUTOINCREMENT
// high-water mark it lowered.
//
// SQLite keeps "never reissue an id" in sqlite_sequence. GORM's SQLite migrator
// changes a column or a constraint by rebuilding the table (create a copy,
// INSERT ... SELECT, DROP, RENAME); the DROP deletes the table's sqlite_sequence
// row and the copy re-seeds it from MAX(id). Had the highest row been deleted,
// its id is issued again. For users that hands the new account the deleted
// account's kept tombstones (its Job pin guard), so every table's mark is
// raised back to at least what it was. Postgres sequences are unaffected.
func PreserveSQLiteSequences(db *gorm.DB, migrate func() error) error {
	if db.Dialector.Name() != "sqlite" {
		return migrate()
	}
	before, err := readSQLiteSequences(db)
	if err != nil {
		return err
	}
	if err := migrate(); err != nil {
		return err
	}
	return restoreSQLiteSequences(db, before)
}

func readSQLiteSequences(db *gorm.DB) (map[string]int64, error) {
	seqs := map[string]int64{}
	var present int64
	if err := db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'sqlite_sequence'").Scan(&present).Error; err != nil {
		return nil, fmt.Errorf("models: look for sqlite_sequence: %w", err)
	}
	if present == 0 {
		return seqs, nil
	}
	var rows []struct {
		Name string
		Seq  int64
	}
	if err := db.Raw("SELECT name, seq FROM sqlite_sequence").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("models: read sqlite_sequence: %w", err)
	}
	for _, r := range rows {
		if r.Seq > seqs[r.Name] {
			seqs[r.Name] = r.Seq
		}
	}
	return seqs, nil
}

func restoreSQLiteSequences(db *gorm.DB, before map[string]int64) error {
	if len(before) == 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for name, seq := range before {
			var tables int64
			if err := tx.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&tables).Error; err != nil {
				return fmt.Errorf("models: look for table %s: %w", name, err)
			}
			if tables == 0 {
				continue // the migration dropped the table; nothing to protect
			}
			if err := tx.Exec("UPDATE sqlite_sequence SET seq = ? WHERE name = ? AND seq < ?", seq, name, seq).Error; err != nil {
				return fmt.Errorf("models: restore the sequence of %s: %w", name, err)
			}
			if err := tx.Exec("INSERT INTO sqlite_sequence (name, seq) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = ?)", name, seq, name).Error; err != nil {
				return fmt.Errorf("models: restore the sequence of %s: %w", name, err)
			}
		}
		return nil
	})
}
