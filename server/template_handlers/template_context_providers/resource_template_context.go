package template_context_providers

import (
	"fmt"
	"github.com/flosch/pongo2/v8"
	"mahresources/application_context"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/mrql"
	"mahresources/server/http_utils"
	"mahresources/server/template_handlers/template_entities"
	"mahresources/server/template_handlers/template_filters"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

func ResourceListContextProvider(context ResourcePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		baseContext := StaticTemplateCtx(request)
		values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
		if err != nil {
			return addErrContext(err, baseContext)
		}

		page := http_utils.GetPageParameter(request)
		basePath := strings.TrimSuffix(strings.TrimSuffix(request.URL.Path, ".body"), ".json")
		simpleMode := strings.HasSuffix(basePath, "/simple")
		defaultPerPage := constants.MaxResultsPerPage
		if simpleMode {
			defaultPerPage = constants.MaxResultsPerPage * 4
		}
		resultsPerPage := getResultsPerPage(request, defaultPerPage)

		offset := (page - 1) * int64(resultsPerPage)
		var query query_models.ResourceSearchQuery
		err = decoder.Decode(&query, values)
		// HTML list pages paginate strictly by resultsPerPage (pageSize); ignore
		// API-only MaxResults so fetch limit, offset, count, and pagination links
		// always agree.
		query.MaxResults = 0
		if err != nil {
			return addErrContext(err, baseContext)
		}
		query_models.FillMetaQueryFromValues(values, &query)

		// Package 5 filter bar: fail closed on a bad MRQL expression — render the
		// list with a banner and zero results, never the unfiltered list (bulk
		// actions act on "everything that matched"; a dropped filter is dangerous).
		mrqlError := ""
		if fe := context.CheckMRQLFilter(mrql.EntityResource, query.MRQL); fe != nil {
			mrqlError = fe.Error()
		}

		var resources []models.Resource
		var resourceCount int64
		var popularTags []application_context.PopularTag
		if mrqlError == "" {
			resources, resourceCount, popularTags, err = loadResourceList(context, &query, int(offset), resultsPerPage, true)
			if mrqlError = mrqlFilterErrorText(err); err != nil && mrqlError == "" {
				return addErrContext(err, baseContext)
			}
		}
		if mrqlError != "" {
			resources = []models.Resource{}
			popularTags = []application_context.PopularTag{}
		}

		// WS6 68/146: an out-of-range ?page= redirects to the last real page
		// instead of rendering blank under a footer that offers pages it has.
		if redirect := outOfRangePageRedirect(request, resourceCount, resultsPerPage, page); redirect != nil {
			return redirect
		}

		pagination, err := template_entities.GeneratePagination(request.URL.String(), resourceCount, resultsPerPage, int(page))

		if err != nil {
			return addErrContext(err, baseContext)
		}

		tags, err := context.GetTagsWithIds(&query.Tags, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		notes, _ := context.GetNotesWithIds(&query.Notes)
		groups, _ := context.GetGroupsWithIds(&query.Groups)

		owner := make([]*models.Group, 0)
		if query.OwnerId != 0 {
			ownerEntity, err := context.GetGroup(query.OwnerId)

			if err == nil {
				owner = []*models.Group{ownerEntity}
			}
		}

		var selectedResourceCategory []*models.ResourceCategory
		// listHeaderCarrier is the single resource category the list is filtered to
		// (or nil). It drives the shared customListHeader.tpl partial, which renders
		// the category's CustomListHeader slot against the category itself.
		var listHeaderCarrier *models.ResourceCategory
		if query.ResourceCategoryId != 0 {
			rc, err := context.GetResourceCategory(query.ResourceCategoryId)
			if err == nil {
				selectedResourceCategory = []*models.ResourceCategory{rc}
				listHeaderCarrier = rc
			}
		}

		isBodyFragment := strings.HasSuffix(request.URL.Path, ".body")
		activeNamePrefixHTML := ""
		if query.NamePrefix != "" && !isBodyFragment {
			activeNamePrefixHTML = template_filters.RenderActiveNamePrefixWithQueryHTML(query.NamePrefix, request.URL.Path, values)
		}

		resIDs := make([]uint, 0, len(resources))
		for i := range resources {
			resIDs = append(resIDs, resources[i].ID)
		}

		return pongo2.Context{
			"listTaxonomyID":    query.ResourceCategoryId,
			"listHeaderCarrier": listHeaderCarrier,
			"pageTitle":         "Resources",
			"resources":         resources,
			"pagination":        pagination,
			// The mass-edit panel's "edit all N results" reads this; the count is
			// already computed on every render, it just was not published before.
			"totalCount":               resourceCount,
			"massEditEntity":           "resource",
			"massEditMetaKeysUrl":      "/v1/resources/meta/keys",
			"mrqlError":                mrqlError,
			"tags":                     tags,
			"popularTags":              popularTags,
			"notes":                    notes,
			"owner":                    owner,
			"groups":                   groups,
			"selectedResourceCategory": selectedResourceCategory,
			"parsedQuery":              query,
			"isBodyFragment":           isBodyFragment,
			"activeNamePrefixHTML":     activeNamePrefixHTML,
			"clearNamePrefixUrl":       clearNamePrefixURL(request.URL.Path, values),
			"simpleMode":               simpleMode,
			"action": template_entities.Entry{
				Name: "Create",
				Url:  "/resource/new",
			},
			"sortMetaSupported": true,
			"sortValues": createSortCols([]SortColumn{
				{Name: "Created", Value: "created_at"},
				{Name: "Name", Value: "name"},
				{Name: "Updated", Value: "updated_at"},
				{Name: "Size", Value: "file_size"},
			}, query.SortBy),
			"displayOptions": getPathExtensionOptions(request.URL, &[]*SelectOption{
				{Title: "Thumbnails", Link: "/resources"},
				{Title: "Details", Link: "/resources/details"},
				{Title: "Simple", Link: "/resources/simple"},
				{Title: "Timeline", Link: "/resources/timeline"},
				{Title: "Calendar", Link: "/resources/calendar"},
			}),
		}.Update(batchConflictContext(context, models.SchemaEntityResource, resIDs)).Update(baseContext)
	}
}

// loadResourceList runs a resource list's queries at the same time: the page of
// resources (when withResources is set), the total count and the popular tags.
// They do not depend on each other, and on a large library the count and the tag
// aggregate each scan the whole table, so run in sequence they add up. Errors
// are reported in that order, and a panic is raised again on the caller's
// goroutine, where the server's recovery can see it.
func loadResourceList(context ResourcePageContext, query *query_models.ResourceSearchQuery, offset, limit int, withResources bool) ([]models.Resource, int64, []application_context.PopularTag, error) {
	var (
		resources   []models.Resource
		count       int64
		popularTags []application_context.PopularTag
		errs        [3]error
		panics      [3]any
		wg          sync.WaitGroup
	)
	run := func(i int, f func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { panics[i] = recover() }()
			errs[i] = f()
		}()
	}

	if withResources {
		run(0, func() (err error) {
			resources, err = context.GetResources(offset, limit, query)
			return err
		})
	}
	run(1, func() (err error) {
		count, err = context.GetResourceCount(query)
		return err
	})
	run(2, func() (err error) {
		popularTags, err = context.GetPopularResourceTags(query)
		return err
	})
	wg.Wait()

	for _, p := range panics {
		if p != nil {
			panic(p)
		}
	}
	for _, err := range errs {
		if err != nil {
			return nil, 0, nil, err
		}
	}
	return resources, count, popularTags, nil
}

