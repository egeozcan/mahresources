package application_context

import (
	"context"
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/shortcodes"
)

// relationLink is one many-to-many link [relations] can list: the junction
// table, its column holding the carrier and its column holding the far entity.
type relationLink struct {
	junction, near, far string
}

// relationLinks maps a carrier type and a link kind to its junction. Only
// group-to-group links have a direction; relationLinkFor swaps their columns
// for direction=in.
var relationLinks = map[string]map[string]relationLink{
	"group": {
		shortcodes.RelationsKindGroups:    {"group_related_groups", "group_id", "related_group_id"},
		shortcodes.RelationsKindResources: {"groups_related_resources", "group_id", "resource_id"},
		shortcodes.RelationsKindNotes:     {"groups_related_notes", "group_id", "note_id"},
	},
	"resource": {
		shortcodes.RelationsKindGroups: {"groups_related_resources", "resource_id", "group_id"},
		shortcodes.RelationsKindNotes:  {"resource_notes", "resource_id", "note_id"},
	},
	"note": {
		shortcodes.RelationsKindGroups:    {"groups_related_notes", "note_id", "group_id"},
		shortcodes.RelationsKindResources: {"resource_notes", "note_id", "resource_id"},
	},
}

// relationLinkTarget is the far entity's table, the model whose scope callback
// confines it, and the join that names its category, resource category or
// note type.
type relationLinkTarget struct {
	table        string
	model        any
	categoryJoin string
}

var relationLinkTargets = map[string]relationLinkTarget{
	shortcodes.RelationsKindGroups:    {"groups", &models.Group{}, "LEFT JOIN categories c ON c.id = groups.category_id"},
	shortcodes.RelationsKindResources: {"resources", &models.Resource{}, "LEFT JOIN resource_categories c ON c.id = resources.resource_category_id"},
	shortcodes.RelationsKindNotes:     {"notes", &models.Note{}, "LEFT JOIN note_types c ON c.id = notes.note_type_id"},
}

// carrierTables are the tables of the carrier types that are confined by
// owner, whose own visibility the statement checks.
var carrierTables = map[string]string{"resource": "resources", "note": "notes"}

func relationLinkFor(carrierType, kind, direction string) (relationLink, bool) {
	link, ok := relationLinks[carrierType][kind]
	if ok && carrierType == "group" && kind == shortcodes.RelationsKindGroups && direction == shortcodes.RelationsDirectionIn {
		link.near, link.far = link.far, link.near
	}
	return link, ok
}

// relationLinkRow is one far entity of a link listing.
type relationLinkRow struct {
	ID           uint
	Name         string
	CategoryName *string
	Description  string
	Meta         []byte
}

// scopeIDsSubquery is a subquery yielding the scope snapshot's group IDs from
// one bound JSON array, which neither driver's bind limit can refuse.
func scopeIDsSubquery(db *gorm.DB) string {
	if db.Dialector.Name() == "postgres" {
		return "SELECT CAST(value AS bigint) FROM jsonb_array_elements_text(CAST(? AS jsonb))"
	}
	return "SELECT value FROM json_each(?)"
}

// relationLinkQuery builds the one statement a link kind runs: the far
// entities joined to the junction rows that name the carrier, in the order the
// far entities were made.
//
// db is the unscoped handle, so the scope callback does not also bind the
// allow-list here. The far end is confined here against the snapshot bound as
// one JSON parameter at any subtree size (the callback itself binds it inline
// up to maxInlinedScopeIDs(db, 1) ids), before LIMIT, so hidden rows never displace
// visible ones. A carrier confined by owner (a resource or note) is checked in
// the same statement; a group carrier was checked against the snapshot before
// any statement ran.
func relationLinkQuery(db *gorm.DB, req shortcodes.RelationsRequest, link relationLink, target relationLinkTarget, limit int, scope *scopeFilter) *gorm.DB {
	cols := target.table + ".id, " + target.table + ".name, c.name AS category_name"
	if req.Details {
		cols += ", " + target.table + ".description, " + target.table + ".meta"
	}
	q := db.Model(target.model).
		Select(cols).
		Joins("JOIN "+link.junction+" j ON j."+link.far+" = "+target.table+".id").
		Joins(target.categoryJoin).
		Where("j."+link.near+" = ?", req.EntityID)
	if scope != nil {
		col, _ := scopeColumn(target.table)
		q = q.Where(target.table+"."+col+" IN ("+scopeIDsSubquery(db)+")", scope.relationScopeJSON())
	}
	if carrier, ok := carrierTables[req.EntityType]; ok && scope != nil {
		q = q.Where("EXISTS (SELECT 1 FROM "+carrier+" cr WHERE cr.id = ? AND cr.owner_id IN ("+scopeIDsSubquery(db)+"))",
			req.EntityID, scope.relationScopeJSON())
	}
	return q.Order("j." + link.far).Limit(limit)
}

// IsEntityVisibleForTemplateRelations checks whether a [relations] lookup will
// reach SQL, so the render layer need not spend query budget on a refused
// lookup. A group carrier is answered from the scope snapshot. A resource or
// note carrier is confined by its owner, which only the statement itself reads,
// so a confined handle answers true and the statement checks it. A confined
// binding without an ORM scope (e.g. WithMRQLPrincipal) cannot answer and is
// unavailable.
func (ctx *MahresourcesContext) IsEntityVisibleForTemplateRelations(entityType string, id uint) (bool, error) {
	switch entityType {
	case "group":
		return ctx.IsGroupVisibleForTemplateRelations(id)
	case "resource", "note":
		if ctx.groupScopeFilter() == nil && ctx.isScopedPrincipal() {
			return false, shortcodes.ErrRelationsUnavailable
		}
		return true, nil
	}
	return false, nil
}

// ListLinkedEntitiesForTemplate lists the entities one kind of many-to-many
// link joins to the carrier, for the [relations] shortcode, as this context's
// principal sees them: a far entity is listed only when the principal may see
// it, and nothing is listed for a carrier the principal may not see. It runs
// one statement, and none for a group carrier outside the scope. With Details
// the far entity's Description and Meta come from the same statement.
func (ctx *MahresourcesContext) ListLinkedEntitiesForTemplate(reqCtx context.Context, req shortcodes.RelationsRequest) ([]shortcodes.RelationEntry, error) {
	link, ok := relationLinkFor(req.EntityType, req.Kind, req.Direction)
	if !ok {
		return nil, fmt.Errorf("relations: a %s has no %q links", req.EntityType, req.Kind)
	}
	target := relationLinkTargets[req.Kind]
	limit := min(max(req.Limit, 1), shortcodes.MaxRelationsLimit)
	if ok, err := ctx.IsEntityVisibleForTemplateRelations(req.EntityType, req.EntityID); !ok {
		return nil, err
	}

	var rows []relationLinkRow
	if err := relationLinkQuery(ctx.WithParentContext(reqCtx).unscopedDB(), req, link, target, limit, ctx.groupScopeFilter()).Find(&rows).Error; err != nil {
		return nil, err
	}
	entries := make([]shortcodes.RelationEntry, 0, len(rows))
	for _, r := range rows {
		e := shortcodes.RelationEntry{EntityID: r.ID, EntityName: r.Name}
		if r.CategoryName != nil {
			e.EntityCategory = *r.CategoryName
		}
		if req.Details {
			e.EntityDescription = r.Description
			if len(r.Meta) > 0 {
				e.EntityMeta = json.RawMessage(r.Meta)
			}
		}
		entries = append(entries, e)
	}
	return entries, nil
}
