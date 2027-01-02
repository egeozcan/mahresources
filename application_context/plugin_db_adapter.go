package application_context

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/hostfetch"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/plugin_system"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"
)

// pluginDBAdapter implements plugin_system.EntityQuerier using MahresourcesContext.
type pluginDBAdapter struct {
	ctx *MahresourcesContext
}

// BindInvocation returns querier and writer views that run as the user who
// triggered this plugin call, and that carry the call chain so a nested hook
// dispatch can refuse to re-enter a VM already on it.
//
// This is what makes a plugin's writes land with a real CreatedByUserId. Before
// it, every mah.db call ran on one adapter captured at wiring time whose context
// had no principal, so under -auth everything a plugin created was attributed to
// nobody.
//
// A zero actor deliberately skips the bind rather than binding a role-less
// principal with UserID 0. Auth-off and context-less worker paths land here, and
// the unbound singleton is exactly where the existing default-actor stamping
// already produces the right answer (root). applyPrincipalScope happens to
// early-return on actor 0 today, but relying on that would leave a non-nil
// principal with no role and no id on the context — a state nothing else in the
// tree produces.
func (a *pluginDBAdapter) BindInvocation(inv *plugin_system.Invocation) (plugin_system.EntityQuerier, plugin_system.EntityWriter) {
	adapter := &pluginDBAdapter{ctx: a.boundContext(inv)}
	return adapter, adapter
}

// boundContext is the context half of BindInvocation, shared with
// RunInTransaction so that opening a transaction for a plugin binds its
// principal by exactly the same rule as every other call it makes.
func (a *pluginDBAdapter) boundContext(inv *plugin_system.Invocation) *MahresourcesContext {
	var bound *MahresourcesContext
	if inv != nil && inv.ActorUserID != 0 {
		bound = a.ctx.WithPrincipal(a.ctx.resolvePluginActor(inv.ActorUserID, !inv.ModelPreview))
	} else {
		clone := *a.ctx
		bound = &clone
	}
	bound.pluginInvocation = inv
	// Set after the bind, on both branches: WithPrincipal builds its context from
	// the adapter's, which carries no source of its own.
	bound.revisionSource = models.RevisionSourcePlugin
	if inv != nil {
		// pluginFetch is set for EVERY plugin invocation, not only those
		// carrying a policy. Setting it alongside the policy made it
		// equivalent to "pluginEgress != nil", which left the fail-closed
		// branch in AddRemoteResource dead — and that branch exists precisely
		// for the case where a plugin is fetching and the policy did NOT
		// survive the trip.
		bound.pluginEgress = inv.Egress
		bound.pluginFetch = true
	}
	return bound
}

// actorUnresolvedLogName labels the log entry an unreadable acting user leaves.
// It names no caller: plugin calls, background downloads, deferred downloads and
// every Job adapter resolve their actor here.
const actorUnresolvedLogName = "Acting user unresolved"

// principalForPluginActor resolves the identity a plugin call must run as, from
// the only thing the plugin host is allowed to know about the caller: a user id.
//
// It reads the account rather than fabricating a principal from the id, and that
// is the whole point. A &auth.Principal{UserID: id} carries no role and no scope
// group, so it is neither IsScoped nor RequiresScope, applyPrincipalScope adds
// no subtree filter, and every mah.db call in the invocation runs unscoped. The
// URL-path deny (auth.PluginCodeAllowed) does not cover this, because hooks are
// not a URL path: they fire from ordinary scoped CRUD that a group-confined user
// is entitled to perform, so such a user creating a note in its own subtree woke
// a plugin that could then read the whole database.
//
// Fail-closed when the account cannot be read. A plugin call can outlive the
// request that started it — an async job or a drained HTTP callback carries its
// submitter's id and runs later — so the account may have been deleted or
// disabled in between, and "I could not find out what you may see" must not mean
// "everything".
//
// Cost: one indexed read per bind, plus the subtree CTE that WithPrincipal
// already runs for a scoped principal. Both are per mah.db call, because that is
// where the bind happens; the CTE is the dominant term and is unavoidable
// wherever the principal comes from. If it ever matters, the fix is to bind once
// per VM entry point rather than once per call — not to guess the principal.
func (ctx *MahresourcesContext) principalForPluginActor(actorID uint) *auth.Principal {
	return ctx.resolvePluginActor(actorID, true)
}

// resolvePluginActor is principalForPluginActor with the outage log optional. A
// model preview passes false: the log row is an application write, and a
// harness Tool must not write. The lookup still fails closed either way.
func (ctx *MahresourcesContext) resolvePluginActor(actorID uint, logOutage bool) *auth.Principal {
	if actorID == 0 {
		return nil
	}
	user, err := ctx.GetUser(actorID)
	if err != nil {
		// Only an *outage* is logged. A deleted account is an expected refusal
		// and arrives here as ErrUserNotFound, because GetUser maps
		// gorm.ErrRecordNotFound to it rather than returning (nil, nil) — so
		// testing err != nil alone logs the ordinary case and defeats the very
		// distinction the line exists to draw.
		//
		// It matters twice over. An admin deleting a user while that user's
		// async job is still looping over mah.db would otherwise write one row
		// per call; and the row is written by Logger.log through the same db
		// handle whose read just failed, with its own error swallowed to
		// stdout, so in a real outage it is the least likely write to land.
		// Logging only the outage keeps the noise off the common path.
		if logOutage && !errors.Is(err, ErrUserNotFound) {
			ctx.Logger().Warning(models.LogActionSystem, "user", nil, actorUnresolvedLogName,
				fmt.Sprintf("could not read user %d; denying what that user's work would have done: %v", actorID, err), nil)
		}
		return deniedPluginPrincipal(actorID)
	}
	// GetUser never returns (nil, nil) today, so the nil arm is unreachable. It
	// stays because this is a security-critical resolver and the alternative to
	// an unreachable branch here is a nil dereference if that ever changes.
	if user == nil || user.Disabled {
		return deniedPluginPrincipal(actorID)
	}
	return auth.FromUser(user)
}

// deniedPluginPrincipal is this tree's canonical deny-all identity for
// subtree-scoped data: a role that must be scoped (Role.RequiresScopeGroup) with
// no scope group to resolve, so applyPrincipalScope materialises an empty
// allow-list — matching no rows and rejecting every write to a table
// scopeColumn maps (groups, resources, notes).
//
// It is a statement about what the caller may reach, not a claim that the actor
// is a guest. And it is deliberately not called "deny everything": global
// taxonomy (tags, categories, note types, relation types) carries no owner and
// is not subtree-scoped, so it stays reachable — that is a property of the scope
// mechanism, not of this principal. The principal is refused every mah.db write,
// tags included, by the adapter's write-role guard (requireWriteRole).
//
// Relation *edges* were mostly taken out of that set by relationInScope
// (relation_context.go). They are the case that shows why the list is worth
// keeping accurate: an edge is not taxonomy, it is a statement about two
// groups, and nothing about "carries no owner" made it safe to expose.
//
// Closing it took two guards and a backstop. relationInScope covers the direct
// writes; refuseGlobalCascadeWhenScoped (scoping.go) rejects the three taxonomy
// operations that cascade to edges database-wide; and globalCascadeDeleteCallback
// backstops the two of those three whose cascades are transactional, for a
// delete issued through a handle carrying the scope filter.
//
// Still reachable, recorded rather than claimed closed: a group's own category
// change and its deletion both remove incident edges whose far endpoint is
// outside the subtree. Both are closable with subtree predicates on those
// specific statements. Merge's degenerate self-edge sweep was the third and now
// carries the filter when the merge is scoped. The general case — a confined
// caller performing any admin-only taxonomy write — is closed by the role
// capability guard in role_capability.go. See
// docs/architecture/authentication-and-roles.md.
func deniedPluginPrincipal(actorID uint) *auth.Principal {
	return &auth.Principal{UserID: actorID, Role: models.RoleGuest}
}

// skipNotFound collapses a missing row to a nil error, so the getters can
// honour the EntityQuerier contract: (nil, nil) means "no such entity",
// (nil, err) means the read itself failed. A plugin that cannot tell those
// apart takes its empty-data branch during an outage.
func skipNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

// ProbeResourceExistsUnscoped reports whether a resource row exists, for a binding
// that can see every resource and for no other. A plugin's own "not found" from
// GetResourceData cannot tell a deleted resource from one outside the bound
// principal's reach, so a plugin that destroys its own data on "not found"
// asks this instead. A scoped or non-admin principal, and the deny-all identity
// of a deleted, disabled or unreadable account, get an error: never false.
func (a *pluginDBAdapter) ProbeResourceExistsUnscoped(id uint) (bool, error) {
	// A nil principal is the unbound singleton or an actor-less worker path
	// (authentication off): the same unscoped state requireRole treats as
	// permitted. Principal() would turn it into the system principal. An
	// administrator is never scoped by the account store; IsScoped is checked
	// anyway, as the page-side check does.
	if p := a.ctx.principal; p != nil && (!p.IsAdmin() || p.IsScoped()) {
		return false, errors.New("resource_exists_unscoped needs an administrator with no scope; this account cannot see every resource")
	}
	var n int64
	if err := a.ctx.db.Model(&models.Resource{}).Where("id = ?", id).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (a *pluginDBAdapter) GetNoteData(id uint) (map[string]any, error) {
	note, err := a.ctx.GetNote(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	result := map[string]any{
		"id":          float64(note.ID),
		"name":        note.Name,
		"description": note.Description,
		"meta":        string(note.Meta),
	}
	addNoteContext(result, note)
	result["blocks"] = pluginBlocks(note.Blocks)
	if note.NoteType != nil {
		result["note_type"] = note.NoteType.Name
	}
	if note.OwnerId != nil {
		result["owner_id"] = float64(*note.OwnerId)
	}
	if len(note.Tags) > 0 {
		tags := make([]any, len(note.Tags))
		for i, t := range note.Tags {
			tags[i] = map[string]any{"id": float64(t.ID), "name": t.Name}
		}
		result["tags"] = tags
	}
	return result, nil
}

func (a *pluginDBAdapter) GetSeriesData(id uint) (map[string]any, error) {
	series, err := a.ctx.GetSeries(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	return seriesToMap(series), nil
}

func (a *pluginDBAdapter) GetResourceData(id uint) (map[string]any, error) {
	resource, err := a.ctx.GetResource(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	result := map[string]any{
		"id":                float64(resource.ID),
		"name":              resource.Name,
		"description":       resource.Description,
		"meta":              string(resource.Meta),
		"content_type":      resource.ContentType,
		"original_filename": resource.OriginalName,
		"hash":              resource.Hash,
		"width":             float64(resource.Width),
		"height":            float64(resource.Height),
		"file_size":         float64(resource.FileSize),
	}
	if resource.OwnerId != nil {
		result["owner_id"] = float64(*resource.OwnerId)
	}
	if len(resource.Tags) > 0 {
		tags := make([]any, len(resource.Tags))
		for i, t := range resource.Tags {
			tags[i] = map[string]any{"id": float64(t.ID), "name": t.Name}
		}
		result["tags"] = tags
	}
	if len(resource.Groups) > 0 {
		groups := make([]any, len(resource.Groups))
		for i, g := range resource.Groups {
			groups[i] = map[string]any{"id": float64(g.ID), "name": g.Name}
		}
		result["groups"] = groups
	}
	if len(resource.Notes) > 0 {
		notes := make([]any, len(resource.Notes))
		for i, n := range resource.Notes {
			notes[i] = map[string]any{"id": float64(n.ID), "name": n.Name}
		}
		result["notes"] = notes
	}
	return result, nil
}

func (a *pluginDBAdapter) GetGroupData(id uint) (map[string]any, error) {
	group, err := a.ctx.GetGroup(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	result := map[string]any{
		"id":          float64(group.ID),
		"name":        group.Name,
		"description": group.Description,
		"meta":        string(group.Meta),
	}
	result["category_id"] = hookID(group.CategoryId)
	if group.OwnerId != nil {
		result["owner_id"] = float64(*group.OwnerId)
	}
	if group.Category != nil {
		result["category"] = group.Category.Name
	}
	if len(group.Tags) > 0 {
		tags := make([]any, len(group.Tags))
		for i, t := range group.Tags {
			tags[i] = map[string]any{"id": float64(t.ID), "name": t.Name}
		}
		result["tags"] = tags
	}
	return result, nil
}

func (a *pluginDBAdapter) GetTagData(id uint) (map[string]any, error) {
	tag, err := a.ctx.GetTag(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	return map[string]any{
		"id":   float64(tag.ID),
		"name": tag.Name,
	}, nil
}

func (a *pluginDBAdapter) GetCategoryData(id uint) (map[string]any, error) {
	cat, err := a.ctx.GetCategory(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	// The full shape, matching list_categories and the other taxonomy getters.
	// It used to return only id/name/description, so a plugin could enumerate
	// categories and read their templates but not fetch one by id and do the
	// same.
	return categoryToMap(cat), nil
}

func (a *pluginDBAdapter) GetNoteTypeData(id uint) (map[string]any, error) {
	nt, err := a.ctx.GetNoteType(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	return noteTypeToMap(nt), nil
}

func (a *pluginDBAdapter) GetResourceCategoryData(id uint) (map[string]any, error) {
	rc, err := a.ctx.GetResourceCategory(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	return resourceCategoryToMap(rc), nil
}

// --- Taxonomy listing ---
//
// Taxonomies have no owner and no scoping fields, so these take only
// {name=..., description=..., limit=..., offset=...}. They exist so a plugin
// can resolve a tag by name before creating it — the alternative was a
// hardcoded ID or a detour through MRQL.

func (a *pluginDBAdapter) ListTags(filter map[string]any) ([]map[string]any, error) {
	query := &query_models.TagQuery{
		Name:        getStringOpt(filter, "name"),
		Description: getStringOpt(filter, "description"),
	}
	if sortBy := getStringSliceOpt(filter, "sort_by"); len(sortBy) > 0 {
		query.SortBy = sortBy
	}
	tags, err := a.ctx.GetTags(queryOffset(filter), queryLimit(filter), query)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(tags))
	for i := range tags {
		results[i] = tagToMap(&tags[i])
	}
	return results, nil
}

func (a *pluginDBAdapter) ListCategories(filter map[string]any) ([]map[string]any, error) {
	query := &query_models.CategoryQuery{
		Name:        getStringOpt(filter, "name"),
		Description: getStringOpt(filter, "description"),
	}
	if sortBy := getStringSliceOpt(filter, "sort_by"); len(sortBy) > 0 {
		query.SortBy = sortBy
	}
	categories, err := a.ctx.GetCategories(queryOffset(filter), queryLimit(filter), query)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(categories))
	for i := range categories {
		results[i] = categoryToMap(&categories[i])
	}
	return results, nil
}

func (a *pluginDBAdapter) ListNoteTypes(filter map[string]any) ([]map[string]any, error) {
	query := &query_models.NoteTypeQuery{
		Name:        getStringOpt(filter, "name"),
		Description: getStringOpt(filter, "description"),
	}
	// GetNoteTypes takes the query first, unlike its siblings.
	noteTypes, err := a.ctx.GetNoteTypes(query, queryOffset(filter), queryLimit(filter))
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(noteTypes))
	for i := range noteTypes {
		results[i] = noteTypeToMap(&noteTypes[i])
	}
	return results, nil
}

// GetRelationTypeData returns one relation type, or nil when it does not exist.
func (a *pluginDBAdapter) GetRelationTypeData(id uint) (map[string]any, error) {
	rt, err := a.ctx.GetRelationType(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	return relationTypeToMap(rt), nil
}

// ListRelationTypes lists relation types by name (substring), description,
// limit and offset, in the same shape GetRelationTypeData returns, ordered by
// name then id.
func (a *pluginDBAdapter) ListRelationTypes(filter map[string]any) ([]map[string]any, error) {
	query := &query_models.RelationshipTypeQuery{
		Name:        getStringOpt(filter, "name"),
		Description: getStringOpt(filter, "description"),
	}
	// GetRelationTypes has no ORDER BY, so limit/offset paging over it is not
	// stable. The plugin listing orders by name, then id, here; the REST reader
	// is left as it is.
	var types []*models.GroupRelationType
	err := a.ctx.db.Scopes(database_scopes.RelationTypeQuery(query, a.ctx.listVisibility())).
		Order("name ASC, id ASC").
		Limit(queryLimit(filter)).Offset(queryOffset(filter)).
		Find(&types).Error
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(types))
	for i := range types {
		results[i] = relationTypeToMap(types[i])
	}
	return results, nil
}

// ListGroupRelations lists the relations between groups, in the shape the
// relation writers return, ordered by id. group_id matches either end,
// from_group_id and to_group_id one of them, relation_type_id one type and
// relation_types any of several.
// A relation is listed only when both of its groups are visible.
func (a *pluginDBAdapter) ListGroupRelations(filter map[string]any) ([]map[string]any, error) {
	query := &query_models.GroupRelationshipQuery{
		FromGroupId:         getUintOpt(filter, "from_group_id"),
		ToGroupId:           getUintOpt(filter, "to_group_id"),
		GroupRelationTypeId: getUintOpt(filter, "relation_type_id"),
	}
	rows, err := a.ctx.listRelationRows(query, getUintOpt(filter, "group_id"),
		getUintSliceOpt(filter, "relation_types"), queryOffset(filter), queryLimit(filter))
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(rows))
	for i := range rows {
		results[i] = groupRelationToMap(rows[i])
	}
	return results, nil
}

// GetSavedMRQLQueryData returns one saved MRQL query, or nil when it does not
// exist.
func (a *pluginDBAdapter) GetSavedMRQLQueryData(id uint) (map[string]any, error) {
	q, err := a.ctx.GetSavedMRQLQuery(id)
	if err != nil {
		return nil, skipNotFound(err)
	}
	return savedMRQLQueryToMap(q), nil
}

// ListSavedMRQLQueries lists saved MRQL queries ordered by name. A name filter
// is an exact match (names are unique), so it returns at most one row.
func (a *pluginDBAdapter) ListSavedMRQLQueries(filter map[string]any) ([]map[string]any, error) {
	// A name that is present but not a string is an error, not "no filter":
	// silently listing everything for name = 5 would hand back rows the
	// caller meant to exclude. The name is trimmed as create and update trim it.
	name := ""
	if raw, present := filter["name"]; present && raw != nil {
		s, ok := raw.(string)
		if !ok {
			return nil, errors.New("list_saved_mrql_queries: name must be a string")
		}
		name = strings.TrimSpace(s)
	}
	if name != "" {
		q, err := a.ctx.GetSavedMRQLQueryByName(name)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return []map[string]any{}, nil
			}
			return nil, err
		}
		return []map[string]any{savedMRQLQueryToMap(q)}, nil
	}
	queries, err := a.ctx.GetSavedMRQLQueries(queryOffset(filter), queryLimit(filter))
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(queries))
	for i := range queries {
		results[i] = savedMRQLQueryToMap(&queries[i])
	}
	return results, nil
}

func savedMRQLQueryToMap(q *models.SavedMRQLQuery) map[string]any {
	return map[string]any{
		"id":          float64(q.ID),
		"name":        q.Name,
		"query":       q.Query,
		"description": q.Description,
		"created_at":  q.CreatedAt.Format(time.RFC3339),
		"updated_at":  q.UpdatedAt.Format(time.RFC3339),
	}
}

func (a *pluginDBAdapter) ListResourceCategories(filter map[string]any) ([]map[string]any, error) {
	query := &query_models.ResourceCategoryQuery{
		Name:        getStringOpt(filter, "name"),
		Description: getStringOpt(filter, "description"),
	}
	categories, err := a.ctx.GetResourceCategories(queryOffset(filter), queryLimit(filter), query)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(categories))
	for i := range categories {
		results[i] = resourceCategoryToMap(&categories[i])
	}
	return results, nil
}

// queryLimit extracts a capped limit from the filter map.
// Default is 20, maximum is 100.
func queryLimit(filter map[string]any) int {
	limit := 20
	if l, ok := filter["limit"].(float64); ok && l > 0 {
		limit = int(l)
		if limit > 100 {
			limit = 100
		}
	}
	return limit
}

// queryOffset extracts a capped offset from the filter map.
// Default is 0, maximum is 10000.
func queryOffset(filter map[string]any) int {
	offset := 0
	if o, ok := filter["offset"].(float64); ok && o > 0 {
		offset = int(o)
		if offset > 10000 {
			offset = 10000
		}
	}
	return offset
}

func buildNoteQuery(filter map[string]any) *query_models.NoteQuery {
	query := &query_models.NoteQuery{MRQL: getStringOpt(filter, "mrql")}
	if name, ok := filter["name"].(string); ok {
		query.Name = name
	}
	if oid := getUintOpt(filter, "owner_id"); oid > 0 {
		query.OwnerId = oid
	}
	if ntid := getUintOpt(filter, "note_type_id"); ntid > 0 {
		query.NoteTypeId = ntid
	}
	if tags := getUintSliceOpt(filter, "tags"); len(tags) > 0 {
		query.Tags = tags
	}
	if groups := getUintSliceOpt(filter, "groups"); len(groups) > 0 {
		query.Groups = groups
	}
	if sortBy := getStringSliceOpt(filter, "sort_by"); len(sortBy) > 0 {
		query.SortBy = sortBy
	}
	return query
}

func buildResourceQuery(filter map[string]any) *query_models.ResourceSearchQuery {
	query := &query_models.ResourceSearchQuery{}
	if name, ok := filter["name"].(string); ok {
		query.Name = name
	}
	if namePrefix, ok := filter["name_prefix"].(string); ok {
		query.NamePrefix = namePrefix
	}
	if ct, ok := filter["content_type"].(string); ok {
		query.ContentType = ct
	}
	if oid := getUintOpt(filter, "owner_id"); oid > 0 {
		query.OwnerId = oid
	}
	if rcid := getUintOpt(filter, "resource_category_id"); rcid > 0 {
		query.ResourceCategoryId = rcid
	}
	if tags := getUintSliceOpt(filter, "tags"); len(tags) > 0 {
		query.Tags = tags
	}
	if groups := getUintSliceOpt(filter, "groups"); len(groups) > 0 {
		query.Groups = groups
	}
	if sortBy := getStringSliceOpt(filter, "sort_by"); len(sortBy) > 0 {
		query.SortBy = sortBy
	}
	return query
}

func buildGroupQuery(filter map[string]any) *query_models.GroupQuery {
	query := &query_models.GroupQuery{MRQL: getStringOpt(filter, "mrql")}
	if name, ok := filter["name"].(string); ok {
		query.Name = name
	}
	if oid := getUintOpt(filter, "owner_id"); oid > 0 {
		query.OwnerId = oid
	}
	if cid := getUintOpt(filter, "category_id"); cid > 0 {
		query.CategoryId = cid
	}
	if tags := getUintSliceOpt(filter, "tags"); len(tags) > 0 {
		query.Tags = tags
	}
	if sortBy := getStringSliceOpt(filter, "sort_by"); len(sortBy) > 0 {
		query.SortBy = sortBy
	}
	return query
}

func (a *pluginDBAdapter) QueryNotes(filter map[string]any) ([]map[string]any, error) {
	limit := queryLimit(filter)
	offset := queryOffset(filter)
	query := buildNoteQuery(filter)
	notes, err := a.ctx.GetNotes(offset, limit, query)
	if err != nil {
		return nil, err
	}
	blocksByNote := map[uint][]*models.NoteBlock{}
	if include, _ := filter["include_blocks"].(bool); include && len(notes) > 0 {
		ids := make([]uint, len(notes))
		for i, note := range notes {
			ids[i] = note.ID
		}
		var blocks []*models.NoteBlock
		if err := a.ctx.db.Where("note_id IN ?", ids).Order("position ASC, id ASC").Find(&blocks).Error; err != nil {
			return nil, err
		}
		for _, block := range blocks {
			blocksByNote[block.NoteID] = append(blocksByNote[block.NoteID], block)
		}
	}
	results := make([]map[string]any, len(notes))
	for i, n := range notes {
		m := map[string]any{
			"id":          float64(n.ID),
			"name":        n.Name,
			"description": n.Description,
			"meta":        string(n.Meta),
			"created_at":  n.CreatedAt.Format(time.RFC3339),
			"updated_at":  n.UpdatedAt.Format(time.RFC3339),
		}
		addNoteContext(m, &n)
		if include, _ := filter["include_blocks"].(bool); include {
			m["blocks"] = pluginBlocks(blocksByNote[n.ID])
		}
		if n.OwnerId != nil {
			m["owner_id"] = float64(*n.OwnerId)
		}
		results[i] = m
	}
	return results, nil
}

func (a *pluginDBAdapter) QueryResources(filter map[string]any) ([]map[string]any, error) {
	limit := queryLimit(filter)
	offset := queryOffset(filter)
	query := buildResourceQuery(filter)
	resources, err := a.ctx.GetResources(offset, limit, query)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(resources))
	for i, r := range resources {
		m := map[string]any{
			"id":                float64(r.ID),
			"name":              r.Name,
			"description":       r.Description,
			"content_type":      r.ContentType,
			"meta":              string(r.Meta),
			"original_filename": r.OriginalName,
			"hash":              r.Hash,
			"created_at":        r.CreatedAt.Format(time.RFC3339),
			"updated_at":        r.UpdatedAt.Format(time.RFC3339),
		}
		if r.OwnerId != nil {
			m["owner_id"] = float64(*r.OwnerId)
		}
		results[i] = m
	}
	return results, nil
}

