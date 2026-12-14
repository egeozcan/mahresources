package template_context_providers

import (
	"github.com/flosch/pongo2/v4"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"mahresources/server/template_handlers/template_entities"
	"net/http"
	"strconv"
)

func QueryListContextProvider(context QueryPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		page := http_utils.GetPageParameter(request)
		resultsPerPage := getResultsPerPage(request, constants.MaxResultsPerPage)
		offset := (page - 1) * int64(resultsPerPage)
		var query query_models.QueryQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		queries, err := context.GetQueries(int(offset), resultsPerPage, &query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		queriesCount, err := context.GetQueriesCount(&query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// WS6 68/146: an out-of-range ?page= redirects to the last real page
		// instead of rendering blank under a footer that offers pages it has.
		if redirect := outOfRangePageRedirect(request, queriesCount, resultsPerPage, page); redirect != nil {
			return redirect
		}

		pagination, err := template_entities.GeneratePagination(request.URL.String(), queriesCount, resultsPerPage, int(page))

		if err != nil {
			return addErrContext(err, baseContext)
		}

		return pongo2.Context{
			"pageTitle":        "Queries",
			"queries":          queries,
			"pagination":       pagination,
			"readOnlyEnforced": context.IsReadOnlyDBEnforced(),
			"readOnlyProblem":  context.ReadOnlyDBProblem(),
			"canRunQueries":    context.CanRunSavedSQL(),
			"action": template_entities.Entry{
				Name: "Add",
				Url:  "/query/new",
			},
			"sortValues": createSortCols([]SortColumn{
				{Name: "Created", Value: "created_at"},
				{Name: "Name", Value: "name"},
				{Name: "Updated", Value: "updated_at"},
			}, query.SortBy),
			"displayOptions": getPathExtensionOptions(request.URL, &[]*SelectOption{
				{Title: "List", Link: "/queries"},
				{Title: "Timeline", Link: "/queries/timeline"},
			}),
		}.Update(baseContext)
	}
}

func QueryTimelineContextProvider(context QueryPageContext) func(request *http.Request) pongo2.Context {
	listProvider := QueryListContextProvider(context)
	return func(request *http.Request) pongo2.Context {
		ctx := listProvider(request)
		ctx["pageTitle"] = "Queries - Timeline"
		return ctx
	}
}

func QueryCreateContextProvider(context QueryPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		tplContext := pongo2.Context{
			"pageTitle":        "Create Query",
			"dbType":           context.DatabaseType(),
			"readOnlyEnforced": context.IsReadOnlyDBEnforced(),
			"readOnlyProblem":  context.ReadOnlyDBProblem(),
		}.Update(StaticTemplateCtx(request))

		var entityId query_models.EntityIdQuery
		if err := decoder.Decode(&entityId, request.URL.Query()); err != nil {
			return addErrContext(err, tplContext)
		}

		if entityId.ID == 0 {
			return tplContext
		}

		query, err := context.GetQuery(entityId.ID)

		if err != nil {
			return addErrContext(err, tplContext)
		}

		tplContext["pageTitle"] = "Edit Query"
		tplContext["query"] = query

		return tplContext
	}
}

func QueryContextProvider(context QueryPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var entityId query_models.EntityIdQuery
		err := decoder.Decode(&entityId, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		query, err := context.GetQuery(entityId.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		unavailable := context.SavedSQLUnavailableReason()
		return pongo2.Context{
			"pageTitle":        "Query: " + query.Name,
			"prefix":           "Query",
			"query":            query,
			"readOnlyEnforced": context.IsReadOnlyDBEnforced(),
			"readOnlyProblem":  context.ReadOnlyDBProblem(),
			"canRunQueries":    unavailable == "",
			"cannotRunReason":  unavailable,
			"paramFields":      queryParamFields(query, request),
			"action": template_entities.Entry{
				Name: "Edit",
				Url:  "/query/edit?id=" + strconv.Itoa(int(query.ID)),
			},
			"deleteAction": template_entities.Entry{
				Name: "Delete",
				Url:  "/v1/query/delete",
				ID:   query.ID,
			},
			"mainEntity":     query,
			"mainEntityType": "query",
		}.Update(baseContext)
	}
}

// QueryParamField is one input of a saved query's run form: the parameter's
// name and the value the page address carries for it (`?p.NAME=`), so a
// bookmarked or reloaded run comes back with its values filled.
type QueryParamField struct {
	Name  string
	Value string
}

func queryParamFields(query *models.Query, request *http.Request) []QueryParamField {
	values := request.URL.Query()
	names := query.Parameters()
	fields := make([]QueryParamField, len(names))
	for i, name := range names {
		fields[i] = QueryParamField{Name: name, Value: values.Get("p." + name)}
	}
	return fields
}