// clearNamePrefixURL returns the current list URL with NamePrefix (in any
// casing) and page removed while preserving all other active filters.
func clearNamePrefixURL(requestPath string, values url.Values) string {
	q := url.Values{}
	for key, vals := range values {
		if strings.EqualFold(key, "NamePrefix") || strings.EqualFold(key, "page") {
			continue
		}
		q[key] = vals
	}
	cleanPath := strings.TrimSuffix(strings.TrimSuffix(requestPath, ".body"), ".json")
	out := &url.URL{Path: cleanPath}
	out.RawQuery = q.Encode()
	return out.String()
}

func ResourceCreateContextProvider(context ResourcePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		tplContext := pongo2.Context{
			"pageTitle":      "Create Resource",
			"altFileSystems": context.AltFileSystems(), // BH-023: expose alt-fs keys for Storage select
		}.Update(StaticTemplateCtx(request))

		values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
		if err != nil {
			return addErrContext(err, tplContext)
		}

		var query query_models.EntityIdQuery
		err = decoder.Decode(&query, values)

		if err != nil || query.ID == 0 {
			var resourceTpl query_models.ResourceSearchQuery
			err := decoder.Decode(&resourceTpl, values)

			if err == nil {
				tplContext["resource"] = resourceTpl

				groups, _ := context.GetGroupsWithIds(&resourceTpl.Groups)
				tags, _ := context.GetTagsWithIds(&resourceTpl.Tags, 0)
				notes, _ := context.GetNotesWithIds(&resourceTpl.Notes)

				if resourceTpl.OwnerId != 0 {
					owner, _ := context.GetGroup(resourceTpl.OwnerId)
					tplContext["owner"] = []*models.Group{owner}
				}

				tplContext["groups"] = groups
				tplContext["tags"] = tags
				tplContext["notes"] = notes

				// Pre-select the resource category only if explicitly specified
				initialSchema := ""
				rcId := resourceTpl.ResourceCategoryId
				if rcId != 0 {
					if rc, rcErr := context.GetResourceCategory(rcId); rcErr == nil {
						tplContext["resourceCategories"] = &[]*models.ResourceCategory{rc}
						initialSchema = rc.MetaSchema
					}
				}
				tplContext["initialSchema"] = initialSchema
			} else {
				// Decode failed — no pre-selection for new resources
				tplContext["initialSchema"] = ""
			}
			tplContext["initialMeta"] = resolveSubmittedMeta(values.Get("Meta"), nil)

			return tplContext
		}

		resource, err := context.GetResource(query.ID)

		if err != nil {
			return addErrContext(err, tplContext)
		}

		if resource.OwnerId != nil {
			ownerEntity, err := context.GetGroup(*resource.OwnerId)

			if err == nil {
				tplContext["owner"] = []*models.Group{ownerEntity}
			}
		}

		tplContext["resource"] = resource
		tplContext["pageTitle"] = "Edit Resource"
		tplContext["tags"] = &resource.Tags
		tplContext["groups"] = &resource.Groups
		tplContext["notes"] = &resource.Notes
		tplContext["entitySchemaConflict"] = entityConflictRecord(context, models.SchemaEntityResource, resource.ID)

		initialSchema := ""
		submittedRCID := http_utils.GetUIntQueryParameter(request, "ResourceCategoryId", 0)
		if submittedRCID != 0 {
			if rc, rcErr := context.GetResourceCategory(submittedRCID); rcErr == nil {
				tplContext["resourceCategories"] = &[]*models.ResourceCategory{rc}
				initialSchema = rc.MetaSchema
			}
		} else if resource.ResourceCategoryId != 0 {
			resourceCategory, err := context.GetResourceCategory(resource.ResourceCategoryId)
			if err == nil {
				tplContext["resourceCategories"] = &[]*models.ResourceCategory{resourceCategory}
				initialSchema = resourceCategory.MetaSchema
			}
		}
		tplContext["initialSchema"] = initialSchema
		tplContext["initialMeta"] = resolveSubmittedMeta(values.Get("Meta"), resource.Meta)

		if resource.SeriesID != nil && resource.Series != nil {
			tplContext["series"] = []*models.Series{resource.Series}
		}

		return tplContext
	}
}

