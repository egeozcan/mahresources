package application_context

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
)

// relationInScope reports whether both endpoints of a relation edge are visible
// under the current principal's scope.
//
// group_relations is not in scopeColumn (scoping.go), and it cannot be: subtree
// containment for an edge is a property of two columns, not one, so the ORM
// callbacks that confine groups, resources and notes never see it. GetRelation
// below has compensated for that on the read path since before this change; the
// write paths did not, which left every relation edge in the database renameable
// and deletable by any principal that could reach a write at all. A
// group-confined user reaches one whenever its own ordinary CRUD wakes a plugin
// hook, because mah.db exposes UpdateGroupRelation and DeleteGroupRelation.
//
// Both endpoints must be visible, not either: an edge whose far end is outside
// the subtree still describes a group the principal may not see, and renaming or
// deleting it is a write about that group. AddRelation already enforces this
// implicitly, by reading both groups through the scoped handle before inserting.
func (ctx *MahresourcesContext) relationInScope(relation *models.GroupRelation) bool {
	if !ctx.isScopedPrincipal() {
		return true
	}
	if relation == nil || relation.FromGroupId == nil || relation.ToGroupId == nil {
		// A dangling edge belongs to no subtree, so no scoped principal owns it.
		return false
	}
	// visibleGroupIDs, not GroupVisible: it reads the allow-list applyPrincipalScope
	// already materialised onto the db context and issues no query at all, and it
	// is the helper written for tables scopeColumn does not map. GroupVisible would
	// run two COUNTs through the scoped handle, each carrying the whole subtree as
	// an IN list — past SQLite's variable limit that query *errors*, and
	// entityVisible reads an error as "not visible", so a principal with a large
	// enough subtree would be denied its own in-subtree edges.
	visible := ctx.visibleGroupIDs([]uint{*relation.FromGroupId, *relation.ToGroupId})
	return visible[*relation.FromGroupId] && visible[*relation.ToGroupId]
}

// Lock strengths for relation type rows. The two are not interchangeable.
//
// The relation edge tables reference relation_types by foreign key, so inserting
// an edge (AddRelation, and its mirror edge) takes FOR KEY SHARE on the referenced
// type row. FOR UPDATE conflicts with it; FOR NO KEY UPDATE does not. A writer that
// rewrites no key column of a row (a type or relation edit: id never changes; a
// back-pointer clear: back_relation_id is no unique key) must therefore lock with
// NO KEY UPDATE, or it makes a create's mirror insert wait on it while the create
// holds the row the edit queues for next, a 40P01 cycle between two valid writes.
// NO KEY UPDATE still conflicts with another edit's NO KEY UPDATE, with FOR UPDATE
// and with DELETE, so edits still serialise against each other and against deletes.
// FOR UPDATE stays for a row that is being deleted.
const (
	relationRowLockDelete = "UPDATE"        // FOR UPDATE: the row is deleted
	relationRowLockEdit   = "NO KEY UPDATE" // FOR NO KEY UPDATE: a non-key column is written
)

// lockedFirst reads the row with id into dst inside tx. On Postgres the read locks
// the row (FOR NO KEY UPDATE: the edits that call it rewrite no key column, see
// relationRowLockEdit) until the transaction ends, so a competing writer waits for
// the edit's Save instead of being overwritten by it, and a delete waits too. SQLite
// serialises write transactions already and rejects the clause.
func lockedFirst(tx *gorm.DB, dst any, id uint) error {
	read := tx
	if tx.Dialector.Name() == "postgres" {
		read = tx.Clauses(clause.Locking{Strength: relationRowLockEdit})
	}
	return read.First(dst, id).Error
}

// errRelationTypeLinksMoved reports that the back-relation links of a type changed
// between the unlocked read that chose which type rows to lock and the locked read:
// the transaction holds the wrong set of locks and is rerun from its first read.
var errRelationTypeLinksMoved = errors.New("relation type links changed while locking")

// relationTypeLockBatch bounds how many type rows one locking statement takes, so
// a category with thousands of types costs a handful of round trips, not one each,
// and stays far below the driver's bind parameter limit.
const relationTypeLockBatch = 200

// lockRelationTypeRows takes the given lock strength on the relation type rows
// (see relationRowLockEdit and relationRowLockDelete); it is
// lockRelationTypeRowsMixed with nothing deleted.
func lockRelationTypeRows(tx *gorm.DB, strength string, ids ...uint) error {
	return lockRelationTypeRowsMixed(tx, nil, strength, ids...)
}

