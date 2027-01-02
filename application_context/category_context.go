package application_context

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"strings"
)

func (ctx *MahresourcesContext) GetCategory(id uint) (*models.Category, error) {
	var category models.Category

	return &category, ctx.db.Preload(clause.Associations, pageLimit).
		Preload("Groups.Category").
		First(&category, id).Error
}

func (ctx *MahresourcesContext) GetCategories(offset, maxResults int, query *query_models.CategoryQuery) ([]models.Category, error) {
	var categories []models.Category
	scope := database_scopes.CategoryQuery(query, false)

	return categories, ctx.db.Scopes(scope).Limit(maxResults).Offset(offset).Find(&categories).Error
}

func (ctx *MahresourcesContext) GetCategoriesCount(query *query_models.CategoryQuery) (int64, error) {
	var category models.Category
	var count int64

	return count, ctx.db.Scopes(database_scopes.CategoryQuery(query, true)).Model(&category).Count(&count).Error
}

func (ctx *MahresourcesContext) GetCategoriesWithIds(ids *[]uint, limit int) ([]models.Category, error) {
	var categories []models.Category

	if len(*ids) == 0 {
		return categories, nil
	}

	query := ctx.db

	if limit > 0 {
		query = query.Limit(limit)
	}

	return categories, query.Find(&categories, *ids).Error
}

