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

func (ctx *MahresourcesContext) GetResourceCategory(id uint) (*models.ResourceCategory, error) {
	var resourceCategory models.ResourceCategory

	return &resourceCategory, ctx.db.Preload(clause.Associations, pageLimit).First(&resourceCategory, id).Error
}

func (ctx *MahresourcesContext) GetResourceCategories(offset, maxResults int, query *query_models.ResourceCategoryQuery) ([]models.ResourceCategory, error) {
	var resourceCategories []models.ResourceCategory
	scope := database_scopes.ResourceCategoryQuery(query)

	return resourceCategories, ctx.db.Scopes(scope).Limit(maxResults).Offset(offset).Find(&resourceCategories).Error
}

func (ctx *MahresourcesContext) GetResourceCategoriesCount(query *query_models.ResourceCategoryQuery) (int64, error) {
	var resourceCategory models.ResourceCategory
	var count int64

	return count, ctx.db.Scopes(database_scopes.ResourceCategoryQuery(query)).Model(&resourceCategory).Count(&count).Error
}

func (ctx *MahresourcesContext) GetResourceCategoriesWithIds(ids *[]uint, limit int) ([]models.ResourceCategory, error) {
	var resourceCategories []models.ResourceCategory

	if len(*ids) == 0 {
		return resourceCategories, nil
	}

	query := ctx.db

	if limit > 0 {
		query = query.Limit(limit)
	}

	return resourceCategories, query.Find(&resourceCategories, *ids).Error
}

func (ctx *MahresourcesContext) CreateResourceCategory(query *query_models.ResourceCategoryCreator) (*models.ResourceCategory, error) {
	if err := ctx.requireTaxonomyRole("creating a resource category"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(query.Name) == "" {
		return nil, errors.New("resource category name must be non-empty")
	}

	if err := ValidateEntityName(query.Name, "resource category"); err != nil {
		return nil, err
	}

	// Findings 17/93.
	if err := validateCategoryMetadataIndexes(query.MetadataIndexes, "resource"); err != nil {
		return nil, err
	}
	if err := ValidateMetaSchema(query.MetaSchema); err != nil {
		return nil, err
	}
	if err := ValidateSectionConfig(query.SectionConfig); err != nil {
		return nil, err
	}

	if err := ValidateAutoDetectRules(query.AutoDetectRules); err != nil {
		return nil, err
	}

	resourceCategory := models.ResourceCategory{
		Name:                        query.Name,
		Description:                 query.Description,
		CustomHeader:                query.CustomHeader,
		CustomHeaderCSS:             query.CustomHeaderCSS,
		CustomSidebar:               query.CustomSidebar,
		CustomSidebarCSS:            query.CustomSidebarCSS,
		CustomSummary:               query.CustomSummary,
		CustomSummaryCSS:            query.CustomSummaryCSS,
		CustomAvatar:                query.CustomAvatar,
		CustomAvatarCSS:             query.CustomAvatarCSS,
		CustomListHeader:            query.CustomListHeader,
		CustomListHeaderCSS:         query.CustomListHeaderCSS,
		CustomDetailFooter:          query.CustomDetailFooter,
		CustomDetailFooterCSS:       query.CustomDetailFooterCSS,
		CustomListFooter:            query.CustomListFooter,
		CustomListFooterCSS:         query.CustomListFooterCSS,
		CustomHoverCard:             query.CustomHoverCard,
		CustomHoverCardCSS:          query.CustomHoverCardCSS,
		CustomPanelSummary:          query.CustomPanelSummary,
		CustomPanelSummaryCSS:       query.CustomPanelSummaryCSS,
		CustomDetailBody:            query.CustomDetailBody,
		CustomDetailBodyCSS:         query.CustomDetailBodyCSS,
		CustomRelatedEntities:       query.CustomRelatedEntities,
		CustomRelatedEntitiesCSS:    query.CustomRelatedEntitiesCSS,
		CustomSidebarFooter:         query.CustomSidebarFooter,
		CustomSidebarFooterCSS:      query.CustomSidebarFooterCSS,
		CustomCardFooter:            query.CustomCardFooter,
		CustomCardFooterCSS:         query.CustomCardFooterCSS,
		CustomCalendarEntry:         query.CustomCalendarEntry,
		CustomCalendarEntryCSS:      query.CustomCalendarEntryCSS,
		CustomListEmpty:             query.CustomListEmpty,
		CustomListEmptyCSS:          query.CustomListEmptyCSS,
		CustomFormGuide:             query.CustomFormGuide,
		CustomFormGuideCSS:          query.CustomFormGuideCSS,
		CustomDetailTitle:           query.CustomDetailTitle,
		CustomDetailTitleCSS:        query.CustomDetailTitleCSS,
		CustomDetailDescription:     query.CustomDetailDescription,
		CustomDetailDescriptionCSS:  query.CustomDetailDescriptionCSS,
		CustomCardTitle:             query.CustomCardTitle,
		CustomCardTitleCSS:          query.CustomCardTitleCSS,
		CustomCardDescription:       query.CustomCardDescription,
		CustomCardDescriptionCSS:    query.CustomCardDescriptionCSS,
		CustomPreview:               query.CustomPreview,
		CustomPreviewCSS:            query.CustomPreviewCSS,
		CustomDetailPreview:         query.CustomDetailPreview,
		CustomDetailPreviewCSS:      query.CustomDetailPreviewCSS,
		CustomCardPreview:           query.CustomCardPreview,
		CustomCardPreviewCSS:        query.CustomCardPreviewCSS,
		CustomLightbox:              query.CustomLightbox,
		CustomLightboxCSS:           query.CustomLightboxCSS,
		CustomCell:                  query.CustomCell,
		CustomCellCSS:               query.CustomCellCSS,
		CustomCellHeader:            query.CustomCellHeader,
		CustomCellHeaderCSS:         query.CustomCellHeaderCSS,
		CustomMRQLResult:            query.CustomMRQLResult,
		CustomMRQLResultCSS:         query.CustomMRQLResultCSS,
		CustomEntityPickerResult:    query.CustomEntityPickerResult,
		CustomEntityPickerResultCSS: query.CustomEntityPickerResultCSS,
		CustomCSS:                   query.CustomCSS,
		MetaSchema:                  query.MetaSchema,
		MetadataIndexes:             metadataIndexesValue(query.MetadataIndexes),
		AutoDetectRules:             query.AutoDetectRules,
	}
	if query.SectionConfig != "" {
		resourceCategory.SectionConfig = types.JSON(query.SectionConfig)
	}

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&resourceCategory).Error; err != nil {
			return friendlyUniqueError("resource category", err)
		}
		_, err := ctx.recordTemplateRevision(tx, models.RevisionKindCreate, models.TemplateCarrierResourceCategory, resourceCategory.ID,
			nil, models.NewTemplateSnapshot(models.TemplateCarrierResourceCategory, &resourceCategory), query.RevisionApplied)
		return err
	})
	if err != nil {
		return nil, err
	}

	ctx.Logger().Info(models.LogActionCreate, "resourceCategory", &resourceCategory.ID, resourceCategory.Name, "Created resource category", nil)

	ctx.InvalidateSearchCacheByType(EntityTypeResourceCategory)
	return &resourceCategory, nil
}

