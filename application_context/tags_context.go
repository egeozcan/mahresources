package application_context

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"strings"
)

func (ctx *MahresourcesContext) GetTags(offset, maxResults int, query *query_models.TagQuery) ([]models.Tag, error) {
	var tags []models.Tag

	return tags, ctx.db.Scopes(database_scopes.TagQuery(query, false, ctx.listVisibility())).Limit(maxResults).Offset(offset).Find(&tags).Error
}

func (ctx *MahresourcesContext) GetTagsCount(query *query_models.TagQuery) (int64, error) {
	var tag models.Tag
	var count int64

	return count, ctx.db.Scopes(database_scopes.TagQuery(query, true, ctx.listVisibility())).Model(&tag).Count(&count).Error
}

func (ctx *MahresourcesContext) GetTag(id uint) (*models.Tag, error) {
	var tag models.Tag

	return &tag, ctx.db.Preload(clause.Associations, pageLimit).
		Preload("Notes.NoteType").
		Preload("Groups.Category").
		Preload("Resources.ResourceCategory").
		First(&tag, id).Error
}

// GetTagByID returns a tag without preloading associations.
// Use this for internal operations that only need the tag entity itself.
func (ctx *MahresourcesContext) GetTagByID(id uint) (*models.Tag, error) {
	var tag models.Tag
	return &tag, ctx.db.First(&tag, id).Error
}

// GetTagByName returns the tag with an exact-match name. Used to resolve an
// idempotent CreateTag on a unique-name conflict so callers get the existing
// tag back instead of an error.
func (ctx *MahresourcesContext) GetTagByName(name string) (*models.Tag, error) {
	var tag models.Tag
	return &tag, ctx.db.Where("name = ?", name).First(&tag).Error
}

