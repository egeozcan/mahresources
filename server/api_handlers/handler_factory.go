package api_handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
)

// CRUDHandlerFactory creates HTTP handlers for standard CRUD operations.
// T is the entity type, Q is the query type, C is the creator type.
//
// IMPORTANT: Q must be a pointer type (e.g., *TagQuery, not TagQuery).
// The ListHandler and CountHandler use reflection to instantiate query objects,
// which requires Q to be a pointer so we can create the underlying struct.
type CRUDHandlerFactory[T contracts.BasicEntityReader, Q, C any] struct {
	entityName       string // Singular form, e.g., "tag"
	entityNamePlural string // Plural form, e.g., "tags"
	reader           contracts.GenericReader[T, Q]
	writer           contracts.GenericWriter[T, C]
}

// NewCRUDHandlerFactory creates a new handler factory for an entity.
func NewCRUDHandlerFactory[T contracts.BasicEntityReader, Q, C any](
	entityName, entityNamePlural string,
	reader contracts.GenericReader[T, Q],
	writer contracts.GenericWriter[T, C],
) *CRUDHandlerFactory[T, Q, C] {
	return &CRUDHandlerFactory[T, Q, C]{
		entityName:       entityName,
		entityNamePlural: entityNamePlural,
		reader:           reader,
		writer:           writer,
	}
}

// GetHandler returns a handler for retrieving a single entity by ID.
func (f *CRUDHandlerFactory[T, Q, C]) GetHandler() http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		id := uint(http_utils.GetIntQueryParameter(request, "id", 0))
		if id == 0 {
			http_utils.HandleError(errors.New(f.entityName+" id is required"), writer, request, http.StatusBadRequest)
			return
		}

		entity, err := f.reader.Get(id)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusNotFound)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(entity)
	}
}

// ListHandler returns a handler for listing entities with pagination and filtering.
// Note: Q must be a pointer type (e.g., *TagQuery) for proper decoding.
func (f *CRUDHandlerFactory[T, Q, C]) ListHandler() http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage

		// Create a new instance of the underlying query type
		var query Q
		// Use reflect to create a new instance if Q is a pointer type
		queryVal := reflect.New(reflect.TypeOf(query).Elem())
		queryPtr := queryVal.Interface()

		if err := decoder.Decode(queryPtr, request.URL.Query()); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}
		// gorilla/schema converter doesn't work for slice fields; parse manually
		query_models.FillMetaQueryFromRequest(request, queryPtr)

		// Cast back to Q
		typedQuery := queryPtr.(Q)
		entities, err := f.reader.List(int(offset), constants.MaxResultsPerPage, typedQuery)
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

		// Get total count for pagination metadata
		totalCount, countErr := f.reader.Count(typedQuery)
		if countErr != nil {
			totalCount = -1
		}

		http_utils.SetPaginationHeaders(writer, int(page), constants.MaxResultsPerPage, totalCount)
		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(entities)
	}
}

// CountHandler returns a handler for counting entities matching a query.
// Note: Q must be a pointer type (e.g., *TagQuery) for proper decoding.
func (f *CRUDHandlerFactory[T, Q, C]) CountHandler() http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Create a new instance of the underlying query type
		var query Q
		queryVal := reflect.New(reflect.TypeOf(query).Elem())
		queryPtr := queryVal.Interface()

		if err := decoder.Decode(queryPtr, request.URL.Query()); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}
		// gorilla/schema converter doesn't work for slice fields; parse manually
		query_models.FillMetaQueryFromRequest(request, queryPtr)

		typedQuery := queryPtr.(Q)
		count, err := f.reader.Count(typedQuery)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(map[string]int64{"count": count})
	}
}

