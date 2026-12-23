package application_context

import (
	"context"
	"strings"

	"mahresources/models"
	"mahresources/mrql"
)

// The readers behind the relations of a query result's rows. Each reads one
// relation for a whole result in one statement. They run on reqCtx, which does
// not carry the ORM's scope filter, and on WithMRQLPrincipal handles, which
// have none, so each confines a group-limited principal in its own SQL.

// ResultOwners returns the groups of ids the principal may see, without
// associations. A hidden or missing group is absent. The scope root's own owner
// is masked as everywhere else.
func (ctx *MahresourcesContext) ResultOwners(reqCtx context.Context, ids []uint) (map[uint]*models.Group, error) {
	out := map[uint]*models.Group{}
	ids = uniqueNonZeroIDs(ids)
	root, forced, deny := ctx.principalForcedScope()
	if len(ids) == 0 || deny {
		return out, nil
	}
	db := ctx.db.WithContext(reqCtx)
	cond, arg := idSetCondition(db, "groups.id", ids, 1)
	db = db.Where(cond, arg)
	if forced {
		db = mrql.ApplyScopeCTEToListed(db, mrql.EntityGroup, root)
	}
	var groups []*models.Group
	if err := db.Find(&groups).Error; err != nil {
		return nil, err
	}
	ctx.MaskHiddenOwner(groups...)
	for _, g := range groups {
		out[g.ID] = g
	}
	return out, nil
}

// ResultSeries returns the series of ids. Series are not scoped: whoever sees a
// resource sees its series.
func (ctx *MahresourcesContext) ResultSeries(reqCtx context.Context, ids []uint) (map[uint]*models.Series, error) {
	out := map[uint]*models.Series{}
	ids = uniqueNonZeroIDs(ids)
	if len(ids) == 0 {
		return out, nil
	}
	db := ctx.db.WithContext(reqCtx)
	cond, arg := idSetCondition(db, "id", ids, 1)
	var series []*models.Series
	if err := db.Where(cond, arg).Find(&series).Error; err != nil {
		return nil, err
	}
	for _, s := range series {
		out[s.ID] = s
	}
	return out, nil
}

// ResultRow names one row of a query result.
type ResultRow struct {
	EntityType string
	EntityID   uint
}

// resultRowIDs splits rows into the distinct ids of each entity type.
func resultRowIDs(rows []ResultRow) map[string][]uint {
	ids := map[string][]uint{}
	for _, row := range rows {
		ids[row.EntityType] = append(ids[row.EntityType], row.EntityID)
	}
	for entityType := range ids {
		ids[entityType] = uniqueNonZeroIDs(ids[entityType])
	}
	return ids
}

var tagJunctions = []struct{ entityType, table, column string }{
	{"resource", "resource_tags", "resource_id"},
	{"note", "note_tags", "note_id"},
	{"group", "group_tags", "group_id"},
}

