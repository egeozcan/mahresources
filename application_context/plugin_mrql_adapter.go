package application_context

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"mahresources/models"
	"mahresources/mrql"
	"mahresources/plugin_system"
)

// pluginMRQLAdapter implements plugin_system.MRQLExecutor using MahresourcesContext.
type pluginMRQLAdapter struct {
	ctx *MahresourcesContext
}

// ExecuteMRQL runs a plugin's mrql_query as the principal that triggered the
// call.
//
// mah.db.mrql_query is the one plugin data path that does not go through
// BindInvocation — it has its own executor — so the identity every other mah.db
// function acquired had to be carried here separately, as the actor id on
// MRQLExecOptions. Without the bind below, a group-confined user's write firing
// a plugin hook let that hook query the entire database through MRQL, which is
// the same defect the entity readers had and is not covered by the URL-path
// plugin deny.
//
// WithMRQLPrincipal rather than WithPrincipal: MRQL enforces scope in SQL
// through its own recursive CTE, so flattening the subtree into a Go allow-list
// here would be duplicated work (see scoping.go).
func (a *pluginMRQLAdapter) ExecuteMRQL(reqCtx context.Context, query string, opts plugin_system.MRQLExecOptions) (*plugin_system.MRQLResult, error) {
	execCtx := a.ctx
	if opts.ActorUserID != 0 {
		execCtx = a.ctx.WithMRQLPrincipal(reqCtx, a.ctx.principalForPluginActor(opts.ActorUserID))
	}

	parsed, err := mrql.Parse(query)
	if err != nil {
		return nil, err
	}
	// Bind $name placeholders supplied via opts.Params before validation.
	// Always called so an unbound placeholder surfaces a clear missing-param
	// error instead of reaching the translator.
	bindParams := make(map[string]any, len(opts.Params))
	for k, v := range opts.Params {
		bindParams[k] = v
	}
	if err := mrql.BindParams(parsed, bindParams); err != nil {
		return nil, err
	}
	if err := mrql.Validate(parsed); err != nil {
		return nil, err
	}

	if opts.Limit > 0 {
		parsed.Limit = opts.Limit
	}

	entityType := mrql.ExtractEntityType(parsed)
	if entityType == mrql.EntityUnspecified {
		return nil, fmt.Errorf("MRQL query must specify an entity type (e.g. type=resource)")
	}
	parsed.EntityType = entityType

	// Explicit SCOPE in the query string wins over the plugin's external scope.
	// ResolveMRQLScope rather than mrql.ResolveScope: for a confined principal
	// the former resolves within its subtree, so a SCOPE naming a group outside
	// it cannot be used to probe for that group's existence by name.
	scopeID := opts.ScopeID
	if parsed.Scope != nil {
		resolvedID, err := execCtx.ResolveMRQLScope(parsed)
		if err != nil {
			return nil, err
		}
		scopeID = resolvedID
	}

	// GROUP BY path. ExecuteMRQLGroupedWithScope applies the principal's forced
	// scope itself, so it needs no clamp here.
	if parsed.GroupBy != nil {
		if opts.Buckets > 0 {
			parsed.BucketLimit = opts.Buckets
		}
		grouped, err := execCtx.ExecuteMRQLGroupedWithScope(reqCtx, parsed, scopeID)
		if err != nil {
			return nil, err
		}
		return a.convertGrouped(grouped), nil
	}

	// Flat path. ExecuteSingleEntityWithScope takes the scope it is handed and
	// asks nothing about the principal — it is the only executor entry point
	// that does not, which is why the clamp is explicit here and mirrors
	// ExecuteMRQLScoped: a confined principal's scope replaces whatever the
	// plugin requested, including scope = "global", and an unresolvable one
	// becomes the sentinel that matches no rows.
	effectiveScope, err := execCtx.effectiveMRQLRequestedScope(scopeID)
	if err != nil {
		return nil, err
	}
	translateOpts := execCtx.mrqlTranslateOptions()
	result, err := execCtx.ExecuteSingleEntityWithScope(reqCtx, parsed, entityType, translateOpts, effectiveScope)
	if err != nil {
		return nil, err
	}
	return a.convertFlat(result), nil
}