// CreateHandler returns a handler for creating a new entity.
// This is a basic create handler - entities with update logic should use CreateOrUpdateHandler.
func (f *CRUDHandlerFactory[T, Q, C]) CreateHandler() http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		var creator C
		// When C is a pointer type (e.g., *SeriesCreator), allocate the
		// underlying struct and pass the pointer directly to the decoder.
		// This avoids passing a pointer-to-pointer which gorilla/schema rejects.
		var dst any
		if v := reflect.ValueOf(&creator).Elem(); v.Kind() == reflect.Ptr {
			v.Set(reflect.New(v.Type().Elem()))
			dst = creator // already a pointer — pass as-is
		} else {
			dst = &creator // value type — take address
		}

		if err := tryFillStructValuesFromRequest(dst, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		entity, err := f.writer.Create(creator)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		redirectURL := "/" + f.entityName + "?id=" + strconv.Itoa(int((*entity).GetId()))
		if http_utils.RedirectIfHTMLAccepted(writer, request, redirectURL) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(entity)
	}
}

// CreateTagHandler returns a handler that creates or updates tags based on ID presence.
// For JSON update requests, it pre-fills unset fields from the existing tag
// so that partial JSON updates don't clear fields, while still allowing explicit clearing.
func CreateTagHandler(writer contracts.TagsWriter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Request-scope so CreatedByUserId is stamped with the acting user.
		writer := withRequestContext(writer, r).(contracts.TagsWriter)
		var creator query_models.TagCreator
		var sentFields map[string]bool

		if strings.HasPrefix(r.Header.Get("Content-type"), constants.JSON) {
			bodyBytes, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				http_utils.HandleError(readErr, w, r, http.StatusBadRequest)
				return
			}
			if err := json.Unmarshal(bodyBytes, &creator); err != nil {
				http_utils.HandleError(err, w, r, http.StatusBadRequest)
				return
			}
			var raw map[string]json.RawMessage
			_ = json.Unmarshal(bodyBytes, &raw)
			sentFields = make(map[string]bool, len(raw))
			for k := range raw {
				sentFields[k] = true
			}
		} else {
			if err := tryFillStructValuesFromRequest(&creator, r); err != nil {
				http_utils.HandleError(err, w, r, http.StatusBadRequest)
				return
			}
		}

		var result any
		var err error

		if creator.ID != 0 {
			if sentFields != nil {
				existing, getErr := writer.GetTagByID(creator.ID)
				if getErr == nil {
					if !sentFields["Description"] {
						creator.Description = existing.Description
					}
				}
			}
			result, err = writer.UpdateTag(&creator)
		} else {
			// An explicit /tag/new browser submission of a name that already exists should get a
			// friendly "already exists" error with its input preserved (BH-006 Post-Redirect-Get),
			// rather than silently adopting the existing tag. Programmatic/JSON callers (the
			// lightbox autocompleter and the mr CLI both send Content-Type: application/json) keep
			// CreateTag's idempotent behaviour, so this branch only affects HTML form posts.
			//
			// The duplicate check runs against the name CreateTag will actually attempt to
			// persist (after validation and the before_tag_create hook), not the raw submission:
			// a normalizing hook can turn a non-colliding name into a colliding one, which would
			// otherwise let CreateTag's idempotent resolve silently redirect to the existing tag
			// here instead of showing this error.
			if http_utils.RequestAcceptsHTML(r) {
				if resolvedName, previewErr := writer.PreviewTagCreateName(creator.Name, creator.Description); previewErr == nil {
					if existing, lookupErr := writer.GetTagByName(resolvedName); lookupErr == nil && existing != nil && existing.ID != 0 {
						http_utils.HandleFormError(w, r, "/tag/new", fmt.Errorf("a tag named %q already exists", creator.Name), r.PostForm)
						return
					}
				}
			}
			result, err = writer.CreateTag(&creator)
		}

		if err != nil {
			redirectTarget := "/tag/new"
			if creator.ID != 0 {
				redirectTarget = fmt.Sprintf("/tag/edit?id=%d", creator.ID)
			}
			http_utils.HandleFormErrorWithStatus(w, r, redirectTarget, err, r.PostForm, updateErrorStatus(err, http.StatusBadRequest))
			return
		}

		type hasID interface{ GetId() uint }
		if entity, ok := result.(hasID); ok {
			if http_utils.RedirectIfHTMLAccepted(w, r, "/tag?id="+strconv.Itoa(int(entity.GetId()))) {
				return
			}
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(result)
	}
}