func (a *pluginDBAdapter) QueryGroups(filter map[string]any) ([]map[string]any, error) {
	limit := queryLimit(filter)
	offset := queryOffset(filter)
	query := buildGroupQuery(filter)
	groups, err := a.ctx.GetGroups(offset, limit, query)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(groups))
	for i, g := range groups {
		m := map[string]any{
			"id":          float64(g.ID),
			"name":        g.Name,
			"description": g.Description,
			"meta":        string(g.Meta),
			"created_at":  g.CreatedAt.Format(time.RFC3339),
			"updated_at":  g.UpdatedAt.Format(time.RFC3339),
		}
		m["category_id"] = hookID(g.CategoryId)
		if g.OwnerId != nil {
			m["owner_id"] = float64(*g.OwnerId)
		}
		results[i] = m
	}
	return results, nil
}

func (a *pluginDBAdapter) CountNotes(filter map[string]any) (int64, error) {
	query := buildNoteQuery(filter)
	return a.ctx.GetNoteCount(query)
}

func (a *pluginDBAdapter) CountResources(filter map[string]any) (int64, error) {
	query := buildResourceQuery(filter)
	return a.ctx.GetResourceCount(query)
}

func (a *pluginDBAdapter) CountGroups(filter map[string]any) (int64, error) {
	query := buildGroupQuery(filter)
	return a.ctx.GetGroupsCount(query)
}

const maxResourceFileSize = 50 * 1024 * 1024 // 50MB

func (a *pluginDBAdapter) GetResourceFileData(id uint) (string, string, error) {
	// Use GetResourceByID (no association preloading) since we only need
	// StorageLocation, Location, and ContentType — not tags or relations.
	resource, err := a.ctx.GetResourceByID(id)
	if err != nil {
		return "", "", err
	}

	fs, err := a.ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return "", "", fmt.Errorf("storage not available: %w", err)
	}

	file, err := fs.Open(resource.GetCleanLocation())
	if err != nil {
		return "", "", fmt.Errorf("could not open file: %w", err)
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxResourceFileSize+1))
	if err != nil {
		return "", "", fmt.Errorf("could not read file: %w", err)
	}
	if len(data) > maxResourceFileSize {
		return "", "", fmt.Errorf("file too large (max %d bytes)", maxResourceFileSize)
	}

	return base64.StdEncoding.EncodeToString(data), resource.ContentType, nil
}

// OpenResourceFile opens a resource's file for mah.db.each_resource_json,
// which streams it rather than holding it, so no size cap applies here.
func (a *pluginDBAdapter) OpenResourceFile(id uint) (io.ReadCloser, int64, error) {
	resource, err := a.ctx.GetResourceByID(id)
	if err != nil {
		return nil, 0, err
	}
	fs, err := a.ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return nil, 0, fmt.Errorf("storage not available: %w", err)
	}
	file, err := fs.Open(resource.GetCleanLocation())
	if err != nil {
		return nil, 0, fmt.Errorf("could not open file: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, fmt.Errorf("could not read file: %w", err)
	}
	return file, info.Size(), nil
}

func (a *pluginDBAdapter) CreateResourceFromURL(reqCtx context.Context, url string, options map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create resource from url"); err != nil {
		return nil, err
	}
	lower := strings.ToLower(url)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return nil, fmt.Errorf("unsupported URL scheme (only http and https are allowed)")
	}

	creator := &query_models.ResourceFromRemoteCreator{
		URL: url,
	}
	applyResourceOptions(&creator.ResourceQueryBase, options)

	if err := applyRemoteHeaders(creator, options); err != nil {
		return nil, err
	}

	// AddRemoteResource uses FileName (not ResourceQueryBase.Name) for naming.
	// Propagate the Name option so the plugin-specified name is used instead of
	// falling back to path.Base(url).
	if name, ok := options["name"].(string); ok && name != "" {
		creator.FileName = name
	}

	resource, err := a.ctx.AddRemoteResource(reqCtx, creator)
	if err != nil {
		return nil, err
	}
	return resourceToMap(resource), nil
}

func (a *pluginDBAdapter) CreateResourceFromData(base64Data string, options map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create resource from data"); err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return nil, fmt.Errorf("invalid base64 data: %w", err)
	}

	creator := &query_models.ResourceCreator{}
	applyResourceOptions(&creator.ResourceQueryBase, options)

	fileName := "plugin_upload"
	if name, ok := options["name"].(string); ok && name != "" {
		fileName = name
	}

	resource, err := a.ctx.AddResource(io.NopCloser(bytes.NewReader(data)), fileName, creator)
	if err != nil {
		return nil, err
	}
	return resourceToMap(resource), nil
}

func (a *pluginDBAdapter) AddResourceVersionFromURL(reqCtx context.Context, resourceID uint, rawURL string, comment string) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("add resource version from url"); err != nil {
		return nil, err
	}
	lower := strings.ToLower(rawURL)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return nil, fmt.Errorf("unsupported URL scheme (only http and https are allowed)")
	}

	connectTimeout := a.ctx.Config.RemoteResourceConnectTimeout
	overallTimeout := a.ctx.Config.RemoteResourceOverallTimeout
	client := createRemoteResourceHTTPClient(connectTimeout, overallTimeout)
	// This fetch is only ever reached from a plugin, so a missing policy means
	// the invocation lost it on the way here rather than that none applies.
	// Refuse: an unpoliced server-side fetch is what the capability gate on
	// this function exists to prevent.
	if a.ctx.pluginEgress == nil {
		return nil, fmt.Errorf("refusing to fetch: this plugin's network policy is not available")
	}
	if err := plugin_system.CheckEgressURL(*a.ctx.pluginEgress, rawURL); err != nil {
		return nil, err
	}
	client = plugin_system.ApplyEgressPolicy(client, *a.ctx.pluginEgress, connectTimeout)
	// The same agent as every other host fetch. A version upload from a URL is
	// the same request against the same endpoints as the resource upload from
	// one, so leaving it on Go's default meant one of the two 403'd and the
	// other did not, for no reason an author could see. It takes no per-call
	// headers: this surface has no options table to carry them.
	client = hostfetch.Decorate(client, a.ctx.RemoteUserAgent(), nil, rawURL)

	// Bounded by the caller's own budget rather than only by the host's remote
	// timeout, which is up to 30 minutes and is held with the plugin's VM lock.
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to download: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("remote URL returned HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Derive filename from URL path
	parsed, _ := url.Parse(rawURL)
	filename := "version_upload"
	if parsed != nil && parsed.Path != "" {
		parts := strings.Split(parsed.Path, "/")
		if last := parts[len(parts)-1]; last != "" {
			filename = last
		}
	}

	file := &bytesMultipartFile{Reader: bytes.NewReader(data)}
	header := &multipart.FileHeader{
		Filename: filename,
		Size:     int64(len(data)),
	}

	version, err := a.ctx.UploadNewVersion(resourceID, file, header, comment)
	if err != nil {
		return nil, err
	}

	return versionToMap(version), nil
}

// bytesMultipartFile wraps bytes.Reader to satisfy multipart.File.
type bytesMultipartFile struct {
	*bytes.Reader
}

func (b *bytesMultipartFile) Close() error { return nil }

func versionToMap(v *models.ResourceVersion) map[string]any {
	return map[string]any{
		"id":             float64(v.ID),
		"resource_id":    float64(v.ResourceID),
		"version_number": float64(v.VersionNumber),
		"content_type":   v.ContentType,
		"file_size":      float64(v.FileSize),
		"hash":           v.Hash,
	}
}

// resourceToMap converts a Resource model to a map suitable for Lua.
// Note: this intentionally omits description, meta, and tags (unlike GetResourceData)
// because newly-created resources may not have those fields populated yet.
func seriesToMap(s *models.Series) map[string]any {
	return map[string]any{
		"id":   float64(s.ID),
		"name": s.Name,
		"slug": s.Slug,
		"meta": string(s.Meta),
	}
}

func resourceToMap(r *models.Resource) map[string]any {
	result := map[string]any{
		"id":                float64(r.ID),
		"name":              r.Name,
		"description":       r.Description,
		"content_type":      r.ContentType,
		"original_filename": r.OriginalName,
		"hash":              r.Hash,
	}
	if r.OwnerId != nil {
		result["owner_id"] = float64(*r.OwnerId)
	}
	return result
}

// Compile-time interface compliance checks.
var _ plugin_system.EntityWriter = (*pluginDBAdapter)(nil)
var _ plugin_system.PluginLogger = (*pluginDBAdapter)(nil)
var _ plugin_system.KVStore = (*pluginDBAdapter)(nil)

func (a *pluginDBAdapter) KVGet(pluginName, key string) (string, bool, error) {
	return a.ctx.PluginKVGet(pluginName, key)
}
func (a *pluginDBAdapter) KVSet(pluginName, key, value string) error {
	return a.ctx.PluginKVSet(pluginName, key, value)
}
func (a *pluginDBAdapter) KVCompareAndSet(pluginName, key string, expected *string, value string) (bool, error) {
	return a.ctx.PluginKVCompareAndSet(pluginName, key, expected, value)
}
func (a *pluginDBAdapter) KVDelete(pluginName, key string) error {
	return a.ctx.PluginKVDelete(pluginName, key)
}
func (a *pluginDBAdapter) KVList(pluginName, prefix string) ([]string, error) {
	return a.ctx.PluginKVList(pluginName, prefix)
}
func (a *pluginDBAdapter) KVPurge(pluginName string) error {
	return a.ctx.PluginKVPurge(pluginName)
}