func (ctx *MahresourcesContext) UpdateResourceCategory(query *query_models.ResourceCategoryEditor) (*models.ResourceCategory, error) {
	if err := ctx.requireTaxonomyRole("editing a resource category"); err != nil {
		return nil, err
	}
	// Findings 17/93.
	if err := validateCategoryMetadataIndexes(query.MetadataIndexes, "resource"); err != nil {
		return nil, err
	}
	if err := ValidateMetaSchema(query.MetaSchema); err != nil {
		return nil, err
	}
	if err := ValidateSectionConfig(query.SectionConfig); err != nil {
		return nil, err
	}

	if err := ValidateAutoDetectRules(query.AutoDetectRules); err != nil {
		return nil, err
	}

	var resourceCategory models.ResourceCategory
	var checkPlan carrierCheckPlan
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// Lock first, then read the pre-save state under the lock.
		if err := lockTemplateCarrier(tx, &resourceCategory, query.ID); err != nil {
			return err
		}
		oldMetaSchema := resourceCategory.MetaSchema
		before := models.NewTemplateSnapshot(models.TemplateCarrierResourceCategory, &resourceCategory)
		applyResourceCategoryEditor(&resourceCategory, query)
		if err := saveExisting(tx, &resourceCategory); err != nil {
			return friendlyUniqueError("resource category", err)
		}
		plan, err := ctx.prepareCarrierSchemaCheckTx(tx, models.TemplateCarrierResourceCategory, resourceCategory.ID, resourceCategory.Name, oldMetaSchema, resourceCategory.MetaSchema, false)
		if err != nil {
			return err
		}
		checkPlan = plan
		_, err = ctx.recordTemplateRevision(tx, models.RevisionKindUpdate, models.TemplateCarrierResourceCategory, resourceCategory.ID,
			before, models.NewTemplateSnapshot(models.TemplateCarrierResourceCategory, &resourceCategory), query.RevisionApplied)
		return err
	})
	if err != nil {
		return nil, err
	}

	ctx.scheduleCarrierSchemaCheck(checkPlan)

	ctx.Logger().Info(models.LogActionUpdate, "resourceCategory", &resourceCategory.ID, resourceCategory.Name, "Updated resource category", nil)

	ctx.InvalidateSearchCacheByType(EntityTypeResourceCategory)
	return &resourceCategory, nil
}