// CreateCategoryHandler returns a handler that creates or updates categories.
// For update requests, it pre-fills unset fields from the existing entity so
// that partial updates (both JSON and form-encoded) don't clear fields that
// were not included in the request body, while still allowing explicit clearing.
func CreateCategoryHandler(ctx contracts.CategoryCRUDReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Request-scope so CreatedByUserId is stamped with the acting user.
		ctx := withRequestContext(ctx, r).(contracts.CategoryCRUDReader)
		var editor query_models.CategoryEditor
		var sentFields map[string]bool

		// For JSON requests, buffer the body so we can detect which fields
		// were explicitly included (distinguishing absent vs. empty).
		if strings.HasPrefix(r.Header.Get("Content-type"), constants.JSON) {
			bodyBytes, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				http_utils.HandleError(readErr, w, r, http.StatusBadRequest)
				return
			}

			// Decode into the struct
			if err := json.Unmarshal(bodyBytes, &editor); err != nil {
				http_utils.HandleError(err, w, r, http.StatusBadRequest)
				return
			}

			// Decode into a raw map to discover which keys were sent
			var raw map[string]json.RawMessage
			_ = json.Unmarshal(bodyBytes, &raw)
			sentFields = make(map[string]bool, len(raw))
			for k := range raw {
				sentFields[k] = true
			}
		} else {
			if err := tryFillStructValuesFromRequest(&editor, r); err != nil {
				http_utils.HandleError(err, w, r, http.StatusBadRequest)
				return
			}
		}

		var result any
		var err error

		if editor.ID != 0 {
			// Pre-populate unset fields from the existing category so partial
			// updates don't clear them. For JSON, use sentFields to distinguish
			// absent vs explicitly empty. For form-encoded, use formHasField.
			existing, getErr := ctx.GetCategory(editor.ID)
			if getErr == nil {
				fieldWasSent := func(field string) bool {
					if sentFields != nil {
						return sentFields[field]
					}
					return formHasField(r, field)
				}
				if !fieldWasSent("Name") && existing.Name != "" {
					editor.Name = existing.Name
				}
				if !fieldWasSent("Description") {
					editor.Description = existing.Description
				}
				if !fieldWasSent("CustomHeader") {
					editor.CustomHeader = existing.CustomHeader
				}
				if !fieldWasSent("CustomHeaderCSS") {
					editor.CustomHeaderCSS = existing.CustomHeaderCSS
				}
				if !fieldWasSent("CustomSidebar") {
					editor.CustomSidebar = existing.CustomSidebar
				}
				if !fieldWasSent("CustomSidebarCSS") {
					editor.CustomSidebarCSS = existing.CustomSidebarCSS
				}
				if !fieldWasSent("CustomSummary") {
					editor.CustomSummary = existing.CustomSummary
				}
				if !fieldWasSent("CustomSummaryCSS") {
					editor.CustomSummaryCSS = existing.CustomSummaryCSS
				}
				if !fieldWasSent("CustomAvatar") {
					editor.CustomAvatar = existing.CustomAvatar
				}
				if !fieldWasSent("CustomAvatarCSS") {
					editor.CustomAvatarCSS = existing.CustomAvatarCSS
				}
				if !fieldWasSent("CustomListHeader") {
					editor.CustomListHeader = existing.CustomListHeader
				}
				if !fieldWasSent("CustomListHeaderCSS") {
					editor.CustomListHeaderCSS = existing.CustomListHeaderCSS
				}
				if !fieldWasSent("CustomDetailFooter") {
					editor.CustomDetailFooter = existing.CustomDetailFooter
				}
				if !fieldWasSent("CustomDetailFooterCSS") {
					editor.CustomDetailFooterCSS = existing.CustomDetailFooterCSS
				}
				if !fieldWasSent("CustomListFooter") {
					editor.CustomListFooter = existing.CustomListFooter
				}
				if !fieldWasSent("CustomListFooterCSS") {
					editor.CustomListFooterCSS = existing.CustomListFooterCSS
				}
				if !fieldWasSent("CustomHoverCard") {
					editor.CustomHoverCard = existing.CustomHoverCard
				}
				if !fieldWasSent("CustomHoverCardCSS") {
					editor.CustomHoverCardCSS = existing.CustomHoverCardCSS
				}
				if !fieldWasSent("CustomPanelSummary") {
					editor.CustomPanelSummary = existing.CustomPanelSummary
				}
				if !fieldWasSent("CustomPanelSummaryCSS") {
					editor.CustomPanelSummaryCSS = existing.CustomPanelSummaryCSS
				}
				if !fieldWasSent("CustomDetailBody") {
					editor.CustomDetailBody = existing.CustomDetailBody
				}
				if !fieldWasSent("CustomDetailBodyCSS") {
					editor.CustomDetailBodyCSS = existing.CustomDetailBodyCSS
				}
				if !fieldWasSent("CustomRelatedEntities") {
					editor.CustomRelatedEntities = existing.CustomRelatedEntities
				}
				if !fieldWasSent("CustomRelatedEntitiesCSS") {
					editor.CustomRelatedEntitiesCSS = existing.CustomRelatedEntitiesCSS
				}
				if !fieldWasSent("CustomSidebarFooter") {
					editor.CustomSidebarFooter = existing.CustomSidebarFooter
				}
				if !fieldWasSent("CustomSidebarFooterCSS") {
					editor.CustomSidebarFooterCSS = existing.CustomSidebarFooterCSS
				}
				if !fieldWasSent("CustomCardFooter") {
					editor.CustomCardFooter = existing.CustomCardFooter
				}
				if !fieldWasSent("CustomCardFooterCSS") {
					editor.CustomCardFooterCSS = existing.CustomCardFooterCSS
				}
				if !fieldWasSent("CustomCalendarEntry") {
					editor.CustomCalendarEntry = existing.CustomCalendarEntry
				}
				if !fieldWasSent("CustomCalendarEntryCSS") {
					editor.CustomCalendarEntryCSS = existing.CustomCalendarEntryCSS
				}
				if !fieldWasSent("CustomListEmpty") {
					editor.CustomListEmpty = existing.CustomListEmpty
				}
				if !fieldWasSent("CustomListEmptyCSS") {
					editor.CustomListEmptyCSS = existing.CustomListEmptyCSS
				}
				if !fieldWasSent("CustomFormGuide") {
					editor.CustomFormGuide = existing.CustomFormGuide
				}
				if !fieldWasSent("CustomFormGuideCSS") {
					editor.CustomFormGuideCSS = existing.CustomFormGuideCSS
				}
				if !fieldWasSent("CustomDetailTitle") {
					editor.CustomDetailTitle = existing.CustomDetailTitle
				}
				if !fieldWasSent("CustomDetailTitleCSS") {
					editor.CustomDetailTitleCSS = existing.CustomDetailTitleCSS
				}
				if !fieldWasSent("CustomDetailDescription") {
					editor.CustomDetailDescription = existing.CustomDetailDescription
				}
				if !fieldWasSent("CustomDetailDescriptionCSS") {
					editor.CustomDetailDescriptionCSS = existing.CustomDetailDescriptionCSS
				}
				if !fieldWasSent("CustomCardTitle") {
					editor.CustomCardTitle = existing.CustomCardTitle
				}
				if !fieldWasSent("CustomCardTitleCSS") {
					editor.CustomCardTitleCSS = existing.CustomCardTitleCSS
				}
				if !fieldWasSent("CustomCardDescription") {
					editor.CustomCardDescription = existing.CustomCardDescription
				}
				if !fieldWasSent("CustomCardDescriptionCSS") {
					editor.CustomCardDescriptionCSS = existing.CustomCardDescriptionCSS
				}
				if !fieldWasSent("CustomEntityPickerResult") {
					editor.CustomEntityPickerResult = existing.CustomEntityPickerResult
				}
				if !fieldWasSent("CustomEntityPickerResultCSS") {
					editor.CustomEntityPickerResultCSS = existing.CustomEntityPickerResultCSS
				}
				if !fieldWasSent("CustomOwnEntities") {
					editor.CustomOwnEntities = existing.CustomOwnEntities
				}
				if !fieldWasSent("CustomOwnEntitiesCSS") {
					editor.CustomOwnEntitiesCSS = existing.CustomOwnEntitiesCSS
				}
				if !fieldWasSent("CustomStatistics") {
					editor.CustomStatistics = existing.CustomStatistics
				}
				if !fieldWasSent("CustomStatisticsCSS") {
					editor.CustomStatisticsCSS = existing.CustomStatisticsCSS
				}
				if !fieldWasSent("CustomMRQLResult") {
					editor.CustomMRQLResult = existing.CustomMRQLResult
				}
				if !fieldWasSent("CustomMRQLResultCSS") {
					editor.CustomMRQLResultCSS = existing.CustomMRQLResultCSS
				}
				if !fieldWasSent("CustomCSS") {
					editor.CustomCSS = existing.CustomCSS
				}
				if !fieldWasSent("MetaSchema") {
					editor.MetaSchema = existing.MetaSchema
				}
			}
			result, err = ctx.UpdateCategory(&editor)
		} else {
			result, err = ctx.CreateCategory(&editor.CategoryCreator)
		}

		if err != nil {
			redirectTarget := "/category/new"
			if editor.ID != 0 {
				redirectTarget = fmt.Sprintf("/category/edit?id=%d", editor.ID)
			}
			http_utils.HandleFormErrorWithStatus(w, r, redirectTarget, err, r.PostForm, updateErrorStatus(err, http.StatusBadRequest))
			return
		}

		type hasID interface{ GetId() uint }
		if entity, ok := result.(hasID); ok {
			redirectURL := "/category?id=" + strconv.Itoa(int(entity.GetId()))
			if http_utils.RedirectIfHTMLAccepted(w, r, redirectURL) {
				return
			}
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(result)
	}
}