// PluginLog persists a plugin log message to the application log store.
func (a *pluginDBAdapter) PluginLog(pluginName, level, message string, details map[string]any) {
	switch level {
	case "warning":
		a.ctx.Logger().Warning("plugin", "plugin", nil, pluginName, message, details)
	case "error":
		a.ctx.Logger().Error("plugin", "plugin", nil, pluginName, message, details)
	default:
		a.ctx.Logger().Info("plugin", "plugin", nil, pluginName, message, details)
	}
}

// --- Helper functions for extracting typed values from option maps ---

// getStringOpt extracts a string value from an options map.
func getStringOpt(opts map[string]any, key string) string {
	if v, ok := opts[key].(string); ok {
		return v
	}
	return ""
}

func getBoolOpt(opts map[string]any, key string) bool {
	v, _ := opts[key].(bool)
	return v
}

// getUintOpt extracts a uint value from an options map (expects float64 from Lua).
//
// A fractional value is not read as its floor: Lua has one number type, so an
// id can arrive from a division, and truncating 2.9 to group 2 would move an
// entity under a group the caller never named. Unreadable means absent, which
// on a create or update is the same as omitting the key.
// fullUpdateOwner is the owner a full update (update_group, update_note) writes:
// opts' owner_id, where an omitted one clears the owner. A group-limited caller
// may not clear an owner (#104, ErrScopedOwnerClear), so for that caller an
// omitted owner_id keeps the stored owner. The read is unscoped (the scope
// root's owner is outside the subtree); the update itself still refuses a
// target outside the caller's subtree.
func (a *pluginDBAdapter) fullUpdateOwner(opts map[string]any, table string, id uint) (uint, error) {
	if _, given := opts["owner_id"]; given || !a.ctx.isScopedPrincipal() {
		return getUintOpt(opts, "owner_id"), nil
	}
	return a.ctx.storedOwnerID(table, id)
}

func getUintOpt(opts map[string]any, key string) uint {
	v, ok := opts[key].(float64)
	if !ok || v <= 0 || v != math.Trunc(v) || v > maxLuaExactInteger {
		return 0
	}
	return uint(v)
}

// maxLuaExactInteger is 2^53-1, the largest integer float64 represents
// unambiguously. Mirrors plugin_system's bound of the same name — 2^53+1
// arrives as 2^53, so 2^53 itself cannot be trusted to be the id that was sent.
const maxLuaExactInteger = 1<<53 - 1

// getUintSliceOpt extracts a []uint from an options map.
// Handles both []any (proper arrays) and map[string]any (Lua tables with
// integer keys that luaTableToGoMap parses as maps).
func getUintSliceOpt(opts map[string]any, key string) []uint {
	switch v := opts[key].(type) {
	case []any:
		result := make([]uint, 0, len(v))
		for _, item := range v {
			if id, ok := item.(float64); ok && id > 0 {
				result = append(result, uint(id))
			}
		}
		return result
	case map[string]any:
		result := make([]uint, 0, len(v))
		for _, item := range v {
			if id, ok := item.(float64); ok && id > 0 {
				result = append(result, uint(id))
			}
		}
		return result
	}
	return nil
}

// getStringSliceOpt extracts a []string from an options map.
// Handles both []any (proper arrays) and map[string]any (Lua tables with
// integer keys that luaTableToGoMap parses as maps).
func getStringSliceOpt(opts map[string]any, key string) []string {
	switch v := opts[key].(type) {
	case []any:
		result := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				result = append(result, s)
			}
		}
		return result
	case map[string]any:
		result := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				result = append(result, s)
			}
		}
		return result
	}
	return nil
}

// --- Patch helpers: use current value when key is absent from opts ---

// patchString returns opts[key] if present, otherwise current.
// patchString returns the supplied string, or the entity's current one when the
// key is absent — or when the supplied value is not a string at all.
//
// getStringOpt answers "" for a value it cannot read, and on a patch that is
// not "leave it alone", it is "blank it": mah.db.patch_resource(id, {name =
// false}) silently replaced the resource's name with an empty string. An
// explicit "" still clears, because that is unambiguous.
func patchString(opts map[string]any, key, current string) string {
	raw, exists := opts[key]
	if !exists {
		return current
	}
	if _, ok := raw.(string); !ok {
		return current
	}
	return getStringOpt(opts, key)
}

func patchBool(opts map[string]any, key string, current bool) bool {
	v, ok := opts[key].(bool)
	if !ok {
		return current
	}
	return v
}

// patchUint returns opts[key] if present, otherwise current.
// patchUint returns the supplied id, or the entity's current one when the key
// is absent — or when the supplied value cannot be read as an id. On a patch,
// falling back to 0 for an unreadable value would not mean "leave it alone", it
// would mean "clear the owner", so an unreadable value keeps what is stored.
func patchUint(opts map[string]any, key string, current uint) uint {
	raw, exists := opts[key]
	if !exists {
		return current
	}
	if _, ok := raw.(float64); !ok {
		return current
	}
	if parsed := getUintOpt(opts, key); parsed > 0 {
		return parsed
	}
	// An explicit 0 is a deliberate clear; a fractional or out-of-range number
	// is not, and must not be read as one.
	if v, _ := raw.(float64); v == 0 {
		return 0
	}
	return current
}

// patchUintSlice returns opts[key] if present, otherwise current.
// patchUintSlice returns the supplied ID list, or the entity's current one when
// the key is absent.
//
// A value of the wrong shape — a string where a list of ids belongs — keeps the
// current list rather than clearing it. getUintSliceOpt cannot tell "you asked
// for none" from "I could not read what you sent", and on a patch the two have
// opposite consequences: `patch_resource(id, {tags = "photos"})` used to
// succeed and strip every tag off the resource. An explicit empty list still
// clears, because that is unambiguous.
func patchUintSlice(opts map[string]any, key string, current []uint) []uint {
	raw, exists := opts[key]
	if !exists {
		return current
	}
	switch raw.(type) {
	case []any, map[string]any:
		return getUintSliceOpt(opts, key)
	default:
		return current
	}
}

func uintPtrVal(p *uint) uint {
	if p == nil {
		return 0
	}
	return *p
}

func extractTagIDs(tags []*models.Tag) []uint {
	ids := make([]uint, len(tags))
	for i, t := range tags {
		ids[i] = t.ID
	}
	return ids
}

func extractGroupIDs(groups []*models.Group) []uint {
	ids := make([]uint, len(groups))
	for i, g := range groups {
		ids[i] = g.ID
	}
	return ids
}

func extractResourceIDs(resources []*models.Resource) []uint {
	ids := make([]uint, len(resources))
	for i, r := range resources {
		ids[i] = r.ID
	}
	return ids
}

func extractNoteIDs(notes []*models.Note) []uint {
	ids := make([]uint, len(notes))
	for i, n := range notes {
		ids[i] = n.ID
	}
	return ids
}

// --- Converter functions: model -> map[string]any (float64 for Lua) ---

func groupToMap(g *models.Group) map[string]any {
	result := map[string]any{
		"id":          float64(g.ID),
		"name":        g.Name,
		"description": g.Description,
		"meta":        string(g.Meta),
	}
	if g.OwnerId != nil {
		result["owner_id"] = float64(*g.OwnerId)
	}
	if g.CategoryId != nil {
		result["category_id"] = float64(*g.CategoryId)
	}
	return result
}

func noteToMap(n *models.Note) map[string]any {
	result := map[string]any{
		"id":          float64(n.ID),
		"name":        n.Name,
		"description": n.Description,
		"meta":        string(n.Meta),
	}
	if n.OwnerId != nil {
		result["owner_id"] = float64(*n.OwnerId)
	}
	if n.NoteTypeId != nil {
		result["note_type_id"] = float64(*n.NoteTypeId)
	}
	return result
}

func tagToMap(t *models.Tag) map[string]any {
	return map[string]any{
		"id":          float64(t.ID),
		"name":        t.Name,
		"description": t.Description,
	}
}

func categoryToMap(c *models.Category) map[string]any {
	return map[string]any{
		"id":                              float64(c.ID),
		"name":                            c.Name,
		"description":                     c.Description,
		"custom_header":                   c.CustomHeader,
		"custom_header_css":               c.CustomHeaderCSS,
		"custom_sidebar":                  c.CustomSidebar,
		"custom_sidebar_css":              c.CustomSidebarCSS,
		"custom_summary":                  c.CustomSummary,
		"custom_summary_css":              c.CustomSummaryCSS,
		"custom_avatar":                   c.CustomAvatar,
		"custom_avatar_css":               c.CustomAvatarCSS,
		"custom_list_header":              c.CustomListHeader,
		"custom_list_header_css":          c.CustomListHeaderCSS,
		"custom_detail_footer":            c.CustomDetailFooter,
		"custom_detail_footer_css":        c.CustomDetailFooterCSS,
		"custom_list_footer":              c.CustomListFooter,
		"custom_list_footer_css":          c.CustomListFooterCSS,
		"custom_hover_card":               c.CustomHoverCard,
		"custom_hover_card_css":           c.CustomHoverCardCSS,
		"custom_panel_summary":            c.CustomPanelSummary,
		"custom_panel_summary_css":        c.CustomPanelSummaryCSS,
		"custom_detail_body":              c.CustomDetailBody,
		"custom_detail_body_css":          c.CustomDetailBodyCSS,
		"custom_related_entities":         c.CustomRelatedEntities,
		"custom_related_entities_css":     c.CustomRelatedEntitiesCSS,
		"custom_sidebar_footer":           c.CustomSidebarFooter,
		"custom_sidebar_footer_css":       c.CustomSidebarFooterCSS,
		"custom_card_footer":              c.CustomCardFooter,
		"custom_card_footer_css":          c.CustomCardFooterCSS,
		"custom_calendar_entry":           c.CustomCalendarEntry,
		"custom_calendar_entry_css":       c.CustomCalendarEntryCSS,
		"custom_list_empty":               c.CustomListEmpty,
		"custom_list_empty_css":           c.CustomListEmptyCSS,
		"custom_form_guide":               c.CustomFormGuide,
		"custom_form_guide_css":           c.CustomFormGuideCSS,
		"custom_detail_title":             c.CustomDetailTitle,
		"custom_detail_title_css":         c.CustomDetailTitleCSS,
		"custom_detail_description":       c.CustomDetailDescription,
		"custom_detail_description_css":   c.CustomDetailDescriptionCSS,
		"custom_card_title":               c.CustomCardTitle,
		"custom_card_title_css":           c.CustomCardTitleCSS,
		"custom_card_description":         c.CustomCardDescription,
		"custom_card_description_css":     c.CustomCardDescriptionCSS,
		"custom_own_entities":             c.CustomOwnEntities,
		"custom_own_entities_css":         c.CustomOwnEntitiesCSS,
		"custom_statistics":               c.CustomStatistics,
		"custom_statistics_css":           c.CustomStatisticsCSS,
		"custom_mrql_result":              c.CustomMRQLResult,
		"custom_mrql_result_css":          c.CustomMRQLResultCSS,
		"custom_entity_picker_result":     c.CustomEntityPickerResult,
		"custom_entity_picker_result_css": c.CustomEntityPickerResultCSS,
		"custom_css":                      c.CustomCSS,
		"section_config":                  string(c.SectionConfig),
		"meta_schema":                     c.MetaSchema,
	}
}

func resourceCategoryToMap(rc *models.ResourceCategory) map[string]any {
	return map[string]any{
		"id":                              float64(rc.ID),
		"name":                            rc.Name,
		"description":                     rc.Description,
		"custom_header":                   rc.CustomHeader,
		"custom_header_css":               rc.CustomHeaderCSS,
		"custom_sidebar":                  rc.CustomSidebar,
		"custom_sidebar_css":              rc.CustomSidebarCSS,
		"custom_summary":                  rc.CustomSummary,
		"custom_summary_css":              rc.CustomSummaryCSS,
		"custom_avatar":                   rc.CustomAvatar,
		"custom_avatar_css":               rc.CustomAvatarCSS,
		"custom_list_header":              rc.CustomListHeader,
		"custom_list_header_css":          rc.CustomListHeaderCSS,
		"custom_detail_footer":            rc.CustomDetailFooter,
		"custom_detail_footer_css":        rc.CustomDetailFooterCSS,
		"custom_list_footer":              rc.CustomListFooter,
		"custom_list_footer_css":          rc.CustomListFooterCSS,
		"custom_hover_card":               rc.CustomHoverCard,
		"custom_hover_card_css":           rc.CustomHoverCardCSS,
		"custom_panel_summary":            rc.CustomPanelSummary,
		"custom_panel_summary_css":        rc.CustomPanelSummaryCSS,
		"custom_detail_body":              rc.CustomDetailBody,
		"custom_detail_body_css":          rc.CustomDetailBodyCSS,
		"custom_related_entities":         rc.CustomRelatedEntities,
		"custom_related_entities_css":     rc.CustomRelatedEntitiesCSS,
		"custom_sidebar_footer":           rc.CustomSidebarFooter,
		"custom_sidebar_footer_css":       rc.CustomSidebarFooterCSS,
		"custom_card_footer":              rc.CustomCardFooter,
		"custom_card_footer_css":          rc.CustomCardFooterCSS,
		"custom_calendar_entry":           rc.CustomCalendarEntry,
		"custom_calendar_entry_css":       rc.CustomCalendarEntryCSS,
		"custom_list_empty":               rc.CustomListEmpty,
		"custom_list_empty_css":           rc.CustomListEmptyCSS,
		"custom_form_guide":               rc.CustomFormGuide,
		"custom_form_guide_css":           rc.CustomFormGuideCSS,
		"custom_detail_title":             rc.CustomDetailTitle,
		"custom_detail_title_css":         rc.CustomDetailTitleCSS,
		"custom_detail_description":       rc.CustomDetailDescription,
		"custom_detail_description_css":   rc.CustomDetailDescriptionCSS,
		"custom_card_title":               rc.CustomCardTitle,
		"custom_card_title_css":           rc.CustomCardTitleCSS,
		"custom_card_description":         rc.CustomCardDescription,
		"custom_card_description_css":     rc.CustomCardDescriptionCSS,
		"custom_preview":                  rc.CustomPreview,
		"custom_preview_css":              rc.CustomPreviewCSS,
		"custom_detail_preview":           rc.CustomDetailPreview,
		"custom_detail_preview_css":       rc.CustomDetailPreviewCSS,
		"custom_card_preview":             rc.CustomCardPreview,
		"custom_card_preview_css":         rc.CustomCardPreviewCSS,
		"custom_lightbox":                 rc.CustomLightbox,
		"custom_lightbox_css":             rc.CustomLightboxCSS,
		"custom_cell":                     rc.CustomCell,
		"custom_cell_css":                 rc.CustomCellCSS,
		"custom_cell_header":              rc.CustomCellHeader,
		"custom_cell_header_css":          rc.CustomCellHeaderCSS,
		"custom_mrql_result":              rc.CustomMRQLResult,
		"custom_mrql_result_css":          rc.CustomMRQLResultCSS,
		"custom_entity_picker_result":     rc.CustomEntityPickerResult,
		"custom_entity_picker_result_css": rc.CustomEntityPickerResultCSS,
		"custom_css":                      rc.CustomCSS,
		"section_config":                  string(rc.SectionConfig),
		"meta_schema":                     rc.MetaSchema,
		"auto_detect_rules":               rc.AutoDetectRules,
	}
}

