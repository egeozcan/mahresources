package template_context_providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/flosch/pongo2/v8"
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/mrql"
	"mahresources/server/http_utils"
	"mahresources/server/template_handlers/template_entities"
	"net/http"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// loadGroupList reads the rows of a list page, their count and their tags. An
// error in one of them returns none.
func loadGroupList(context GroupPageContext, query *query_models.GroupQuery, offset, limit int, withGroups bool) (groups []models.Group, count int64, tags []application_context.PopularTag, err error) {
	if withGroups {
		if groups, err = context.GetGroups(offset, limit, query); err != nil {
			return nil, 0, nil, err
		}
	}
	if count, err = context.GetGroupsCount(query); err != nil {
		return nil, 0, nil, err
	}
	if tags, err = context.GetPopularGroupTags(query); err != nil {
		return nil, 0, nil, err
	}
	return groups, count, tags, nil
}

func GroupsListContextProvider(context GroupPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		page := http_utils.GetPageParameter(request)
		resultsPerPage := getResultsPerPage(request, constants.MaxResultsPerPage)
		offset := (page - 1) * int64(resultsPerPage)
		var query query_models.GroupQuery
		err := decoder.Decode(&query, request.URL.Query())
		query_models.FillMetaQueryFromRequest(request, &query)
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// Package 5 filter bar: fail closed on a bad MRQL expression.
		mrqlError := ""
		if fe := context.CheckMRQLFilter(mrql.EntityGroup, query.MRQL); fe != nil {
			mrqlError = fe.Error()
		}

		var groups []models.Group
		var groupsCount int64
		var popularTags []application_context.PopularTag
		if mrqlError == "" {
			groups, groupsCount, popularTags, err = loadGroupList(context, &query, int(offset), resultsPerPage, true)
			if mrqlError = mrqlFilterErrorText(err); err != nil && mrqlError == "" {
				return addErrContext(err, baseContext)
			}
		}
		if mrqlError != "" {
			groups = []models.Group{}
			popularTags = []application_context.PopularTag{}
		}

		// WS6 68/146: an out-of-range ?page= redirects to the last real page
		// instead of rendering blank under a footer that offers pages it has.
		if redirect := outOfRangePageRedirect(request, groupsCount, resultsPerPage, page); redirect != nil {
			return redirect
		}

		pagination, err := template_entities.GeneratePagination(request.URL.String(), groupsCount, resultsPerPage, int(page))

		if err != nil {
			return addErrContext(err, baseContext)
		}

		tags, err := context.GetTagsWithIds(&query.Tags, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		notes, err := context.GetNotesWithIds(&query.Notes)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		resources, err := context.GetResourcesWithIds(&query.Resources)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		categories, err := context.GetCategoriesWithIds(&query.Categories, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		groupsSelection, err := context.GetGroupsWithIds(&query.Groups)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		owners, err := context.GetGroupsWithIds(&[]uint{query.OwnerId})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// listHeaderCarrier is the single category the list is filtered to (or nil).
		// It drives the shared customListHeader.tpl partial, which renders the
		// category's CustomListHeader slot against the category itself. Groups filter
		// on the multi-value Categories slice, so "single" means exactly one.
		var listHeaderCarrier *models.Category
		if id := query_models.SingleTaxonomy(query.CategoryId, query.Categories); id != 0 {
			selected, err := context.GetCategoriesWithIds(&[]uint{id}, 0)
			if err == nil && len(selected) == 1 {
				listHeaderCarrier = &selected[0]
			}
		}

		groupIDs := make([]uint, 0, len(groups))
		for i := range groups {
			groupIDs = append(groupIDs, groups[i].ID)
		}

		return pongo2.Context{
			"pageTitle":         "Groups",
			"groups":            groups,
			"owners":            owners,
			"groupsSelection":   groupsSelection,
			"categories":        categories,
			"listTaxonomyID":    query_models.SingleTaxonomy(query.CategoryId, query.Categories),
			"listHeaderCarrier": listHeaderCarrier,
			"pagination":        pagination,
			// The mass-edit panel's "edit all N results" reads this.
			"totalCount":          groupsCount,
			"massEditEntity":      "group",
			"massEditMetaKeysUrl": "/v1/groups/meta/keys",
			"mrqlError":           mrqlError,
			"tags":                tags,
			"popularTags":         popularTags,
			"notes":               notes,
			"resources":           resources,
			"parsedQuery":         query,
			"action": template_entities.Entry{
				Name: "Add",
				Url:  "/group/new",
			},
			"sortMetaSupported": true,
			"sortValues": createSortCols([]SortColumn{
				{Name: "Created", Value: "created_at"},
				{Name: "Name", Value: "name"},
				{Name: "Updated", Value: "updated_at"},
			}, query.SortBy),
			"displayOptions": getPathExtensionOptions(request.URL, &[]*SelectOption{
				{Title: "List", Link: "/groups"},
				{Title: "Text", Link: "/groups/text"},
				{Title: "Tree", Link: "/group/tree"},
				{Title: "Timeline", Link: "/groups/timeline"},
				{Title: "Calendar", Link: "/groups/calendar"},
			}),
		}.Update(batchConflictContext(context, models.SchemaEntityGroup, groupIDs)).Update(baseContext)
	}
}

func GroupTimelineContextProvider(context GroupPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.GroupQuery
		err := decoder.Decode(&query, request.URL.Query())
		query_models.FillMetaQueryFromRequest(request, &query)
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		tags, err := context.GetTagsWithIds(&query.Tags, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		notes, err := context.GetNotesWithIds(&query.Notes)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		resources, err := context.GetResourcesWithIds(&query.Resources)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		categories, err := context.GetCategoriesWithIds(&query.Categories, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		groupsSelection, err := context.GetGroupsWithIds(&query.Groups)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		owners, err := context.GetGroupsWithIds(&[]uint{query.OwnerId})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		mrqlError := ""
		if fe := context.CheckMRQLFilter(mrql.EntityGroup, query.MRQL); fe != nil {
			mrqlError = fe.Error()
		}

		var groupsCount int64
		var popularTags []application_context.PopularTag
		if mrqlError == "" {
			_, groupsCount, popularTags, err = loadGroupList(context, &query, 0, 0, false)
			if mrqlError = mrqlFilterErrorText(err); err != nil && mrqlError == "" {
				return addErrContext(err, baseContext)
			}
		}
		if mrqlError != "" {
			popularTags = []application_context.PopularTag{}
		}

		var listHeaderCarrier *models.Category
		if id := query_models.SingleTaxonomy(query.CategoryId, query.Categories); id != 0 {
			selected, err := context.GetCategoriesWithIds(&[]uint{id}, 0)
			if err == nil && len(selected) == 1 {
				listHeaderCarrier = &selected[0]
			}
		}

		return pongo2.Context{
			"pageTitle":           "Groups - Timeline",
			"totalCount":          groupsCount,
			"massEditEntity":      "group",
			"massEditMetaKeysUrl": "/v1/groups/meta/keys",
			"owners":              owners,
			"groupsSelection":     groupsSelection,
			"categories":          categories,
			"listHeaderCarrier":   listHeaderCarrier,
			"mrqlError":           mrqlError,
			"tags":                tags,
			"popularTags":         popularTags,
			"notes":               notes,
			"resources":           resources,
			"parsedQuery":         query,
			"action": template_entities.Entry{
				Name: "Add",
				Url:  "/group/new",
			},
			"sortMetaSupported": true,
			"sortValues": createSortCols([]SortColumn{
				{Name: "Created", Value: "created_at"},
				{Name: "Name", Value: "name"},
				{Name: "Updated", Value: "updated_at"},
			}, query.SortBy),
			"displayOptions": getPathExtensionOptions(request.URL, &[]*SelectOption{
				{Title: "List", Link: "/groups"},
				{Title: "Text", Link: "/groups/text"},
				{Title: "Tree", Link: "/group/tree"},
				{Title: "Timeline", Link: "/groups/timeline"},
				{Title: "Calendar", Link: "/groups/calendar"},
			}),
		}.Update(baseContext)
	}
}

func GroupCreateContextProvider(context GroupPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		tplContext := pongo2.Context{
			"pageTitle": "Create Group",
		}.Update(StaticTemplateCtx(request))

		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())

		if err != nil || query.ID == 0 {
			var groupQuery query_models.GroupQuery
			err := decoder.Decode(&groupQuery, request.URL.Query())
			query_models.FillMetaQueryFromRequest(request, &groupQuery)

			initialSchema := ""
			if err == nil {
				tplContext["group"] = groupQuery

				tags, _ := context.GetTagsWithIds(&groupQuery.Tags, 0)
				groups, _ := context.GetGroupsWithIds(&groupQuery.Groups)

				if groupQuery.CategoryId != 0 {
					category, _ := context.GetCategoriesWithIds(&[]uint{groupQuery.CategoryId}, 0)
					tplContext["category"] = category
					if len(category) > 0 {
						initialSchema = category[0].MetaSchema
					}
				}

				if groupQuery.OwnerId != 0 {
					owner, _ := context.GetGroup(groupQuery.OwnerId)
					tplContext["owner"] = []*models.Group{owner}
				}

				tplContext["tags"] = tags
				tplContext["groups"] = groups
			}
			tplContext["initialSchema"] = initialSchema
			tplContext["initialMeta"] = resolveSubmittedMeta(request.URL.Query().Get("Meta"), nil)

			return tplContext
		}

		group, err := context.GetGroup(query.ID)

		if err != nil {
			return addErrContext(err, tplContext)
		}

		relatedIDs, err := context.RelatedGroupIDs(group.ID)
		if err != nil {
			return addErrContext(err, tplContext)
		}
		related, err := context.GetGroupsWithIds(&relatedIDs)
		if err != nil {
			return addErrContext(err, tplContext)
		}

		tplContext["group"] = group
		tplContext["pageTitle"] = "Edit Group"
		tplContext["tags"] = &group.Tags
		tplContext["groups"] = related
		tplContext["entitySchemaConflict"] = entityConflictRecord(context, models.SchemaEntityGroup, group.ID)

		initialSchema := ""
		if submittedCatID := http_utils.GetUIntQueryParameter(request, "categoryId", 0); submittedCatID != 0 {
			if cats, cErr := context.GetCategoriesWithIds(&[]uint{submittedCatID}, 0); cErr == nil && len(cats) > 0 {
				catCopy := cats[0]
				tplContext["category"] = []*models.Category{&catCopy}
				initialSchema = catCopy.MetaSchema
			}
		} else if group.CategoryId != nil && group.Category != nil {
			tplContext["category"] = []*models.Category{group.Category}
			initialSchema = group.Category.MetaSchema
		}
		tplContext["initialSchema"] = initialSchema
		tplContext["initialMeta"] = resolveSubmittedMeta(request.URL.Query().Get("Meta"), group.Meta)

		if group.OwnerId != nil {
			ownerEntity, err := context.GetGroup(*group.OwnerId)
			if err == nil {
				tplContext["owner"] = []*models.Group{ownerEntity}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return addErrContext(err, tplContext)
			} else if auth.PrincipalFromContext(request.Context()).IsGroupLimited() {
				// The owner is outside the caller's subtree (a group-limited
				// account editing its scope group). An empty picker would post
				// ownerId= and ask to detach the group (#104), so the form
				// leaves the field out and the save keeps the owner.
				// An unscoped caller keeps the (empty) picker: a dangling
				// owner_id is theirs to clear or replace.
				tplContext["ownerHidden"] = true
			}
		}

		// A group-limited account's own scope root reads as owner-less (#158):
		// its parent is outside the subtree. Leave the field out here too, so
		// a save keeps the stored parent instead of posting ownerId= (#104).
		if p := auth.PrincipalFromContext(request.Context()); group.OwnerId == nil && p.IsGroupLimited() &&
			p.ScopeGroupID != nil && *p.ScopeGroupID == group.ID {
			tplContext["ownerHidden"] = true
		}

		return tplContext
	}
}