func ResourceTimelineContextProvider(context ResourcePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		baseContext := StaticTemplateCtx(request)
		values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
		if err != nil {
			return addErrContext(err, baseContext)
		}

		var query query_models.ResourceSearchQuery
		err = decoder.Decode(&query, values)
		query.MaxResults = 0
		if err != nil {
			return addErrContext(err, baseContext)
		}
		query_models.FillMetaQueryFromValues(values, &query)

		tags, err := context.GetTagsWithIds(&query.Tags, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		notes, _ := context.GetNotesWithIds(&query.Notes)
		groups, _ := context.GetGroupsWithIds(&query.Groups)

		owner := make([]*models.Group, 0)
		if query.OwnerId != 0 {
			ownerEntity, err := context.GetGroup(query.OwnerId)

			if err == nil {
				owner = []*models.Group{ownerEntity}
			}
		}

		var selectedResourceCategory []*models.ResourceCategory
		var listHeaderCarrier *models.ResourceCategory
		if query.ResourceCategoryId != 0 {
			rc, err := context.GetResourceCategory(query.ResourceCategoryId)
			if err == nil {
				selectedResourceCategory = []*models.ResourceCategory{rc}
				listHeaderCarrier = rc
			}
		}

		mrqlError := ""
		if fe := context.CheckMRQLFilter(mrql.EntityResource, query.MRQL); fe != nil {
			mrqlError = fe.Error()
		}

		var resourceCount int64
		var popularTags []application_context.PopularTag
		if mrqlError == "" {
			_, resourceCount, popularTags, err = loadResourceList(context, &query, 0, 0, false)
			if mrqlError = mrqlFilterErrorText(err); err != nil && mrqlError == "" {
				return addErrContext(err, baseContext)
			}
		}
		if mrqlError != "" {
			popularTags = []application_context.PopularTag{}
		}

		isBodyFragment := strings.HasSuffix(request.URL.Path, ".body")
		activeNamePrefixHTML := ""
		if query.NamePrefix != "" && !isBodyFragment {
			activeNamePrefixHTML = template_filters.RenderActiveNamePrefixWithQueryHTML(query.NamePrefix, request.URL.Path, values)
		}

		return pongo2.Context{
			"pageTitle":                "Resources - Timeline",
			"totalCount":               resourceCount,
			"massEditEntity":           "resource",
			"massEditMetaKeysUrl":      "/v1/resources/meta/keys",
			"mrqlError":                mrqlError,
			"tags":                     tags,
			"popularTags":              popularTags,
			"notes":                    notes,
			"owner":                    owner,
			"groups":                   groups,
			"selectedResourceCategory": selectedResourceCategory,
			"listHeaderCarrier":        listHeaderCarrier,
			"parsedQuery":              query,
			"isBodyFragment":           isBodyFragment,
			"activeNamePrefixHTML":     activeNamePrefixHTML,
			"clearNamePrefixUrl":       clearNamePrefixURL(request.URL.Path, values),
			"action": template_entities.Entry{
				Name: "Create",
				Url:  "/resource/new",
			},
			"sortMetaSupported": true,
			"sortValues": createSortCols([]SortColumn{
				{Name: "Created", Value: "created_at"},
				{Name: "Name", Value: "name"},
				{Name: "Updated", Value: "updated_at"},
				{Name: "Size", Value: "file_size"},
			}, query.SortBy),
			"displayOptions": getPathExtensionOptions(request.URL, &[]*SelectOption{
				{Title: "Thumbnails", Link: "/resources"},
				{Title: "Details", Link: "/resources/details"},
				{Title: "Simple", Link: "/resources/simple"},
				{Title: "Timeline", Link: "/resources/timeline"},
				{Title: "Calendar", Link: "/resources/calendar"},
			}),
		}.Update(baseContext)
	}
}