func noteTypeToMap(nt *models.NoteType) map[string]any {
	return map[string]any{
		"id":                              float64(nt.ID),
		"name":                            nt.Name,
		"description":                     nt.Description,
		"custom_header":                   nt.CustomHeader,
		"custom_header_css":               nt.CustomHeaderCSS,
		"custom_sidebar":                  nt.CustomSidebar,
		"custom_sidebar_css":              nt.CustomSidebarCSS,
		"custom_summary":                  nt.CustomSummary,
		"custom_summary_css":              nt.CustomSummaryCSS,
		"custom_avatar":                   nt.CustomAvatar,
		"custom_avatar_css":               nt.CustomAvatarCSS,
		"custom_list_header":              nt.CustomListHeader,
		"custom_list_header_css":          nt.CustomListHeaderCSS,
		"custom_detail_footer":            nt.CustomDetailFooter,
		"custom_detail_footer_css":        nt.CustomDetailFooterCSS,
		"custom_list_footer":              nt.CustomListFooter,
		"custom_list_footer_css":          nt.CustomListFooterCSS,
		"custom_hover_card":               nt.CustomHoverCard,
		"custom_hover_card_css":           nt.CustomHoverCardCSS,
		"custom_panel_summary":            nt.CustomPanelSummary,
		"custom_panel_summary_css":        nt.CustomPanelSummaryCSS,
		"custom_detail_body":              nt.CustomDetailBody,
		"custom_detail_body_css":          nt.CustomDetailBodyCSS,
		"custom_related_entities":         nt.CustomRelatedEntities,
		"custom_related_entities_css":     nt.CustomRelatedEntitiesCSS,
		"custom_sidebar_footer":           nt.CustomSidebarFooter,
		"custom_sidebar_footer_css":       nt.CustomSidebarFooterCSS,
		"custom_card_footer":              nt.CustomCardFooter,
		"custom_card_footer_css":          nt.CustomCardFooterCSS,
		"custom_calendar_entry":           nt.CustomCalendarEntry,
		"custom_calendar_entry_css":       nt.CustomCalendarEntryCSS,
		"custom_list_empty":               nt.CustomListEmpty,
		"custom_list_empty_css":           nt.CustomListEmptyCSS,
		"custom_form_guide":               nt.CustomFormGuide,
		"custom_form_guide_css":           nt.CustomFormGuideCSS,
		"custom_share_header":             nt.CustomShareHeader,
		"custom_share_header_css":         nt.CustomShareHeaderCSS,
		"custom_share_footer":             nt.CustomShareFooter,
		"custom_share_footer_css":         nt.CustomShareFooterCSS,
		"custom_detail_title":             nt.CustomDetailTitle,
		"custom_detail_title_css":         nt.CustomDetailTitleCSS,
		"custom_detail_description":       nt.CustomDetailDescription,
		"custom_detail_description_css":   nt.CustomDetailDescriptionCSS,
		"custom_card_title":               nt.CustomCardTitle,
		"custom_card_title_css":           nt.CustomCardTitleCSS,
		"custom_card_description":         nt.CustomCardDescription,
		"custom_card_description_css":     nt.CustomCardDescriptionCSS,
		"apply_templates_to_shares":       nt.ApplyTemplatesToShares,
		"custom_mrql_result":              nt.CustomMRQLResult,
		"custom_mrql_result_css":          nt.CustomMRQLResultCSS,
		"custom_entity_picker_result":     nt.CustomEntityPickerResult,
		"custom_entity_picker_result_css": nt.CustomEntityPickerResultCSS,
		"custom_css":                      nt.CustomCSS,
		"meta_schema":                     nt.MetaSchema,
		"section_config":                  string(nt.SectionConfig),
	}
}

func groupRelationToMap(r *models.GroupRelation) map[string]any {
	result := map[string]any{
		"id":          float64(r.ID),
		"name":        r.Name,
		"description": r.Description,
	}
	if r.FromGroupId != nil {
		result["from_group_id"] = float64(*r.FromGroupId)
	}
	if r.ToGroupId != nil {
		result["to_group_id"] = float64(*r.ToGroupId)
	}
	if r.RelationTypeId != nil {
		result["relation_type_id"] = float64(*r.RelationTypeId)
	}
	return result
}

func relationTypeToMap(rt *models.GroupRelationType) map[string]any {
	result := map[string]any{
		"id":          float64(rt.ID),
		"name":        rt.Name,
		"description": rt.Description,
	}
	if rt.FromCategoryId != nil {
		result["from_category_id"] = float64(*rt.FromCategoryId)
	}
	if rt.ToCategoryId != nil {
		result["to_category_id"] = float64(*rt.ToCategoryId)
	}
	if rt.BackRelationId != nil {
		result["back_relation_id"] = float64(*rt.BackRelationId)
	}
	return result
}

// --- EntityWriter: Group CRUD ---

func (a *pluginDBAdapter) CreateGroup(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create group"); err != nil {
		return nil, err
	}
	creator := &query_models.GroupCreator{
		Name:        getStringOpt(opts, "name"),
		Description: getStringOpt(opts, "description"),
		Meta:        getStringOpt(opts, "meta"),
		URL:         getStringOpt(opts, "url"),
		CategoryId:  getUintOpt(opts, "category_id"),
		OwnerId:     getUintOpt(opts, "owner_id"),
		Tags:        getUintSliceOpt(opts, "tags"),
		Groups:      getUintSliceOpt(opts, "groups"),
	}
	group, err := a.ctx.CreateGroup(creator)
	if err != nil {
		return nil, err
	}
	return groupToMap(group), nil
}

func (a *pluginDBAdapter) UpdateGroup(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update group"); err != nil {
		return nil, err
	}
	ownerID, err := a.fullUpdateOwner(opts, "groups", id)
	if err != nil {
		return nil, err
	}
	editor := &query_models.GroupEditor{
		GroupCreator: query_models.GroupCreator{
			Name:        getStringOpt(opts, "name"),
			Description: getStringOpt(opts, "description"),
			Meta:        getStringOpt(opts, "meta"),
			URL:         getStringOpt(opts, "url"),
			CategoryId:  getUintOpt(opts, "category_id"),
			OwnerId:     ownerID,
			Tags:        getUintSliceOpt(opts, "tags"),
			Groups:      getUintSliceOpt(opts, "groups"),
		},
		ID: id,
	}
	group, err := a.ctx.UpdateGroup(editor)
	if err != nil {
		return nil, err
	}
	return groupToMap(group), nil
}

func (a *pluginDBAdapter) DeleteGroup(id uint) error {
	if err := a.ctx.requireWriteRole("delete group"); err != nil {
		return err
	}
	return a.ctx.DeleteGroup(id)
}

func (a *pluginDBAdapter) PatchGroup(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch group"); err != nil {
		return nil, err
	}
	group, err := a.ctx.GetGroup(id)
	if err != nil {
		return nil, err
	}
	// GetGroup reads only the first of them, and the editor takes its list as all.
	related, err := a.ctx.relatedGroupIDs(id)
	if err != nil {
		return nil, err
	}
	var urlStr string
	if group.URL != nil {
		u := url.URL(*group.URL)
		urlStr = u.String()
	}
	editor := &query_models.GroupEditor{
		ID: id,
		GroupCreator: query_models.GroupCreator{
			Name:        patchString(opts, "name", group.Name),
			Description: patchString(opts, "description", group.Description),
			Meta:        patchString(opts, "meta", string(group.Meta)),
			URL:         patchString(opts, "url", urlStr),
			CategoryId:  patchUint(opts, "category_id", uintPtrVal(group.CategoryId)),
			OwnerId:     patchUint(opts, "owner_id", uintPtrVal(group.OwnerId)),
			Tags:        patchUintSlice(opts, "tags", extractTagIDs(group.Tags)),
			Groups:      patchUintSlice(opts, "groups", related),
		},
	}
	result, err := a.ctx.UpdateGroup(editor)
	if err != nil {
		return nil, err
	}
	return groupToMap(result), nil
}

// --- EntityWriter: Note CRUD ---

func (a *pluginDBAdapter) CreateNote(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create note"); err != nil {
		return nil, err
	}
	editor := &query_models.NoteEditor{
		NoteCreator: query_models.NoteCreator{
			Name:        getStringOpt(opts, "name"),
			Description: getStringOpt(opts, "description"),
			Meta:        getStringOpt(opts, "meta"),
			StartDate:   getStringOpt(opts, "start_date"),
			EndDate:     getStringOpt(opts, "end_date"),
			OwnerId:     getUintOpt(opts, "owner_id"),
			NoteTypeId:  getUintOpt(opts, "note_type_id"),
			Tags:        getUintSliceOpt(opts, "tags"),
			Groups:      getUintSliceOpt(opts, "groups"),
			Resources:   getUintSliceOpt(opts, "resources"),
		},
		ID: 0, // ID=0 means create
	}

	note, err := a.ctx.CreateOrUpdateNote(editor)
	if err != nil {
		return nil, err
	}
	return noteToMap(note), nil
}

func (a *pluginDBAdapter) UpdateNote(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update note"); err != nil {
		return nil, err
	}
	ownerID, err := a.fullUpdateOwner(opts, "notes", id)
	if err != nil {
		return nil, err
	}
	editor := &query_models.NoteEditor{
		NoteCreator: query_models.NoteCreator{
			Name:        getStringOpt(opts, "name"),
			Description: getStringOpt(opts, "description"),
			Meta:        getStringOpt(opts, "meta"),
			StartDate:   getStringOpt(opts, "start_date"),
			EndDate:     getStringOpt(opts, "end_date"),
			OwnerId:     ownerID,
			NoteTypeId:  getUintOpt(opts, "note_type_id"),
			Tags:        getUintSliceOpt(opts, "tags"),
			Groups:      getUintSliceOpt(opts, "groups"),
			Resources:   getUintSliceOpt(opts, "resources"),
		},
		ID: id, // ID!=0 means update
	}

	note, err := a.ctx.CreateOrUpdateNote(editor)
	if err != nil {
		return nil, err
	}
	return noteToMap(note), nil
}

func (a *pluginDBAdapter) DeleteNote(id uint) error {
	if err := a.ctx.requireWriteRole("delete note"); err != nil {
		return err
	}
	return a.ctx.DeleteNote(id)
}

func (a *pluginDBAdapter) PatchNote(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch note"); err != nil {
		return nil, err
	}
	note, err := a.ctx.GetNote(id)
	if err != nil {
		return nil, err
	}
	var startDate, endDate string
	if note.StartDate != nil {
		startDate = note.StartDate.Format(constants.TimeFormat)
	}
	if note.EndDate != nil {
		endDate = note.EndDate.Format(constants.TimeFormat)
	}
	editor := &query_models.NoteEditor{
		NoteCreator: query_models.NoteCreator{
			Name:        patchString(opts, "name", note.Name),
			Description: patchString(opts, "description", note.Description),
			Meta:        patchString(opts, "meta", string(note.Meta)),
			StartDate:   patchString(opts, "start_date", startDate),
			EndDate:     patchString(opts, "end_date", endDate),
			OwnerId:     patchUint(opts, "owner_id", uintPtrVal(note.OwnerId)),
			NoteTypeId:  patchUint(opts, "note_type_id", uintPtrVal(note.NoteTypeId)),
			Tags:        patchUintSlice(opts, "tags", extractTagIDs(note.Tags)),
			Groups:      patchUintSlice(opts, "groups", extractGroupIDs(note.Groups)),
			Resources:   patchUintSlice(opts, "resources", extractResourceIDs(note.Resources)),
		},
		ID: id,
	}

	result, err := a.ctx.CreateOrUpdateNote(editor)
	if err != nil {
		return nil, err
	}
	return noteToMap(result), nil
}

// --- EntityWriter: Note block CRUD ---

// blockJSONOpt encodes a block's content or state option. It returns nil when
// the caller left the key out.
func blockJSONOpt(opts map[string]any, key string) (json.RawMessage, error) {
	value, given := opts[key]
	if !given {
		return nil, nil
	}
	switch value.(type) {
	case map[string]any, []any:
	default:
		return nil, errBlockInvalid(fmt.Sprintf("block %s must be a table", key))
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, errBlockInvalid(fmt.Sprintf("block %s cannot be stored as JSON: %v", key, err))
	}
	return raw, nil
}

func blockJSONOpts(opts map[string]any) (content, state json.RawMessage, err error) {
	if content, err = blockJSONOpt(opts, "content"); err != nil {
		return nil, nil, err
	}
	state, err = blockJSONOpt(opts, "state")
	return content, state, err
}

func writtenBlock(block *models.NoteBlock) map[string]any {
	result := pluginBlock(block)
	result["note_id"] = float64(block.NoteID)
	return result
}

func (a *pluginDBAdapter) CreateNoteBlock(noteID uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create note block"); err != nil {
		return nil, err
	}
	content, state, err := blockJSONOpts(opts)
	if err != nil {
		return nil, err
	}
	editor := &query_models.NoteBlockEditor{NoteID: noteID, Type: getStringOpt(opts, "type"), Content: content}
	if editor.Type == "" {
		return nil, errBlockInvalid("block type is required")
	}
	var block *models.NoteBlock
	if state == nil {
		block, err = a.ctx.CreateBlock(editor)
	} else {
		// CreateBlock stores the type's default state, so a caller's state is a
		// second write: one transaction, or a refused state leaves the block.
		err = a.ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
			created, txErr := txCtx.CreateBlock(editor)
			if txErr != nil {
				return txErr
			}
			block, txErr = txCtx.UpdateBlockState(created.ID, state)
			return txErr
		})
	}
	if err != nil {
		return nil, err
	}
	return writtenBlock(block), nil
}

func (a *pluginDBAdapter) UpdateNoteBlock(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update note block"); err != nil {
		return nil, err
	}
	content, state, err := blockJSONOpts(opts)
	if err != nil {
		return nil, err
	}
	var block *models.NoteBlock
	switch {
	case content == nil && state == nil:
		return nil, errBlockInvalid("give content, state or both to update a block")
	case state == nil:
		block, err = a.ctx.UpdateBlockContent(id, content)
	case content == nil:
		block, err = a.ctx.UpdateBlockState(id, state)
	default:
		err = a.ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
			if _, txErr := txCtx.UpdateBlockContent(id, content); txErr != nil {
				return txErr
			}
			var txErr error
			block, txErr = txCtx.UpdateBlockState(id, state)
			return txErr
		})
	}
	if err != nil {
		return nil, err
	}
	return writtenBlock(block), nil
}

func (a *pluginDBAdapter) DeleteNoteBlock(id uint) error {
	if err := a.ctx.requireWriteRole("delete note block"); err != nil {
		return err
	}
	return a.ctx.DeleteBlock(id)
}

// --- EntityWriter: Tag CRUD ---

func (a *pluginDBAdapter) CreateTag(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create tag"); err != nil {
		return nil, err
	}
	creator := &query_models.TagCreator{
		Name:        getStringOpt(opts, "name"),
		Description: getStringOpt(opts, "description"),
	}
	tag, err := a.ctx.CreateTag(creator)
	if err != nil {
		return nil, err
	}
	return tagToMap(tag), nil
}

func (a *pluginDBAdapter) UpdateTag(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update tag"); err != nil {
		return nil, err
	}
	creator := &query_models.TagCreator{
		ID:          id,
		Name:        getStringOpt(opts, "name"),
		Description: getStringOpt(opts, "description"),
	}
	tag, err := a.ctx.UpdateTag(creator)
	if err != nil {
		return nil, err
	}
	return tagToMap(tag), nil
}

func (a *pluginDBAdapter) DeleteTag(id uint) error {
	if err := a.ctx.requireWriteRole("delete tag"); err != nil {
		return err
	}
	return a.ctx.DeleteTag(id)
}

func (a *pluginDBAdapter) PatchTag(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch tag"); err != nil {
		return nil, err
	}
	tag, err := a.ctx.GetTag(id)
	if err != nil {
		return nil, err
	}
	creator := &query_models.TagCreator{
		ID:          id,
		Name:        patchString(opts, "name", tag.Name),
		Description: patchString(opts, "description", tag.Description),
	}
	result, err := a.ctx.UpdateTag(creator)
	if err != nil {
		return nil, err
	}
	return tagToMap(result), nil
}

// --- EntityWriter: Category CRUD ---

func (a *pluginDBAdapter) CreateCategory(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create category"); err != nil {
		return nil, err
	}
	creator := &query_models.CategoryCreator{
		CustomEntityPickerResult:    getStringOpt(opts, "custom_entity_picker_result"),
		CustomEntityPickerResultCSS: getStringOpt(opts, "custom_entity_picker_result_css"),
		Name:                        getStringOpt(opts, "name"),
		Description:                 getStringOpt(opts, "description"),
		CustomHeader:                getStringOpt(opts, "custom_header"),
		CustomHeaderCSS:             getStringOpt(opts, "custom_header_css"),
		CustomSidebar:               getStringOpt(opts, "custom_sidebar"),
		CustomSidebarCSS:            getStringOpt(opts, "custom_sidebar_css"),
		CustomSummary:               getStringOpt(opts, "custom_summary"),
		CustomSummaryCSS:            getStringOpt(opts, "custom_summary_css"),
		CustomAvatar:                getStringOpt(opts, "custom_avatar"),
		CustomAvatarCSS:             getStringOpt(opts, "custom_avatar_css"),
		CustomListHeader:            getStringOpt(opts, "custom_list_header"),
		CustomListHeaderCSS:         getStringOpt(opts, "custom_list_header_css"),
		CustomDetailFooter:          getStringOpt(opts, "custom_detail_footer"),
		CustomDetailFooterCSS:       getStringOpt(opts, "custom_detail_footer_css"),
		CustomListFooter:            getStringOpt(opts, "custom_list_footer"),
		CustomListFooterCSS:         getStringOpt(opts, "custom_list_footer_css"),
		CustomHoverCard:             getStringOpt(opts, "custom_hover_card"),
		CustomHoverCardCSS:          getStringOpt(opts, "custom_hover_card_css"),
		CustomPanelSummary:          getStringOpt(opts, "custom_panel_summary"),
		CustomPanelSummaryCSS:       getStringOpt(opts, "custom_panel_summary_css"),
		CustomDetailBody:            getStringOpt(opts, "custom_detail_body"),
		CustomDetailBodyCSS:         getStringOpt(opts, "custom_detail_body_css"),
		CustomRelatedEntities:       getStringOpt(opts, "custom_related_entities"),
		CustomRelatedEntitiesCSS:    getStringOpt(opts, "custom_related_entities_css"),
		CustomSidebarFooter:         getStringOpt(opts, "custom_sidebar_footer"),
		CustomSidebarFooterCSS:      getStringOpt(opts, "custom_sidebar_footer_css"),
		CustomCardFooter:            getStringOpt(opts, "custom_card_footer"),
		CustomCardFooterCSS:         getStringOpt(opts, "custom_card_footer_css"),
		CustomCalendarEntry:         getStringOpt(opts, "custom_calendar_entry"),
		CustomCalendarEntryCSS:      getStringOpt(opts, "custom_calendar_entry_css"),
		CustomListEmpty:             getStringOpt(opts, "custom_list_empty"),
		CustomListEmptyCSS:          getStringOpt(opts, "custom_list_empty_css"),
		CustomFormGuide:             getStringOpt(opts, "custom_form_guide"),
		CustomFormGuideCSS:          getStringOpt(opts, "custom_form_guide_css"),
		CustomDetailTitle:           getStringOpt(opts, "custom_detail_title"),
		CustomDetailTitleCSS:        getStringOpt(opts, "custom_detail_title_css"),
		CustomDetailDescription:     getStringOpt(opts, "custom_detail_description"),
		CustomDetailDescriptionCSS:  getStringOpt(opts, "custom_detail_description_css"),
		CustomCardTitle:             getStringOpt(opts, "custom_card_title"),
		CustomCardTitleCSS:          getStringOpt(opts, "custom_card_title_css"),
		CustomCardDescription:       getStringOpt(opts, "custom_card_description"),
		CustomCardDescriptionCSS:    getStringOpt(opts, "custom_card_description_css"),
		CustomOwnEntities:           getStringOpt(opts, "custom_own_entities"),
		CustomOwnEntitiesCSS:        getStringOpt(opts, "custom_own_entities_css"),
		CustomStatistics:            getStringOpt(opts, "custom_statistics"),
		CustomStatisticsCSS:         getStringOpt(opts, "custom_statistics_css"),
		CustomMRQLResult:            getStringOpt(opts, "custom_mrql_result"),
		CustomMRQLResultCSS:         getStringOpt(opts, "custom_mrql_result_css"),
		CustomCSS:                   getStringOpt(opts, "custom_css"),
		SectionConfig:               getStringOpt(opts, "section_config"),
		MetaSchema:                  getStringOpt(opts, "meta_schema"),
	}
	cat, err := a.ctx.CreateCategory(creator)
	if err != nil {
		return nil, err
	}
	return categoryToMap(cat), nil
}