func (ctx *MahresourcesContext) CreateCategory(categoryQuery *query_models.CategoryCreator) (*models.Category, error) {
	if err := ctx.requireTaxonomyRole("creating a category"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(categoryQuery.Name) == "" {
		return nil, errors.New("category name must be non-empty")
	}

	if err := ValidateEntityName(categoryQuery.Name, "category"); err != nil {
		return nil, err
	}

	// Findings 17/93: an unparseable Meta JSON Schema used to persist verbatim.
	if err := validateCategoryMetadataIndexes(categoryQuery.MetadataIndexes, "group"); err != nil {
		return nil, err
	}
	if err := ValidateMetaSchema(categoryQuery.MetaSchema); err != nil {
		return nil, err
	}
	if err := ValidateSectionConfig(categoryQuery.SectionConfig); err != nil {
		return nil, err
	}

	hookData := map[string]any{
		"id":          float64(0),
		"name":        categoryQuery.Name,
		"description": categoryQuery.Description,
	}
	hookData, hookErr := ctx.RunBeforePluginHooks("before_category_create", hookData)
	if hookErr != nil {
		return nil, hookErr
	}
	if name, ok := hookData["name"].(string); ok {
		categoryQuery.Name = name
	}
	if desc, ok := hookData["description"].(string); ok {
		categoryQuery.Description = desc
	}

	category := models.Category{
		Name:                        categoryQuery.Name,
		Description:                 categoryQuery.Description,
		CustomHeader:                categoryQuery.CustomHeader,
		CustomHeaderCSS:             categoryQuery.CustomHeaderCSS,
		CustomSidebar:               categoryQuery.CustomSidebar,
		CustomSidebarCSS:            categoryQuery.CustomSidebarCSS,
		CustomSummary:               categoryQuery.CustomSummary,
		CustomSummaryCSS:            categoryQuery.CustomSummaryCSS,
		CustomAvatar:                categoryQuery.CustomAvatar,
		CustomAvatarCSS:             categoryQuery.CustomAvatarCSS,
		CustomListHeader:            categoryQuery.CustomListHeader,
		CustomListHeaderCSS:         categoryQuery.CustomListHeaderCSS,
		CustomDetailFooter:          categoryQuery.CustomDetailFooter,
		CustomDetailFooterCSS:       categoryQuery.CustomDetailFooterCSS,
		CustomListFooter:            categoryQuery.CustomListFooter,
		CustomListFooterCSS:         categoryQuery.CustomListFooterCSS,
		CustomHoverCard:             categoryQuery.CustomHoverCard,
		CustomHoverCardCSS:          categoryQuery.CustomHoverCardCSS,
		CustomPanelSummary:          categoryQuery.CustomPanelSummary,
		CustomPanelSummaryCSS:       categoryQuery.CustomPanelSummaryCSS,
		CustomDetailBody:            categoryQuery.CustomDetailBody,
		CustomDetailBodyCSS:         categoryQuery.CustomDetailBodyCSS,
		CustomRelatedEntities:       categoryQuery.CustomRelatedEntities,
		CustomRelatedEntitiesCSS:    categoryQuery.CustomRelatedEntitiesCSS,
		CustomSidebarFooter:         categoryQuery.CustomSidebarFooter,
		CustomSidebarFooterCSS:      categoryQuery.CustomSidebarFooterCSS,
		CustomCardFooter:            categoryQuery.CustomCardFooter,
		CustomCardFooterCSS:         categoryQuery.CustomCardFooterCSS,
		CustomCalendarEntry:         categoryQuery.CustomCalendarEntry,
		CustomCalendarEntryCSS:      categoryQuery.CustomCalendarEntryCSS,
		CustomListEmpty:             categoryQuery.CustomListEmpty,
		CustomListEmptyCSS:          categoryQuery.CustomListEmptyCSS,
		CustomFormGuide:             categoryQuery.CustomFormGuide,
		CustomFormGuideCSS:          categoryQuery.CustomFormGuideCSS,
		CustomDetailTitle:           categoryQuery.CustomDetailTitle,
		CustomDetailTitleCSS:        categoryQuery.CustomDetailTitleCSS,
		CustomDetailDescription:     categoryQuery.CustomDetailDescription,
		CustomDetailDescriptionCSS:  categoryQuery.CustomDetailDescriptionCSS,
		CustomCardTitle:             categoryQuery.CustomCardTitle,
		CustomCardTitleCSS:          categoryQuery.CustomCardTitleCSS,
		CustomCardDescription:       categoryQuery.CustomCardDescription,
		CustomCardDescriptionCSS:    categoryQuery.CustomCardDescriptionCSS,
		CustomOwnEntities:           categoryQuery.CustomOwnEntities,
		CustomOwnEntitiesCSS:        categoryQuery.CustomOwnEntitiesCSS,
		CustomStatistics:            categoryQuery.CustomStatistics,
		CustomStatisticsCSS:         categoryQuery.CustomStatisticsCSS,
		CustomMRQLResult:            categoryQuery.CustomMRQLResult,
		CustomMRQLResultCSS:         categoryQuery.CustomMRQLResultCSS,
		CustomEntityPickerResult:    categoryQuery.CustomEntityPickerResult,
		CustomEntityPickerResultCSS: categoryQuery.CustomEntityPickerResultCSS,
		CustomCSS:                   categoryQuery.CustomCSS,
		MetaSchema:                  categoryQuery.MetaSchema,
		MetadataIndexes:             metadataIndexesValue(categoryQuery.MetadataIndexes),
	}
	if categoryQuery.SectionConfig != "" {
		category.SectionConfig = types.JSON(categoryQuery.SectionConfig)
	}

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&category).Error; err != nil {
			return friendlyUniqueError("category", err)
		}
		_, err := ctx.recordTemplateRevision(tx, models.RevisionKindCreate, models.TemplateCarrierCategory, category.ID,
			nil, models.NewTemplateSnapshot(models.TemplateCarrierCategory, &category), categoryQuery.RevisionApplied)
		return err
	})
	if err != nil {
		return nil, err
	}

	ctx.Logger().Info(models.LogActionCreate, "category", &category.ID, category.Name, "Created category", nil)

	ctx.RunAfterPluginHooks("after_category_create", map[string]any{
		"id":          float64(category.ID),
		"name":        category.Name,
		"description": category.Description,
	})

	ctx.InvalidateSearchCacheByType(EntityTypeCategory)
	return &category, nil
}

