package application_context

import (
	"errors"
	"fmt"
	"path"
	"reflect"
	"sort"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/application_context/validation"
	"mahresources/models"
)

// MaxEntityNameLength is the maximum allowed length for entity names.
// Names longer than this are rejected to prevent database bloat and rendering issues.
const MaxEntityNameLength = 1000

// ValidateEntityName checks that a name is well-formed for the given entity type.
//
// A name is rejected if it:
//   - exceeds MaxEntityNameLength bytes
//   - contains NUL bytes, C0 controls (except TAB), C1 controls, CR/LF,
//     or Unicode directional overrides/isolates (BH-019)
//
// Empty names are accepted here so that callers preserving backward-compatible
// "name is optional on update" semantics can continue to do so; callers that
// require a non-empty name must still check for that themselves (the existing
// call sites do, and they check before invoking this function).
func ValidateEntityName(name, entityType string) error {
	if len(name) > MaxEntityNameLength {
		return fmt.Errorf("%s name must not exceed %d characters", entityType, MaxEntityNameLength)
	}
	// Allow empty names through — the existing "name optional on update"
	// semantics in some context files rely on that. Non-empty names must
	// pass the control-character / bidi-override checks.
	if name == "" {
		return nil
	}
	if _, err := validation.SanitizeEntityName(name); err != nil {
		return fmt.Errorf("%s %s", entityType, err.Error())
	}
	return nil
}

func TrimEntityName(name string) string {
	if len(name) <= MaxEntityNameLength {
		return name
	}

	ext := path.Ext(name)
	if ext != "" && len(ext) < MaxEntityNameLength {
		stemLimit := MaxEntityNameLength - len(ext)
		return trimStringBytes(name[:len(name)-len(ext)], stemLimit) + ext
	}

	return trimStringBytes(name, MaxEntityNameLength)
}

func trimStringBytes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for i := range value {
		if i >= limit {
			return value[:i]
		}
	}
	return value[:limit]
}

// ValidateAssociationIDs checks that all given IDs exist in the database for the model type T.
// It locks nothing, so a delete can commit after it. A writer that goes on to link
// the ids must do so through appendLinks: GORM's plain Append and Replace upsert
// the target, and on Postgres a row deleted in between is recreated as a blank
// stub (#124).
func ValidateAssociationIDs[T any](db *gorm.DB, ids []uint, entityName string) error {
	if len(ids) == 0 {
		return nil
	}
	unique := make(map[uint]bool)
	for _, id := range ids {
		unique[id] = true
	}
	uniqueSlice := make([]uint, 0, len(unique))
	for id := range unique {
		uniqueSlice = append(uniqueSlice, id)
	}
	var count int64
	if err := db.Model(new(T)).Where("id IN ?", uniqueSlice).Count(&count).Error; err != nil {
		return err
	}
	if int(count) != len(uniqueSlice) {
		return fmt.Errorf("one or more %s not found", entityName)
	}
	return nil
}

// ValidateAndLockAssociationIDs is ValidateAssociationIDs that also holds the
// rows it validated for the rest of the transaction.
//
// A plain COUNT is a check-then-act. On Postgres READ COMMITTED a delete
// committing between it and the write that follows is immediately visible, and
// GORM's Association.Append upserts its target — so the association write
// *recreates* the deleted row as a blank stub carrying nothing but the id, and
// no foreign key objects because by then it exists again. SQLite's snapshot
// isolation masks that, which is exactly why it needs saying out loud here.
//
// SELECT ... FOR UPDATE closes the window: the delete blocks until this
// transaction ends. The lock clause is Postgres-only — SQLite serializes writers
// already, and rejects the syntax.
//
// Aggregates cannot be locked, so this selects the ids rather than counting
// them.
func ValidateAndLockAssociationIDs[T any](db *gorm.DB, ids []uint, entityName string) error {
	return validateAndLockIDs(db, new(T), ids, entityName)
}

// validateAndLockIDs is the non-generic core of
// ValidateAndLockAssociationIDs, so callers holding a model value rather than a
// type parameter (the mass edit's spec-driven op table) get the same
// sorted-then-locked existence check.
func validateAndLockIDs(db *gorm.DB, model any, ids []uint, entityName string) error {
	// The comparison is against the DEDUPLICATED count: lockIDs dedupes (the
	// original implementation did too), and a caller legitimately passing the
	// same id twice would otherwise be falsely refused.
	seen := make(map[uint]struct{}, len(ids))
	for _, id := range ids {
		seen[id] = struct{}{}
	}
	found, err := lockIDs(db, model, ids)
	if err != nil {
		return err
	}
	if len(found) != len(seen) {
		return fmt.Errorf("one or more %s not found", entityName)
	}
	return nil
}

