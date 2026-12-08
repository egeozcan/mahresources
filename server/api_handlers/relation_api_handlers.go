package api_handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

func GetAddGroupRelationTypeHandler(ctx contracts.RelationshipWriter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.RelationshipWriter)

		var editor = query_models.RelationshipTypeEditorQuery{}

		if err := tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		relationType, err := effectiveCtx.AddRelationType(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/relationType?id="+strconv.Itoa(int(relationType.ID))) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(relationType)
	}
}

func GetEditGroupRelationTypeHandler(ctx contracts.RelationshipWriter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.RelationshipWriter)

		var editor = query_models.RelationshipTypeEditorQuery{}
		var sentFields map[string]bool

		if strings.HasPrefix(request.Header.Get("Content-type"), constants.JSON) {
			bodyBytes, readErr := io.ReadAll(request.Body)
			if readErr != nil {
				http_utils.HandleError(readErr, writer, request, http.StatusBadRequest)
				return
			}
			if err := json.Unmarshal(bodyBytes, &editor); err != nil {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
			var raw map[string]json.RawMessage
			_ = json.Unmarshal(bodyBytes, &raw)
			sentFields = make(map[string]bool, len(raw))
			for k := range raw {
				sentFields[k] = true
			}
		} else {
			if err := tryFillStructValuesFromRequest(&editor, request); err != nil {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
		}

		// Pre-populate unset fields from the existing relation type so partial
		// updates don't clear them. For JSON, use sentFields to distinguish
		// absent vs explicitly empty. For form-encoded, use formHasField.
		if editor.Id != 0 {
			fieldWasSent := func(field string) bool {
				if sentFields != nil {
					return sentFields[field]
				}
				return formHasField(request, field)
			}
			if editor.Description == "" && !fieldWasSent("Description") {
				existing, getErr := effectiveCtx.GetRelationTypeDescription(editor.Id)
				if getErr != nil && !errors.Is(getErr, gorm.ErrRecordNotFound) {
					// Writing now would store an empty description over the real one.
					http_utils.HandleError(getErr, writer, request, http.StatusInternalServerError)
					return
				}
				if getErr == nil {
					editor.Description = existing
				}
			}
		}

		relationType, err := effectiveCtx.EditRelationType(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/relationType?id="+strconv.Itoa(int(relationType.ID))) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(relationType)
	}
}

func GetAddRelationHandler(ctx contracts.RelationshipWriter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.RelationshipWriter)

		var editor = query_models.GroupRelationshipQuery{}
		var sentFields map[string]bool

		if strings.HasPrefix(request.Header.Get("Content-type"), constants.JSON) {
			bodyBytes, readErr := io.ReadAll(request.Body)
			if readErr != nil {
				http_utils.HandleError(readErr, writer, request, http.StatusBadRequest)
				return
			}
			if err := json.Unmarshal(bodyBytes, &editor); err != nil {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
			var raw map[string]json.RawMessage
			_ = json.Unmarshal(bodyBytes, &raw)
			sentFields = make(map[string]bool, len(raw))
			for k := range raw {
				sentFields[k] = true
			}
		} else {
			if err := tryFillStructValuesFromRequest(&editor, request); err != nil {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
		}

		var relation *models.GroupRelation
		var err error

		if editor.Id != 0 {
			// Pre-populate unset fields from the existing relation so partial
			// updates don't clear them. For JSON, use sentFields to distinguish
			// absent vs explicitly empty. For form-encoded, use formHasField.
			fieldWasSent := func(field string) bool {
				if sentFields != nil {
					return sentFields[field]
				}
				return formHasField(request, field)
			}
			// Read only when the description was omitted, and then only the
			// description (same scope check as GetRelation, no preloads).
			if editor.Description == "" && !fieldWasSent("Description") {
				existing, getErr := effectiveCtx.GetRelationDescription(editor.Id)
				if getErr != nil && !errors.Is(getErr, gorm.ErrRecordNotFound) {
					// Writing now would store an empty description over the real one.
					http_utils.HandleError(getErr, writer, request, http.StatusInternalServerError)
					return
				}
				if getErr == nil {
					editor.Description = existing
				}
			}
			relation, err = effectiveCtx.EditRelation(editor)
		} else {
			relation, err = effectiveCtx.AddRelation(editor.FromGroupId, editor.ToGroupId, editor.GroupRelationTypeId, editor.Name, editor.Description)
		}

		if err != nil {
			if http_utils.RequestAcceptsHTML(request) {
				// An edit goes back to the edit form (the create form has no ID to
				// edit), a create to the create form. Both keep what was typed and,
				// when the request carried a safe redirect, pass it on so the retry
				// still returns to the page the user came from.
				var backUrl string
				if editor.Id != 0 {
					backUrl = fmt.Sprintf(
						"/relation/edit?id=%v&Name=%v&Description=%v&Error=%v",
						editor.Id, url.QueryEscape(editor.Name), url.QueryEscape(editor.Description),
						url.QueryEscape(err.Error()),
					)
				} else {
					backUrl = fmt.Sprintf(
						"/relation/new?FromGroupId=%v&ToGroupId=%v&GroupRelationTypeId=%v&Name=%v&Description=%v&Error=%v",
						editor.FromGroupId, editor.ToGroupId, editor.GroupRelationTypeId,
						url.QueryEscape(editor.Name), url.QueryEscape(editor.Description),
						url.QueryEscape(err.Error()),
					)
				}
				if redirect := http_utils.GetQueryParameter(request, "redirect", ""); redirect != "" && http_utils.IsSafeLocalPath(redirect) {
					backUrl += "&redirect=" + url.QueryEscape(redirect)
				}
				http.Redirect(writer, request, backUrl, http.StatusSeeOther)
				return
			}
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/relation?id=%v", relation.ID)) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(relation)
	}
}

func GetRelationTypesHandler(ctx contracts.RelationshipReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage
		var query = query_models.RelationshipTypeQuery{}

		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		relationships, err := ctx.GetRelationTypes(int(offset), constants.MaxResultsPerPage, &query)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusNotFound)
			return
		}

		http_utils.SetPaginationHeaders(writer, int(page), constants.MaxResultsPerPage, -1)
		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(relationships)
	}
}

func GetRemoveRelationHandler(ctx contracts.RelationshipDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.RelationshipDeleter)

		id := getEntityID(request)

		if id == 0 {
			http_utils.HandleError(fmt.Errorf("missing or invalid relation ID"), writer, request, http.StatusBadRequest)
			return
		}

		err := effectiveCtx.DeleteRelationship(id)
		if err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		// Finding 137: this landed on /groups — neither the relation's own list
		// nor either endpoint group — so confirming a deletion meant navigating
		// to Admin > Relations by hand. An explicit ?redirect= still wins, which
		// is how a group page's relation card sends the reader back to itself.
		if http_utils.RedirectIfHTMLAccepted(writer, request, "/relations") {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(map[string]uint{"id": id})
	}
}

func GetRemoveRelationTypeHandler(ctx contracts.RelationshipDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.RelationshipDeleter)

		id := getEntityID(request)

		if id == 0 {
			http_utils.HandleError(fmt.Errorf("missing or invalid relation type ID"), writer, request, http.StatusBadRequest)
			return
		}

		err := effectiveCtx.DeleteRelationshipType(id)
		if err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/relationTypes") {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(map[string]uint{"id": id})
	}
}