func (ctx *MahresourcesContext) UpdateCategory(categoryQuery *query_models.CategoryEditor) (*models.Category, error) {
	if err := ctx.requireTaxonomyRole("editing a category"); err != nil {
		return nil, err
	}
	if err := ValidateEntityName(categoryQuery.Name, "category"); err != nil {
		return nil, err
	}

	// Findings 17/93: the edit form was the path the report reproduced on.
	if err := validateCategoryMetadataIndexes(categoryQuery.MetadataIndexes, "group"); err != nil {
		return nil, err
	}
	if err := ValidateMetaSchema(categoryQuery.MetaSchema); err != nil {
		return nil, err
	}
	if err := ValidateSectionConfig(categoryQuery.SectionConfig); err != nil {
		return nil, err
	}

	hookData := map[string]any{
		"id":          float64(categoryQuery.ID),
		"name":        categoryQuery.Name,
		"description": categoryQuery.Description,
	}
	hookData, hookErr := ctx.RunBeforePluginHooks("before_category_update", hookData)
	if hookErr != nil {
		return nil, hookErr
	}
	if name, ok := hookData["name"].(string); ok {
		categoryQuery.Name = name
	}
	if desc, ok := hookData["description"].(string); ok {
		categoryQuery.Description = desc
	}

	var category models.Category
	var checkPlan carrierCheckPlan
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// Lock first, then read the pre-save state under the lock: the revision
		// diffs against what is really stored, and a concurrent save waits here.
		if err := lockTemplateCarrier(tx, &category, categoryQuery.ID); err != nil {
			return err
		}
		oldMetaSchema := category.MetaSchema
		before := models.NewTemplateSnapshot(models.TemplateCarrierCategory, &category)
		applyCategoryEditor(&category, categoryQuery)
		if err := saveExisting(tx, &category); err != nil {
			return friendlyUniqueError("category", err)
		}
		plan, err := ctx.prepareCarrierSchemaCheckTx(tx, models.TemplateCarrierCategory, category.ID, category.Name, oldMetaSchema, category.MetaSchema, false)
		if err != nil {
			return err
		}
		checkPlan = plan
		_, err = ctx.recordTemplateRevision(tx, models.RevisionKindUpdate, models.TemplateCarrierCategory, category.ID,
			before, models.NewTemplateSnapshot(models.TemplateCarrierCategory, &category), categoryQuery.RevisionApplied)
		return err
	})
	if err != nil {
		return nil, err
	}

	ctx.scheduleCarrierSchemaCheck(checkPlan)

	ctx.Logger().Info(models.LogActionUpdate, "category", &category.ID, category.Name, "Updated category", nil)

	ctx.RunAfterPluginHooks("after_category_update", map[string]any{
		"id":          float64(category.ID),
		"name":        category.Name,
		"description": category.Description,
	})

	ctx.InvalidateSearchCacheByType(EntityTypeCategory)
	return &category, nil
}