// lockRelationTypeRowsMixed locks relation type rows in ascending id order:
// FOR UPDATE on deleting (rows the caller deletes) and FOR <strength> on the
// rest (rows it only reads or rewrites a non-key column of). A row in both is
// deleted. Duplicates and zero ids are skipped, and a row that no longer exists is
// skipped. Every writer that touches the edges of a type and the type rows around
// it (a type edit, a type delete, the category-delete cascade) takes its type-row
// locks here, before the first edge statement, so two of them that share a type
// row queue on the lowest shared id instead of each holding the row the other
// needs next: the edit used to hold a type row and wait on edges the delete had
// already locked, while the delete held those edges and waited on the type row
// (40P01).
//
// The ids are taken in batches of relationTypeLockBatch, each a single
// SELECT id ... WHERE id IN ? ORDER BY id FOR ... (Postgres locks the rows of an
// ordered select in that order), runs of one strength together, ascending across
// batches. Mixing strengths never reorders the ids: the global order is by id and
// a batch ends where the strength changes. SQLite serialises write transactions
// and rejects the clause.
func lockRelationTypeRowsMixed(tx *gorm.DB, deleting []uint, strength string, ids ...uint) error {
	if tx.Dialector.Name() != "postgres" {
		return nil
	}
	strengthOf := make(map[uint]string, len(ids)+len(deleting))
	for _, id := range ids {
		if id != 0 {
			strengthOf[id] = strength
		}
	}
	for _, id := range deleting {
		if id != 0 {
			strengthOf[id] = relationRowLockDelete
		}
	}
	ordered := make([]uint, 0, len(strengthOf))
	for id := range strengthOf {
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	for start := 0; start < len(ordered); {
		end := start + 1
		for end < len(ordered) && end-start < relationTypeLockBatch && strengthOf[ordered[end]] == strengthOf[ordered[start]] {
			end++
		}
		var locked []uint
		if err := tx.Model(&models.GroupRelationType{}).Clauses(clause.Locking{Strength: strengthOf[ordered[start]]}).
			Where("id IN ?", ordered[start:end]).Order("id").Pluck("id", &locked).Error; err != nil {
			return err
		}
		start = end
	}
	return nil
}

func derefID(id *uint) uint {
	if id == nil {
		return 0
	}
	return *id
}

// retryRelationTypeWrite runs a type write (edit or delete) through
// retryOnLockContention and also reruns it when its lock set turned out stale or
// Postgres chose it as a deadlock victim. The ordered locking above should keep
// the latter from happening; 40P01 aborts a transaction that did nothing wrong, so
// it is retried rather than reported as a failed edit.
func retryRelationTypeWrite(write func() error) error {
	var err error
	for attempt := 0; attempt < relationWriteAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
		}
		err = retryOnLockContention(relationWriteAttempts, write)
		if err == nil || (!errors.Is(err, errRelationTypeLinksMoved) && !isDeadlockError(err)) {
			return err
		}
	}
	return err
}

// EditRelation writes a relation as the plugin and CLI callers always have: the
// name only when non-empty, the description always (an empty one clears it).
func (ctx *MahresourcesContext) EditRelation(query query_models.GroupRelationshipQuery) (*models.GroupRelation, error) {
	if err := ctx.requireEditorRole("editing a relation"); err != nil {
		return nil, err
	}
	return ctx.EditRelationWithOptions(query, query_models.RelationEditOptions{})
}

// EditRelationWithOptions is EditRelation with the omitted-field decisions the HTTP
// layer makes. The row is read under a lock inside the write transaction and the
// options are applied to that locked read, so KeepDescription keeps the description
// as it is at commit time, not as an earlier read saw it. The returned relation is
// the row as saved. A relation that does not exist (or is deleted before the read)
// is gorm.ErrRecordNotFound and nothing is written.
func (ctx *MahresourcesContext) EditRelationWithOptions(query query_models.GroupRelationshipQuery, opts query_models.RelationEditOptions) (*models.GroupRelation, error) {
	if err := ctx.requireEditorRole("editing a relation"); err != nil {
		return nil, err
	}

	var relation models.GroupRelation
	// Retried on lock contention: on SQLite a commit landing between the read and
	// the write fails the promotion (SQLITE_BUSY_SNAPSHOT never reaches the busy
	// handler); the retry re-reads the new row and applies the options to it.
	err := retryOnLockContention(relationWriteAttempts, func() error {
		relation = models.GroupRelation{}
		return ctx.db.Transaction(func(tx *gorm.DB) error {
			if err := lockedFirst(tx, &relation, query.Id); err != nil {
				return err
			}

			// gorm.ErrRecordNotFound rather than a distinct "forbidden", matching what
			// GetRelation already answers: an out-of-scope group reads as absent, so a
			// different answer here would be an oracle for which relation ids exist.
			if !ctx.relationInScope(&relation) {
				return gorm.ErrRecordNotFound
			}

			if query.Name != "" {
				relation.Name = query.Name
			} else if opts.ClearName {
				relation.Name = ""
			}
			if !opts.KeepDescription {
				relation.Description = query.Description
			}
			return saveExisting(tx, &relation)
		})
	})
	if err != nil {
		return nil, err
	}

	ctx.Logger().Info(models.LogActionUpdate, "relation", &relation.ID, relation.Name, "Updated relation", nil)

	return &relation, nil
}

func (ctx *MahresourcesContext) AddRelation(fromGroupId, toGroupId, relationTypeId uint, name, description string) (*models.GroupRelation, error) {
	if err := ctx.requireEditorRole("creating a relation"); err != nil {
		return nil, err
	}

	if fromGroupId == 0 || toGroupId == 0 {
		return nil, errors.New("fromGroupId and toGroupId are required")
	}

	if fromGroupId == toGroupId {
		return nil, errors.New("cannot relate to self")
	}

	// Checked once before the transaction, so a request that cannot succeed is refused
	// with its reason and without taking the writer lock; the transaction checks again
	// after its insert, which is the check that holds.
	if _, err := relationEndpoints(ctx.db, fromGroupId, toGroupId, relationTypeId, false); err != nil {
		return nil, err
	}

	var relation models.GroupRelation
	// Retried on the residue the write-first order does not remove, and on a 40P01
	// Postgres chose this create as the victim of (backstop: the type writers lock
	// with FOR NO KEY UPDATE precisely so a valid create is not one); a failed
	// attempt rolled back, so each one starts from fresh rows.
	err := retryRelationTypeWrite(func() error {
		relation = models.GroupRelation{
			FromGroupId:    &fromGroupId,
			ToGroupId:      &toGroupId,
			RelationTypeId: &relationTypeId,
			Name:           name,
			Description:    description,
		}
		return ctx.db.Transaction(func(tx *gorm.DB) error {
			// The insert is the transaction's first statement. On SQLite in WAL mode a
			// transaction that reads first holds a snapshot, and a commit landing before
			// its write makes promoting it fail at once with "database is locked"
			// (SQLITE_BUSY_SNAPSHOT never reaches the busy handler).
			if err := tx.Create(&relation).Error; err != nil {
				return err
			}
			// Then the endpoints are checked against what this transaction commits with:
			// on SQLite the insert already holds the writer lock, and on Postgres the rows
			// are locked here, so a group moved to another category in the meantime is
			// seen, and refusing rolls the insert back.
			relationType, err := relationEndpoints(tx, fromGroupId, toGroupId, relationTypeId, true)
			if err != nil {
				return err
			}
			if relationType.BackRelationId != nil {
				backRelation := &models.GroupRelation{
					FromGroupId:    &toGroupId,
					ToGroupId:      &fromGroupId,
					RelationTypeId: relationType.BackRelationId,
				}
				return tx.Create(backRelation).Error
			}
			return nil
		})
	})

	if err == nil {
		ctx.Logger().Info(models.LogActionCreate, "relation", &relation.ID, relation.Name, "Created relation", nil)
	}

	return &relation, err
}

