package template_filters

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/mrql"
	"mahresources/shortcodes"
)

// ResultRelationsContext reads the relations of a query result's rows, each in
// one statement confined to what the principal may see.
type ResultRelationsContext interface {
	budgetLogger
	MRQLQueryTimeout() time.Duration
	ResultOwners(reqCtx context.Context, ids []uint) (map[uint]*models.Group, error)
	ResultSeries(reqCtx context.Context, ids []uint) (map[uint]*models.Series, error)
	ResultTags(reqCtx context.Context, rows []application_context.ResultRow) (map[application_context.ResultRow][]*models.Tag, error)
	ResultLists(reqCtx context.Context, field string, names int, rows []application_context.ResultRow) (map[application_context.ResultRow]application_context.ResultList, error)
	LoadMRQLRenderData(reqCtx context.Context, resourceCategoryIDs, noteTypeIDs, categoryIDs, scopeGroupIDs []uint) (*application_context.MRQLRenderData, error)
}

// BuildRelationReader returns the reader a result's rows and a page's cards
// load their owner, tags and series with, and a table its relation columns.
// Each relation takes one unit of the page's query budget for all rows and runs
// under the MRQL query timeout; a relation no row has a reference to costs
// neither.
func BuildRelationReader(appCtx ResultRelationsContext) shortcodes.RelationReader {
	return relationReader(appCtx, true)
}

// relationReader is BuildRelationReader; log is false for a render that may not
// write log rows.
func relationReader(appCtx ResultRelationsContext, log bool) shortcodes.RelationReader {
	return func(reqCtx context.Context, relation string, rows []shortcodes.RelationRow) (map[shortcodes.RelationKey]any, error) {
		read := relationStatement(appCtx, relation, rows)
		if read == nil {
			return nil, nil
		}
		var onExceeded func(int)
		if log {
			onExceeded = func(limit int) { logPageQueryBudgetExceeded(appCtx, limit) }
		}
		if err := shortcodes.ChargeQueryBudget(reqCtx, onExceeded); err != nil {
			return nil, err
		}
		// WithTimeout keeps an earlier parent deadline.
		bounded, cancel := context.WithTimeout(reqCtx, appCtx.MRQLQueryTimeout())
		defer cancel()
		values, err := read(bounded)
		if err != nil && log && reqCtx.Err() == nil {
			appCtx.Logger().Warning(models.LogActionSystem, "shortcode", nil, "",
				fmt.Sprintf("loading %s for %d template rows failed: %v", relation, len(rows), err),
				map[string]interface{}{"relation": relation, "rows": len(rows)})
		}
		return values, err
	}
}