// CreateResourceCategoryHandler returns a handler that creates or updates resource categories.
// For update requests, pre-fills unset fields from the existing entity so that
// partial updates (both JSON and form-encoded) don't clear unsent fields.
func CreateResourceCategoryHandler(writer contracts.ResourceCategoryWriter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Request-scope so CreatedByUserId is stamped with the acting user.
		writer := withRequestContext(writer, r).(contracts.ResourceCategoryWriter)
		var editor query_models.ResourceCategoryEditor
		var sentFields map[string]bool

		if strings.HasPrefix(r.Header.Get("Content-type"), constants.JSON) {
			bodyBytes, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				http_utils.HandleError(readErr, w, r, http.StatusBadRequest)
				return
			}
			if err := json.Unmarshal(bodyBytes, &editor); err != nil {
				http_utils.HandleError(err, w, r, http.StatusBadRequest)
				return
			}
			var raw map[string]json.RawMessage
			_ = json.Unmarshal(bodyBytes, &raw)
			sentFields = make(map[string]bool, len(raw))
			for k := range raw {
				sentFields[k] = true
			}
		} else {
			if err := tryFillStructValuesFromRequest(&editor, r); err != nil {
				http_utils.HandleError(err, w, r, http.StatusBadRequest)
				return
			}
		}

		var result any
		var err error

		if editor.ID != 0 {
			// Pre-populate unset fields from the existing resource category so
			// partial updates don't clear them. For JSON, use sentFields to
			// distinguish absent vs explicitly empty. For form-encoded, use formHasField.
			existing, getErr := writer.GetResourceCategory(editor.ID)
			if getErr == nil {
				fieldWasSent := func(field string) bool {
					if sentFields != nil {
						return sentFields[field]
					}
					return formHasField(r, field)
				}
				if !fieldWasSent("Name") && existing.Name != "" {
					editor.Name = existing.Name
				}
				if !fieldWasSent("Description") {
					editor.Description = existing.Description
				}
				if !fieldWasSent("CustomHeader") {
					editor.CustomHeader = existing.CustomHeader
				}
				if !fieldWasSent("CustomHeaderCSS") {
					editor.CustomHeaderCSS = existing.CustomHeaderCSS
				}
				if !fieldWasSent("CustomSidebar") {
					editor.CustomSidebar = existing.CustomSidebar
				}
				if !fieldWasSent("CustomSidebarCSS") {
					editor.CustomSidebarCSS = existing.CustomSidebarCSS
				}
				if !fieldWasSent("CustomSummary") {
					editor.CustomSummary = existing.CustomSummary
				}
				if !fieldWasSent("CustomSummaryCSS") {
					editor.CustomSummaryCSS = existing.CustomSummaryCSS
				}
				if !fieldWasSent("CustomAvatar") {
					editor.CustomAvatar = existing.CustomAvatar
				}
				if !fieldWasSent("CustomAvatarCSS") {
					editor.CustomAvatarCSS = existing.CustomAvatarCSS
				}
				if !fieldWasSent("CustomListHeader") {
					editor.CustomListHeader = existing.CustomListHeader
				}
				if !fieldWasSent("CustomListHeaderCSS") {
					editor.CustomListHeaderCSS = existing.CustomListHeaderCSS
				}
				if !fieldWasSent("CustomDetailFooter") {
					editor.CustomDetailFooter = existing.CustomDetailFooter
				}
				if !fieldWasSent("CustomDetailFooterCSS") {
					editor.CustomDetailFooterCSS = existing.CustomDetailFooterCSS
				}
				if !fieldWasSent("CustomListFooter") {
					editor.CustomListFooter = existing.CustomListFooter
				}
				if !fieldWasSent("CustomListFooterCSS") {
					editor.CustomListFooterCSS = existing.CustomListFooterCSS
				}
				if !fieldWasSent("CustomHoverCard") {
					editor.CustomHoverCard = existing.CustomHoverCard
				}
				if !fieldWasSent("CustomHoverCardCSS") {
					editor.CustomHoverCardCSS = existing.CustomHoverCardCSS
				}
				if !fieldWasSent("CustomPanelSummary") {
					editor.CustomPanelSummary = existing.CustomPanelSummary
				}
				if !fieldWasSent("CustomPanelSummaryCSS") {
					editor.CustomPanelSummaryCSS = existing.CustomPanelSummaryCSS
				}
				if !fieldWasSent("CustomDetailBody") {
					editor.CustomDetailBody = existing.CustomDetailBody
				}
				if !fieldWasSent("CustomDetailBodyCSS") {
					editor.CustomDetailBodyCSS = existing.CustomDetailBodyCSS
				}
				if !fieldWasSent("CustomRelatedEntities") {
					editor.CustomRelatedEntities = existing.CustomRelatedEntities
				}
				if !fieldWasSent("CustomRelatedEntitiesCSS") {
					editor.CustomRelatedEntitiesCSS = existing.CustomRelatedEntitiesCSS
				}
				if !fieldWasSent("CustomSidebarFooter") {
					editor.CustomSidebarFooter = existing.CustomSidebarFooter
				}
				if !fieldWasSent("CustomSidebarFooterCSS") {
					editor.CustomSidebarFooterCSS = existing.CustomSidebarFooterCSS
				}
				if !fieldWasSent("CustomCardFooter") {
					editor.CustomCardFooter = existing.CustomCardFooter
				}
				if !fieldWasSent("CustomCardFooterCSS") {
					editor.CustomCardFooterCSS = existing.CustomCardFooterCSS
				}
				if !fieldWasSent("CustomCalendarEntry") {
					editor.CustomCalendarEntry = existing.CustomCalendarEntry
				}
				if !fieldWasSent("CustomCalendarEntryCSS") {
					editor.CustomCalendarEntryCSS = existing.CustomCalendarEntryCSS
				}
				if !fieldWasSent("CustomListEmpty") {
					editor.CustomListEmpty = existing.CustomListEmpty
				}
				if !fieldWasSent("CustomListEmptyCSS") {
					editor.CustomListEmptyCSS = existing.CustomListEmptyCSS
				}
				if !fieldWasSent("CustomFormGuide") {
					editor.CustomFormGuide = existing.CustomFormGuide
				}
				if !fieldWasSent("CustomFormGuideCSS") {
					editor.CustomFormGuideCSS = existing.CustomFormGuideCSS
				}
				if !fieldWasSent("CustomDetailTitle") {
					editor.CustomDetailTitle = existing.CustomDetailTitle
				}
				if !fieldWasSent("CustomDetailTitleCSS") {
					editor.CustomDetailTitleCSS = existing.CustomDetailTitleCSS
				}
				if !fieldWasSent("CustomDetailDescription") {
					editor.CustomDetailDescription = existing.CustomDetailDescription
				}
				if !fieldWasSent("CustomDetailDescriptionCSS") {
					editor.CustomDetailDescriptionCSS = existing.CustomDetailDescriptionCSS
				}
				if !fieldWasSent("CustomCardTitle") {
					editor.CustomCardTitle = existing.CustomCardTitle
				}
				if !fieldWasSent("CustomCardTitleCSS") {
					editor.CustomCardTitleCSS = existing.CustomCardTitleCSS
				}
				if !fieldWasSent("CustomCardDescription") {
					editor.CustomCardDescription = existing.CustomCardDescription
				}
				if !fieldWasSent("CustomCardDescriptionCSS") {
					editor.CustomCardDescriptionCSS = existing.CustomCardDescriptionCSS
				}
				if !fieldWasSent("CustomEntityPickerResult") {
					editor.CustomEntityPickerResult = existing.CustomEntityPickerResult
				}
				if !fieldWasSent("CustomEntityPickerResultCSS") {
					editor.CustomEntityPickerResultCSS = existing.CustomEntityPickerResultCSS
				}
				if !fieldWasSent("CustomPreview") {
					editor.CustomPreview = existing.CustomPreview
				}
				if !fieldWasSent("CustomPreviewCSS") {
					editor.CustomPreviewCSS = existing.CustomPreviewCSS
				}
				if !fieldWasSent("CustomDetailPreview") {
					editor.CustomDetailPreview = existing.CustomDetailPreview
				}
				if !fieldWasSent("CustomDetailPreviewCSS") {
					editor.CustomDetailPreviewCSS = existing.CustomDetailPreviewCSS
				}
				if !fieldWasSent("CustomCardPreview") {
					editor.CustomCardPreview = existing.CustomCardPreview
				}
				if !fieldWasSent("CustomCardPreviewCSS") {
					editor.CustomCardPreviewCSS = existing.CustomCardPreviewCSS
				}
				if !fieldWasSent("CustomLightbox") {
					editor.CustomLightbox = existing.CustomLightbox
				}
				if !fieldWasSent("CustomLightboxCSS") {
					editor.CustomLightboxCSS = existing.CustomLightboxCSS
				}
				if !fieldWasSent("CustomCell") {
					editor.CustomCell = existing.CustomCell
				}
				if !fieldWasSent("CustomCellCSS") {
					editor.CustomCellCSS = existing.CustomCellCSS
				}
				if !fieldWasSent("CustomCellHeader") {
					editor.CustomCellHeader = existing.CustomCellHeader
				}
				if !fieldWasSent("CustomCellHeaderCSS") {
					editor.CustomCellHeaderCSS = existing.CustomCellHeaderCSS
				}
				if !fieldWasSent("CustomMRQLResult") {
					editor.CustomMRQLResult = existing.CustomMRQLResult
				}
				if !fieldWasSent("CustomMRQLResultCSS") {
					editor.CustomMRQLResultCSS = existing.CustomMRQLResultCSS
				}
				if !fieldWasSent("CustomCSS") {
					editor.CustomCSS = existing.CustomCSS
				}
				if !fieldWasSent("MetaSchema") {
					editor.MetaSchema = existing.MetaSchema
				}
				if !fieldWasSent("AutoDetectRules") {
					editor.AutoDetectRules = existing.AutoDetectRules
				}
			}
			result, err = writer.UpdateResourceCategory(&editor)
		} else {
			result, err = writer.CreateResourceCategory(&editor.ResourceCategoryCreator)
		}

		if err != nil {
			redirectTarget := "/resourceCategory/new"
			if editor.ID != 0 {
				redirectTarget = fmt.Sprintf("/resourceCategory/edit?id=%d", editor.ID)
			}
			http_utils.HandleFormErrorWithStatus(w, r, redirectTarget, err, r.PostForm, updateErrorStatus(err, http.StatusBadRequest))
			return
		}

		type hasID interface{ GetId() uint }
		if entity, ok := result.(hasID); ok {
			if http_utils.RedirectIfHTMLAccepted(w, r, "/resourceCategory?id="+strconv.Itoa(int(entity.GetId()))) {
				return
			}
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(result)
	}
}