// TagNameExists reports whether [conditional tag=] can match name: whether a tag
// has it, ignoring case as Go does. The database's own LOWER may fold only A to Z
// (SQLite always, PostgreSQL by its locale), so when it finds no tag, the names
// that hold other letters are compared here.
func (ctx *MahresourcesContext) TagNameExists(name string) (bool, error) {
	var found []uint
	err := ctx.db.Model(&models.Tag{}).Where("name = ? OR LOWER(name) = LOWER(?)", name, name).Limit(1).Pluck("id", &found).Error
	if err != nil || len(found) > 0 {
		return len(found) > 0, err
	}
	notASCII := "LENGTH(CAST(name AS BLOB)) <> LENGTH(name)"
	if ctx.Config.DbType == constants.DbTypePosgres {
		notASCII = "OCTET_LENGTH(name) <> CHAR_LENGTH(name)"
	}
	rows, err := ctx.db.Model(&models.Tag{}).Where(notASCII).Select("name").Rows()
	if err != nil {
		return false, err
	}
	defer rows.Close()
	want := strings.ToLower(name)
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return false, err
		}
		if strings.ToLower(tag) == want {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (ctx *MahresourcesContext) GetTagsWithIds(ids *[]uint, limit int) ([]models.Tag, error) {
	var tags []models.Tag

	if len(*ids) == 0 {
		return tags, nil
	}

	query := ctx.db

	if limit > 0 {
		query = query.Limit(limit)
	}

	return tags, query.Find(&tags, *ids).Error
}

// resolveTagCreateInput validates a prospective tag name/description and runs the
// before_tag_create hook, returning the values an actual CreateTag call would use.
// Factored out so PreviewTagCreateName can determine the post-hook name (e.g. for an
// HTML duplicate check) without duplicating the hook-invocation logic.
func (ctx *MahresourcesContext) resolveTagCreateInput(name, description string) (string, string, error) {
	if strings.TrimSpace(name) == "" {
		return "", "", errors.New("tag name must be non-empty")
	}

	if err := ValidateEntityName(name, "tag"); err != nil {
		return "", "", err
	}

	hookData := map[string]any{
		"id":          float64(0),
		"name":        name,
		"description": description,
	}
	hookData, hookErr := ctx.RunBeforePluginHooks("before_tag_create", hookData)
	if hookErr != nil {
		return "", "", hookErr
	}
	if v, ok := hookData["name"].(string); ok {
		name = v
	}
	if v, ok := hookData["description"].(string); ok {
		description = v
	}
	return name, description, nil
}

// PreviewTagCreateName resolves the name a CreateTag call would actually attempt to
// persist, after validation and the before_tag_create hook (which may normalize it).
// Callers that need to detect a duplicate before committing -- e.g. the HTML /tag/new
// form, which shows a friendly preserved-input error instead of CreateTag's idempotent
// silent-resolve -- must check against this resolved name, not the raw user input,
// since a normalizing hook can turn a non-colliding name into a colliding one.
func (ctx *MahresourcesContext) PreviewTagCreateName(name, description string) (string, error) {
	resolvedName, _, err := ctx.resolveTagCreateInput(name, description)
	return resolvedName, err
}

func (ctx *MahresourcesContext) CreateTag(tagQuery *query_models.TagCreator) (*models.Tag, error) {
	name, description, err := ctx.resolveTagCreateInput(tagQuery.Name, tagQuery.Description)
	if err != nil {
		return nil, err
	}
	tagQuery.Name = name
	tagQuery.Description = description

	tag := models.Tag{
		Name:        tagQuery.Name,
		Description: tagQuery.Description,
	}

	if err := ctx.db.Create(&tag).Error; err != nil {
		if isUniqueConstraintError(err) {
			// Idempotent create: a tag with this name already exists, so return it
			// rather than erroring. This lets the autocompleter "Add" a name that
			// exists but sits beyond the suggestion window resolve to the real tag.
			// Nothing was created, so skip the create hooks, audit log, and search
			// cache invalidation. Fall back to the friendly error only if the
			// existing row cannot be read back (so the raw constraint never leaks).
			if existing, lookupErr := ctx.GetTagByName(tag.Name); lookupErr == nil {
				return existing, nil
			}
			return nil, fmt.Errorf("a tag named %q already exists", tagQuery.Name)
		}
		return nil, err
	}

	ctx.Logger().Info(models.LogActionCreate, "tag", &tag.ID, tag.Name, "Created tag", nil)

	ctx.RunAfterPluginHooks("after_tag_create", map[string]any{
		"id":          float64(tag.ID),
		"name":        tag.Name,
		"description": tag.Description,
	})

	ctx.InvalidateSearchCacheByType(EntityTypeTag)
	return &tag, nil
}

func (ctx *MahresourcesContext) UpdateTag(tagQuery *query_models.TagCreator) (*models.Tag, error) {
	if err := ValidateEntityName(tagQuery.Name, "tag"); err != nil {
		return nil, err
	}

	hookData := map[string]any{
		"id":          float64(tagQuery.ID),
		"name":        tagQuery.Name,
		"description": tagQuery.Description,
	}
	hookData, hookErr := ctx.RunBeforePluginHooks("before_tag_update", hookData)
	if hookErr != nil {
		return nil, hookErr
	}
	if name, ok := hookData["name"].(string); ok {
		tagQuery.Name = name
	}
	if desc, ok := hookData["description"].(string); ok {
		tagQuery.Description = desc
	}

	var tag models.Tag
	if err := ctx.db.First(&tag, tagQuery.ID).Error; err != nil {
		return nil, err
	}

	if strings.TrimSpace(tagQuery.Name) != "" {
		tag.Name = tagQuery.Name
	}
	tag.Description = tagQuery.Description

	if err := saveExisting(ctx.db, &tag); err != nil {
		if isUniqueConstraintError(err) {
			return nil, fmt.Errorf("a tag named %q already exists", tag.Name)
		}
		return nil, err
	}

	ctx.Logger().Info(models.LogActionUpdate, "tag", &tag.ID, tag.Name, "Updated tag", nil)

	ctx.RunAfterPluginHooks("after_tag_update", map[string]any{
		"id":          float64(tag.ID),
		"name":        tag.Name,
		"description": tag.Description,
	})

	ctx.invalidateTagAndTaggedSearchCaches()
	return &tag, nil
}

// invalidateTagAndTaggedSearchCaches drops cached results for the tag type and
// for the entity types whose relevance score reads tag names (resources,
// notes, groups), so a rename, delete or merge is not ranked from the old
// names.
func (ctx *MahresourcesContext) invalidateTagAndTaggedSearchCaches() {
	for _, t := range []string{EntityTypeTag, EntityTypeResource, EntityTypeNote, EntityTypeGroup} {
		ctx.InvalidateSearchCacheByType(t)
	}
}

// invalidateAfterTagAssociation drops the cached results of entityType once a
// tag association change has committed. Relevance scores read tag names, so a
// cached result keeps the score it had before the tag was added or removed.
// It passes err through so callers can return it directly.
func (ctx *MahresourcesContext) invalidateAfterTagAssociation(entityType string, err error) error {
	if err == nil {
		ctx.InvalidateSearchCacheByType(entityType)
	}
	return err
}

// tagDeleteEffect is the after-commit payload for one deleted tag, mirroring
// groupDeleteEffect.
type tagDeleteEffect struct {
	ID   uint
	Name string
}

// prepareTagDelete runs the before-delete hook, giving a plugin its veto.
func (ctx *MahresourcesContext) prepareTagDelete(tagID uint) error {
	_, err := ctx.RunBeforePluginHooks("before_tag_delete", map[string]any{"id": float64(tagID)})
	return err
}

// deleteTagInTransaction performs only the database work and returns the effect
// payload to emit once the owning transaction has committed.
func (ctx *MahresourcesContext) deleteTagInTransaction(tagID uint) (tagDeleteEffect, error) {
	// Load tag name before deletion for audit log
	var tag models.Tag
	if err := ctx.db.First(&tag, tagID).Error; err != nil {
		return tagDeleteEffect{}, err
	}
	res := ctx.db.Select(clause.Associations).Delete(&tag)
	if res.Error != nil {
		return tagDeleteEffect{}, res.Error
	}
	// A concurrent delete that won between the read and this delete leaves
	// nothing to delete: report not found, so its effects are not emitted twice.
	if res.RowsAffected == 0 {
		return tagDeleteEffect{}, gorm.ErrRecordNotFound
	}
	return tagDeleteEffect{ID: tagID, Name: tag.Name}, nil
}

// emitTagDeleteEffects runs the log line, after-hook and cache invalidation for
// a committed batch. See emitNoteDeleteEffects.
func (ctx *MahresourcesContext) emitTagDeleteEffects(events []tagDeleteEffect) {
	for _, event := range events {
		id := event.ID
		ctx.Logger().Info(models.LogActionDelete, "tag", &id, event.Name, "Deleted tag", nil)
		ctx.RunAfterPluginHooks("after_tag_delete", map[string]any{"id": float64(event.ID), "name": event.Name})
		ctx.invalidateTagAndTaggedSearchCaches()
	}
}

func (ctx *MahresourcesContext) DeleteTag(tagId uint) error {
	if err := ctx.prepareTagDelete(tagId); err != nil {
		return err
	}

	effect, err := ctx.deleteTagInTransaction(tagId)
	if err != nil {
		return err
	}

	ctx.emitTagDeleteEffects([]tagDeleteEffect{effect})
	return nil
}
