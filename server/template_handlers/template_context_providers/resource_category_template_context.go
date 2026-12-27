package template_context_providers

import (
	"github.com/flosch/pongo2/v8"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"mahresources/server/template_handlers/template_entities"
	"net/http"
	"strconv"
)

func ResourceCategoryListContextProvider(context ResourceCategoryPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage
		var query query_models.ResourceCategoryQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		resourceCategories, err := context.GetResourceCategories(int(offset), constants.MaxResultsPerPage, &query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		resourceCategoriesCount, err := context.GetResourceCategoriesCount(&query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// WS6 68/146: an out-of-range ?page= redirects to the last real page
		// instead of rendering blank under a footer that offers pages it has.
		if redirect := outOfRangePageRedirect(request, resourceCategoriesCount, constants.MaxResultsPerPage, page); redirect != nil {
			return redirect
		}

		pagination, err := template_entities.GeneratePagination(request.URL.String(), resourceCategoriesCount, constants.MaxResultsPerPage, int(page))

		if err != nil {
			return addErrContext(err, baseContext)
		}

		return pongo2.Context{
			"pageTitle":          "Resource Categories",
			"resourceCategories": resourceCategories,
			"pagination":         pagination,
			"action": template_entities.Entry{
				Name: "Add",
				Url:  "/resourceCategory/new",
			},
		}.Update(baseContext)
	}
}

func ResourceCategoryCreateContextProvider(context ResourceCategoryPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		tplContext := pongo2.Context{
			"pageTitle": "Create Resource Category",
		}.Update(StaticTemplateCtx(request))

		var query query_models.EntityIdQuery
		if err := decoder.Decode(&query, request.URL.Query()); err != nil {
			return addErrContext(err, tplContext)
		}

		if query.ID == 0 {
			return tplContext
		}

		resourceCategory, err := context.GetResourceCategory(query.ID)

		if err != nil {
			return addErrContext(err, tplContext)
		}

		tplContext["pageTitle"] = "Edit Resource Category"
		tplContext["resourceCategory"] = resourceCategory
		tplContext.Update(carrierConflictContext(context, models.TemplateCarrierResourceCategory, resourceCategory.ID, auth.PrincipalFromContext(request.Context()).IsAdmin()))

		return tplContext
	}
}

func ResourceCategoryContextProvider(context ResourceCategoryPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		resourceCategory, err := context.GetResourceCategory(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// Fetch resources in this category with pagination
		resourcePage := http_utils.GetIntQueryParameter(request, "resourcePage", 1)
		resourceOffset := (resourcePage - 1) * constants.MaxResultsPerPage
		resourceQuery := &query_models.ResourceSearchQuery{
			ResourceCategoryId: query.ID,
		}

		resources, err := context.GetResources(int(resourceOffset), constants.MaxResultsPerPage, resourceQuery)
		if err != nil {
			return addErrContext(err, baseContext)
		}

		// resources is only the current page slice (capped at MaxResultsPerPage),
		// so derive the real category total from a COUNT query for the meta-strip.
		resourcesTotal, err := context.GetResourceCount(resourceQuery)
		if err != nil {
			return addErrContext(err, baseContext)
		}

		resIDs := make([]uint, 0, len(resources))
		for i := range resources {
			resIDs = append(resIDs, resources[i].ID)
		}

		result := pongo2.Context{
			"pageTitle":        "Resource Category: " + resourceCategory.Name,
			"prefix":           "Resource Category",
			"resourceCategory": resourceCategory,
			"resources":        resources,
			"resourcesTotal":   resourcesTotal,
			"action": template_entities.Entry{
				Name: "Edit",
				Url:  "/resourceCategory/edit?id=" + strconv.Itoa(int(query.ID)),
			},
			"secondaryAction": template_entities.Entry{
				Name: "History",
				Url:  "/resourceCategory/revisions?id=" + strconv.Itoa(int(query.ID)),
			},
			"mainEntity":     resourceCategory,
			"mainEntityType": "resourceCategory",
		}.Update(batchConflictContext(context, models.SchemaEntityResource, resIDs)).
			Update(carrierConflictContext(context, models.TemplateCarrierResourceCategory, resourceCategory.ID, auth.PrincipalFromContext(request.Context()).IsAdmin()))

		// Only show delete action for non-default categories
		if !context.IsDefaultResourceCategory(resourceCategory.ID) {
			result["deleteAction"] = template_entities.Entry{
				Name: "Delete",
				Url:  "/v1/resourceCategory/delete",
				ID:   resourceCategory.ID,
			}
		}

		return result.Update(baseContext)
	}
}