// lockIDs is validateAndLockIDs without the verdict: it returns the ids that
// resolved (sorted ascending, locked on Postgres), so a caller that unions
// several requirements into one lock statement can still attribute a failure
// to the right one WITHOUT re-querying — re-querying a failed phase with the
// lock clause could acquire fresh, out-of-order row locks on the failure path.
func lockIDs(db *gorm.DB, model any, ids []uint) ([]uint, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	unique := make(map[uint]bool, len(ids))
	for _, id := range ids {
		unique[id] = true
	}
	uniqueSlice := make([]uint, 0, len(unique))
	for id := range unique {
		uniqueSlice = append(uniqueSlice, id)
	}

	// Sorted, and locked in that order. Two transactions taking the same row
	// locks in opposite orders deadlock, and uniqueSlice comes from a map, whose
	// iteration order Go deliberately randomises — so without this, two uploads
	// naming the same two tags could pick opposite orders and Postgres would
	// abort one with 40P01.
	sort.Slice(uniqueSlice, func(i, j int) bool { return uniqueSlice[i] < uniqueSlice[j] })

	query := db.Model(model).Where("id IN ?", uniqueSlice).Order("id")
	if db.Dialector.Name() == "postgres" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}

	var found []uint
	if err := query.Pluck("id", &found).Error; err != nil {
		return nil, err
	}
	return found, nil
}

// appendLinks writes the carrier's many2many join rows for rows WITHOUT
// upserting the rows themselves. GORM's plain Association.Append first runs
// INSERT ... ON CONFLICT DO NOTHING on each target, so on Postgres a row deleted
// after the writer validated it was recreated as a blank stub carrying only its
// id, attributed to the caller and outside every subtree (#124). With the
// target upsert omitted, a delete that wins the race can at most leave a join
// row whose far row is gone (a preload fetches far rows by id and skips it),
// and nothing comes back to life.
//
// GORM's many2many Append also saves the carrier's WHOLE association slice, not
// only rows, so a carrier preloaded before a concurrent unlink would re-insert
// that link (a scoped edit keeps unseen links in the slice; clearLinks deletes
// only the visible ones). The write therefore goes through a copy of the
// carrier that holds only its primary key, and the rows it appended are then
// added to the caller's slice, as Append would have.
//
// The app's own migrations create no join-table foreign keys (Postgres migrates
// with DisableForeignKeyConstraintWhenMigrating), but a database can carry
// them. There a target deleted after it was validated fails the join insert,
// and that is reported as ErrLinkTargetGone rather than as a server fault.
func appendLinks(tx *gorm.DB, carrier any, assoc string, rows any) error {
	src := reflect.ValueOf(carrier)
	if src.Kind() != reflect.Pointer || src.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("appendLinks: carrier must be a pointer to a struct, got %T", carrier)
	}
	idOnly := reflect.New(src.Elem().Type())
	idField := idOnly.Elem().FieldByName("ID")
	if !idField.IsValid() {
		return fmt.Errorf("appendLinks: %T has no ID field", carrier)
	}
	idField.Set(src.Elem().FieldByName("ID"))
	if err := tx.Model(idOnly.Interface()).Omit(assoc + ".*").Association(assoc).Append(rows); err != nil {
		if isForeignKeyError(err) {
			return fmt.Errorf("%w: %v", ErrLinkTargetGone, err)
		}
		return err
	}
	dst := src.Elem().FieldByName(assoc)
	dst.Set(reflect.AppendSlice(dst, idOnly.Elem().FieldByName(assoc)))
	return nil
}

// ErrLinkTargetGone reports a link to an entity that was deleted after the
// request validated it (see appendLinks).
var ErrLinkTargetGone = errors.New("a linked entity no longer exists")

// BuildAssociationSlice converts a slice of IDs to a slice of model structs.
// The factory function creates a model instance from an ID.
func BuildAssociationSlice[T any](ids []uint, factory func(uint) T) []T {
	result := make([]T, len(ids))
	for i, id := range ids {
		result[i] = factory(id)
	}
	return result
}

// BuildAssociationSlicePtr converts a slice of IDs to a slice of model struct pointers.
// The factory function creates a model instance pointer from an ID.
func BuildAssociationSlicePtr[T any](ids []uint, factory func(uint) *T) []*T {
	result := make([]*T, len(ids))
	for i, id := range ids {
		result[i] = factory(id)
	}
	return result
}

// Factory functions for creating model instances from IDs

func TagFromID(id uint) models.Tag {
	return models.Tag{ID: id}
}

func TagPtrFromID(id uint) *models.Tag {
	return &models.Tag{ID: id}
}

func GroupFromID(id uint) models.Group {
	return models.Group{ID: id}
}

func GroupPtrFromID(id uint) *models.Group {
	return &models.Group{ID: id}
}

func NoteFromID(id uint) models.Note {
	return models.Note{ID: id}
}

func NotePtrFromID(id uint) *models.Note {
	return &models.Note{ID: id}
}

func ResourceFromID(id uint) models.Resource {
	return models.Resource{ID: id}
}

func ResourcePtrFromID(id uint) *models.Resource {
	return &models.Resource{ID: id}
}

// deduplicateUints returns a new slice with duplicate values removed, preserving order.
func deduplicateUints(ids []uint) []uint {
	seen := make(map[uint]struct{}, len(ids))
	result := make([]uint, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			result = append(result, id)
		}
	}
	return result
}