// applyCategoryEditor maps editor input onto the loaded category. An empty
// SectionConfig means "keep the current one", which is why a restore does not
// use it: it applies an exact target state instead.
func applyCategoryEditor(category *models.Category, categoryQuery *query_models.CategoryEditor) {
	if strings.TrimSpace(categoryQuery.Name) != "" {
		category.Name = categoryQuery.Name
	}
	category.Description = categoryQuery.Description
	category.CustomHeader = categoryQuery.CustomHeader
	category.CustomHeaderCSS = categoryQuery.CustomHeaderCSS
	category.CustomSidebar = categoryQuery.CustomSidebar
	category.CustomSidebarCSS = categoryQuery.CustomSidebarCSS
	category.CustomSummary = categoryQuery.CustomSummary
	category.CustomSummaryCSS = categoryQuery.CustomSummaryCSS
	category.CustomAvatar = categoryQuery.CustomAvatar
	category.CustomAvatarCSS = categoryQuery.CustomAvatarCSS
	category.CustomListHeader = categoryQuery.CustomListHeader
	category.CustomListHeaderCSS = categoryQuery.CustomListHeaderCSS
	category.CustomDetailFooter = categoryQuery.CustomDetailFooter
	category.CustomDetailFooterCSS = categoryQuery.CustomDetailFooterCSS
	category.CustomListFooter = categoryQuery.CustomListFooter
	category.CustomListFooterCSS = categoryQuery.CustomListFooterCSS
	category.CustomHoverCard = categoryQuery.CustomHoverCard
	category.CustomHoverCardCSS = categoryQuery.CustomHoverCardCSS
	category.CustomPanelSummary = categoryQuery.CustomPanelSummary
	category.CustomPanelSummaryCSS = categoryQuery.CustomPanelSummaryCSS
	category.CustomDetailBody = categoryQuery.CustomDetailBody
	category.CustomDetailBodyCSS = categoryQuery.CustomDetailBodyCSS
	category.CustomRelatedEntities = categoryQuery.CustomRelatedEntities
	category.CustomRelatedEntitiesCSS = categoryQuery.CustomRelatedEntitiesCSS
	category.CustomSidebarFooter = categoryQuery.CustomSidebarFooter
	category.CustomSidebarFooterCSS = categoryQuery.CustomSidebarFooterCSS
	category.CustomCardFooter = categoryQuery.CustomCardFooter
	category.CustomCardFooterCSS = categoryQuery.CustomCardFooterCSS
	category.CustomCalendarEntry = categoryQuery.CustomCalendarEntry
	category.CustomCalendarEntryCSS = categoryQuery.CustomCalendarEntryCSS
	category.CustomListEmpty = categoryQuery.CustomListEmpty
	category.CustomListEmptyCSS = categoryQuery.CustomListEmptyCSS
	category.CustomFormGuide = categoryQuery.CustomFormGuide
	category.CustomFormGuideCSS = categoryQuery.CustomFormGuideCSS
	category.CustomDetailTitle = categoryQuery.CustomDetailTitle
	category.CustomDetailTitleCSS = categoryQuery.CustomDetailTitleCSS
	category.CustomDetailDescription = categoryQuery.CustomDetailDescription
	category.CustomDetailDescriptionCSS = categoryQuery.CustomDetailDescriptionCSS
	category.CustomCardTitle = categoryQuery.CustomCardTitle
	category.CustomCardTitleCSS = categoryQuery.CustomCardTitleCSS
	category.CustomCardDescription = categoryQuery.CustomCardDescription
	category.CustomCardDescriptionCSS = categoryQuery.CustomCardDescriptionCSS
	category.CustomOwnEntities = categoryQuery.CustomOwnEntities
	category.CustomOwnEntitiesCSS = categoryQuery.CustomOwnEntitiesCSS
	category.CustomStatistics = categoryQuery.CustomStatistics
	category.CustomStatisticsCSS = categoryQuery.CustomStatisticsCSS
	category.CustomMRQLResult = categoryQuery.CustomMRQLResult
	category.CustomMRQLResultCSS = categoryQuery.CustomMRQLResultCSS
	category.CustomEntityPickerResult = categoryQuery.CustomEntityPickerResult
	category.CustomEntityPickerResultCSS = categoryQuery.CustomEntityPickerResultCSS
	category.CustomCSS = categoryQuery.CustomCSS
	category.MetaSchema = categoryQuery.MetaSchema
	if categoryQuery.MetadataIndexes != nil {
		category.MetadataIndexes = *categoryQuery.MetadataIndexes
	}
	if categoryQuery.SectionConfig != "" {
		category.SectionConfig = types.JSON(categoryQuery.SectionConfig)
	}
}