func (a *pluginMRQLAdapter) convertFlat(result *MRQLResult) *plugin_system.MRQLResult {
	pr := &plugin_system.MRQLResult{
		EntityType: result.EntityType,
		Mode:       "flat",
	}
	for _, r := range result.Resources {
		pr.Items = append(pr.Items, mrqlResourceToMap(&r))
	}
	for _, n := range result.Notes {
		pr.Items = append(pr.Items, mrqlNoteToMap(&n))
	}
	for _, g := range result.Groups {
		pr.Items = append(pr.Items, mrqlGroupToMap(&g))
	}
	return pr
}

func (a *pluginMRQLAdapter) convertGrouped(result *MRQLGroupedResult) *plugin_system.MRQLResult {
	pr := &plugin_system.MRQLResult{
		EntityType: result.EntityType,
	}
	if result.Mode == "aggregated" {
		pr.Mode = "aggregated"
		pr.Rows = result.Rows
		return pr
	}
	pr.Mode = "bucketed"
	for _, bucket := range result.Groups {
		group := plugin_system.MRQLResultGroup{Key: bucket.Key}
		switch items := bucket.Items.(type) {
		case []models.Resource:
			for i := range items {
				group.Items = append(group.Items, mrqlResourceToMap(&items[i]))
			}
		case []models.Note:
			for i := range items {
				group.Items = append(group.Items, mrqlNoteToMap(&items[i]))
			}
		case []models.Group:
			for i := range items {
				group.Items = append(group.Items, mrqlGroupToMap(&items[i]))
			}
		}
		pr.Groups = append(pr.Groups, group)
	}
	return pr
}

// mrqlResourceToMap converts a Resource to a map with lowercase/camelCase keys
// matching MRQL field naming conventions.
func mrqlResourceToMap(r *models.Resource) map[string]any {
	m := map[string]any{
		"id":           float64(r.ID),
		"name":         r.Name,
		"description":  r.Description,
		"contentType":  r.ContentType,
		"fileSize":     float64(r.FileSize),
		"width":        float64(r.Width),
		"height":       float64(r.Height),
		"originalName": r.OriginalName,
		"hash":         r.Hash,
		"category":     r.Category,
		// resourceCategoryId is the id of the Resource Category (always set,
		// defaulting to 1); "category" above is the legacy free-text string.
		"resourceCategoryId": float64(r.ResourceCategoryId),
		"entity_type":        "resource",
		"createdAt":          r.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		"updatedAt":          r.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if r.OwnerId != nil {
		m["ownerId"] = float64(*r.OwnerId)
	}
	if len(r.Meta) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(r.Meta, &meta); err == nil {
			m["meta"] = meta
		}
	}
	return m
}

// mrqlNoteToMap converts a Note to a map with lowercase/camelCase keys.
func mrqlNoteToMap(n *models.Note) map[string]any {
	m := map[string]any{
		"id":          float64(n.ID),
		"name":        n.Name,
		"description": n.Description,
		"entity_type": "note",
		"createdAt":   n.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		"updatedAt":   n.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if n.OwnerId != nil {
		m["ownerId"] = float64(*n.OwnerId)
	}
	if n.NoteTypeId != nil {
		m["noteTypeId"] = float64(*n.NoteTypeId)
	}
	if n.StartDate != nil {
		m["startDate"] = n.StartDate.Format("2006-01-02T15:04:05Z07:00")
	}
	if n.EndDate != nil {
		m["endDate"] = n.EndDate.Format("2006-01-02T15:04:05Z07:00")
	}
	if len(n.Meta) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(n.Meta, &meta); err == nil {
			m["meta"] = meta
		}
	}
	return m
}

// mrqlGroupToMap converts a Group to a map with lowercase/camelCase keys.
func mrqlGroupToMap(g *models.Group) map[string]any {
	m := map[string]any{
		"id":          float64(g.ID),
		"name":        g.Name,
		"description": g.Description,
		"entity_type": "group",
		"createdAt":   g.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		"updatedAt":   g.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if g.OwnerId != nil {
		m["ownerId"] = float64(*g.OwnerId)
	}
	if g.CategoryId != nil {
		m["categoryId"] = float64(*g.CategoryId)
	}
	if g.URL != nil {
		u := url.URL(*g.URL)
		m["url"] = u.String()
	}
	if len(g.Meta) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(g.Meta, &meta); err == nil {
			m["meta"] = meta
		}
	}
	return m
}