// ResultTags returns the tags of every row, by id as the detail pages list
// them. Every requested row has an entry, empty when it has no tags. The rows
// must be ones the principal can see; tags themselves are not scoped.
func (ctx *MahresourcesContext) ResultTags(reqCtx context.Context, rows []ResultRow) (map[ResultRow][]*models.Tag, error) {
	out := make(map[ResultRow][]*models.Tag, len(rows))
	ids := resultRowIDs(rows)
	db := ctx.db.WithContext(reqCtx)
	var links []string
	var args []any
	for _, j := range tagJunctions {
		if len(ids[j.entityType]) == 0 {
			continue
		}
		for _, id := range ids[j.entityType] {
			out[ResultRow{j.entityType, id}] = []*models.Tag{}
		}
		cond, arg := idSetCondition(db, j.column, ids[j.entityType], len(tagJunctions))
		links = append(links, "SELECT '"+j.entityType+"' AS entity_type, "+j.column+" AS entity_id, tag_id FROM "+j.table+" WHERE "+cond)
		args = append(args, arg)
	}
	if len(links) == 0 {
		return out, nil
	}
	found, err := db.Table("tags").
		Select("tags.*, links.entity_type AS link_type, links.entity_id AS link_id").
		Joins("JOIN ("+strings.Join(links, " UNION ALL ")+") links ON links.tag_id = tags.id", args...).
		Order("tags.id").Rows()
	if err != nil {
		return nil, err
	}
	defer found.Close()
	tags := map[uint]*models.Tag{}
	for found.Next() {
		var row struct {
			ID       uint
			LinkType string
			LinkID   uint
		}
		if err := db.ScanRows(found, &row); err != nil {
			return nil, err
		}
		tag := tags[row.ID]
		if tag == nil {
			tag = &models.Tag{}
			if err := db.ScanRows(found, tag); err != nil {
				return nil, err
			}
			tags[row.ID] = tag
		}
		key := ResultRow{row.LinkType, row.LinkID}
		out[key] = append(out[key], tag)
	}
	if err := found.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ResultList is what a table column shows of one row's relation: the first
// names, by id, and how many entities there are.
type ResultList struct {
	Names []string
	Total int64
}

// ResultLists reads the relation field of every row, named as in MRQL, with at
// most names names each; names 0 only counts. Only entities the principal may
// see are named or counted, as in MRQL's <relation>.count. A row without any, or
// of a type that lacks the relation, is absent.
func (ctx *MahresourcesContext) ResultLists(reqCtx context.Context, field string, names int, rows []ResultRow) (map[ResultRow]ResultList, error) {
	out := make(map[ResultRow]ResultList, len(rows))
	root, forced, deny := ctx.principalForcedScope()
	if deny {
		return out, nil
	}
	ids := resultRowIDs(rows)
	db := ctx.db.WithContext(reqCtx)
	var parts []string
	var args []any
	for _, entityType := range mrql.AllEntityTypes {
		link, ok := mrql.LookupRelationLink(entityType, field)
		if !ok || len(ids[entityType.String()]) == 0 {
			continue
		}
		entity, related := link.Table+"."+link.EntityColumn, link.RelatedTable
		cond, arg := idSetCondition(db, entity, ids[entityType.String()], len(mrql.AllEntityTypes))
		list := db.Table(link.Table).Where(cond, arg)
		if relatedType, scoped := relatedEntityTypes[related]; related != link.Table && (names > 0 || forced && scoped) {
			list = list.Joins("JOIN " + related + " ON " + related + ".id = " + link.Table + "." + link.RelatedColumn)
			if forced && scoped {
				list = mrql.ApplyScopeCTEToListed(list, relatedType, root)
			}
		} else if forced && scoped {
			list = mrql.ApplyScopeCTEToListed(list, relatedType, root)
		}
		columns, filter := "x.entity_id, '' AS name, x.total, 1 AS pos", ""
		if names > 0 {
			partition := "OVER (PARTITION BY " + entity + " ORDER BY " + related + ".id)"
			list = list.Select(entity + " AS entity_id, " + related + ".id AS related_id, " + related + ".name AS name, " +
				"COUNT(*) OVER (PARTITION BY " + entity + ") AS total, ROW_NUMBER() " + partition + " AS pos")
			columns, filter = "x.entity_id, COALESCE(x.name, '') AS name, x.total, x.pos", " WHERE x.pos <= ?"
		} else {
			list = list.Select(entity + " AS entity_id, COUNT(*) AS total").Group(entity)
		}
		parts = append(parts, "SELECT '"+entityType.String()+"' AS entity_type, "+columns+" FROM (?) x"+filter)
		args = append(args, list)
		if names > 0 {
			args = append(args, names)
		}
	}
	if len(parts) == 0 {
		return out, nil
	}
	var found []struct {
		EntityType string
		EntityID   uint
		Name       string
		Total      int64
		Pos        int64
	}
	statement := strings.Join(parts, " UNION ALL ")
	if names > 0 {
		statement += " ORDER BY entity_type, entity_id, pos"
	}
	if err := db.Raw(statement, args...).Scan(&found).Error; err != nil {
		return nil, err
	}
	for _, row := range found {
		key := ResultRow{row.EntityType, row.EntityID}
		list := out[key]
		list.Total = row.Total
		if names > 0 {
			list.Names = append(list.Names, row.Name)
		}
		out[key] = list
	}
	return out, nil
}

// relatedEntityTypes are the related tables a group limit applies to.
var relatedEntityTypes = map[string]mrql.EntityType{
	"resources": mrql.EntityResource, "notes": mrql.EntityNote, "groups": mrql.EntityGroup,
}