func (ctx *MahresourcesContext) DeleteCategory(categoryId uint) error {
	if err := ctx.requireTaxonomyRole("deleting a category"); err != nil {
		return err
	}
	// Deleting a category deletes every relation type that references it, and
	// with them every edge of those types, database-wide. Checked before the
	// hook runs, so a refused call cannot fire before_category_delete either.
	// See refuseGlobalCascadeWhenScoped.
	if err := ctx.refuseGlobalCascadeWhenScoped("deleting a category"); err != nil {
		return err
	}

	_, hookErr := ctx.RunBeforePluginHooks("before_category_delete", map[string]any{"id": float64(categoryId)})
	if hookErr != nil {
		return hookErr
	}

	// Load category name before deletion for audit log
	var category models.Category
	if err := ctx.db.First(&category, categoryId).Error; err != nil {
		return err
	}
	categoryName := category.Name

	// Wrap all writes in a transaction to maintain consistency.
	// Without this, a failure midway (e.g. when deleting relation types)
	// would leave the database in an inconsistent state where groups have
	// already lost their category_id but the category still exists.
	// Retried like a relation type delete: with a foreign key from the edge table
	// to the type table (installed outside the app), a concurrent create of a
	// reverse edge can make Postgres pick this transaction as a deadlock victim.
	// The whole transaction reruns; everything after it runs once, on success.
	err := retryRelationTypeWrite(func() error {
		return ctx.db.Transaction(func(tx *gorm.DB) error {
			// Step 2: Take the carrier lock first, like a save does, so a delete cannot
			// interleave with a save that is recording a revision.
			var locked models.Category
			if err := lockTemplateCarrier(tx, &locked, categoryId); err != nil {
				return err
			}
			// Step 3: Remove SchemaCheckState before touching entity rows.
			if err := deleteCarrierSchemaCheckStateTx(tx, models.TemplateCarrierCategory, categoryId); err != nil {
				return err
			}

			// Step 5: Do NOT use Select(clause.Associations) — Category's only association is
			// Groups, and deleting a category must SET NULL on groups (not cascade-delete them).
			// Explicitly clear CategoryId since SQLite FK constraints don't fire reliably.
			if err := tx.Model(&models.Group{}).Where("category_id = ?", categoryId).Update("category_id", nil).Error; err != nil {
				return err
			}
			// Step 6: Clear SchemaConflict rows after entity updates.
			if err := clearCarrierSchemaConflictsTx(tx, models.TemplateCarrierCategory, categoryId); err != nil {
				return err
			}

			// Cascade-delete GroupRelationType records that reference this category
			// (FromCategoryId or ToCategoryId). SQLite FK cascades don't fire reliably.
			var relTypeIDs []uint
			if err := tx.Model(&models.GroupRelationType{}).
				Where("from_category_id = ? OR to_category_id = ?", categoryId, categoryId).
				Pluck("id", &relTypeIDs).Error; err != nil {
				return err
			}
			if len(relTypeIDs) > 0 {
				// Lock every type row this cascade deletes or rewrites (the types and
				// the ones pointing back at them) lowest id first, before the first edge
				// statement. An edit of a type locks its type rows before its edges, so
				// deleting the edges first and the rows after inverts that order.
				var referencing []uint
				if err := tx.Model(&models.GroupRelationType{}).
					Where("back_relation_id IN ?", relTypeIDs).
					Pluck("id", &referencing).Error; err != nil {
					return err
				}
				if err := lockRelationTypeRowsMixed(tx, relTypeIDs, relationRowLockEdit, referencing...); err != nil {
					return err
				}
				// Delete GroupRelation records whose RelationTypeId references these types
				if err := tx.Where("relation_type_id IN ?", relTypeIDs).
					Delete(&models.GroupRelation{}).Error; err != nil {
					return err
				}
				// Clear BackRelationId on any GroupRelationType that points to one of these
				if err := tx.Model(&models.GroupRelationType{}).
					Where("back_relation_id IN ?", relTypeIDs).
					Update("back_relation_id", nil).Error; err != nil {
					return err
				}
				// Delete the GroupRelationType records themselves
				if err := tx.Where("id IN ?", relTypeIDs).
					Delete(&models.GroupRelationType{}).Error; err != nil {
					return err
				}
			}

			if err := models.DeleteTemplateRevisions(tx, models.TemplateCarrierCategory, categoryId); err != nil {
				return err
			}
			return tx.Delete(&category).Error
		})
	})

	if err == nil {
		ctx.Logger().Info(models.LogActionDelete, "category", &categoryId, categoryName, "Deleted category", nil)
		ctx.RunAfterPluginHooks("after_category_delete", map[string]any{"id": float64(categoryId), "name": categoryName})
		ctx.InvalidateSearchCacheByType(EntityTypeCategory)
	}
	return err
}