func (a *pluginDBAdapter) UpdateCategory(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update category"); err != nil {
		return nil, err
	}
	editor := &query_models.CategoryEditor{
		CategoryCreator: query_models.CategoryCreator{
			CustomEntityPickerResult:    getStringOpt(opts, "custom_entity_picker_result"),
			CustomEntityPickerResultCSS: getStringOpt(opts, "custom_entity_picker_result_css"),
			Name:                        getStringOpt(opts, "name"),
			Description:                 getStringOpt(opts, "description"),
			CustomHeader:                getStringOpt(opts, "custom_header"),
			CustomHeaderCSS:             getStringOpt(opts, "custom_header_css"),
			CustomSidebar:               getStringOpt(opts, "custom_sidebar"),
			CustomSidebarCSS:            getStringOpt(opts, "custom_sidebar_css"),
			CustomSummary:               getStringOpt(opts, "custom_summary"),
			CustomSummaryCSS:            getStringOpt(opts, "custom_summary_css"),
			CustomAvatar:                getStringOpt(opts, "custom_avatar"),
			CustomAvatarCSS:             getStringOpt(opts, "custom_avatar_css"),
			CustomListHeader:            getStringOpt(opts, "custom_list_header"),
			CustomListHeaderCSS:         getStringOpt(opts, "custom_list_header_css"),
			CustomDetailFooter:          getStringOpt(opts, "custom_detail_footer"),
			CustomDetailFooterCSS:       getStringOpt(opts, "custom_detail_footer_css"),
			CustomListFooter:            getStringOpt(opts, "custom_list_footer"),
			CustomListFooterCSS:         getStringOpt(opts, "custom_list_footer_css"),
			CustomHoverCard:             getStringOpt(opts, "custom_hover_card"),
			CustomHoverCardCSS:          getStringOpt(opts, "custom_hover_card_css"),
			CustomPanelSummary:          getStringOpt(opts, "custom_panel_summary"),
			CustomPanelSummaryCSS:       getStringOpt(opts, "custom_panel_summary_css"),
			CustomDetailBody:            getStringOpt(opts, "custom_detail_body"),
			CustomDetailBodyCSS:         getStringOpt(opts, "custom_detail_body_css"),
			CustomRelatedEntities:       getStringOpt(opts, "custom_related_entities"),
			CustomRelatedEntitiesCSS:    getStringOpt(opts, "custom_related_entities_css"),
			CustomSidebarFooter:         getStringOpt(opts, "custom_sidebar_footer"),
			CustomSidebarFooterCSS:      getStringOpt(opts, "custom_sidebar_footer_css"),
			CustomCardFooter:            getStringOpt(opts, "custom_card_footer"),
			CustomCardFooterCSS:         getStringOpt(opts, "custom_card_footer_css"),
			CustomCalendarEntry:         getStringOpt(opts, "custom_calendar_entry"),
			CustomCalendarEntryCSS:      getStringOpt(opts, "custom_calendar_entry_css"),
			CustomListEmpty:             getStringOpt(opts, "custom_list_empty"),
			CustomListEmptyCSS:          getStringOpt(opts, "custom_list_empty_css"),
			CustomFormGuide:             getStringOpt(opts, "custom_form_guide"),
			CustomFormGuideCSS:          getStringOpt(opts, "custom_form_guide_css"),
			CustomDetailTitle:           getStringOpt(opts, "custom_detail_title"),
			CustomDetailTitleCSS:        getStringOpt(opts, "custom_detail_title_css"),
			CustomDetailDescription:     getStringOpt(opts, "custom_detail_description"),
			CustomDetailDescriptionCSS:  getStringOpt(opts, "custom_detail_description_css"),
			CustomCardTitle:             getStringOpt(opts, "custom_card_title"),
			CustomCardTitleCSS:          getStringOpt(opts, "custom_card_title_css"),
			CustomCardDescription:       getStringOpt(opts, "custom_card_description"),
			CustomCardDescriptionCSS:    getStringOpt(opts, "custom_card_description_css"),
			CustomOwnEntities:           getStringOpt(opts, "custom_own_entities"),
			CustomOwnEntitiesCSS:        getStringOpt(opts, "custom_own_entities_css"),
			CustomStatistics:            getStringOpt(opts, "custom_statistics"),
			CustomStatisticsCSS:         getStringOpt(opts, "custom_statistics_css"),
			CustomMRQLResult:            getStringOpt(opts, "custom_mrql_result"),
			CustomMRQLResultCSS:         getStringOpt(opts, "custom_mrql_result_css"),
			CustomCSS:                   getStringOpt(opts, "custom_css"),
			SectionConfig:               getStringOpt(opts, "section_config"),
			MetaSchema:                  getStringOpt(opts, "meta_schema"),
		},
		ID: id,
	}
	cat, err := a.ctx.UpdateCategory(editor)
	if err != nil {
		return nil, err
	}
	return categoryToMap(cat), nil
}

func (a *pluginDBAdapter) DeleteCategory(id uint) error {
	if err := a.ctx.requireWriteRole("delete category"); err != nil {
		return err
	}
	return a.ctx.DeleteCategory(id)
}

func (a *pluginDBAdapter) PatchCategory(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch category"); err != nil {
		return nil, err
	}
	cat, err := a.ctx.GetCategory(id)
	if err != nil {
		return nil, err
	}
	editor := &query_models.CategoryEditor{
		CategoryCreator: query_models.CategoryCreator{
			Name:                        patchString(opts, "name", cat.Name),
			Description:                 patchString(opts, "description", cat.Description),
			CustomHeader:                patchString(opts, "custom_header", cat.CustomHeader),
			CustomHeaderCSS:             patchString(opts, "custom_header_css", cat.CustomHeaderCSS),
			CustomSidebar:               patchString(opts, "custom_sidebar", cat.CustomSidebar),
			CustomSidebarCSS:            patchString(opts, "custom_sidebar_css", cat.CustomSidebarCSS),
			CustomSummary:               patchString(opts, "custom_summary", cat.CustomSummary),
			CustomSummaryCSS:            patchString(opts, "custom_summary_css", cat.CustomSummaryCSS),
			CustomAvatar:                patchString(opts, "custom_avatar", cat.CustomAvatar),
			CustomAvatarCSS:             patchString(opts, "custom_avatar_css", cat.CustomAvatarCSS),
			CustomListHeader:            patchString(opts, "custom_list_header", cat.CustomListHeader),
			CustomListHeaderCSS:         patchString(opts, "custom_list_header_css", cat.CustomListHeaderCSS),
			CustomDetailFooter:          patchString(opts, "custom_detail_footer", cat.CustomDetailFooter),
			CustomDetailFooterCSS:       patchString(opts, "custom_detail_footer_css", cat.CustomDetailFooterCSS),
			CustomListFooter:            patchString(opts, "custom_list_footer", cat.CustomListFooter),
			CustomListFooterCSS:         patchString(opts, "custom_list_footer_css", cat.CustomListFooterCSS),
			CustomHoverCard:             patchString(opts, "custom_hover_card", cat.CustomHoverCard),
			CustomHoverCardCSS:          patchString(opts, "custom_hover_card_css", cat.CustomHoverCardCSS),
			CustomPanelSummary:          patchString(opts, "custom_panel_summary", cat.CustomPanelSummary),
			CustomPanelSummaryCSS:       patchString(opts, "custom_panel_summary_css", cat.CustomPanelSummaryCSS),
			CustomDetailBody:            patchString(opts, "custom_detail_body", cat.CustomDetailBody),
			CustomDetailBodyCSS:         patchString(opts, "custom_detail_body_css", cat.CustomDetailBodyCSS),
			CustomRelatedEntities:       patchString(opts, "custom_related_entities", cat.CustomRelatedEntities),
			CustomRelatedEntitiesCSS:    patchString(opts, "custom_related_entities_css", cat.CustomRelatedEntitiesCSS),
			CustomSidebarFooter:         patchString(opts, "custom_sidebar_footer", cat.CustomSidebarFooter),
			CustomSidebarFooterCSS:      patchString(opts, "custom_sidebar_footer_css", cat.CustomSidebarFooterCSS),
			CustomCardFooter:            patchString(opts, "custom_card_footer", cat.CustomCardFooter),
			CustomCardFooterCSS:         patchString(opts, "custom_card_footer_css", cat.CustomCardFooterCSS),
			CustomCalendarEntry:         patchString(opts, "custom_calendar_entry", cat.CustomCalendarEntry),
			CustomCalendarEntryCSS:      patchString(opts, "custom_calendar_entry_css", cat.CustomCalendarEntryCSS),
			CustomListEmpty:             patchString(opts, "custom_list_empty", cat.CustomListEmpty),
			CustomListEmptyCSS:          patchString(opts, "custom_list_empty_css", cat.CustomListEmptyCSS),
			CustomFormGuide:             patchString(opts, "custom_form_guide", cat.CustomFormGuide),
			CustomFormGuideCSS:          patchString(opts, "custom_form_guide_css", cat.CustomFormGuideCSS),
			CustomDetailTitle:           patchString(opts, "custom_detail_title", cat.CustomDetailTitle),
			CustomDetailTitleCSS:        patchString(opts, "custom_detail_title_css", cat.CustomDetailTitleCSS),
			CustomDetailDescription:     patchString(opts, "custom_detail_description", cat.CustomDetailDescription),
			CustomDetailDescriptionCSS:  patchString(opts, "custom_detail_description_css", cat.CustomDetailDescriptionCSS),
			CustomCardTitle:             patchString(opts, "custom_card_title", cat.CustomCardTitle),
			CustomCardTitleCSS:          patchString(opts, "custom_card_title_css", cat.CustomCardTitleCSS),
			CustomCardDescription:       patchString(opts, "custom_card_description", cat.CustomCardDescription),
			CustomCardDescriptionCSS:    patchString(opts, "custom_card_description_css", cat.CustomCardDescriptionCSS),
			CustomOwnEntities:           patchString(opts, "custom_own_entities", cat.CustomOwnEntities),
			CustomOwnEntitiesCSS:        patchString(opts, "custom_own_entities_css", cat.CustomOwnEntitiesCSS),
			CustomStatistics:            patchString(opts, "custom_statistics", cat.CustomStatistics),
			CustomStatisticsCSS:         patchString(opts, "custom_statistics_css", cat.CustomStatisticsCSS),
			CustomMRQLResult:            patchString(opts, "custom_mrql_result", cat.CustomMRQLResult),
			CustomMRQLResultCSS:         patchString(opts, "custom_mrql_result_css", cat.CustomMRQLResultCSS),
			CustomEntityPickerResult:    patchString(opts, "custom_entity_picker_result", cat.CustomEntityPickerResult),
			CustomEntityPickerResultCSS: patchString(opts, "custom_entity_picker_result_css", cat.CustomEntityPickerResultCSS),
			CustomCSS:                   patchString(opts, "custom_css", cat.CustomCSS),
			SectionConfig:               patchString(opts, "section_config", ""),
			MetaSchema:                  patchString(opts, "meta_schema", cat.MetaSchema),
		},
		ID: id,
	}
	result, err := a.ctx.UpdateCategory(editor)
	if err != nil {
		return nil, err
	}
	return categoryToMap(result), nil
}

// --- EntityWriter: ResourceCategory CRUD ---

func (a *pluginDBAdapter) CreateResourceCategory(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create resource category"); err != nil {
		return nil, err
	}
	creator := &query_models.ResourceCategoryCreator{
		CustomEntityPickerResult:    getStringOpt(opts, "custom_entity_picker_result"),
		CustomEntityPickerResultCSS: getStringOpt(opts, "custom_entity_picker_result_css"),
		Name:                        getStringOpt(opts, "name"),
		Description:                 getStringOpt(opts, "description"),
		CustomHeader:                getStringOpt(opts, "custom_header"),
		CustomHeaderCSS:             getStringOpt(opts, "custom_header_css"),
		CustomSidebar:               getStringOpt(opts, "custom_sidebar"),
		CustomSidebarCSS:            getStringOpt(opts, "custom_sidebar_css"),
		CustomSummary:               getStringOpt(opts, "custom_summary"),
		CustomSummaryCSS:            getStringOpt(opts, "custom_summary_css"),
		CustomAvatar:                getStringOpt(opts, "custom_avatar"),
		CustomAvatarCSS:             getStringOpt(opts, "custom_avatar_css"),
		CustomListHeader:            getStringOpt(opts, "custom_list_header"),
		CustomListHeaderCSS:         getStringOpt(opts, "custom_list_header_css"),
		CustomDetailFooter:          getStringOpt(opts, "custom_detail_footer"),
		CustomDetailFooterCSS:       getStringOpt(opts, "custom_detail_footer_css"),
		CustomListFooter:            getStringOpt(opts, "custom_list_footer"),
		CustomListFooterCSS:         getStringOpt(opts, "custom_list_footer_css"),
		CustomHoverCard:             getStringOpt(opts, "custom_hover_card"),
		CustomHoverCardCSS:          getStringOpt(opts, "custom_hover_card_css"),
		CustomPanelSummary:          getStringOpt(opts, "custom_panel_summary"),
		CustomPanelSummaryCSS:       getStringOpt(opts, "custom_panel_summary_css"),
		CustomDetailBody:            getStringOpt(opts, "custom_detail_body"),
		CustomDetailBodyCSS:         getStringOpt(opts, "custom_detail_body_css"),
		CustomRelatedEntities:       getStringOpt(opts, "custom_related_entities"),
		CustomRelatedEntitiesCSS:    getStringOpt(opts, "custom_related_entities_css"),
		CustomSidebarFooter:         getStringOpt(opts, "custom_sidebar_footer"),
		CustomSidebarFooterCSS:      getStringOpt(opts, "custom_sidebar_footer_css"),
		CustomCardFooter:            getStringOpt(opts, "custom_card_footer"),
		CustomCardFooterCSS:         getStringOpt(opts, "custom_card_footer_css"),
		CustomCalendarEntry:         getStringOpt(opts, "custom_calendar_entry"),
		CustomCalendarEntryCSS:      getStringOpt(opts, "custom_calendar_entry_css"),
		CustomListEmpty:             getStringOpt(opts, "custom_list_empty"),
		CustomListEmptyCSS:          getStringOpt(opts, "custom_list_empty_css"),
		CustomFormGuide:             getStringOpt(opts, "custom_form_guide"),
		CustomFormGuideCSS:          getStringOpt(opts, "custom_form_guide_css"),
		CustomDetailTitle:           getStringOpt(opts, "custom_detail_title"),
		CustomDetailTitleCSS:        getStringOpt(opts, "custom_detail_title_css"),
		CustomDetailDescription:     getStringOpt(opts, "custom_detail_description"),
		CustomDetailDescriptionCSS:  getStringOpt(opts, "custom_detail_description_css"),
		CustomCardTitle:             getStringOpt(opts, "custom_card_title"),
		CustomCardTitleCSS:          getStringOpt(opts, "custom_card_title_css"),
		CustomCardDescription:       getStringOpt(opts, "custom_card_description"),
		CustomCardDescriptionCSS:    getStringOpt(opts, "custom_card_description_css"),
		CustomPreview:               getStringOpt(opts, "custom_preview"),
		CustomPreviewCSS:            getStringOpt(opts, "custom_preview_css"),
		CustomDetailPreview:         getStringOpt(opts, "custom_detail_preview"),
		CustomDetailPreviewCSS:      getStringOpt(opts, "custom_detail_preview_css"),
		CustomCardPreview:           getStringOpt(opts, "custom_card_preview"),
		CustomCardPreviewCSS:        getStringOpt(opts, "custom_card_preview_css"),
		CustomLightbox:              getStringOpt(opts, "custom_lightbox"),
		CustomLightboxCSS:           getStringOpt(opts, "custom_lightbox_css"),
		CustomCell:                  getStringOpt(opts, "custom_cell"),
		CustomCellCSS:               getStringOpt(opts, "custom_cell_css"),
		CustomCellHeader:            getStringOpt(opts, "custom_cell_header"),
		CustomCellHeaderCSS:         getStringOpt(opts, "custom_cell_header_css"),
		CustomMRQLResult:            getStringOpt(opts, "custom_mrql_result"),
		CustomMRQLResultCSS:         getStringOpt(opts, "custom_mrql_result_css"),
		CustomCSS:                   getStringOpt(opts, "custom_css"),
		SectionConfig:               getStringOpt(opts, "section_config"),
		MetaSchema:                  getStringOpt(opts, "meta_schema"),
		AutoDetectRules:             getStringOpt(opts, "auto_detect_rules"),
	}
	rc, err := a.ctx.CreateResourceCategory(creator)
	if err != nil {
		return nil, err
	}
	return resourceCategoryToMap(rc), nil
}