// relationEndpoints reads a prospective relation's type and both groups and refuses
// a pair its type does not allow. The reads go through the given handle, so under a
// scoped principal a group outside the subtree is not found. With lock set, on
// Postgres, the groups (in id order) and then the type are locked for the rest of
// the transaction; SQLite serializes writers already and rejects the clause.
func relationEndpoints(db *gorm.DB, fromGroupId, toGroupId, relationTypeId uint, lock bool) (*models.GroupRelationType, error) {
	read := func() *gorm.DB {
		if lock && db.Dialector.Name() == "postgres" {
			return db.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		return db
	}

	var fromGroup, toGroup models.Group
	first, second := &fromGroup, &toGroup
	firstID, secondID := fromGroupId, toGroupId
	if secondID < firstID {
		first, second = second, first
		firstID, secondID = secondID, firstID
	}
	if err := read().First(first, firstID).Error; err != nil {
		return nil, err
	}
	if err := read().First(second, secondID).Error; err != nil {
		return nil, err
	}
	var relationType models.GroupRelationType
	if err := read().First(&relationType, relationTypeId).Error; err != nil {
		return nil, err
	}

	if fromGroup.CategoryId == nil || toGroup.CategoryId == nil ||
		relationType.FromCategoryId == nil || relationType.ToCategoryId == nil {
		return nil, errors.New("both groups and the relation type must have categories assigned")
	}

	// Findings 60 and 65 both ask for this message to say what is wrong.
	// "category mismatch" names neither side, neither requirement, and not
	// even which of the two groups is the problem — a reader who picked one
	// wrong group out of two has to guess. Naming both sides is also what
	// makes the message actionable without opening the relation type.
	//
	// docs/todo.md recorded this as fixed in Batch 12 and it was not: the
	// line below was untouched since the auth merge, and a live POST still
	// answered {"error":"category mismatch"}. Found by the Phase 3 coverage
	// audit, which asks whether every finding marked FIXED is named by a test.
	if *toGroup.CategoryId != *relationType.ToCategoryId || *fromGroup.CategoryId != *relationType.FromCategoryId {
		var fromCategory, toCategory models.Category
		fromName := categoryNameFor(db, relationType.FromCategoryId, &fromCategory)
		toName := categoryNameFor(db, relationType.ToCategoryId, &toCategory)

		var problems []string
		if *fromGroup.CategoryId != *relationType.FromCategoryId {
			problems = append(problems, fmt.Sprintf(
				"%q is the From group and relation type %q requires its From group to be in category %s",
				fromGroup.Name, relationType.Name, fromName))
		}
		if *toGroup.CategoryId != *relationType.ToCategoryId {
			problems = append(problems, fmt.Sprintf(
				"%q is the To group and relation type %q requires its To group to be in category %s",
				toGroup.Name, relationType.Name, toName))
		}
		return nil, errors.New("category mismatch: " + strings.Join(problems, "; "))
	}
	return &relationType, nil
}

func (ctx *MahresourcesContext) GetRelation(id uint) (*models.GroupRelation, error) {
	return ctx.getRelation(id, ctx.db.Preload(clause.Associations, pageLimit))
}

// GetRelationForDisplay is GetRelation plus the categories the relation pages
// show: each endpoint group's category and the type's from/to categories. It is
// a separate reader so GetRelation, which plugin patches and other writers call,
// does not run display-only queries a fault in could fail a write.
func (ctx *MahresourcesContext) GetRelationForDisplay(id uint) (*models.GroupRelation, error) {
	return ctx.getRelation(id, ctx.db.Preload(clause.Associations, pageLimit).
		Preload("FromGroup.Category").
		Preload("ToGroup.Category").
		Preload("RelationType.FromCategory").
		Preload("RelationType.ToCategory"))
}

func (ctx *MahresourcesContext) getRelation(id uint, query *gorm.DB) (*models.GroupRelation, error) {
	var relation models.GroupRelation

	if err := query.First(&relation, id).Error; err != nil {
		return nil, err
	}
	// group_relations is not owner-scoped, so a scoped principal could otherwise
	// read a relation (and its endpoint group IDs) outside its subtree. Require
	// both endpoints visible; fail-closed to not-found otherwise.
	if ctx.isScopedPrincipal() {
		fromVisible := relation.FromGroupId != nil && ctx.GroupVisible(*relation.FromGroupId)
		toVisible := relation.ToGroupId != nil && ctx.GroupVisible(*relation.ToGroupId)
		if !fromVisible || !toVisible {
			return nil, gorm.ErrRecordNotFound
		}
	}
	return &relation, nil
}

func (ctx *MahresourcesContext) GetRelationType(id uint) (*models.GroupRelationType, error) {
	var relationType models.GroupRelationType
	err := ctx.db.Preload(clause.Associations, pageLimit).First(&relationType, id).Error

	return &relationType, err
}

// GetRelationTypeForDisplay is GetRelationType plus the categories of the reverse
// type, which the relation-type pages show. A separate reader for the same reason
// as GetRelationForDisplay: writers keep the narrower GetRelationType.
func (ctx *MahresourcesContext) GetRelationTypeForDisplay(id uint) (*models.GroupRelationType, error) {
	var relationType models.GroupRelationType
	err := ctx.db.Preload(clause.Associations, pageLimit).
		Preload("BackRelation.FromCategory").
		Preload("BackRelation.ToCategory").
		First(&relationType, id).Error

	return &relationType, err
}

func (ctx *MahresourcesContext) AddRelationType(query *query_models.RelationshipTypeEditorQuery) (*models.GroupRelationType, error) {
	if err := ctx.requireEditorRole("creating a relation type"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(query.Name) == "" {
		return nil, errors.New("relation type name is required")
	}

	if query.FromCategory == 0 || query.ToCategory == 0 {
		return nil, errors.New("fromCategory and toCategory are required")
	}

	var relationType = models.GroupRelationType{
		Name:           query.Name,
		FromCategoryId: &query.FromCategory,
		ToCategoryId:   &query.ToCategory,
		Description:    query.Description,
	}

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&relationType).Error; err != nil {
			if isForeignKeyError(err) {
				return errors.New("fromCategory and toCategory must reference existing categories")
			}
			return err
		}

		if query.ReverseName != "" {
			if query.ReverseName == query.Name {
				if query.FromCategory != query.ToCategory {
					return errors.New("self-referential relation types require FromCategory == ToCategory")
				}

				relationType.BackRelationId = &relationType.ID

				return saveExisting(tx, &relationType)
			}

			backRelationType := models.GroupRelationType{
				Name:           query.ReverseName,
				FromCategoryId: &query.ToCategory,
				ToCategoryId:   &query.FromCategory,
			}

			// Adopting an existing reverse type is deliberate: it is how a pair
			// created separately gets linked, and inserting a duplicate instead
			// would be worse. But only "not found" may fall through to the insert.
			// Treating every error as "not found" turned a transient read failure
			// into a second, unlinked reverse type — and left the caller with no
			// sign that the lookup had failed at all.
			lookupErr := tx.Where(&backRelationType).First(&backRelationType).Error
			switch {
			case lookupErr == nil:
				// Claim the existing row conditionally rather than Save()-ing over
				// it. The read below and the write after it are two statements, so
				// two concurrent creates both saw back_relation_id NULL and both
				// wrote: the second silently won, leaving the first's forward type
				// pointing at a reverse type that points at somebody else. Making
				// the claim the predicate is the shape ClaimDownloadHistoryRetry
				// already uses, and RowsAffected is the answer.
				claim := tx.Model(&models.GroupRelationType{}).
					Where("id = ? AND back_relation_id IS NULL", backRelationType.ID).
					Update("back_relation_id", relationType.ID)
				if claim.Error != nil {
					return claim.Error
				}
				// Two conjuncts, so two causes: the row is already linked, or it
				// was deleted between the lookup above and this claim. The message
				// names both. It used to name only the first, because it was
				// inherited verbatim from a guard that literally tested
				// BackRelationId != nil -- broadening the predicate to a claim
				// left the wording describing the narrower thing it replaced.
				if claim.RowsAffected == 0 {
					return errors.New("back relation is already linked to another relation type or was removed concurrently")
				}
				backRelationType.BackRelationId = &relationType.ID
			case errors.Is(lookupErr, gorm.ErrRecordNotFound):
				backRelationType.BackRelationId = &relationType.ID
				if err := tx.Create(&backRelationType).Error; err != nil {
					return err
				}
			default:
				return lookupErr
			}

			relationType.BackRelationId = &backRelationType.ID

			return saveExisting(tx, &relationType)
		}

		return nil
	})

	if err == nil {
		ctx.Logger().Info(models.LogActionCreate, "relationType", &relationType.ID, relationType.Name, "Created relation type", nil)
		ctx.InvalidateSearchCacheByType(EntityTypeRelationType)
	}
	return &relationType, err
}

