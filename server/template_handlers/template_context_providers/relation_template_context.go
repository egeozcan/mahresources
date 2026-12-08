package template_context_providers

import (
	"fmt"
	"github.com/flosch/pongo2/v4"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"mahresources/server/template_handlers/template_entities"
	"mahresources/server/template_handlers/template_filters"
	"net/http"
	"net/url"
	"strings"
)

// relationFormTarget is where a relation create or edit form posts and where its
// Cancel goes. With a safe local `redirect` in the query the form posts to
// /v1/relation?redirect=<it> (the handler redirects there on success and on
// failure) and Cancel goes there too; otherwise cancel is "" and the caller keeps
// formCancelURL's answer.
func relationFormTarget(request *http.Request) (formAction, cancel string) {
	redirect := request.URL.Query().Get("redirect")
	if redirect != "" && http_utils.IsSafeLocalPath(redirect) {
		return "/v1/relation?redirect=" + url.QueryEscape(redirect), redirect
	}
	return "/v1/relation", ""
}

// viewerIsEditor mirrors the menu gate (`not authEnabled or currentUser.CanEditorWrite`):
// relation and relation-type writes are editor-only.
func viewerIsEditor(context RelationPageContext, request *http.Request) bool {
	return !context.AuthEnabled() || auth.PrincipalFromContext(request.Context()).CanEditorWrite()
}

// queryValue reads a form value the edit failure redirect carries, under either
// spelling of its key.
func queryValue(request *http.Request, key string) (string, bool) {
	q := request.URL.Query()
	for _, k := range []string{key, strings.ToLower(key[:1]) + key[1:]} {
		if q.Has(k) {
			return q.Get(k), true
		}
	}
	return "", false
}