func (a *pluginDBAdapter) UpdateResourceCategory(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update resource category"); err != nil {
		return nil, err
	}
	editor := &query_models.ResourceCategoryEditor{
		ResourceCategoryCreator: query_models.ResourceCategoryCreator{
			CustomEntityPickerResult:    getStringOpt(opts, "custom_entity_picker_result"),
			CustomEntityPickerResultCSS: getStringOpt(opts, "custom_entity_picker_result_css"),
			Name:                        getStringOpt(opts, "name"),
			Description:                 getStringOpt(opts, "description"),
			CustomHeader:                getStringOpt(opts, "custom_header"),
			CustomHeaderCSS:             getStringOpt(opts, "custom_header_css"),
			CustomSidebar:               getStringOpt(opts, "custom_sidebar"),
			CustomSidebarCSS:            getStringOpt(opts, "custom_sidebar_css"),
			CustomSummary:               getStringOpt(opts, "custom_summary"),
			CustomSummaryCSS:            getStringOpt(opts, "custom_summary_css"),
			CustomAvatar:                getStringOpt(opts, "custom_avatar"),
			CustomAvatarCSS:             getStringOpt(opts, "custom_avatar_css"),
			CustomListHeader:            getStringOpt(opts, "custom_list_header"),
			CustomListHeaderCSS:         getStringOpt(opts, "custom_list_header_css"),
			CustomDetailFooter:          getStringOpt(opts, "custom_detail_footer"),
			CustomDetailFooterCSS:       getStringOpt(opts, "custom_detail_footer_css"),
			CustomListFooter:            getStringOpt(opts, "custom_list_footer"),
			CustomListFooterCSS:         getStringOpt(opts, "custom_list_footer_css"),
			CustomHoverCard:             getStringOpt(opts, "custom_hover_card"),
			CustomHoverCardCSS:          getStringOpt(opts, "custom_hover_card_css"),
			CustomPanelSummary:          getStringOpt(opts, "custom_panel_summary"),
			CustomPanelSummaryCSS:       getStringOpt(opts, "custom_panel_summary_css"),
			CustomDetailBody:            getStringOpt(opts, "custom_detail_body"),
			CustomDetailBodyCSS:         getStringOpt(opts, "custom_detail_body_css"),
			CustomRelatedEntities:       getStringOpt(opts, "custom_related_entities"),
			CustomRelatedEntitiesCSS:    getStringOpt(opts, "custom_related_entities_css"),
			CustomSidebarFooter:         getStringOpt(opts, "custom_sidebar_footer"),
			CustomSidebarFooterCSS:      getStringOpt(opts, "custom_sidebar_footer_css"),
			CustomCardFooter:            getStringOpt(opts, "custom_card_footer"),
			CustomCardFooterCSS:         getStringOpt(opts, "custom_card_footer_css"),
			CustomCalendarEntry:         getStringOpt(opts, "custom_calendar_entry"),
			CustomCalendarEntryCSS:      getStringOpt(opts, "custom_calendar_entry_css"),
			CustomListEmpty:             getStringOpt(opts, "custom_list_empty"),
			CustomListEmptyCSS:          getStringOpt(opts, "custom_list_empty_css"),
			CustomFormGuide:             getStringOpt(opts, "custom_form_guide"),
			CustomFormGuideCSS:          getStringOpt(opts, "custom_form_guide_css"),
			CustomDetailTitle:           getStringOpt(opts, "custom_detail_title"),
			CustomDetailTitleCSS:        getStringOpt(opts, "custom_detail_title_css"),
			CustomDetailDescription:     getStringOpt(opts, "custom_detail_description"),
			CustomDetailDescriptionCSS:  getStringOpt(opts, "custom_detail_description_css"),
			CustomCardTitle:             getStringOpt(opts, "custom_card_title"),
			CustomCardTitleCSS:          getStringOpt(opts, "custom_card_title_css"),
			CustomCardDescription:       getStringOpt(opts, "custom_card_description"),
			CustomCardDescriptionCSS:    getStringOpt(opts, "custom_card_description_css"),
			CustomPreview:               getStringOpt(opts, "custom_preview"),
			CustomPreviewCSS:            getStringOpt(opts, "custom_preview_css"),
			CustomDetailPreview:         getStringOpt(opts, "custom_detail_preview"),
			CustomDetailPreviewCSS:      getStringOpt(opts, "custom_detail_preview_css"),
			CustomCardPreview:           getStringOpt(opts, "custom_card_preview"),
			CustomCardPreviewCSS:        getStringOpt(opts, "custom_card_preview_css"),
			CustomLightbox:              getStringOpt(opts, "custom_lightbox"),
			CustomLightboxCSS:           getStringOpt(opts, "custom_lightbox_css"),
			CustomCell:                  getStringOpt(opts, "custom_cell"),
			CustomCellCSS:               getStringOpt(opts, "custom_cell_css"),
			CustomCellHeader:            getStringOpt(opts, "custom_cell_header"),
			CustomCellHeaderCSS:         getStringOpt(opts, "custom_cell_header_css"),
			CustomMRQLResult:            getStringOpt(opts, "custom_mrql_result"),
			CustomMRQLResultCSS:         getStringOpt(opts, "custom_mrql_result_css"),
			CustomCSS:                   getStringOpt(opts, "custom_css"),
			SectionConfig:               getStringOpt(opts, "section_config"),
			MetaSchema:                  getStringOpt(opts, "meta_schema"),
			AutoDetectRules:             getStringOpt(opts, "auto_detect_rules"),
		},
		ID: id,
	}
	rc, err := a.ctx.UpdateResourceCategory(editor)
	if err != nil {
		return nil, err
	}
	return resourceCategoryToMap(rc), nil
}

func (a *pluginDBAdapter) DeleteResourceCategory(id uint) error {
	if err := a.ctx.requireWriteRole("delete resource category"); err != nil {
		return err
	}
	return a.ctx.DeleteResourceCategory(id)
}

func (a *pluginDBAdapter) PatchResourceCategory(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch resource category"); err != nil {
		return nil, err
	}
	rc, err := a.ctx.GetResourceCategory(id)
	if err != nil {
		return nil, err
	}
	editor := &query_models.ResourceCategoryEditor{
		ResourceCategoryCreator: query_models.ResourceCategoryCreator{
			Name:                        patchString(opts, "name", rc.Name),
			Description:                 patchString(opts, "description", rc.Description),
			CustomHeader:                patchString(opts, "custom_header", rc.CustomHeader),
			CustomHeaderCSS:             patchString(opts, "custom_header_css", rc.CustomHeaderCSS),
			CustomSidebar:               patchString(opts, "custom_sidebar", rc.CustomSidebar),
			CustomSidebarCSS:            patchString(opts, "custom_sidebar_css", rc.CustomSidebarCSS),
			CustomSummary:               patchString(opts, "custom_summary", rc.CustomSummary),
			CustomSummaryCSS:            patchString(opts, "custom_summary_css", rc.CustomSummaryCSS),
			CustomAvatar:                patchString(opts, "custom_avatar", rc.CustomAvatar),
			CustomAvatarCSS:             patchString(opts, "custom_avatar_css", rc.CustomAvatarCSS),
			CustomListHeader:            patchString(opts, "custom_list_header", rc.CustomListHeader),
			CustomListHeaderCSS:         patchString(opts, "custom_list_header_css", rc.CustomListHeaderCSS),
			CustomDetailFooter:          patchString(opts, "custom_detail_footer", rc.CustomDetailFooter),
			CustomDetailFooterCSS:       patchString(opts, "custom_detail_footer_css", rc.CustomDetailFooterCSS),
			CustomListFooter:            patchString(opts, "custom_list_footer", rc.CustomListFooter),
			CustomListFooterCSS:         patchString(opts, "custom_list_footer_css", rc.CustomListFooterCSS),
			CustomHoverCard:             patchString(opts, "custom_hover_card", rc.CustomHoverCard),
			CustomHoverCardCSS:          patchString(opts, "custom_hover_card_css", rc.CustomHoverCardCSS),
			CustomPanelSummary:          patchString(opts, "custom_panel_summary", rc.CustomPanelSummary),
			CustomPanelSummaryCSS:       patchString(opts, "custom_panel_summary_css", rc.CustomPanelSummaryCSS),
			CustomDetailBody:            patchString(opts, "custom_detail_body", rc.CustomDetailBody),
			CustomDetailBodyCSS:         patchString(opts, "custom_detail_body_css", rc.CustomDetailBodyCSS),
			CustomRelatedEntities:       patchString(opts, "custom_related_entities", rc.CustomRelatedEntities),
			CustomRelatedEntitiesCSS:    patchString(opts, "custom_related_entities_css", rc.CustomRelatedEntitiesCSS),
			CustomSidebarFooter:         patchString(opts, "custom_sidebar_footer", rc.CustomSidebarFooter),
			CustomSidebarFooterCSS:      patchString(opts, "custom_sidebar_footer_css", rc.CustomSidebarFooterCSS),
			CustomCardFooter:            patchString(opts, "custom_card_footer", rc.CustomCardFooter),
			CustomCardFooterCSS:         patchString(opts, "custom_card_footer_css", rc.CustomCardFooterCSS),
			CustomCalendarEntry:         patchString(opts, "custom_calendar_entry", rc.CustomCalendarEntry),
			CustomCalendarEntryCSS:      patchString(opts, "custom_calendar_entry_css", rc.CustomCalendarEntryCSS),
			CustomListEmpty:             patchString(opts, "custom_list_empty", rc.CustomListEmpty),
			CustomListEmptyCSS:          patchString(opts, "custom_list_empty_css", rc.CustomListEmptyCSS),
			CustomFormGuide:             patchString(opts, "custom_form_guide", rc.CustomFormGuide),
			CustomFormGuideCSS:          patchString(opts, "custom_form_guide_css", rc.CustomFormGuideCSS),
			CustomDetailTitle:           patchString(opts, "custom_detail_title", rc.CustomDetailTitle),
			CustomDetailTitleCSS:        patchString(opts, "custom_detail_title_css", rc.CustomDetailTitleCSS),
			CustomDetailDescription:     patchString(opts, "custom_detail_description", rc.CustomDetailDescription),
			CustomDetailDescriptionCSS:  patchString(opts, "custom_detail_description_css", rc.CustomDetailDescriptionCSS),
			CustomCardTitle:             patchString(opts, "custom_card_title", rc.CustomCardTitle),
			CustomCardTitleCSS:          patchString(opts, "custom_card_title_css", rc.CustomCardTitleCSS),
			CustomCardDescription:       patchString(opts, "custom_card_description", rc.CustomCardDescription),
			CustomCardDescriptionCSS:    patchString(opts, "custom_card_description_css", rc.CustomCardDescriptionCSS),
			CustomPreview:               patchString(opts, "custom_preview", rc.CustomPreview),
			CustomPreviewCSS:            patchString(opts, "custom_preview_css", rc.CustomPreviewCSS),
			CustomDetailPreview:         patchString(opts, "custom_detail_preview", rc.CustomDetailPreview),
			CustomDetailPreviewCSS:      patchString(opts, "custom_detail_preview_css", rc.CustomDetailPreviewCSS),
			CustomCardPreview:           patchString(opts, "custom_card_preview", rc.CustomCardPreview),
			CustomCardPreviewCSS:        patchString(opts, "custom_card_preview_css", rc.CustomCardPreviewCSS),
			CustomLightbox:              patchString(opts, "custom_lightbox", rc.CustomLightbox),
			CustomLightboxCSS:           patchString(opts, "custom_lightbox_css", rc.CustomLightboxCSS),
			CustomCell:                  patchString(opts, "custom_cell", rc.CustomCell),
			CustomCellCSS:               patchString(opts, "custom_cell_css", rc.CustomCellCSS),
			CustomCellHeader:            patchString(opts, "custom_cell_header", rc.CustomCellHeader),
			CustomCellHeaderCSS:         patchString(opts, "custom_cell_header_css", rc.CustomCellHeaderCSS),
			CustomMRQLResult:            patchString(opts, "custom_mrql_result", rc.CustomMRQLResult),
			CustomMRQLResultCSS:         patchString(opts, "custom_mrql_result_css", rc.CustomMRQLResultCSS),
			CustomEntityPickerResult:    patchString(opts, "custom_entity_picker_result", rc.CustomEntityPickerResult),
			CustomEntityPickerResultCSS: patchString(opts, "custom_entity_picker_result_css", rc.CustomEntityPickerResultCSS),
			CustomCSS:                   patchString(opts, "custom_css", rc.CustomCSS),
			SectionConfig:               patchString(opts, "section_config", ""),
			MetaSchema:                  patchString(opts, "meta_schema", rc.MetaSchema),
			AutoDetectRules:             patchString(opts, "auto_detect_rules", rc.AutoDetectRules),
		},
		ID: id,
	}
	result, err := a.ctx.UpdateResourceCategory(editor)
	if err != nil {
		return nil, err
	}
	return resourceCategoryToMap(result), nil
}

// --- EntityWriter: NoteType CRUD ---

func (a *pluginDBAdapter) CreateNoteType(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create note type"); err != nil {
		return nil, err
	}
	editor := &query_models.NoteTypeEditor{
		ID:                          0, // ID=0 means create
		CustomEntityPickerResult:    getStringOpt(opts, "custom_entity_picker_result"),
		CustomEntityPickerResultCSS: getStringOpt(opts, "custom_entity_picker_result_css"),
		Name:                        getStringOpt(opts, "name"),
		Description:                 getStringOpt(opts, "description"),
		CustomHeader:                getStringOpt(opts, "custom_header"),
		CustomHeaderCSS:             getStringOpt(opts, "custom_header_css"),
		CustomSidebar:               getStringOpt(opts, "custom_sidebar"),
		CustomSidebarCSS:            getStringOpt(opts, "custom_sidebar_css"),
		CustomSummary:               getStringOpt(opts, "custom_summary"),
		CustomSummaryCSS:            getStringOpt(opts, "custom_summary_css"),
		CustomAvatar:                getStringOpt(opts, "custom_avatar"),
		CustomAvatarCSS:             getStringOpt(opts, "custom_avatar_css"),
		CustomListHeader:            getStringOpt(opts, "custom_list_header"),
		CustomListHeaderCSS:         getStringOpt(opts, "custom_list_header_css"),
		CustomDetailFooter:          getStringOpt(opts, "custom_detail_footer"),
		CustomDetailFooterCSS:       getStringOpt(opts, "custom_detail_footer_css"),
		CustomListFooter:            getStringOpt(opts, "custom_list_footer"),
		CustomListFooterCSS:         getStringOpt(opts, "custom_list_footer_css"),
		CustomHoverCard:             getStringOpt(opts, "custom_hover_card"),
		CustomHoverCardCSS:          getStringOpt(opts, "custom_hover_card_css"),
		CustomPanelSummary:          getStringOpt(opts, "custom_panel_summary"),
		CustomPanelSummaryCSS:       getStringOpt(opts, "custom_panel_summary_css"),
		CustomDetailBody:            getStringOpt(opts, "custom_detail_body"),
		CustomDetailBodyCSS:         getStringOpt(opts, "custom_detail_body_css"),
		CustomRelatedEntities:       getStringOpt(opts, "custom_related_entities"),
		CustomRelatedEntitiesCSS:    getStringOpt(opts, "custom_related_entities_css"),
		CustomSidebarFooter:         getStringOpt(opts, "custom_sidebar_footer"),
		CustomSidebarFooterCSS:      getStringOpt(opts, "custom_sidebar_footer_css"),
		CustomCardFooter:            getStringOpt(opts, "custom_card_footer"),
		CustomCardFooterCSS:         getStringOpt(opts, "custom_card_footer_css"),
		CustomCalendarEntry:         getStringOpt(opts, "custom_calendar_entry"),
		CustomCalendarEntryCSS:      getStringOpt(opts, "custom_calendar_entry_css"),
		CustomListEmpty:             getStringOpt(opts, "custom_list_empty"),
		CustomListEmptyCSS:          getStringOpt(opts, "custom_list_empty_css"),
		CustomFormGuide:             getStringOpt(opts, "custom_form_guide"),
		CustomFormGuideCSS:          getStringOpt(opts, "custom_form_guide_css"),
		CustomShareHeader:           getStringOpt(opts, "custom_share_header"),
		CustomShareHeaderCSS:        getStringOpt(opts, "custom_share_header_css"),
		CustomShareFooter:           getStringOpt(opts, "custom_share_footer"),
		CustomShareFooterCSS:        getStringOpt(opts, "custom_share_footer_css"),
		CustomDetailTitle:           getStringOpt(opts, "custom_detail_title"),
		CustomDetailTitleCSS:        getStringOpt(opts, "custom_detail_title_css"),
		CustomDetailDescription:     getStringOpt(opts, "custom_detail_description"),
		CustomDetailDescriptionCSS:  getStringOpt(opts, "custom_detail_description_css"),
		CustomCardTitle:             getStringOpt(opts, "custom_card_title"),
		CustomCardTitleCSS:          getStringOpt(opts, "custom_card_title_css"),
		CustomCardDescription:       getStringOpt(opts, "custom_card_description"),
		CustomCardDescriptionCSS:    getStringOpt(opts, "custom_card_description_css"),
		ApplyTemplatesToShares:      getBoolOpt(opts, "apply_templates_to_shares"),
		CustomMRQLResult:            getStringOpt(opts, "custom_mrql_result"),
		CustomMRQLResultCSS:         getStringOpt(opts, "custom_mrql_result_css"),
		CustomCSS:                   getStringOpt(opts, "custom_css"),
		MetaSchema:                  getStringOpt(opts, "meta_schema"),
		SectionConfig:               getStringOpt(opts, "section_config"),
	}
	nt, err := a.ctx.CreateOrUpdateNoteType(editor)
	if err != nil {
		return nil, err
	}
	return noteTypeToMap(nt), nil
}