// EditRelationType writes a relation type as the plugin and CLI callers always
// have: the name only when non-empty, the description always (an empty one clears it).
func (ctx *MahresourcesContext) EditRelationType(query *query_models.RelationshipTypeEditorQuery) (*models.GroupRelationType, error) {
	if err := ctx.requireEditorRole("editing a relation type"); err != nil {
		return nil, err
	}
	return ctx.EditRelationTypeWithOptions(query, query_models.RelationEditOptions{})
}

// EditRelationTypeWithOptions is EditRelationType with the omitted-description
// decision the HTTP layer makes (ClearName does not apply: a type's name is never
// cleared). The row is read under a lock inside the write transaction, the options,
// the self-reverse check and the edge cleanup all run on that locked read, and the
// whole row is saved there, so two concurrent edits serialise instead of each
// writing columns validated against a row the other has since changed. The returned
// type is the row as saved; a type deleted before the read is gorm.ErrRecordNotFound.
func (ctx *MahresourcesContext) EditRelationTypeWithOptions(query *query_models.RelationshipTypeEditorQuery, opts query_models.RelationEditOptions) (*models.GroupRelationType, error) {
	if err := ctx.requireEditorRole("editing a relation type"); err != nil {
		return nil, err
	}
	// Re-pointing a relation type's categories deletes every edge that no longer
	// matches, database-wide. See refuseGlobalCascadeWhenScoped.
	if err := ctx.refuseGlobalCascadeWhenScoped("editing a relation type"); err != nil {
		return nil, err
	}

	var relationType = models.GroupRelationType{}

	// Retried on lock contention: the transaction reads the row first, so on SQLite
	// a commit landing before its write fails promoting it (SQLITE_BUSY_SNAPSHOT
	// never reaches the busy handler); a retry re-reads and applies the options to the new row.
	err := retryRelationTypeWrite(func() error {
		relationType = models.GroupRelationType{}
		return ctx.db.Transaction(func(tx *gorm.DB) error {
			// The type and its back relation are locked together, lowest id first,
			// before any edge is touched (see lockRelationTypeRows). The unlocked
			// probe only names the rows; the locked read below is the one that counts.
			var probe models.GroupRelationType
			if err := tx.Select("id", "back_relation_id").First(&probe, query.Id).Error; err != nil {
				return err
			}
			if err := lockRelationTypeRows(tx, relationRowLockEdit, probe.ID, derefID(probe.BackRelationId)); err != nil {
				return err
			}
			if err := lockedFirst(tx, &relationType, query.Id); err != nil {
				return err
			}
			if derefID(relationType.BackRelationId) != derefID(probe.BackRelationId) {
				return errRelationTypeLinksMoved
			}

			if query.Name != "" {
				relationType.Name = query.Name
			}
			if !opts.KeepDescription {
				relationType.Description = query.Description
			}
			if query.FromCategory != 0 {
				relationType.FromCategoryId = &query.FromCategory
			}
			if query.ToCategory != 0 {
				relationType.ToCategoryId = &query.ToCategory
			}

			// Enforce self-referential invariant: FromCategory must equal ToCategory
			if relationType.BackRelationId != nil && *relationType.BackRelationId == relationType.ID {
				if relationType.FromCategoryId != nil && relationType.ToCategoryId != nil &&
					*relationType.FromCategoryId != *relationType.ToCategoryId {
					return errors.New("self-referential relation types require FromCategory == ToCategory")
				}
			}

			// Delete GroupRelation records whose groups no longer match the updated category constraints
			if query.FromCategory != 0 {
				if err := tx.Where("relation_type_id = ? AND from_group_id IN (SELECT id FROM groups WHERE category_id IS NULL OR category_id != ?)",
					relationType.ID, query.FromCategory).Delete(&models.GroupRelation{}).Error; err != nil {
					return err
				}
			}
			if query.ToCategory != 0 {
				if err := tx.Where("relation_type_id = ? AND to_group_id IN (SELECT id FROM groups WHERE category_id IS NULL OR category_id != ?)",
					relationType.ID, query.ToCategory).Delete(&models.GroupRelation{}).Error; err != nil {
					return err
				}
			}

			// Also clean up back-relation records if this type has a back-relation
			if relationType.BackRelationId != nil {
				if query.FromCategory != 0 {
					// Forward relations with wrong from_group category were deleted.
					// Their back-relations have those same groups as to_group.
					if err := tx.Where("relation_type_id = ? AND to_group_id IN (SELECT id FROM groups WHERE category_id IS NULL OR category_id != ?)",
						*relationType.BackRelationId, query.FromCategory).Delete(&models.GroupRelation{}).Error; err != nil {
						return err
					}
				}
				if query.ToCategory != 0 {
					// Forward relations with wrong to_group category were deleted.
					// Their back-relations have those same groups as from_group.
					if err := tx.Where("relation_type_id = ? AND from_group_id IN (SELECT id FROM groups WHERE category_id IS NULL OR category_id != ?)",
						*relationType.BackRelationId, query.ToCategory).Delete(&models.GroupRelation{}).Error; err != nil {
						return err
					}
				}
			}

			return saveExisting(tx, &relationType)
		})
	})

	if err != nil {
		return nil, err
	}
	ctx.Logger().Info(models.LogActionUpdate, "relationType", &relationType.ID, relationType.Name, "Updated relation type", nil)
	ctx.InvalidateSearchCacheByType(EntityTypeRelationType)
	return &relationType, nil
}