// relationStatement returns the read of relation for rows, or nil when no row
// can have it.
func relationStatement(appCtx ResultRelationsContext, relation string, rows []shortcodes.RelationRow) func(context.Context) (map[shortcodes.RelationKey]any, error) {
	if relation == "Tags" {
		return func(ctx context.Context) (map[shortcodes.RelationKey]any, error) {
			wanted := resultRows(rows)
			tags, err := appCtx.ResultTags(ctx, wanted)
			if err != nil {
				return nil, err
			}
			out := make(map[shortcodes.RelationKey]any, len(tags))
			for row, list := range tags {
				out[shortcodes.RelationKey(row)] = list
			}
			return out, nil
		}
	}

	switch relation {
	case "Owner", "Series", "Category":
	default:
		return listStatement(appCtx, relation, rows)
	}

	refs := make(map[shortcodes.RelationKey]uint, len(rows))
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		if ref := relationRef(row.Entity, relation); ref != nil && *ref != 0 {
			refs[row.RelationKey] = *ref
			ids = append(ids, *ref)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	switch relation {
	case "Owner":
		return func(ctx context.Context) (map[shortcodes.RelationKey]any, error) {
			owners, err := appCtx.ResultOwners(ctx, ids)
			return byReference(refs, owners), err
		}
	case "Series":
		return func(ctx context.Context) (map[shortcodes.RelationKey]any, error) {
			series, err := appCtx.ResultSeries(ctx, ids)
			return byReference(refs, series), err
		}
	case "Category":
		return func(ctx context.Context) (map[shortcodes.RelationKey]any, error) {
			data, err := appCtx.LoadMRQLRenderData(ctx, nil, nil, ids, nil)
			if err != nil {
				return nil, err
			}
			return byReference(refs, data.Categories), nil
		}
	}
	return nil
}

// listStatement is the read of a table's relation column: an MRQL relation
// field, or its count. It is nil when no row's type has the field.
func listStatement(appCtx ResultRelationsContext, column string, rows []shortcodes.RelationRow) func(context.Context) (map[shortcodes.RelationKey]any, error) {
	field, counted := strings.CutSuffix(column, ".count")
	names := shortcodes.RelatedListNames
	if counted {
		names = 0
	}
	if !slices.ContainsFunc(rows, func(row shortcodes.RelationRow) bool {
		_, ok := mrql.LookupRelationLink(mrql.ValidEntityTypes[row.EntityType], field)
		return ok
	}) {
		return nil
	}
	return func(ctx context.Context) (map[shortcodes.RelationKey]any, error) {
		lists, err := appCtx.ResultLists(ctx, field, names, resultRows(rows))
		if err != nil {
			return nil, err
		}
		out := make(map[shortcodes.RelationKey]any, len(lists))
		for row, list := range lists {
			related := shortcodes.RelatedList(list)
			out[shortcodes.RelationKey(row)] = &related
		}
		return out, nil
	}
}

func resultRows(rows []shortcodes.RelationRow) []application_context.ResultRow {
	out := make([]application_context.ResultRow, len(rows))
	for i, row := range rows {
		out[i] = application_context.ResultRow(row.RelationKey)
	}
	return out
}

// relationRef is the foreign key of relation on a row's entity.
func relationRef(entity any, relation string) *uint {
	switch e := entity.(type) {
	case *models.Resource:
		switch relation {
		case "Owner":
			return e.OwnerId
		case "Series":
			return e.SeriesID
		}
	case *models.Note:
		if relation == "Owner" {
			return e.OwnerId
		}
	case *models.Group:
		switch relation {
		case "Owner":
			return e.OwnerId
		case "Category":
			return e.CategoryId
		}
	}
	return nil
}

func byReference[T any](refs map[shortcodes.RelationKey]uint, records map[uint]*T) map[shortcodes.RelationKey]any {
	out := make(map[shortcodes.RelationKey]any, len(refs))
	for key, id := range refs {
		if record := records[id]; record != nil {
			out[key] = record
		}
	}
	return out
}

// withResultRelations runs a query and gives the result's rows their relations.
func withResultRelations(appCtx QueryExecutorContext, read shortcodes.RelationReader) shortcodes.QueryExecutor {
	return func(reqCtx context.Context, query string, opts shortcodes.QueryOptions) (*shortcodes.QueryResult, error) {
		result, err := executeMRQLForShortcode(reqCtx, appCtx, query, opts)
		if err == nil {
			shortcodes.AttachRelations(result, read)
		}
		return result, err
	}
}

// MRQLResultRelations returns the shared relations of an MRQL result a handler
// renders itself.
func MRQLResultRelations(appCtx ResultRelationsContext, result *application_context.MRQLResult) *shortcodes.ResultRelations {
	return shortcodes.NewResultRelations(relationRows(nil, result), BuildRelationReader(appCtx))
}

// MRQLGroupedResultRelations is MRQLResultRelations over every bucket.
func MRQLGroupedResultRelations(appCtx ResultRelationsContext, result *application_context.MRQLGroupedResult) *shortcodes.ResultRelations {
	var rows []shortcodes.RelationRow
	for i := range result.Groups {
		rows = relationRows(rows, bucketResult(result.Groups[i].Items))
	}
	return shortcodes.NewResultRelations(rows, BuildRelationReader(appCtx))
}

func relationRows(rows []shortcodes.RelationRow, result *application_context.MRQLResult) []shortcodes.RelationRow {
	add := func(entityType string, id uint, entity any) {
		rows = append(rows, shortcodes.RelationRow{RelationKey: shortcodes.RelationKey{EntityType: entityType, EntityID: id}, Entity: entity})
	}
	for i := range result.Resources {
		add("resource", result.Resources[i].ID, &result.Resources[i])
	}
	for i := range result.Notes {
		add("note", result.Notes[i].ID, &result.Notes[i])
	}
	for i := range result.Groups {
		add("group", result.Groups[i].ID, &result.Groups[i])
	}
	return rows
}

// bucketResult is the rows of one GROUP BY bucket as a flat result.
func bucketResult(items any) *application_context.MRQLResult {
	switch rows := items.(type) {
	case []models.Resource:
		return &application_context.MRQLResult{Resources: rows}
	case []models.Note:
		return &application_context.MRQLResult{Notes: rows}
	case []models.Group:
		return &application_context.MRQLResult{Groups: rows}
	}
	return &application_context.MRQLResult{}
}