func ResourceContextProvider(context ResourcePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.EntityIdQuery

		baseContext := StaticTemplateCtx(request)

		values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
		if err != nil {
			return addErrContext(err, baseContext)
		}

		if err := decoder.Decode(&query, values); err != nil {
			return addErrContext(err, baseContext)
		}

		similarResources, err := context.GetSimilarResources(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		resource, err := context.GetResource(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		versions, _ := context.GetVersions(resource.ID)

		var seriesSiblings []*models.Resource
		if resource.SeriesID != nil {
			seriesSiblings, _ = context.GetSeriesSiblings(resource.ID, *resource.SeriesID)
		}

		result := pongo2.Context{
			"pageTitle":        "Resource: " + resource.Name,
			"prefix":           "Resource",
			"resource":         resource,
			"versions":         versions,
			"seriesSiblings":   seriesSiblings,
			"similarResources": similarResources,
			"action": template_entities.Entry{
				Name: "Edit",
				Url:  "/resource/edit?id=" + strconv.Itoa(int(query.ID)),
			},
			"secondaryAction": template_entities.Entry{
				Name: "Compare",
				Url:  "/resource/compare?r1=" + strconv.Itoa(int(query.ID)),
			},
			"deleteAction": template_entities.Entry{
				Name: "Delete",
				Url:  "/v1/resource/delete",
				ID:   resource.ID,
			},
			"isImage":              resource.IsImage(),
			"isRasterImage":        resource.IsRasterImage(),
			"isVideo":              resource.IsVideo(),
			"videoDuration":        0.0,
			"mainEntity":           resource,
			"mainEntityType":       "resource",
			"entitySchemaConflict": entityConflictRecord(context, models.SchemaEntityResource, resource.ID),
		}

		var sectionConfig models.ResourceSectionConfig
		if resource.ResourceCategory != nil {
			sectionConfig = models.ResolveResourceSectionConfig(&resource.ResourceCategory.SectionConfig)
		} else {
			sectionConfig = models.ResolveResourceSectionConfig(nil)
		}
		result["sc"] = sectionConfig
		// The version panel compares three or more only when all are images, by
		// the compare page's own test (versionCompareSelection.js).
		result["imageVersionNumbers"] = imageVersionNumbers(versions)

		// Probe video duration for the trim slider (best-effort, errors logged but not fatal)
		if resource.IsVideo() {
			if dur, err := context.ProbeVideoDuration(resource.ID); err == nil {
				result["videoDuration"] = dur
			}
		}

		if resource.OwnerId != nil && sectionConfig.Breadcrumb {
			parents, err := context.FindParentsOfGroup(*resource.OwnerId)

			if err != nil {
				return addErrContext(err, baseContext)
			}

			breadcrumbEls := make([]template_entities.Entry, len(parents)+1)

			for i, m := range parents {
				breadcrumbEls[i] = template_entities.Entry{
					Name: m.Name,
					ID:   m.ID,
					Url:  fmt.Sprintf("/group?id=%v", m.ID),
				}
			}

			breadcrumbEls[len(parents)] = template_entities.Entry{
				Name: resource.Name,
				ID:   resource.ID,
				Url:  fmt.Sprintf("/resource?id=%v", resource.ID),
			}

			result["breadcrumb"] = pongo2.Context{
				"HomeName": "Groups",
				"HomeUrl":  "/groups",
				"Entries":  breadcrumbEls,
			}
		}

		return result.Update(baseContext)
	}
}