func GroupContextProvider(context GroupPageContext) func(request *http.Request) pongo2.Context {
	return groupContextProviderImpl(context)
}

func groupContextProviderImpl(context contracts.GroupReader) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		group, err := context.GetGroup(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		parents, err := context.FindParentsOfGroup(group.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		breadcrumbEls := make([]template_entities.Entry, len(parents))

		for i, m := range parents {
			breadcrumbEls[i] = template_entities.Entry{
				Name: m.Name,
				ID:   m.ID,
				Url:  fmt.Sprintf("/group?id=%v", m.ID),
			}
		}

		var prefix string
		displayType := "Group"

		if group.Category != nil {
			prefix = group.Category.Name
			displayType = group.Category.Name
		} else {
			prefix = "Uncategorized"
		}

		var sectionConfig models.GroupSectionConfig
		if group.Category != nil {
			sectionConfig = models.ResolveGroupSectionConfig(&group.Category.SectionConfig)
		} else {
			sectionConfig = models.ResolveGroupSectionConfig(nil)
		}

		// Load built-in group statistics only when the Statistics section is
		// enabled and not overridden by CustomStatistics. When CustomStatistics
		// (or another slot) uses [stats], the per-page GroupStatsLoader computes
		// and caches it lazily on demand. When loaded here, pageRenderReqCtx
		// pre-seeds the loader cache with result["groupStats"] so any [stats]
		// shortcodes on the same page reuse it with zero extra SQL queries.
		var groupStats *contracts.GroupStatistics
		customStatsSet := group.Category != nil && strings.TrimSpace(group.Category.CustomStatistics) != ""
		if sectionConfig.Statistics.State != string(models.CollapsibleOff) && !customStatsSet {
			if statsReader, ok := context.(contracts.GroupStatsReader); ok {
				groupStats, err = statsReader.GetGroupStatistics(request.Context(), group.ID)
				if err != nil {
					return addErrContext(err, baseContext)
				}
			}
		}

		result := pongo2.Context{
			"pageTitle": displayType + ": " + group.GetName(),
			"prefix":    prefix,
			"group":     group,
			"sc":        sectionConfig,
			"action": template_entities.Entry{
				Name: "Edit",
				Url:  "/group/edit?id=" + strconv.Itoa(int(query.ID)),
			},
			"deleteAction": template_entities.Entry{
				Name: "Delete",
				Url:  fmt.Sprintf("/v1/group/delete?Id=%v", group.ID),
			},
			"mainEntity":     group,
			"mainEntityType": "group",
		}
		if groupStats != nil {
			result["groupStats"] = groupStats
		}

		if sectionConfig.Breadcrumb {
			result["breadcrumb"] = pongo2.Context{
				"HomeName": "Groups",
				"HomeUrl":  "/groups",
				"Entries":  breadcrumbEls,
			}
		}

		if sr, ok := context.(contracts.SchemaConflictReader); ok {
			result["entitySchemaConflict"] = entityConflictRecord(sr, models.SchemaEntityGroup, group.ID)
		}

		return result.Update(baseContext)
	}
}

