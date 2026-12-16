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
	// The snapshot must outlive this process: a rebuild commits before any later
	// step runs, so a crash or failure after it leaves only the lowered marks for
	// the next boot to snapshot. Journal the high-water marks first, never
	// lowering what an interrupted earlier boot already journaled.
	if err := journalSQLiteSequences(db, before); err != nil {
		return err
	}
	journaled, err := readSequenceJournal(db)
	if err != nil {
		return err
	}
	for name, seq := range journaled {
		if seq > before[name] {
			before[name] = seq
		}
	}
	migrateErr := migrate()
	restoreErr := restoreSQLiteSequences(db, before)
	if migrateErr != nil {
		return migrateErr // the journal stays for the next boot
	}
	if restoreErr != nil {
		return restoreErr
	}
	if err := db.Exec("DELETE FROM " + SequenceJournalTable).Error; err != nil {
		return fmt.Errorf("models: clear the sequence journal: %w", err)
	}
	return nil
}

// SequenceJournalTable (SQLite only) is deliberately not a GORM model: AutoMigrate never
// rebuilds or drops it.
const SequenceJournalTable = "mahresources_sequence_marks"

func journalSQLiteSequences(db *gorm.DB, marks map[string]int64) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("CREATE TABLE IF NOT EXISTS " + SequenceJournalTable + " (name TEXT PRIMARY KEY, seq INTEGER NOT NULL)").Error; err != nil {
			return fmt.Errorf("models: create the sequence journal: %w", err)
		}
		for name, seq := range marks {
			if err := tx.Exec("INSERT INTO "+SequenceJournalTable+" (name, seq) VALUES (?, ?) ON CONFLICT(name) DO UPDATE SET seq = MAX(seq, excluded.seq)", name, seq).Error; err != nil {
				return fmt.Errorf("models: journal the sequence of %s: %w", name, err)
			}
		}
		return nil
	})
}

func readSequenceJournal(db *gorm.DB) (map[string]int64, error) {
	var rows []struct {
		Name string
		Seq  int64
	}
	if err := db.Raw("SELECT name, seq FROM " + SequenceJournalTable).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("models: read the sequence journal: %w", err)
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.Name] = r.Seq
	}
	return out, nil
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