func (a *pluginDBAdapter) UpdateNoteType(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update note type"); err != nil {
		return nil, err
	}
	editor := &query_models.NoteTypeEditor{
		ID:                          id,
		CustomEntityPickerResult:    getStringOpt(opts, "custom_entity_picker_result"),
		CustomEntityPickerResultCSS: getStringOpt(opts, "custom_entity_picker_result_css"),
		Name:                        getStringOpt(opts, "name"),
		Description:                 getStringOpt(opts, "description"),
		CustomHeader:                getStringOpt(opts, "custom_header"),
		CustomHeaderCSS:             getStringOpt(opts, "custom_header_css"),
		CustomSidebar:               getStringOpt(opts, "custom_sidebar"),
		CustomSidebarCSS:            getStringOpt(opts, "custom_sidebar_css"),
		CustomSummary:               getStringOpt(opts, "custom_summary"),
		CustomSummaryCSS:            getStringOpt(opts, "custom_summary_css"),
		CustomAvatar:                getStringOpt(opts, "custom_avatar"),
		CustomAvatarCSS:             getStringOpt(opts, "custom_avatar_css"),
		CustomListHeader:            getStringOpt(opts, "custom_list_header"),
		CustomListHeaderCSS:         getStringOpt(opts, "custom_list_header_css"),
		CustomDetailFooter:          getStringOpt(opts, "custom_detail_footer"),
		CustomDetailFooterCSS:       getStringOpt(opts, "custom_detail_footer_css"),
		CustomListFooter:            getStringOpt(opts, "custom_list_footer"),
		CustomListFooterCSS:         getStringOpt(opts, "custom_list_footer_css"),
		CustomHoverCard:             getStringOpt(opts, "custom_hover_card"),
		CustomHoverCardCSS:          getStringOpt(opts, "custom_hover_card_css"),
		CustomPanelSummary:          getStringOpt(opts, "custom_panel_summary"),
		CustomPanelSummaryCSS:       getStringOpt(opts, "custom_panel_summary_css"),
		CustomDetailBody:            getStringOpt(opts, "custom_detail_body"),
		CustomDetailBodyCSS:         getStringOpt(opts, "custom_detail_body_css"),
		CustomRelatedEntities:       getStringOpt(opts, "custom_related_entities"),
		CustomRelatedEntitiesCSS:    getStringOpt(opts, "custom_related_entities_css"),
		CustomSidebarFooter:         getStringOpt(opts, "custom_sidebar_footer"),
		CustomSidebarFooterCSS:      getStringOpt(opts, "custom_sidebar_footer_css"),
		CustomCardFooter:            getStringOpt(opts, "custom_card_footer"),
		CustomCardFooterCSS:         getStringOpt(opts, "custom_card_footer_css"),
		CustomCalendarEntry:         getStringOpt(opts, "custom_calendar_entry"),
		CustomCalendarEntryCSS:      getStringOpt(opts, "custom_calendar_entry_css"),
		CustomListEmpty:             getStringOpt(opts, "custom_list_empty"),
		CustomListEmptyCSS:          getStringOpt(opts, "custom_list_empty_css"),
		CustomFormGuide:             getStringOpt(opts, "custom_form_guide"),
		CustomFormGuideCSS:          getStringOpt(opts, "custom_form_guide_css"),
		CustomShareHeader:           getStringOpt(opts, "custom_share_header"),
		CustomShareHeaderCSS:        getStringOpt(opts, "custom_share_header_css"),
		CustomShareFooter:           getStringOpt(opts, "custom_share_footer"),
		CustomShareFooterCSS:        getStringOpt(opts, "custom_share_footer_css"),
		CustomDetailTitle:           getStringOpt(opts, "custom_detail_title"),
		CustomDetailTitleCSS:        getStringOpt(opts, "custom_detail_title_css"),
		CustomDetailDescription:     getStringOpt(opts, "custom_detail_description"),
		CustomDetailDescriptionCSS:  getStringOpt(opts, "custom_detail_description_css"),
		CustomCardTitle:             getStringOpt(opts, "custom_card_title"),
		CustomCardTitleCSS:          getStringOpt(opts, "custom_card_title_css"),
		CustomCardDescription:       getStringOpt(opts, "custom_card_description"),
		CustomCardDescriptionCSS:    getStringOpt(opts, "custom_card_description_css"),
		ApplyTemplatesToShares:      getBoolOpt(opts, "apply_templates_to_shares"),
		CustomMRQLResult:            getStringOpt(opts, "custom_mrql_result"),
		CustomMRQLResultCSS:         getStringOpt(opts, "custom_mrql_result_css"),
		CustomCSS:                   getStringOpt(opts, "custom_css"),
		MetaSchema:                  getStringOpt(opts, "meta_schema"),
		SectionConfig:               getStringOpt(opts, "section_config"),
	}
	nt, err := a.ctx.CreateOrUpdateNoteType(editor)
	if err != nil {
		return nil, err
	}
	return noteTypeToMap(nt), nil
}

func (a *pluginDBAdapter) DeleteNoteType(id uint) error {
	if err := a.ctx.requireWriteRole("delete note type"); err != nil {
		return err
	}
	return a.ctx.DeleteNoteType(id)
}

func (a *pluginDBAdapter) PatchNoteType(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch note type"); err != nil {
		return nil, err
	}
	nt, err := a.ctx.GetNoteType(id)
	if err != nil {
		return nil, err
	}
	editor := &query_models.NoteTypeEditor{
		ID:                          id,
		Name:                        patchString(opts, "name", nt.Name),
		Description:                 patchString(opts, "description", nt.Description),
		CustomHeader:                patchString(opts, "custom_header", nt.CustomHeader),
		CustomHeaderCSS:             patchString(opts, "custom_header_css", nt.CustomHeaderCSS),
		CustomSidebar:               patchString(opts, "custom_sidebar", nt.CustomSidebar),
		CustomSidebarCSS:            patchString(opts, "custom_sidebar_css", nt.CustomSidebarCSS),
		CustomSummary:               patchString(opts, "custom_summary", nt.CustomSummary),
		CustomSummaryCSS:            patchString(opts, "custom_summary_css", nt.CustomSummaryCSS),
		CustomAvatar:                patchString(opts, "custom_avatar", nt.CustomAvatar),
		CustomAvatarCSS:             patchString(opts, "custom_avatar_css", nt.CustomAvatarCSS),
		CustomListHeader:            patchString(opts, "custom_list_header", nt.CustomListHeader),
		CustomListHeaderCSS:         patchString(opts, "custom_list_header_css", nt.CustomListHeaderCSS),
		CustomDetailFooter:          patchString(opts, "custom_detail_footer", nt.CustomDetailFooter),
		CustomDetailFooterCSS:       patchString(opts, "custom_detail_footer_css", nt.CustomDetailFooterCSS),
		CustomListFooter:            patchString(opts, "custom_list_footer", nt.CustomListFooter),
		CustomListFooterCSS:         patchString(opts, "custom_list_footer_css", nt.CustomListFooterCSS),
		CustomHoverCard:             patchString(opts, "custom_hover_card", nt.CustomHoverCard),
		CustomHoverCardCSS:          patchString(opts, "custom_hover_card_css", nt.CustomHoverCardCSS),
		CustomPanelSummary:          patchString(opts, "custom_panel_summary", nt.CustomPanelSummary),
		CustomPanelSummaryCSS:       patchString(opts, "custom_panel_summary_css", nt.CustomPanelSummaryCSS),
		CustomDetailBody:            patchString(opts, "custom_detail_body", nt.CustomDetailBody),
		CustomDetailBodyCSS:         patchString(opts, "custom_detail_body_css", nt.CustomDetailBodyCSS),
		CustomRelatedEntities:       patchString(opts, "custom_related_entities", nt.CustomRelatedEntities),
		CustomRelatedEntitiesCSS:    patchString(opts, "custom_related_entities_css", nt.CustomRelatedEntitiesCSS),
		CustomSidebarFooter:         patchString(opts, "custom_sidebar_footer", nt.CustomSidebarFooter),
		CustomSidebarFooterCSS:      patchString(opts, "custom_sidebar_footer_css", nt.CustomSidebarFooterCSS),
		CustomCardFooter:            patchString(opts, "custom_card_footer", nt.CustomCardFooter),
		CustomCardFooterCSS:         patchString(opts, "custom_card_footer_css", nt.CustomCardFooterCSS),
		CustomCalendarEntry:         patchString(opts, "custom_calendar_entry", nt.CustomCalendarEntry),
		CustomCalendarEntryCSS:      patchString(opts, "custom_calendar_entry_css", nt.CustomCalendarEntryCSS),
		CustomListEmpty:             patchString(opts, "custom_list_empty", nt.CustomListEmpty),
		CustomListEmptyCSS:          patchString(opts, "custom_list_empty_css", nt.CustomListEmptyCSS),
		CustomFormGuide:             patchString(opts, "custom_form_guide", nt.CustomFormGuide),
		CustomFormGuideCSS:          patchString(opts, "custom_form_guide_css", nt.CustomFormGuideCSS),
		CustomShareHeader:           patchString(opts, "custom_share_header", nt.CustomShareHeader),
		CustomShareHeaderCSS:        patchString(opts, "custom_share_header_css", nt.CustomShareHeaderCSS),
		CustomShareFooter:           patchString(opts, "custom_share_footer", nt.CustomShareFooter),
		CustomShareFooterCSS:        patchString(opts, "custom_share_footer_css", nt.CustomShareFooterCSS),
		CustomDetailTitle:           patchString(opts, "custom_detail_title", nt.CustomDetailTitle),
		CustomDetailTitleCSS:        patchString(opts, "custom_detail_title_css", nt.CustomDetailTitleCSS),
		CustomDetailDescription:     patchString(opts, "custom_detail_description", nt.CustomDetailDescription),
		CustomDetailDescriptionCSS:  patchString(opts, "custom_detail_description_css", nt.CustomDetailDescriptionCSS),
		CustomCardTitle:             patchString(opts, "custom_card_title", nt.CustomCardTitle),
		CustomCardTitleCSS:          patchString(opts, "custom_card_title_css", nt.CustomCardTitleCSS),
		CustomCardDescription:       patchString(opts, "custom_card_description", nt.CustomCardDescription),
		CustomCardDescriptionCSS:    patchString(opts, "custom_card_description_css", nt.CustomCardDescriptionCSS),
		ApplyTemplatesToShares:      patchBool(opts, "apply_templates_to_shares", nt.ApplyTemplatesToShares),
		CustomMRQLResult:            patchString(opts, "custom_mrql_result", nt.CustomMRQLResult),
		CustomMRQLResultCSS:         patchString(opts, "custom_mrql_result_css", nt.CustomMRQLResultCSS),
		CustomEntityPickerResult:    patchString(opts, "custom_entity_picker_result", nt.CustomEntityPickerResult),
		CustomEntityPickerResultCSS: patchString(opts, "custom_entity_picker_result_css", nt.CustomEntityPickerResultCSS),
		CustomCSS:                   patchString(opts, "custom_css", nt.CustomCSS),
		MetaSchema:                  patchString(opts, "meta_schema", nt.MetaSchema),
		SectionConfig:               patchString(opts, "section_config", ""),
	}
	result, err := a.ctx.CreateOrUpdateNoteType(editor)
	if err != nil {
		return nil, err
	}
	return noteTypeToMap(result), nil
}

// --- EntityWriter: GroupRelation CRUD ---

func (a *pluginDBAdapter) CreateGroupRelation(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create group relation"); err != nil {
		return nil, err
	}
	fromGroupId := getUintOpt(opts, "from_group_id")
	toGroupId := getUintOpt(opts, "to_group_id")
	relationTypeId := getUintOpt(opts, "relation_type_id")

	if fromGroupId == 0 || toGroupId == 0 || relationTypeId == 0 {
		return nil, fmt.Errorf("from_group_id, to_group_id, and relation_type_id are required")
	}

	name := getStringOpt(opts, "name")
	description := getStringOpt(opts, "description")
	relation, err := a.ctx.AddRelation(fromGroupId, toGroupId, relationTypeId, name, description)
	if err != nil {
		return nil, err
	}

	return groupRelationToMap(relation), nil
}

func (a *pluginDBAdapter) UpdateGroupRelation(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update group relation"); err != nil {
		return nil, err
	}
	query := query_models.GroupRelationshipQuery{
		Id:          getUintOpt(opts, "id"),
		Name:        getStringOpt(opts, "name"),
		Description: getStringOpt(opts, "description"),
	}
	if query.Id == 0 {
		return nil, fmt.Errorf("id is required for updating a group relation")
	}
	relation, err := a.ctx.EditRelation(query)
	if err != nil {
		return nil, err
	}
	return groupRelationToMap(relation), nil
}

func (a *pluginDBAdapter) DeleteGroupRelation(id uint) error {
	if err := a.ctx.requireWriteRole("delete group relation"); err != nil {
		return err
	}
	return a.ctx.DeleteRelationship(id)
}

func (a *pluginDBAdapter) PatchGroupRelation(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch group relation"); err != nil {
		return nil, err
	}
	id := getUintOpt(opts, "id")
	if id == 0 {
		return nil, fmt.Errorf("id is required for patching a group relation")
	}
	rel, err := a.ctx.GetRelation(id)
	if err != nil {
		return nil, err
	}
	query := query_models.GroupRelationshipQuery{
		Id:          id,
		Name:        patchString(opts, "name", rel.Name),
		Description: patchString(opts, "description", rel.Description),
	}
	result, err := a.ctx.EditRelation(query)
	if err != nil {
		return nil, err
	}
	return groupRelationToMap(result), nil
}

// --- EntityWriter: RelationType CRUD ---

func (a *pluginDBAdapter) CreateRelationType(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create relation type"); err != nil {
		return nil, err
	}
	query := &query_models.RelationshipTypeEditorQuery{
		Name:         getStringOpt(opts, "name"),
		Description:  getStringOpt(opts, "description"),
		FromCategory: getUintOpt(opts, "from_category"),
		ToCategory:   getUintOpt(opts, "to_category"),
		ReverseName:  getStringOpt(opts, "reverse_name"),
	}
	rt, err := a.ctx.AddRelationType(query)
	if err != nil {
		return nil, err
	}
	return relationTypeToMap(rt), nil
}

func (a *pluginDBAdapter) UpdateRelationType(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update relation type"); err != nil {
		return nil, err
	}
	query := &query_models.RelationshipTypeEditorQuery{
		Id:           getUintOpt(opts, "id"),
		Name:         getStringOpt(opts, "name"),
		Description:  getStringOpt(opts, "description"),
		FromCategory: getUintOpt(opts, "from_category"),
		ToCategory:   getUintOpt(opts, "to_category"),
	}
	if query.Id == 0 {
		return nil, fmt.Errorf("id is required for updating a relation type")
	}
	rt, err := a.ctx.EditRelationType(query)
	if err != nil {
		return nil, err
	}
	return relationTypeToMap(rt), nil
}

func (a *pluginDBAdapter) DeleteRelationType(id uint) error {
	if err := a.ctx.requireWriteRole("delete relation type"); err != nil {
		return err
	}
	return a.ctx.DeleteRelationshipType(id)
}