const (
	// defaultTreeDepth is how many levels /group/tree renders when no specific
	// descendant was requested.
	defaultTreeDepth = 3
	// treeRootListLimit bounds the "select a root group" picker. It is also the
	// hard ceiling inside GetGroupTreeRoots, which clamps anything above 100
	// back down to 50 — raising this alone will not widen the list.
	treeRootListLimit = 50
)

func GroupTreeContextProvider(context GroupPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		baseContext := StaticTemplateCtx(request)

		rootID := http_utils.GetUIntQueryParameter(request, "root", 0)
		containingID := http_utils.GetUIntQueryParameter(request, "containing", 0)

		tplContext := pongo2.Context{
			"pageTitle": "Group Tree",
		}

		// If containing= is set, find the root ancestor and build a highlighted path
		var highlightedPath []uint
		if containingID > 0 {
			parents, err := context.FindParentsOfGroup(containingID)
			if err != nil {
				return addErrContext(err, baseContext).Update(tplContext)
			}

			if len(parents) > 0 {
				// parents is ordered [root, ..., parent, self]
				rootID = parents[0].ID
				highlightedPath = make([]uint, len(parents))
				for i, p := range parents {
					highlightedPath[i] = p.ID
				}
			}
		}

		// No root specified: show list of root groups. Ask for one more than we
		// display so the page can say the list is cut off instead of silently
		// omitting every root that sorts after the limit.
		if rootID == 0 {
			roots, err := context.GetGroupTreeRoots(treeRootListLimit + 1)
			if err != nil {
				return addErrContext(err, baseContext).Update(tplContext)
			}

			truncated := len(roots) > treeRootListLimit
			if truncated {
				roots = roots[:treeRootListLimit]
			}

			tplContext["roots"] = roots
			tplContext["rootsTruncated"] = truncated
			tplContext["rootsLimit"] = treeRootListLimit
			return tplContext.Update(baseContext)
		}

		// Fetch the initial tree. Three levels is the default slice, but when
		// "Show in Tree" asks for a specific descendant the fetch has to reach
		// it: highlightedPath is [root … target], and rendering a fixed 3-level
		// slice meant a target below that never appeared on the page while the
		// sidebar still claimed the teal nodes showed the path to it.
		depth := defaultTreeDepth
		if needed := len(highlightedPath); needed > depth {
			depth = needed
		}
		treeRows, err := context.GetGroupTreeDown(rootID, depth, 50)
		if err != nil {
			return addErrContext(err, baseContext).Update(tplContext)
		}

		treeRowsJSON, err := json.Marshal(treeRows)
		if err != nil {
			return addErrContext(err, baseContext).Update(tplContext)
		}

		highlightedPathJSON, err := json.Marshal(highlightedPath)
		if err != nil {
			return addErrContext(err, baseContext).Update(tplContext)
		}

		// Get root group name for the page title
		rootGroup, err := context.GetGroup(rootID)
		if err != nil {
			return addErrContext(err, baseContext).Update(tplContext)
		}

		tplContext["pageTitle"] = "Tree: " + rootGroup.GetName()
		tplContext["rootId"] = rootID
		tplContext["containingId"] = containingID
		tplContext["treeRowsJSON"] = string(treeRowsJSON)
		tplContext["highlightedPathJSON"] = string(highlightedPathJSON)
		tplContext["rootGroup"] = rootGroup
		tplContext["breadcrumb"] = pongo2.Context{
			"HomeName": "Groups",
			"HomeUrl":  "/groups",
			"Entries": []template_entities.Entry{
				{Name: rootGroup.GetName(), ID: rootGroup.ID, Url: fmt.Sprintf("/group?id=%v", rootGroup.ID)},
			},
		}

		return tplContext.Update(baseContext)
	}
}