func RelationTypeListContextProvider(context RelationPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage
		var query query_models.RelationshipTypeQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		fromCategories, err := context.GetCategoriesWithIds(&[]uint{query.FromCategory}, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		toCategories, err := context.GetCategoriesWithIds(&[]uint{query.ToCategory}, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		relationTypes, err := context.GetRelationTypesWithShape(int(offset), constants.MaxResultsPerPage, &query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		relationTypesCount, err := context.GetRelationTypesCount(&query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// WS6 68/146: an out-of-range ?page= redirects to the last real page
		// instead of rendering blank under a footer that offers pages it has.
		if redirect := outOfRangePageRedirect(request, relationTypesCount, constants.MaxResultsPerPage, page); redirect != nil {
			return redirect
		}

		pagination, err := template_entities.GeneratePagination(request.URL.String(), relationTypesCount, constants.MaxResultsPerPage, int(page))

		if err != nil {
			return addErrContext(err, baseContext)
		}

		return pongo2.Context{
			"pageTitle":      "Relation Types",
			"relationTypes":  relationTypes,
			"pagination":     pagination,
			"fromCategories": fromCategories,
			"toCategories":   toCategories,
			"action": template_entities.Entry{
				Name: "Add",
				Url:  "/relationType/new",
			},
		}.Update(baseContext)
	}
}

func RelationTypeContextProvider(context RelationPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		relationType, err := context.GetRelationTypeForDisplay(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// Counts exist only for an unscoped principal (a scoped one would need the
		// subtree's IDs bound into the count). reverseRelationCount only for a
		// reverse type that is a different row.
		typeIDs := []uint{relationType.ID}
		hasOtherReverse := relationType.BackRelationId != nil && *relationType.BackRelationId != relationType.ID
		if hasOtherReverse {
			typeIDs = append(typeIDs, *relationType.BackRelationId)
		}
		counts, counted, err := context.GetRelationTypeCounts(typeIDs)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		var count, reverseCount int64
		if counted {
			count = counts[relationType.ID]
			if hasOtherReverse {
				reverseCount = counts[*relationType.BackRelationId]
			}
		}

		tplContext := pongo2.Context{
			"pageTitle":    "Relation Type: " + relationType.Name,
			"prefix":       "Relation Type",
			"relationType": relationType,
			"action": template_entities.Entry{
				Name: "Edit",
				Url:  fmt.Sprintf("/relationType/edit?id=%v", relationType.ID),
			},
			"deleteAction": template_entities.Entry{
				Name: "Delete",
				Url:  fmt.Sprintf("/v1/relationType/delete?Id=%v", relationType.ID),
				// The counts are shown to editors only: they are who can delete.
				Confirm: template_filters.RelationTypeDeleteConfirm(relationType, count, reverseCount, counted && viewerIsEditor(context, request)),
			},
			"mainEntity":     relationType,
			"mainEntityType": "relationType",
		}.Update(baseContext)
		if counted {
			tplContext["relationCount"] = count
			if hasOtherReverse {
				tplContext["reverseRelationCount"] = reverseCount
			}
		}

		return tplContext
	}
}

func RelationTypeCreateContextProvider(_ RelationPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		tplContext := pongo2.Context{
			"pageTitle": "Create Relation Type",
		}.Update(StaticTemplateCtx(request))

		return tplContext
	}
}

func RelationTypeEditContextProvider(context RelationPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		baseContext := StaticTemplateCtx(request)
		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())

		if err != nil {
			return addErrContext(err, baseContext)
		}

		relationType, err := context.GetRelationTypeForDisplay(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		tplContext := pongo2.Context{
			"pageTitle":    "Edit Relation Type",
			"relationType": relationType,
		}.Update(baseContext)

		return tplContext
	}
}

// canonicalRelationsReturnURL is the return target for a row's Edit and Delete:
// the full /relations page with the query the client asked for. A request for
// the .body fragment or the .json variant carries the same query, but sending a
// save or delete back to the fragment would land on bare HTML, and the fragment
// skips the out-of-range page correction the full page applies.
func canonicalRelationsReturnURL(request *http.Request) string {
	target := *request.URL
	target.Path = strings.TrimSuffix(strings.TrimSuffix(target.Path, ".body"), ".json")
	target.RawPath = ""
	return target.RequestURI()
}

func RelationListContextProvider(context RelationPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage
		var query query_models.GroupRelationshipQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		fromTypes, err := context.GetRelationTypesWithIds(&[]uint{query.GroupRelationTypeId})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		toGroups, err := context.GetGroupsWithIds(&[]uint{query.ToGroupId})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		fromGroups, err := context.GetGroupsWithIds(&[]uint{query.FromGroupId})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		relations, err := context.GetRelations(int(offset), constants.MaxResultsPerPage, &query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		relationTypesCount, err := context.GetRelationsCount(&query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// WS6 68/146: an out-of-range ?page= redirects to the last real page
		// instead of rendering blank under a footer that offers pages it has.
		if redirect := outOfRangePageRedirect(request, relationTypesCount, constants.MaxResultsPerPage, page); redirect != nil {
			return redirect
		}

		pagination, err := template_entities.GeneratePagination(request.URL.String(), relationTypesCount, constants.MaxResultsPerPage, int(page))

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// One lookup per page, for the "paired with" line. An error is the page's
		// error: rendering "no reverse row" for a failed read would be wrong.
		reverses, err := context.GetRelationReverses(relations)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		return pongo2.Context{
			"pageTitle": "Relations",
			// Where a row's Edit and Delete return to: the filtered list as the
			// client asked for it. RequestURI, not URL.String(): an absolute-form
			// request line ("GET http://host/relations?... HTTP/1.1") keeps its
			// scheme and host in URL.String(), and the safe-local redirect check
			// rejects that, which dropped the filter on Delete and sent Edit's
			// Save to the detail page.
			"returnUrl":  canonicalRelationsReturnURL(request),
			"pagination": pagination,
			"relations":  relations,
			"reverses":   reverses,
			"fromTypes":  fromTypes,
			"fromGroups": fromGroups,
			"toGroups":   toGroups,
			"action": template_entities.Entry{
				Name: "Add",
				Url:  "/relation/new",
			},
		}.Update(baseContext)
	}
}

func RelationContextProvider(context RelationPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		relation, err := context.GetRelationForDisplay(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		groupFrom, err := context.GetGroup(*relation.FromGroupId)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		groupTo, err := context.GetGroup(*relation.ToGroupId)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		reverses, err := context.GetRelationReverses([]*models.GroupRelation{relation})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		link := fmt.Sprintf("/v1/relation/delete?Id=%v", relation.ID)
		pageTitle := fmt.Sprintf("Relation from %v to %v", relation.FromGroup.Name, relation.ToGroup.Name)
		reverse := reverses[relation.ID]
		sentence := template_filters.RelationSentence(relation.FromGroup, relation.ToGroup, relation.RelationType)
		var reverseSentence string
		if reverse != nil {
			reverseSentence = template_filters.RelationSentence(relation.ToGroup, relation.FromGroup, reverse.RelationType)
		}
		typeHasReverse := relation.RelationType != nil && relation.RelationType.BackRelationId != nil

		tplContext := pongo2.Context{
			"pageTitle": pageTitle,
			"relation":  relation,
			"groupFrom": groupFrom,
			"groupTo":   groupTo,
			"deleteAction": template_entities.Entry{
				Name:    "Delete",
				Url:     link,
				Confirm: template_filters.RelationDeleteConfirm(sentence, reverseSentence, typeHasReverse),
			},
			"action": template_entities.Entry{
				Name: "Edit",
				Url:  fmt.Sprintf("/relation/edit?id=%v", relation.ID),
			},
			"mainEntity":     relation,
			"mainEntityType": "relation",
		}.Update(baseContext)
		if reverse != nil {
			tplContext["reverse"] = reverse
		}

		return tplContext
	}
}

func applyRelationFormTarget(tplContext pongo2.Context, request *http.Request) {
	formAction, cancel := relationFormTarget(request)
	tplContext["formAction"] = formAction
	if cancel != "" {
		tplContext["cancelUrl"] = cancel
	}
}

func appendUncategorised(into, groups []*models.Group) []*models.Group {
	for _, g := range groups {
		if g != nil && g.CategoryId == nil {
			into = append(into, g)
		}
	}
	return into
}

func RelationCreateContextProvider(context RelationPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		baseContext := StaticTemplateCtx(request)
		tplContext := pongo2.Context{
			"pageTitle": "Create Relation",
		}.Update(baseContext)
		applyRelationFormTarget(tplContext, request)

		var query query_models.GroupRelationshipQuery
		err := decoder.Decode(&query, request.URL.Query())

		if err != nil {
			return addErrContext(err, baseContext)
		}

		if query.GroupRelationTypeId != 0 {
			ids := []uint{query.GroupRelationTypeId}
			relationType, err := context.GetRelationTypesWithIds(&ids)

			if err != nil {
				return addErrContext(err, baseContext)
			}

			tplContext["relationType"] = relationType
		}

		// A prefilled group with no category can be in no relation (a type needs
		// categories on both ends); the form says so instead of offering no types.
		uncategorised := []*models.Group{}

		if query.FromGroupId != 0 {
			ids := []uint{query.FromGroupId}
			fromGroup, err := context.GetGroupsWithIds(&ids)

			if err != nil {
				return addErrContext(err, baseContext)
			}

			tplContext["fromGroup"] = fromGroup
			uncategorised = appendUncategorised(uncategorised, fromGroup)
		}

		if query.ToGroupId != 0 {
			ids := []uint{query.ToGroupId}
			toGroup, err := context.GetGroupsWithIds(&ids)

			if err != nil {
				return addErrContext(err, baseContext)
			}

			tplContext["toGroup"] = toGroup
			uncategorised = appendUncategorised(uncategorised, toGroup)
		}

		tplContext["uncategorisedGroups"] = uncategorised

		if query.Name != "" || query.Description != "" {
			tplContext["relation"] = &models.GroupRelation{
				Name:        query.Name,
				Description: query.Description,
			}
		}

		return tplContext
	}
}

func RelationEditContextProvider(context RelationPageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		baseContext := StaticTemplateCtx(request)
		tplContext := pongo2.Context{
			"pageTitle": "Edit Relation",
		}.Update(baseContext)

		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())

		if err != nil {
			return addErrContext(err, baseContext)
		}

		relation, err := context.GetRelationForDisplay(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// After a failed save the form shows what the user typed, not the saved
		// values; an empty typed value counts.
		if request.URL.Query().Get("Error") != "" {
			typed := *relation
			if name, ok := queryValue(request, "Name"); ok {
				typed.Name = name
			}
			if description, ok := queryValue(request, "Description"); ok {
				typed.Description = description
			}
			tplContext["relation"] = &typed
		} else {
			tplContext["relation"] = relation
		}
		applyRelationFormTarget(tplContext, request)

		reverses, err := context.GetRelationReverses([]*models.GroupRelation{relation})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		if reverse := reverses[relation.ID]; reverse != nil {
			tplContext["reverse"] = reverse
		}

		return tplContext
	}
}