func (ctx *MahresourcesContext) GetRelationTypes(offset int, maxResults int, query *query_models.RelationshipTypeQuery) ([]*models.GroupRelationType, error) {
	var groupRelationTypes []*models.GroupRelationType

	return groupRelationTypes, ctx.db.Scopes(database_scopes.RelationTypeQuery(query, ctx.listVisibility())).Limit(maxResults).Offset(offset).Find(&groupRelationTypes).Error
}

// GetRelationTypesWithShape is GetRelationTypes plus the categories and reverse
// type the template list shows as "Person -> Company". It is a separate reader so
// /v1/relationTypes keeps its payload.
func (ctx *MahresourcesContext) GetRelationTypesWithShape(offset int, maxResults int, query *query_models.RelationshipTypeQuery) ([]*models.GroupRelationType, error) {
	var groupRelationTypes []*models.GroupRelationType

	return groupRelationTypes, ctx.db.Scopes(database_scopes.RelationTypeQuery(query, ctx.listVisibility())).
		Preload("FromCategory").Preload("ToCategory").Preload("BackRelation").
		Limit(maxResults).Offset(offset).Find(&groupRelationTypes).Error
}

// GetRelationTypeCounts counts the relations of each given type. ok is false,
// with no query run, for a scoped principal: group_relations is not mapped by the
// scope callback, so a count would need scopeRelationQuery's subtree ID list bound
// twice, and an unscoped total would count edges the principal may not see. A type
// with no relations is present with 0.
func (ctx *MahresourcesContext) GetRelationTypeCounts(typeIDs []uint) (map[uint]int64, bool, error) {
	if ctx.isScopedPrincipal() {
		return nil, false, nil
	}
	counts := make(map[uint]int64, len(typeIDs))
	unique := make([]uint, 0, len(typeIDs))
	for _, id := range typeIDs {
		if _, seen := counts[id]; !seen {
			counts[id] = 0
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return counts, true, nil
	}
	var rows []struct {
		RelationTypeId uint
		N              int64
	}
	if err := ctx.db.Model(&models.GroupRelation{}).
		Select("relation_type_id, COUNT(*) AS n").
		Where("relation_type_id IN ?", unique).
		Group("relation_type_id").
		Scan(&rows).Error; err != nil {
		return nil, false, err
	}
	for _, row := range rows {
		counts[row.RelationTypeId] = row.N
	}
	return counts, true, nil
}

// relationReverseChunk is how many subjects one edge query looks up: three binds
// each, so a chunk stays far below either driver's limit.
const relationReverseChunk = 50

type relationEdgeKey struct{ from, to, typ uint }

// GetRelationReverses finds, for each subject A -> B of a type with a reverse
// type, the row B -> A of that reverse type (the row DeleteRelationship also
// deletes), keyed by subject ID. Subjects without both endpoints, without a type,
// or whose type has no reverse are absent from the map, as are subjects whose
// reverse row does not exist.
//
// Callers pass subjects they read through a scoped path (GetRelation,
// GetRelations). The query matches exactly the subject's two endpoints swapped, so
// it cannot reveal a group the caller has not already been shown, and it carries
// no subtree predicate, which would bind the subtree's IDs once per column.
// A subject whose RelationType is not loaded has its type read first, in one query.
func (ctx *MahresourcesContext) GetRelationReverses(subjects []*models.GroupRelation) (map[uint]*models.GroupRelation, error) {
	reverses := make(map[uint]*models.GroupRelation)

	var missing []uint
	seen := map[uint]bool{}
	for _, s := range subjects {
		if s == nil || s.FromGroupId == nil || s.ToGroupId == nil || s.RelationTypeId == nil || s.RelationType != nil {
			continue
		}
		if !seen[*s.RelationTypeId] {
			seen[*s.RelationTypeId] = true
			missing = append(missing, *s.RelationTypeId)
		}
	}
	backOf := map[uint]*uint{}
	if len(missing) > 0 {
		var types []models.GroupRelationType
		if err := ctx.db.Select("id", "back_relation_id").Where("id IN ?", missing).Find(&types).Error; err != nil {
			return nil, err
		}
		for _, rt := range types {
			backOf[rt.ID] = rt.BackRelationId
		}
	}

	type eligible struct {
		subject *models.GroupRelation
		key     relationEdgeKey
	}
	var wanted []eligible
	for _, s := range subjects {
		if s == nil || s.FromGroupId == nil || s.ToGroupId == nil || s.RelationTypeId == nil {
			continue
		}
		var back *uint
		if s.RelationType != nil {
			back = s.RelationType.BackRelationId
		} else {
			back = backOf[*s.RelationTypeId]
		}
		if back == nil {
			continue
		}
		wanted = append(wanted, eligible{s, relationEdgeKey{*s.ToGroupId, *s.FromGroupId, *back}})
	}

	for start := 0; start < len(wanted); start += relationReverseChunk {
		chunk := wanted[start:min(start+relationReverseChunk, len(wanted))]
		clauses := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)*3)
		for i, w := range chunk {
			clauses[i] = "(from_group_id = ? AND to_group_id = ? AND relation_type_id = ?)"
			args = append(args, w.key.from, w.key.to, w.key.typ)
		}
		var rows []*models.GroupRelation
		if err := ctx.db.Preload("RelationType").Where(strings.Join(clauses, " OR "), args...).Find(&rows).Error; err != nil {
			return nil, err
		}
		byKey := make(map[relationEdgeKey]*models.GroupRelation, len(rows))
		for _, r := range rows {
			if r.FromGroupId != nil && r.ToGroupId != nil && r.RelationTypeId != nil {
				byKey[relationEdgeKey{*r.FromGroupId, *r.ToGroupId, *r.RelationTypeId}] = r
			}
		}
		for _, w := range chunk {
			// A self-edge of a self-reverse type swaps to its own key: the same row
			// is not a separate reverse.
			if r := byKey[w.key]; r != nil && r.ID != w.subject.ID {
				reverses[w.subject.ID] = r
			}
		}
	}
	return reverses, nil
}