func (a *pluginDBAdapter) PatchRelationType(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch relation type"); err != nil {
		return nil, err
	}
	id := getUintOpt(opts, "id")
	if id == 0 {
		return nil, fmt.Errorf("id is required for patching a relation type")
	}
	rt, err := a.ctx.GetRelationType(id)
	if err != nil {
		return nil, err
	}
	query := &query_models.RelationshipTypeEditorQuery{
		Id:           id,
		Name:         patchString(opts, "name", rt.Name),
		Description:  patchString(opts, "description", rt.Description),
		FromCategory: patchUint(opts, "from_category", uintPtrVal(rt.FromCategoryId)),
		ToCategory:   patchUint(opts, "to_category", uintPtrVal(rt.ToCategoryId)),
	}
	result, err := a.ctx.EditRelationType(query)
	if err != nil {
		return nil, err
	}
	return relationTypeToMap(result), nil
}

// --- EntityWriter: Saved MRQL query CRUD ---

func (a *pluginDBAdapter) CreateSavedMRQLQuery(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create saved MRQL query"); err != nil {
		return nil, err
	}
	q, err := a.ctx.CreateSavedMRQLQuery(
		getStringOpt(opts, "name"),
		getStringOpt(opts, "query"),
		getStringOpt(opts, "description"),
	)
	if err != nil {
		return nil, err
	}
	return savedMRQLQueryToMap(q), nil
}

// UpdateSavedMRQLQuery keeps any of name, query and description the caller
// omits, because the application layer needs a non-empty name and query and a
// replace-all variant would make every caller restate them.
func (a *pluginDBAdapter) UpdateSavedMRQLQuery(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update saved MRQL query"); err != nil {
		return nil, err
	}
	current, err := a.ctx.GetSavedMRQLQuery(id)
	if err != nil {
		return nil, err
	}
	q, err := a.ctx.UpdateSavedMRQLQuery(id,
		patchString(opts, "name", current.Name),
		patchString(opts, "query", current.Query),
		patchString(opts, "description", current.Description),
	)
	if err != nil {
		return nil, err
	}
	return savedMRQLQueryToMap(q), nil
}

func (a *pluginDBAdapter) DeleteSavedMRQLQuery(id uint) error {
	if err := a.ctx.requireWriteRole("delete saved MRQL query"); err != nil {
		return err
	}
	return a.ctx.DeleteSavedMRQLQuery(id)
}

// --- EntityWriter: Series ---

func (a *pluginDBAdapter) CreateSeries(opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("create series"); err != nil {
		return nil, err
	}
	series, err := a.ctx.CreateSeries(&query_models.SeriesCreator{
		Name: getStringOpt(opts, "name"),
		Slug: getStringOpt(opts, "slug"),
		Meta: getStringOpt(opts, "meta"),
	})
	if err != nil {
		return nil, err
	}
	return seriesToMap(series), nil
}

func (a *pluginDBAdapter) PatchSeries(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch series"); err != nil {
		return nil, err
	}
	series, err := a.ctx.UpdateSeries(&query_models.SeriesEditor{
		ID:   id,
		Name: getStringOpt(opts, "name"),
		Meta: getStringOpt(opts, "meta"),
	})
	if err != nil {
		return nil, err
	}
	return seriesToMap(series), nil
}

// --- EntityWriter: Resource deletion ---

func (a *pluginDBAdapter) ForkResourceVersion(resourceID, versionID uint) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("fork resource version"); err != nil {
		return nil, err
	}
	resource, err := a.ctx.ForkVersion(resourceID, versionID)
	if err != nil {
		return nil, err
	}
	return resourceToMap(resource), nil
}

func (a *pluginDBAdapter) DeleteResource(id uint) error {
	if err := a.ctx.requireWriteRole("delete resource"); err != nil {
		return err
	}
	return a.ctx.DeleteResource(id)
}

// UpdateResource replaces every field, associations included — an omitted
// `tags` clears the resource's tags. That is the same contract the other
// Update* writers carry, and the reason PatchResource exists beside it.
//
// Exception: EditResource ignores an empty Meta, Width and Height rather than
// writing them (resource_crud_context.go), so those three survive an update
// that omits them, and cannot be cleared through this path either. That is the
// HTTP edit path's behaviour too; it is documented rather than special-cased
// here, because diverging would make the plugin writer and the form writer
// disagree about the same resource.
func (a *pluginDBAdapter) UpdateResource(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("update resource"); err != nil {
		return nil, err
	}
	editor := &query_models.ResourceEditor{
		ID: id,
		ResourceQueryBase: query_models.ResourceQueryBase{
			Name:               getStringOpt(opts, "name"),
			Description:        getStringOpt(opts, "description"),
			Meta:               getStringOpt(opts, "meta"),
			OwnerId:            getUintOpt(opts, "owner_id"),
			Groups:             getUintSliceOpt(opts, "groups"),
			Tags:               getUintSliceOpt(opts, "tags"),
			Notes:              getUintSliceOpt(opts, "notes"),
			Category:           getStringOpt(opts, "category"),
			ContentCategory:    getStringOpt(opts, "content_category"),
			ResourceCategoryId: getUintOpt(opts, "resource_category_id"),
			OriginalName:       getStringOpt(opts, "original_filename"),
			OriginalLocation:   getStringOpt(opts, "original_location"),
			Width:              getUintOpt(opts, "width"),
			Height:             getUintOpt(opts, "height"),
			SeriesId:           getUintOpt(opts, "series_id"),
			SeriesSlug:         getStringOpt(opts, "series_slug"),
		},
	}
	resource, err := a.ctx.EditResource(editor)
	if err != nil {
		return nil, err
	}
	return resourceToMap(resource), nil
}

// pluginPatchResourceAfterRead is a test seam for the gap between the adapter's
// presentation snapshot and EditResource's transaction. Production leaves it
// nil.
var pluginPatchResourceAfterRead func()

// PatchResource changes only the keys present in opts. The preliminary read
// supplies current values to update hooks and association decoding, but field
// presence is carried into EditResource so omitted values are ultimately
// preserved from its post-lock snapshot rather than replayed from this read.
func (a *pluginDBAdapter) PatchResource(id uint, opts map[string]any) (map[string]any, error) {
	if err := a.ctx.requireWriteRole("patch resource"); err != nil {
		return nil, err
	}
	current, err := a.ctx.GetResource(id)
	if err != nil {
		return nil, err
	}
	if pluginPatchResourceAfterRead != nil {
		pluginPatchResourceAfterRead()
	}
	var seriesID uint
	if current.SeriesID != nil {
		seriesID = *current.SeriesID
	}
	seriesSlug := ""
	requestedID := getUintOpt(opts, "series_id")
	requestedSlug := getStringOpt(opts, "series_slug")
	_, seriesIDProvided := opts["series_id"]
	switch {
	case requestedID > 0:
		seriesID = requestedID
	case requestedSlug != "":
		// EditResource resolves a slug only when SeriesId is zero. Clear the
		// preserved current id so a patch can move a resource by slug.
		seriesID = 0
		seriesSlug = requestedSlug
	case seriesIDProvided:
		// Preserve the established patch_resource({series_id=0}) spelling for
		// removing a resource from its series. An omitted field still preserves
		// the current assignment.
		seriesID = 0
	}
	patchFields := make(map[string]bool, len(opts))
	for key := range opts {
		patchFields[key] = true
	}
	editor := &query_models.ResourceEditor{
		ID:          id,
		PatchFields: patchFields,
		ResourceQueryBase: query_models.ResourceQueryBase{
			Name:               patchString(opts, "name", current.Name),
			Description:        patchString(opts, "description", current.Description),
			Meta:               patchString(opts, "meta", string(current.Meta)),
			OwnerId:            patchUint(opts, "owner_id", uintPtrVal(current.OwnerId)),
			Groups:             patchUintSlice(opts, "groups", extractGroupIDs(current.Groups)),
			Tags:               patchUintSlice(opts, "tags", extractTagIDs(current.Tags)),
			Notes:              patchUintSlice(opts, "notes", extractNoteIDs(current.Notes)),
			Category:           patchString(opts, "category", current.Category),
			ContentCategory:    patchString(opts, "content_category", current.ContentCategory),
			ResourceCategoryId: patchUint(opts, "resource_category_id", current.ResourceCategoryId),
			OriginalName:       patchString(opts, "original_filename", current.OriginalName),
			OriginalLocation:   patchString(opts, "original_location", current.OriginalLocation),
			Width:              patchUint(opts, "width", current.Width),
			Height:             patchUint(opts, "height", current.Height),
			SeriesId:           seriesID,
			SeriesSlug:         seriesSlug,
		},
	}
	resource, err := a.ctx.EditResource(editor)
	if err != nil {
		return nil, err
	}
	return resourceToMap(resource), nil
}

// --- EntityWriter: Relationship management ---

func (a *pluginDBAdapter) AddTagsToEntity(entityType string, id uint, tagIds []uint) error {
	if err := a.ctx.requireWriteRole("add tags to entity"); err != nil {
		return err
	}
	if len(tagIds) == 0 {
		return nil
	}
	switch entityType {
	case "group":
		return a.ctx.BulkAddTagsToGroups(&query_models.BulkEditQuery{
			BulkQuery: query_models.BulkQuery{ID: []uint{id}},
			EditedId:  tagIds,
		})
	case "resource":
		return a.ctx.BulkAddTagsToResources(&query_models.BulkEditQuery{
			BulkQuery: query_models.BulkQuery{ID: []uint{id}},
			EditedId:  tagIds,
		})
	case "note":
		return a.ctx.AddTagsToNote(id, tagIds)
	default:
		return fmt.Errorf("unsupported entity type for AddTagsToEntity: %s", entityType)
	}
}

func (a *pluginDBAdapter) RemoveTagsFromEntity(entityType string, id uint, tagIds []uint) error {
	if err := a.ctx.requireWriteRole("remove tags from entity"); err != nil {
		return err
	}
	if len(tagIds) == 0 {
		return nil
	}
	switch entityType {
	case "group":
		return a.ctx.BulkRemoveTagsFromGroups(&query_models.BulkEditQuery{
			BulkQuery: query_models.BulkQuery{ID: []uint{id}},
			EditedId:  tagIds,
		})
	case "resource":
		return a.ctx.BulkRemoveTagsFromResources(&query_models.BulkEditQuery{
			BulkQuery: query_models.BulkQuery{ID: []uint{id}},
			EditedId:  tagIds,
		})
	case "note":
		return a.ctx.RemoveTagsFromNote(id, tagIds)
	default:
		return fmt.Errorf("unsupported entity type for RemoveTagsFromEntity: %s", entityType)
	}
}

func (a *pluginDBAdapter) AddGroupsToEntity(entityType string, id uint, groupIds []uint) error {
	if err := a.ctx.requireWriteRole("add groups to entity"); err != nil {
		return err
	}
	if len(groupIds) == 0 {
		return nil
	}
	switch entityType {
	case "resource":
		return a.ctx.BulkAddGroupsToResources(&query_models.BulkEditQuery{
			BulkQuery: query_models.BulkQuery{ID: []uint{id}},
			EditedId:  groupIds,
		})
	case "note":
		return a.ctx.AddGroupsToNote(id, groupIds)
	default:
		return fmt.Errorf("unsupported entity type for AddGroupsToEntity: %s", entityType)
	}
}

func (a *pluginDBAdapter) RemoveGroupsFromEntity(entityType string, id uint, groupIds []uint) error {
	if err := a.ctx.requireWriteRole("remove groups from entity"); err != nil {
		return err
	}
	if len(groupIds) == 0 {
		return nil
	}
	switch entityType {
	case "resource":
		return a.ctx.RemoveGroupsFromResource(id, groupIds)
	case "note":
		return a.ctx.RemoveGroupsFromNote(id, groupIds)
	default:
		return fmt.Errorf("unsupported entity type for RemoveGroupsFromEntity: %s", entityType)
	}
}

func (a *pluginDBAdapter) AddResourcesToNote(noteId uint, resourceIds []uint) error {
	if err := a.ctx.requireWriteRole("add resources to note"); err != nil {
		return err
	}
	if len(resourceIds) == 0 {
		return nil
	}
	return a.ctx.AddResourcesToNote(noteId, resourceIds)
}

func (a *pluginDBAdapter) RemoveResourcesFromNote(noteId uint, resourceIds []uint) error {
	if err := a.ctx.requireWriteRole("remove resources from note"); err != nil {
		return err
	}
	if len(resourceIds) == 0 {
		return nil
	}
	return a.ctx.RemoveResourcesFromNote(noteId, resourceIds)
}

// applyRemoteHeaders reads the `headers` option both fetching surfaces accept,
// so a plugin writes one shape of options whether it calls
// mah.db.create_resource_from_url or mah.download.submit.
//
// Validated here rather than at the request, for the reason every intake check
// in this tree is: mah.download.submit returns before anything is fetched, so
// a refusal that waited would reach the author as a failed history row instead
// of an error at the call.
func applyRemoteHeaders(creator *query_models.ResourceFromRemoteCreator, options map[string]any) error {
	value, present := options["headers"]
	if !present || value == nil {
		return nil
	}
	raw, ok := value.(map[string]any)
	if !ok {
		// Named but not a table. Ignoring it would report success on a call
		// whose headers never went anywhere, which is the failure this whole
		// feature is a remedy for.
		return fmt.Errorf("the `headers` option must be a table of header name to string value")
	}
	if len(raw) == 0 {
		return nil
	}
	headers := make(map[string]string, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("request header %q must be a string", k)
		}
		headers[k] = s
	}
	if err := hostfetch.ValidateHeaders(headers); err != nil {
		return err
	}
	creator.Headers = headers
	return nil
}

// applyResourceOptions sets common fields from plugin options map.
func applyResourceOptions(base *query_models.ResourceQueryBase, options map[string]any) {
	if name, ok := options["name"].(string); ok {
		base.Name = name
	}
	if desc, ok := options["description"].(string); ok {
		base.Description = desc
	}
	if ownerID, ok := options["owner_id"].(float64); ok && ownerID > 0 {
		base.OwnerId = uint(ownerID)
	}
	if tags, ok := options["tags"].([]any); ok {
		for _, t := range tags {
			if id, ok := t.(float64); ok {
				base.Tags = append(base.Tags, uint(id))
			}
		}
	}
	if groups, ok := options["groups"].([]any); ok {
		for _, g := range groups {
			if id, ok := g.(float64); ok {
				base.Groups = append(base.Groups, uint(id))
			}
		}
	}
	if meta, ok := options["meta"].(string); ok {
		base.Meta = meta
	}
	base.SeriesId = getUintOpt(options, "series_id")
	if base.SeriesId == 0 {
		base.SeriesSlug = getStringOpt(options, "series_slug")
	}
}

// --- mah.media ---
//
// These are on the adapter rather than on a seam of their own so they inherit
// the binding every other plugin db call has: a is the clone BindInvocation
// made, and a.ctx is therefore scoped to the acting principal. A group-limited
// caller cannot probe or cut a resource outside its subtree, and that follows
// from the handle rather than from a check written here.

func (a *pluginDBAdapter) ProbeMedia(reqCtx context.Context, resourceID uint) (map[string]any, error) {
	return a.ctx.ProbeMedia(reqCtx, resourceID)
}

func (a *pluginDBAdapter) FrameDataURI(reqCtx context.Context, resourceID uint, atSeconds float64, maxWidth int) (string, error) {
	return a.ctx.FrameDataURI(reqCtx, resourceID, atSeconds, maxWidth)
}

func (a *pluginDBAdapter) TrimVideoClip(reqCtx context.Context, resourceID uint, start, end, comment string) error {
	return a.ctx.trimVideoGated(reqCtx, resourceID, start, end, comment)
}

func (a *pluginDBAdapter) TrimVideoClipToResource(reqCtx context.Context, resourceID uint, start, end, name string) (map[string]any, error) {
	res, err := a.ctx.TrimVideoToNewResource(reqCtx, resourceID, start, end, name)
	if err != nil {
		return nil, err
	}
	return resourceToMap(res), nil
}

// Compile-time proof the adapter still satisfies the media seam. Without it,
// mediaProcessorFor's type assertion would simply start answering nil and
// mah.media would report "not available" with nothing failing to build.
var _ plugin_system.MediaProcessor = (*pluginDBAdapter)(nil)

func addNoteContext(result map[string]any, note *models.Note) {
	result["note_type_id"] = hookID(note.NoteTypeId)
	result["start_date"], result["end_date"] = "", ""
	if note.StartDate != nil {
		result["start_date"] = note.StartDate.Format(time.RFC3339)
	}
	if note.EndDate != nil {
		result["end_date"] = note.EndDate.Format(time.RFC3339)
	}
	tags := make([]any, 0, len(note.Tags))
	for _, tag := range note.Tags {
		tags = append(tags, map[string]any{"id": float64(tag.ID), "name": tag.Name})
	}
	result["tags"] = tags
}

func pluginBlocks(blocks []*models.NoteBlock) []any {
	result := make([]any, 0, len(blocks))
	for _, block := range blocks {
		result = append(result, pluginBlock(block))
	}
	return result
}

func pluginBlock(block *models.NoteBlock) map[string]any {
	return map[string]any{
		"id":      float64(block.ID),
		"type":    block.Type,
		"content": plugin_system.DecodeJSONForLua(block.Content),
		"state":   plugin_system.DecodeJSONForLua(block.State),
	}
}
