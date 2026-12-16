package api_handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"mahresources/application_context"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"net/http"
	"strconv"
)

func GetTagsHandler(ctx contracts.TagsReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage
		var query query_models.TagQuery

		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		tags, err := ctx.GetTags(int(offset), constants.MaxResultsPerPage, &query)

		if err != nil {
			if http_utils.IsColumnError(err) {
				http_utils.HandleError(http_utils.ErrInvalidSortColumn, writer, request, http.StatusBadRequest)
				return
			}
			if http_utils.IsDateFilterError(err) {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
			http_utils.HandleError(err, writer, request, http.StatusNotFound)
			return
		}

		http_utils.SetPaginationHeaders(writer, int(page), constants.MaxResultsPerPage, -1)
		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(tags)
	}
}

func GetAddTagHandler(ctx contracts.TagsWriter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.TagsWriter)

		var creator = query_models.TagCreator{}

		if err := tryFillStructValuesFromRequest(&creator, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		var tag *models.Tag
		var err error

		if creator.ID != 0 {
			tag, err = effectiveCtx.UpdateTag(&creator)
		} else {
			tag, err = effectiveCtx.CreateTag(&creator)
		}

		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, application_context.ErrAccountChanged) {
				status = http.StatusForbidden
			}
			http_utils.HandleError(err, writer, request, status)
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/tag?id="+strconv.Itoa(int(tag.ID))) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(tag)
	}
}

// GetRemoveTagHandler serves POST /v1/tag/delete. It deletes through DeleteTag,
// like the bulk delete and merge, so the before_tag_delete veto, the activity-log
// entry, after_tag_delete and the search-cache invalidation all run. The id comes
// from the form ("id"/"ID") or the URL ("Id"/"id"), and the JSON answer is
// {"id": N}, matching the other single deletes.
func GetRemoveTagHandler(ctx contracts.TagDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.TagDeleter)

		id, err := getEntityIDStrict(request)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}
		if id == 0 {
			http_utils.HandleError(fmt.Errorf("tag id is required"), writer, request, http.StatusBadRequest)
			return
		}

		if err := effectiveCtx.DeleteTag(id); err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/tags") {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(map[string]uint{"id": id})
	}
}

func GetBulkDeleteTagsHandler(ctx contracts.BulkTagDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.BulkTagDeleter)

		var editor = query_models.BulkQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if len(editor.ID) == 0 {
			http_utils.HandleError(fmt.Errorf("at least one tag is required"), writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.BulkDeleteTags(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/tags") {
			writeJSONOk(writer)
		}
	}
}

func GetMergeTagsHandler(ctx contracts.TagMerger) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.TagMerger)

		var editor = query_models.MergeQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.MergeTags(editor.Winner, editor.Losers)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusBadRequest))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/tags") {
			writeJSONOk(writer)
		}
	}
}