func (ctx *MahresourcesContext) GetRelationTypesCount(query *query_models.RelationshipTypeQuery) (int64, error) {
	var relationType models.GroupRelationType
	var count int64

	return count, ctx.db.Scopes(database_scopes.RelationTypeQuery(query, ctx.listVisibility())).Model(&relationType).Count(&count).Error
}

func (ctx *MahresourcesContext) GetRelations(offset int, maxResults int, query *query_models.GroupRelationshipQuery) ([]*models.GroupRelation, error) {
	var groupRelations []*models.GroupRelation

	db, deny, err := ctx.scopeRelationQuery(ctx.db.Scopes(database_scopes.RelationQuery(query)), relationQueryOtherBinds)
	if err != nil {
		return nil, err
	}
	if deny {
		return []*models.GroupRelation{}, nil
	}
	return groupRelations, db.Preload(clause.Associations, pageLimit).
		Preload("RelationType.BackRelation").
		Preload("FromGroup.Category").
		Preload("ToGroup.Category").
		Limit(maxResults).Offset(offset).Find(&groupRelations).Error
}

func (ctx *MahresourcesContext) GetRelationsCount(query *query_models.GroupRelationshipQuery) (int64, error) {
	var count int64
	db, deny, err := ctx.scopeRelationQuery(ctx.db.Scopes(database_scopes.RelationQuery(query)), relationQueryOtherBinds)
	if err != nil {
		return 0, err
	}
	if deny {
		return 0, nil
	}
	return count, db.Model(&models.GroupRelation{}).Count(&count).Error
}

