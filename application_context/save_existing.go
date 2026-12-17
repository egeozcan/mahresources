package application_context

import (
	"context"
	"errors"
	"reflect"

	"gorm.io/gorm"
)

// errSaveExistingZeroKey is saveExisting's refusal of a row with no key, which
// is a create: use Create.
var errSaveExistingZeroKey = errors.New("saveExisting: the row has no primary key; use Create")

// saveExisting writes every column of value, a row read earlier, exactly as
// GORM's Save does on its update path (associations and Omits included), and
// returns gorm.ErrRecordNotFound when no row matched: deleted since it was
// read, or outside the caller's scope (the scope callback narrows the UPDATE).
//
// Save itself must not be used for that. When its UPDATE matches no row, Save
// falls back to INSERT ... ON CONFLICT DO UPDATE, so a row deleted while the
// writer held it comes back under its old id, with its old columns and none of
// its links (a tag deleted under UpdateTag, a block under UpdateBlockState).
// Selecting "*" explicitly, which is what Save selects on that path anyway,
// turns the fallback off. internal/arch/gorm_save_test.go keeps Save out of
// production code: a new row goes through Create, an existing one through
// this, and an intended upsert says so with clause.OnConflict.
func saveExisting(db *gorm.DB, value any) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(value); err != nil {
		return err
	}
	c := db.Statement.Context
	if c == nil {
		c = context.Background()
	}
	row := reflect.Indirect(reflect.ValueOf(value))
	for _, field := range stmt.Schema.PrimaryFields {
		if _, zero := field.ValueOf(c, row); zero {
			return errSaveExistingZeroKey
		}
	}
	res := db.Select("*").Save(value)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