// CreateQueryHandler returns a handler that creates or updates queries.
// For updates, it handles form-vs-JSON partial update semantics: form
// submissions can clear the Template field, while partial JSON updates
// (e.g. CLI --name only) preserve unset fields.
func CreateQueryHandler(ctx interface {
	contracts.QueryWriter
	contracts.QueryReader
}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		effectiveCtx := withRequestContext(ctx, r).(interface {
			contracts.QueryWriter
			contracts.QueryReader
		})

		var editor query_models.QueryEditor
		if err := tryFillStructValuesFromRequest(&editor, r); err != nil {
			http_utils.HandleError(err, w, r, http.StatusBadRequest)
			return
		}

		var result any
		var err error

		if editor.ID != 0 {
			// Pre-populate unset fields from the existing query so partial
			// JSON updates don't clear them.
			existing, getErr := effectiveCtx.GetQuery(editor.ID)
			if getErr == nil {
				if strings.TrimSpace(editor.Name) == "" {
					editor.Name = existing.Name
				}
				if editor.Text == "" {
					editor.Text = existing.Text
				}
				if editor.Description == "" && !formHasField(r, "Description") {
					editor.Description = existing.Description
				}
				if editor.Template == "" && !formHasField(r, "Template") {
					editor.Template = existing.Template
				}
			}
			result, err = effectiveCtx.UpdateQuery(&editor)
		} else {
			result, err = effectiveCtx.CreateQuery(&editor.QueryCreator)
		}

		if err != nil {
			http_utils.HandleError(err, w, r, updateErrorStatus(err, http.StatusBadRequest))
			return
		}

		type hasID interface{ GetId() uint }
		if entity, ok := result.(hasID); ok {
			redirectURL := "/query?id=" + strconv.Itoa(int(entity.GetId()))
			if http_utils.RedirectIfHTMLAccepted(w, r, redirectURL) {
				return
			}
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(result)
	}
}