// applyResourceCategoryEditor maps editor input onto the loaded resource
// category. An empty SectionConfig means "keep the current one", which is why a
// restore does not use it: it applies an exact target state instead.
func applyResourceCategoryEditor(resourceCategory *models.ResourceCategory, query *query_models.ResourceCategoryEditor) {
	if strings.TrimSpace(query.Name) != "" {
		resourceCategory.Name = query.Name
	}
	resourceCategory.Description = query.Description
	resourceCategory.CustomHeader = query.CustomHeader
	resourceCategory.CustomHeaderCSS = query.CustomHeaderCSS
	resourceCategory.CustomSidebar = query.CustomSidebar
	resourceCategory.CustomSidebarCSS = query.CustomSidebarCSS
	resourceCategory.CustomSummary = query.CustomSummary
	resourceCategory.CustomSummaryCSS = query.CustomSummaryCSS
	resourceCategory.CustomAvatar = query.CustomAvatar
	resourceCategory.CustomAvatarCSS = query.CustomAvatarCSS
	resourceCategory.CustomListHeader = query.CustomListHeader
	resourceCategory.CustomListHeaderCSS = query.CustomListHeaderCSS
	resourceCategory.CustomDetailFooter = query.CustomDetailFooter
	resourceCategory.CustomDetailFooterCSS = query.CustomDetailFooterCSS
	resourceCategory.CustomListFooter = query.CustomListFooter
	resourceCategory.CustomListFooterCSS = query.CustomListFooterCSS
	resourceCategory.CustomHoverCard = query.CustomHoverCard
	resourceCategory.CustomHoverCardCSS = query.CustomHoverCardCSS
	resourceCategory.CustomPanelSummary = query.CustomPanelSummary
	resourceCategory.CustomPanelSummaryCSS = query.CustomPanelSummaryCSS
	resourceCategory.CustomDetailBody = query.CustomDetailBody
	resourceCategory.CustomDetailBodyCSS = query.CustomDetailBodyCSS
	resourceCategory.CustomRelatedEntities = query.CustomRelatedEntities
	resourceCategory.CustomRelatedEntitiesCSS = query.CustomRelatedEntitiesCSS
	resourceCategory.CustomSidebarFooter = query.CustomSidebarFooter
	resourceCategory.CustomSidebarFooterCSS = query.CustomSidebarFooterCSS
	resourceCategory.CustomCardFooter = query.CustomCardFooter
	resourceCategory.CustomCardFooterCSS = query.CustomCardFooterCSS
	resourceCategory.CustomCalendarEntry = query.CustomCalendarEntry
	resourceCategory.CustomCalendarEntryCSS = query.CustomCalendarEntryCSS
	resourceCategory.CustomListEmpty = query.CustomListEmpty
	resourceCategory.CustomListEmptyCSS = query.CustomListEmptyCSS
	resourceCategory.CustomFormGuide = query.CustomFormGuide
	resourceCategory.CustomFormGuideCSS = query.CustomFormGuideCSS
	resourceCategory.CustomDetailTitle = query.CustomDetailTitle
	resourceCategory.CustomDetailTitleCSS = query.CustomDetailTitleCSS
	resourceCategory.CustomDetailDescription = query.CustomDetailDescription
	resourceCategory.CustomDetailDescriptionCSS = query.CustomDetailDescriptionCSS
	resourceCategory.CustomCardTitle = query.CustomCardTitle
	resourceCategory.CustomCardTitleCSS = query.CustomCardTitleCSS
	resourceCategory.CustomCardDescription = query.CustomCardDescription
	resourceCategory.CustomCardDescriptionCSS = query.CustomCardDescriptionCSS
	resourceCategory.CustomPreview = query.CustomPreview
	resourceCategory.CustomPreviewCSS = query.CustomPreviewCSS
	resourceCategory.CustomDetailPreview = query.CustomDetailPreview
	resourceCategory.CustomDetailPreviewCSS = query.CustomDetailPreviewCSS
	resourceCategory.CustomCardPreview = query.CustomCardPreview
	resourceCategory.CustomCardPreviewCSS = query.CustomCardPreviewCSS
	resourceCategory.CustomLightbox = query.CustomLightbox
	resourceCategory.CustomLightboxCSS = query.CustomLightboxCSS
	resourceCategory.CustomCell = query.CustomCell
	resourceCategory.CustomCellCSS = query.CustomCellCSS
	resourceCategory.CustomCellHeader = query.CustomCellHeader
	resourceCategory.CustomCellHeaderCSS = query.CustomCellHeaderCSS
	resourceCategory.CustomMRQLResult = query.CustomMRQLResult
	resourceCategory.CustomMRQLResultCSS = query.CustomMRQLResultCSS
	resourceCategory.CustomEntityPickerResult = query.CustomEntityPickerResult
	resourceCategory.CustomEntityPickerResultCSS = query.CustomEntityPickerResultCSS
	resourceCategory.CustomCSS = query.CustomCSS
	resourceCategory.MetaSchema = query.MetaSchema
	if query.MetadataIndexes != nil {
		resourceCategory.MetadataIndexes = *query.MetadataIndexes
	}
	resourceCategory.AutoDetectRules = query.AutoDetectRules
	if query.SectionConfig != "" {
		resourceCategory.SectionConfig = types.JSON(query.SectionConfig)
	}
}