// listRelationRows returns the bare relation rows, without the groups and types
// they point to, ordered by id so that limit and offset page stably. groupID
// matches either end and typeIDs any of the types; 0 and an empty list filter
// nothing. Visibility is GetRelations': both ends.
func (ctx *MahresourcesContext) listRelationRows(query *query_models.GroupRelationshipQuery, groupID uint, typeIDs []uint, offset, limit int) ([]*models.GroupRelation, error) {
	db := ctx.db.Scopes(database_scopes.RelationQuery(query))
	otherBinds := relationQueryOtherBinds
	if groupID != 0 {
		db = db.Where("(from_group_id = ? OR to_group_id = ?)", groupID, groupID)
		otherBinds += 2
	}
	if len(typeIDs) > 0 {
		cond, arg := idSetCondition(db, "relation_type_id", typeIDs, 1)
		db = db.Where(cond, arg)
		otherBinds += min(len(typeIDs), maxInlinedScopeIDs(db, 1))
	}
	db, deny, err := ctx.scopeRelationQuery(db, otherBinds)
	if err != nil || deny {
		return nil, err
	}
	var rows []*models.GroupRelation
	err = db.Order("id ASC").Limit(limit).Offset(offset).Find(&rows).Error
	return rows, err
}

// scopeRelationQuery confines a group-relation query to relations whose BOTH
// endpoints are inside the caller's subtree. group_relations is not an
// owner-bearing table, so the GORM scope callback never touches it; without this
// a group-limited principal would learn the IDs and existence of out-of-subtree
// groups via the raw from_group_id/to_group_id columns (the preloaded group
// objects are nil-filtered, but the integer FKs are not). Returns deny=true
// (fail-closed) with the lookup error when the subtree could not be read, and
// deny=true with no error for a principal that sees nothing. No-op for
// unscoped/admin. otherBinds is how many parameters the query has beside the
// scope.
func (ctx *MahresourcesContext) scopeRelationQuery(db *gorm.DB, otherBinds int) (*gorm.DB, bool, error) {
	ids, isScoped, mustDeny, err := ctx.subtreeScopeIDsChecked()
	if err != nil || mustDeny {
		return db, true, err
	}
	if isScoped {
		from, fromArg := idSetConditionCounted(db, "from_group_id", ids, 2, otherBinds)
		// On SQLite two IN lists over unique_rel's leading columns make it probe
		// every (from, to) pair, the square of the subtree. The unary + keeps
		// to_group_id a membership check on the rows the from list finds. A
		// small scope has few pairs to multiply and keeps the two-column seek.
		toCol := "to_group_id"
		if db.Dialector.Name() != "postgres" && len(ids) > relationSeekPairsIDs {
			toCol = "+" + toCol
		}
		to, toArg := idSetConditionCounted(db, toCol, ids, 2, otherBinds)
		return db.Where(from+" AND "+to, fromArg, toArg), false, nil
	}
	return db, false, nil
}

// relationQueryOtherBinds is the most binds a relation list query has beside
// the scope: database_scopes.RelationQuery's five scalar filters and the
// page's limit and offset.
const relationQueryOtherBinds = 7

// relationSeekPairsIDs is the largest scope whose relation predicate keeps the
// two-column unique_rel seek on SQLite: at most its square (1024) probes.
const relationSeekPairsIDs = 32

func (ctx *MahresourcesContext) GetRelationTypesWithIds(ids *[]uint) ([]*models.GroupRelationType, error) {
	var relationTypes []*models.GroupRelationType

	if len(*ids) == 0 {
		return relationTypes, nil
	}

	return relationTypes, ctx.db.Find(&relationTypes, ids).Error
}

func (ctx *MahresourcesContext) DeleteRelationship(relationshipId uint) error {
	if err := ctx.requireEditorRole("deleting a relation"); err != nil {
		return err
	}

	var relation models.GroupRelation
	if err := ctx.db.First(&relation, relationshipId).Error; err != nil {
		return err
	}
	// Before the back-relation sweep below, not after: that sweep deletes a
	// second row selected by group ids, so a principal that may not touch this
	// edge has to be stopped ahead of it. See relationInScope.
	if !ctx.relationInScope(&relation) {
		return gorm.ErrRecordNotFound
	}
	relationName := relation.Name

	// Check if the relation type has a back-relation type
	var relationType models.GroupRelationType
	if relation.RelationTypeId != nil {
		if err := ctx.db.First(&relationType, *relation.RelationTypeId).Error; err == nil {
			if relationType.BackRelationId != nil && relation.FromGroupId != nil && relation.ToGroupId != nil {
				// Delete the auto-created back-relation (swapped groups, back-relation type)
				ctx.db.Where("from_group_id = ? AND to_group_id = ? AND relation_type_id = ?",
					*relation.ToGroupId, *relation.FromGroupId, *relationType.BackRelationId).
					Delete(&models.GroupRelation{})
			}
		}
	}

	err := ctx.db.Select(clause.Associations).Delete(&relation).Error
	if err == nil {
		ctx.Logger().Info(models.LogActionDelete, "relation", &relationshipId, relationName, "Deleted relation", nil)
	}
	return err
}