func (ctx *MahresourcesContext) DeleteResourceCategory(resourceCategoryId uint) error {
	if err := ctx.requireTaxonomyRole("deleting a resource category"); err != nil {
		return err
	}
	if resourceCategoryId == ctx.DefaultResourceCategoryID {
		return errors.New("cannot delete the default resource category")
	}

	var resourceCategory models.ResourceCategory
	if err := ctx.db.First(&resourceCategory, resourceCategoryId).Error; err != nil {
		return err
	}
	resourceCategoryName := resourceCategory.Name

	// Wrap in a transaction so that if the reassignment fails, nothing changes.
	// Strictly follows global lock order:
	// Step 2: lock {resourceCategoryId, DefaultResourceCategoryID} FOR UPDATE asc
	// Step 3: update/delete SchemaCheckState in asc carrier_id order
	// Step 5: reassign resources to DefaultResourceCategoryID
	// Step 6: delete SchemaConflict rows for deleted category
	var defaultCheckPlan carrierCheckPlan
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		lockIDs := []uint{resourceCategoryId}
		if ctx.DefaultResourceCategoryID != 0 {
			lockIDs = append(lockIDs, ctx.DefaultResourceCategoryID)
		}
		lockedCarriers, err := lockCarriersForUpdateTx(tx, models.TemplateCarrierResourceCategory, lockIDs)
		if err != nil {
			return err
		}
		if _, exists := lockedCarriers[resourceCategoryId]; !exists {
			return gorm.ErrRecordNotFound
		}

		defaultCarrier, hasDefault := lockedCarriers[ctx.DefaultResourceCategoryID]
		defaultConcreteHash := ""
		if hasDefault {
			defaultConcreteHash = ctx.concreteHashOf(defaultCarrier.MetaSchema)
		}

		// Step 3: mutate SchemaCheckState rows in ascending carrier_id order.
		step3IDs := []uint{resourceCategoryId}
		if hasDefault && defaultConcreteHash != "" {
			step3IDs = append(step3IDs, ctx.DefaultResourceCategoryID)
		}
		if len(step3IDs) == 2 && step3IDs[0] > step3IDs[1] {
			step3IDs[0], step3IDs[1] = step3IDs[1], step3IDs[0]
		}
		for _, cid := range step3IDs {
			if cid == resourceCategoryId {
				if err := deleteCarrierSchemaCheckStateTx(tx, models.TemplateCarrierResourceCategory, resourceCategoryId); err != nil {
					return err
				}
			} else {
				plan, err := ctx.prepareCarrierSchemaCheckTx(tx, models.TemplateCarrierResourceCategory, defaultCarrier.ID, defaultCarrier.Name, "", defaultCarrier.MetaSchema, true)
				if err != nil {
					return err
				}
				defaultCheckPlan = plan
			}
		}

		// Step 5: Reassign resources to the default category instead of setting NULL.
		// Done explicitly since SQLite FK constraints don't fire reliably.
		if err := tx.Model(&models.Resource{}).Where("resource_category_id = ?", resourceCategoryId).Update("resource_category_id", ctx.DefaultResourceCategoryID).Error; err != nil {
			return err
		}

		// Step 6: Delete SchemaConflict rows for the deleted category after entity updates.
		if err := clearCarrierSchemaConflictsTx(tx, models.TemplateCarrierResourceCategory, resourceCategoryId); err != nil {
			return err
		}

		if err := models.DeleteTemplateRevisions(tx, models.TemplateCarrierResourceCategory, resourceCategoryId); err != nil {
			return err
		}

		return tx.Delete(&resourceCategory).Error
	})

	if err == nil {
		ctx.scheduleCarrierSchemaCheck(defaultCheckPlan)
		ctx.Logger().Info(models.LogActionDelete, "resourceCategory", &resourceCategoryId, resourceCategoryName, "Deleted resource category", nil)
		ctx.InvalidateSearchCacheByType(EntityTypeResourceCategory)
	}
	return err
}