func (ctx *MahresourcesContext) DeleteRelationshipType(relationshipTypeId uint) error {
	if err := ctx.requireEditorRole("deleting a relation type"); err != nil {
		return err
	}
	// Deleting a relation type deletes every edge of that type, everywhere.
	if err := ctx.refuseGlobalCascadeWhenScoped("deleting a relation type"); err != nil {
		return err
	}

	// One transaction, unlike the sequence this used to be. The edge cascades
	// below were standalone statements, so a failure between them left the
	// database holding a relation type whose edges were already gone, or
	// back-relation pointers cleared for a type that then survived. It also
	// means globalCascadeDeleteCallback refusing the final delete rolls the
	// cascades back rather than leaving them committed.
	var relationType models.GroupRelationType
	var relationTypeName string
	err := retryRelationTypeWrite(func() error {
		return ctx.db.Transaction(func(tx *gorm.DB) error {
			relationType = models.GroupRelationType{}
			if err := tx.First(&relationType, relationshipTypeId).Error; err != nil {
				return err
			}
			relationTypeName = relationType.Name

			// Lock every type row this delete writes or whose edges it sweeps (the
			// type, its back relation, the types pointing back at it) lowest id first,
			// before the first edge statement: an edit of any of them takes its type
			// rows before its edges, so taking edges first here is a lock-order
			// inversion. The unlocked reads only choose the set; it is re-checked
			// under the locks.
			var referencing []uint
			if err := tx.Model(&models.GroupRelationType{}).Where("back_relation_id = ?", relationshipTypeId).
				Pluck("id", &referencing).Error; err != nil {
				return err
			}
			if err := lockRelationTypeRowsMixed(tx, []uint{relationshipTypeId}, relationRowLockEdit, append([]uint{derefID(relationType.BackRelationId)}, referencing...)...); err != nil {
				return err
			}
			var locked models.GroupRelationType
			if err := lockedFirst(tx, &locked, relationshipTypeId); err != nil {
				return err
			}
			var after []uint
			if err := tx.Model(&models.GroupRelationType{}).Where("back_relation_id = ?", relationshipTypeId).
				Pluck("id", &after).Error; err != nil {
				return err
			}
			if derefID(locked.BackRelationId) != derefID(relationType.BackRelationId) || !sameIDs(referencing, after) {
				return errRelationTypeLinksMoved
			}
			relationType = locked

			// Delete GroupRelation records of the back-relation type (orphaned mirrors
			// whose forward relations will be deleted). Must happen before clearing
			// BackRelationId so we still know which type to clean up.
			if relationType.BackRelationId != nil && *relationType.BackRelationId != relationshipTypeId {
				if err := tx.Where("relation_type_id = ?", *relationType.BackRelationId).
					Delete(&models.GroupRelation{}).Error; err != nil {
					return err
				}
			}

			// Clear BackRelationId on any relation type that references this one,
			// since SQLite FK constraints (OnDelete:SET NULL) don't fire reliably.
			if err := tx.Model(&models.GroupRelationType{}).
				Where("back_relation_id = ?", relationshipTypeId).
				Update("back_relation_id", nil).Error; err != nil {
				return err
			}

			// Clear our own BackRelationId to avoid circular FK issues during deletion
			if relationType.BackRelationId != nil {
				if err := tx.Model(&relationType).Update("back_relation_id", nil).Error; err != nil {
					return err
				}
			}

			// Explicitly delete GroupRelation records that reference this type,
			// since SQLite FK cascades (OnDelete:CASCADE) don't fire reliably.
			if err := tx.Where("relation_type_id = ?", relationshipTypeId).
				Delete(&models.GroupRelation{}).Error; err != nil {
				return err
			}

			return tx.Select(clause.Associations).Delete(&relationType).Error
		})
	})
	if err != nil {
		return err
	}

	// Outside the transaction, deliberately. Logger.log writes through the
	// PARENT handle, not tx, so logging from inside would ask the pool for a
	// second connection while this transaction holds one — a deadlock at
	// -max-db-connections=1 and lock contention above it. Invalidating the cache
	// after commit rather than before is the same argument: neither should
	// happen for a transaction that then rolls back.
	ctx.Logger().Info(models.LogActionDelete, "relationType", &relationshipTypeId, relationTypeName, "Deleted relation type", nil)
	ctx.InvalidateSearchCacheByType(EntityTypeRelationType)
	return nil
}

// categoryNameFor resolves a category id to a quoted name for an error message,
// falling back to the id when the row cannot be read. An error message must not
// be the thing that fails.
func categoryNameFor(tx *gorm.DB, id *uint, into *models.Category) string {
	if id == nil {
		return "(none)"
	}
	if err := tx.First(into, *id).Error; err != nil || into.Name == "" {
		return fmt.Sprintf("#%d", *id)
	}
	return fmt.Sprintf("%q", into.Name)
}

// sameIDs reports whether a and b hold the same ids, ignoring order.
func sameIDs(a, b []uint) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[uint]int, len(a))
	for _, id := range a {
		seen[id]++
	}
	for _, id := range b {
		seen[id]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}
