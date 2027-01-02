package api_handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"net/http"
	"strconv"
	"strings"
)

func GetNotesHandler(ctx contracts.NoteReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage
		var query query_models.NoteQuery

		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if notes, err := ctx.GetNotes(int(offset), constants.MaxResultsPerPage, &query); err != nil {
			if isMRQLFilterError(err) {
				http_utils.HandleError(err, writer, request, mrqlFilterErrorStatus(err))
				return
			}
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
		} else {
			http_utils.SetPaginationHeaders(writer, int(page), constants.MaxResultsPerPage, -1)
			writer.Header().Set("Content-Type", constants.JSON)
			_ = json.NewEncoder(writer).Encode(notes)
		}
	}
}

func GetNoteHandler(ctx contracts.NoteReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		id := uint(http_utils.GetIntQueryParameter(request, "id", 0))
		note, err := ctx.GetNote(id)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusNotFound)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		// App drafts and calendar sources are for editors (WithoutEditorContent).
		if !auth.PrincipalFromContext(request.Context()).CanWrite() {
			note = models.NoteWithoutEditorContent(note)
		}
		// The share token never serializes from models.Note (#107). This is its
		// one read disclosure, to principals that may share the note anyway: the
		// capability POST /v1/note/share demands, and a group-limited one gets an
		// existing token only as its recorded sharer (ShareTokenFor, #156). The embedded field shadowing
		// relies on models.Note having no MarshalJSON of its own.
		if auth.PrincipalFromContext(request.Context()).CanWrite() {
			_ = json.NewEncoder(writer).Encode(struct {
				*models.Note
				ShareToken *string `json:"shareToken,omitempty"`
			}{note, ctx.ShareTokenFor(note)})
			return
		}
		_ = json.NewEncoder(writer).Encode(note)
	}
}

func GetAddNoteHandler(ctx contracts.NoteWriteReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.NoteWriteReader)

		var queryVars = query_models.NoteEditor{}
		var sentFields map[string]bool

		// For JSON requests, buffer the body so we can detect which fields
		// were explicitly included (distinguishing absent vs. empty).
		if strings.HasPrefix(request.Header.Get("Content-type"), constants.JSON) {
			bodyBytes, readErr := io.ReadAll(request.Body)
			if readErr != nil {
				http_utils.HandleError(readErr, writer, request, http.StatusBadRequest)
				return
			}
			if err := json.Unmarshal(bodyBytes, &queryVars); err != nil {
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
			if err := tryFillStructValuesFromRequest(&queryVars, request); err != nil {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
		}

		// Pre-populate unset fields from the existing note so partial updates
		// don't clear them. For JSON, use sentFields to distinguish absent vs
		// explicitly empty. For form-encoded, use formHasField.
		if queryVars.ID != 0 {
			existing, getErr := effectiveCtx.GetNote(queryVars.ID)
			if getErr == nil {
				fieldWasSent := func(field string) bool {
					if sentFields != nil {
						return sentFields[field]
					}
					return formHasField(request, field)
				}
				if queryVars.Name == "" {
					queryVars.Name = existing.Name
				}
				if queryVars.Description == "" && !fieldWasSent("Description") {
					queryVars.Description = existing.Description
				}
				if queryVars.Meta == "" {
					queryVars.Meta = string(existing.Meta)
				}
				if queryVars.StartDate == "" && existing.StartDate != nil && !fieldWasSent("StartDate") {
					queryVars.StartDate = existing.StartDate.Format("2006-01-02T15:04")
				}
				if queryVars.EndDate == "" && existing.EndDate != nil && !fieldWasSent("EndDate") {
					queryVars.EndDate = existing.EndDate.Format("2006-01-02T15:04")
				}
				if queryVars.NoteTypeId == 0 && existing.NoteTypeId != nil && !formHasField(request, "NoteTypeId") {
					queryVars.NoteTypeId = *existing.NoteTypeId
				}
				if queryVars.OwnerId == 0 && existing.OwnerId != nil && !formHasField(request, "OwnerId") {
					queryVars.OwnerId = *existing.OwnerId
				}
				// Pre-populate nil association arrays so partial JSON updates
				// don't clear them. Explicit empty arrays ([]uint{}) are left
				// as-is, allowing intentional clearing.
				if queryVars.Tags == nil && len(existing.Tags) > 0 {
					queryVars.Tags = make([]uint, len(existing.Tags))
					for i, t := range existing.Tags {
						queryVars.Tags[i] = t.ID
					}
				}
				if queryVars.Groups == nil && len(existing.Groups) > 0 {
					queryVars.Groups = make([]uint, len(existing.Groups))
					for i, g := range existing.Groups {
						queryVars.Groups[i] = g.ID
					}
				}
				if queryVars.Resources == nil && len(existing.Resources) > 0 {
					queryVars.Resources = make([]uint, len(existing.Resources))
					for i, r := range existing.Resources {
						queryVars.Resources[i] = r.ID
					}
				}
			}
		}

		note, err := effectiveCtx.CreateOrUpdateNote(&queryVars)

		if err != nil {
			redirectTarget := "/note/new"
			if queryVars.ID != 0 {
				redirectTarget = fmt.Sprintf("/note/edit?id=%d", queryVars.ID)
			}
			http_utils.HandleFormErrorWithStatus(writer, request, redirectTarget, err, request.PostForm, updateErrorStatus(err, ownerFormErrorStatus(err)))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/note?id=%v", note.ID)) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(note)
	}
}

func GetRemoveNoteHandler(ctx contracts.NoteDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.NoteDeleter)

		id, err := getEntityIDStrict(request)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if id == 0 {
			http_utils.HandleError(fmt.Errorf("missing or invalid note ID"), writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.DeleteNote(id)
		if err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/notes") {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(map[string]uint{"id": id})
	}
}

func GetNoteMetaKeysHandler(ctx contracts.NoteMetaReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		keys, err := ctx.NoteMetaKeys()

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(keys)
	}
}

func GetNoteTypesHandler(ctx contracts.NoteTypeReader) func(http.ResponseWriter, *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage
		var query query_models.NoteTypeQuery
		err := decoder.Decode(&query, request.URL.Query())
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		noteTypes, err := ctx.GetNoteTypes(&query, int(offset), constants.MaxResultsPerPage)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		http_utils.SetPaginationHeaders(writer, int(page), constants.MaxResultsPerPage, -1)
		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(noteTypes)
	}
}

func GetAddNoteTypeHandler(ctx contracts.NoteTypeWriter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.NoteTypeWriter)

		var editor = query_models.NoteTypeEditor{}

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
			// For JSON partial updates, pre-fill absent fields from existing entity
			if editor.ID != 0 {
				var raw map[string]json.RawMessage
				_ = json.Unmarshal(bodyBytes, &raw)
				existing, getErr := effectiveCtx.GetNoteType(editor.ID)
				if getErr == nil {
					if _, sent := raw["Description"]; !sent {
						editor.Description = existing.Description
					}
					if _, sent := raw["CustomHeader"]; !sent {
						editor.CustomHeader = existing.CustomHeader
					}
					if _, sent := raw["CustomHeaderCSS"]; !sent {
						editor.CustomHeaderCSS = existing.CustomHeaderCSS
					}
					if _, sent := raw["CustomSidebar"]; !sent {
						editor.CustomSidebar = existing.CustomSidebar
					}
					if _, sent := raw["CustomSidebarCSS"]; !sent {
						editor.CustomSidebarCSS = existing.CustomSidebarCSS
					}
					if _, sent := raw["CustomSummary"]; !sent {
						editor.CustomSummary = existing.CustomSummary
					}
					if _, sent := raw["CustomSummaryCSS"]; !sent {
						editor.CustomSummaryCSS = existing.CustomSummaryCSS
					}
					if _, sent := raw["CustomAvatar"]; !sent {
						editor.CustomAvatar = existing.CustomAvatar
					}
					if _, sent := raw["CustomAvatarCSS"]; !sent {
						editor.CustomAvatarCSS = existing.CustomAvatarCSS
					}
					if _, sent := raw["CustomListHeader"]; !sent {
						editor.CustomListHeader = existing.CustomListHeader
					}
					if _, sent := raw["CustomListHeaderCSS"]; !sent {
						editor.CustomListHeaderCSS = existing.CustomListHeaderCSS
					}
					if _, sent := raw["CustomDetailFooter"]; !sent {
						editor.CustomDetailFooter = existing.CustomDetailFooter
					}
					if _, sent := raw["CustomDetailFooterCSS"]; !sent {
						editor.CustomDetailFooterCSS = existing.CustomDetailFooterCSS
					}
					if _, sent := raw["CustomListFooter"]; !sent {
						editor.CustomListFooter = existing.CustomListFooter
					}
					if _, sent := raw["CustomListFooterCSS"]; !sent {
						editor.CustomListFooterCSS = existing.CustomListFooterCSS
					}
					if _, sent := raw["CustomHoverCard"]; !sent {
						editor.CustomHoverCard = existing.CustomHoverCard
					}
					if _, sent := raw["CustomHoverCardCSS"]; !sent {
						editor.CustomHoverCardCSS = existing.CustomHoverCardCSS
					}
					if _, sent := raw["CustomPanelSummary"]; !sent {
						editor.CustomPanelSummary = existing.CustomPanelSummary
					}
					if _, sent := raw["CustomPanelSummaryCSS"]; !sent {
						editor.CustomPanelSummaryCSS = existing.CustomPanelSummaryCSS
					}
					if _, sent := raw["CustomDetailBody"]; !sent {
						editor.CustomDetailBody = existing.CustomDetailBody
					}
					if _, sent := raw["CustomDetailBodyCSS"]; !sent {
						editor.CustomDetailBodyCSS = existing.CustomDetailBodyCSS
					}
					if _, sent := raw["CustomRelatedEntities"]; !sent {
						editor.CustomRelatedEntities = existing.CustomRelatedEntities
					}
					if _, sent := raw["CustomRelatedEntitiesCSS"]; !sent {
						editor.CustomRelatedEntitiesCSS = existing.CustomRelatedEntitiesCSS
					}
					if _, sent := raw["CustomSidebarFooter"]; !sent {
						editor.CustomSidebarFooter = existing.CustomSidebarFooter
					}
					if _, sent := raw["CustomSidebarFooterCSS"]; !sent {
						editor.CustomSidebarFooterCSS = existing.CustomSidebarFooterCSS
					}
					if _, sent := raw["CustomCardFooter"]; !sent {
						editor.CustomCardFooter = existing.CustomCardFooter
					}
					if _, sent := raw["CustomCardFooterCSS"]; !sent {
						editor.CustomCardFooterCSS = existing.CustomCardFooterCSS
					}
					if _, sent := raw["CustomCalendarEntry"]; !sent {
						editor.CustomCalendarEntry = existing.CustomCalendarEntry
					}
					if _, sent := raw["CustomCalendarEntryCSS"]; !sent {
						editor.CustomCalendarEntryCSS = existing.CustomCalendarEntryCSS
					}
					if _, sent := raw["CustomListEmpty"]; !sent {
						editor.CustomListEmpty = existing.CustomListEmpty
					}
					if _, sent := raw["CustomListEmptyCSS"]; !sent {
						editor.CustomListEmptyCSS = existing.CustomListEmptyCSS
					}
					if _, sent := raw["CustomFormGuide"]; !sent {
						editor.CustomFormGuide = existing.CustomFormGuide
					}
					if _, sent := raw["CustomFormGuideCSS"]; !sent {
						editor.CustomFormGuideCSS = existing.CustomFormGuideCSS
					}
					if _, sent := raw["CustomShareHeader"]; !sent {
						editor.CustomShareHeader = existing.CustomShareHeader
					}
					if _, sent := raw["CustomShareHeaderCSS"]; !sent {
						editor.CustomShareHeaderCSS = existing.CustomShareHeaderCSS
					}
					if _, sent := raw["CustomShareFooter"]; !sent {
						editor.CustomShareFooter = existing.CustomShareFooter
					}
					if _, sent := raw["CustomShareFooterCSS"]; !sent {
						editor.CustomShareFooterCSS = existing.CustomShareFooterCSS
					}
					if _, sent := raw["CustomDetailTitle"]; !sent {
						editor.CustomDetailTitle = existing.CustomDetailTitle
					}
					if _, sent := raw["CustomDetailTitleCSS"]; !sent {
						editor.CustomDetailTitleCSS = existing.CustomDetailTitleCSS
					}
					if _, sent := raw["CustomDetailDescription"]; !sent {
						editor.CustomDetailDescription = existing.CustomDetailDescription
					}
					if _, sent := raw["CustomDetailDescriptionCSS"]; !sent {
						editor.CustomDetailDescriptionCSS = existing.CustomDetailDescriptionCSS
					}
					if _, sent := raw["CustomCardTitle"]; !sent {
						editor.CustomCardTitle = existing.CustomCardTitle
					}
					if _, sent := raw["CustomCardTitleCSS"]; !sent {
						editor.CustomCardTitleCSS = existing.CustomCardTitleCSS
					}
					if _, sent := raw["CustomCardDescription"]; !sent {
						editor.CustomCardDescription = existing.CustomCardDescription
					}
					if _, sent := raw["CustomCardDescriptionCSS"]; !sent {
						editor.CustomCardDescriptionCSS = existing.CustomCardDescriptionCSS
					}
					if _, sent := raw["ApplyTemplatesToShares"]; !sent {
						editor.ApplyTemplatesToShares = existing.ApplyTemplatesToShares
					}
					if _, sent := raw["CustomEntityPickerResult"]; !sent {
						editor.CustomEntityPickerResult = existing.CustomEntityPickerResult
					}
					if _, sent := raw["CustomEntityPickerResultCSS"]; !sent {
						editor.CustomEntityPickerResultCSS = existing.CustomEntityPickerResultCSS
					}
					if _, sent := raw["CustomMRQLResult"]; !sent {
						editor.CustomMRQLResult = existing.CustomMRQLResult
					}
					if _, sent := raw["CustomMRQLResultCSS"]; !sent {
						editor.CustomMRQLResultCSS = existing.CustomMRQLResultCSS
					}
					if _, sent := raw["CustomCSS"]; !sent {
						editor.CustomCSS = existing.CustomCSS
					}
					if _, sent := raw["MetaSchema"]; !sent {
						editor.MetaSchema = existing.MetaSchema
					}
				}
			}
		} else {
			if err := tryFillStructValuesFromRequest(&editor, request); err != nil {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
			// For form-encoded partial updates, pre-fill absent fields from
			// the existing entity so unsent fields are not wiped.
			if editor.ID != 0 {
				existing, getErr := effectiveCtx.GetNoteType(editor.ID)
				if getErr == nil {
					if editor.Description == "" && !formHasField(request, "Description") {
						editor.Description = existing.Description
					}
					if editor.CustomHeader == "" && !formHasField(request, "CustomHeader") {
						editor.CustomHeader = existing.CustomHeader
					}
					if editor.CustomHeaderCSS == "" && !formHasField(request, "CustomHeaderCSS") {
						editor.CustomHeaderCSS = existing.CustomHeaderCSS
					}
					if editor.CustomSidebar == "" && !formHasField(request, "CustomSidebar") {
						editor.CustomSidebar = existing.CustomSidebar
					}
					if editor.CustomSidebarCSS == "" && !formHasField(request, "CustomSidebarCSS") {
						editor.CustomSidebarCSS = existing.CustomSidebarCSS
					}
					if editor.CustomSummary == "" && !formHasField(request, "CustomSummary") {
						editor.CustomSummary = existing.CustomSummary
					}
					if editor.CustomSummaryCSS == "" && !formHasField(request, "CustomSummaryCSS") {
						editor.CustomSummaryCSS = existing.CustomSummaryCSS
					}
					if editor.CustomAvatar == "" && !formHasField(request, "CustomAvatar") {
						editor.CustomAvatar = existing.CustomAvatar
					}
					if editor.CustomAvatarCSS == "" && !formHasField(request, "CustomAvatarCSS") {
						editor.CustomAvatarCSS = existing.CustomAvatarCSS
					}
					if editor.CustomListHeader == "" && !formHasField(request, "CustomListHeader") {
						editor.CustomListHeader = existing.CustomListHeader
					}
					if editor.CustomListHeaderCSS == "" && !formHasField(request, "CustomListHeaderCSS") {
						editor.CustomListHeaderCSS = existing.CustomListHeaderCSS
					}
					if editor.CustomDetailFooter == "" && !formHasField(request, "CustomDetailFooter") {
						editor.CustomDetailFooter = existing.CustomDetailFooter
					}
					if editor.CustomDetailFooterCSS == "" && !formHasField(request, "CustomDetailFooterCSS") {
						editor.CustomDetailFooterCSS = existing.CustomDetailFooterCSS
					}
					if editor.CustomListFooter == "" && !formHasField(request, "CustomListFooter") {
						editor.CustomListFooter = existing.CustomListFooter
					}
					if editor.CustomListFooterCSS == "" && !formHasField(request, "CustomListFooterCSS") {
						editor.CustomListFooterCSS = existing.CustomListFooterCSS
					}
					if editor.CustomHoverCard == "" && !formHasField(request, "CustomHoverCard") {
						editor.CustomHoverCard = existing.CustomHoverCard
					}
					if editor.CustomHoverCardCSS == "" && !formHasField(request, "CustomHoverCardCSS") {
						editor.CustomHoverCardCSS = existing.CustomHoverCardCSS
					}
					if editor.CustomPanelSummary == "" && !formHasField(request, "CustomPanelSummary") {
						editor.CustomPanelSummary = existing.CustomPanelSummary
					}
					if editor.CustomPanelSummaryCSS == "" && !formHasField(request, "CustomPanelSummaryCSS") {
						editor.CustomPanelSummaryCSS = existing.CustomPanelSummaryCSS
					}
					if editor.CustomDetailBody == "" && !formHasField(request, "CustomDetailBody") {
						editor.CustomDetailBody = existing.CustomDetailBody
					}
					if editor.CustomDetailBodyCSS == "" && !formHasField(request, "CustomDetailBodyCSS") {
						editor.CustomDetailBodyCSS = existing.CustomDetailBodyCSS
					}
					if editor.CustomRelatedEntities == "" && !formHasField(request, "CustomRelatedEntities") {
						editor.CustomRelatedEntities = existing.CustomRelatedEntities
					}
					if editor.CustomRelatedEntitiesCSS == "" && !formHasField(request, "CustomRelatedEntitiesCSS") {
						editor.CustomRelatedEntitiesCSS = existing.CustomRelatedEntitiesCSS
					}
					if editor.CustomSidebarFooter == "" && !formHasField(request, "CustomSidebarFooter") {
						editor.CustomSidebarFooter = existing.CustomSidebarFooter
					}
					if editor.CustomSidebarFooterCSS == "" && !formHasField(request, "CustomSidebarFooterCSS") {
						editor.CustomSidebarFooterCSS = existing.CustomSidebarFooterCSS
					}
					if editor.CustomCardFooter == "" && !formHasField(request, "CustomCardFooter") {
						editor.CustomCardFooter = existing.CustomCardFooter
					}
					if editor.CustomCardFooterCSS == "" && !formHasField(request, "CustomCardFooterCSS") {
						editor.CustomCardFooterCSS = existing.CustomCardFooterCSS
					}
					if editor.CustomCalendarEntry == "" && !formHasField(request, "CustomCalendarEntry") {
						editor.CustomCalendarEntry = existing.CustomCalendarEntry
					}
					if editor.CustomCalendarEntryCSS == "" && !formHasField(request, "CustomCalendarEntryCSS") {
						editor.CustomCalendarEntryCSS = existing.CustomCalendarEntryCSS
					}
					if editor.CustomListEmpty == "" && !formHasField(request, "CustomListEmpty") {
						editor.CustomListEmpty = existing.CustomListEmpty
					}
					if editor.CustomListEmptyCSS == "" && !formHasField(request, "CustomListEmptyCSS") {
						editor.CustomListEmptyCSS = existing.CustomListEmptyCSS
					}
					if editor.CustomFormGuide == "" && !formHasField(request, "CustomFormGuide") {
						editor.CustomFormGuide = existing.CustomFormGuide
					}
					if editor.CustomFormGuideCSS == "" && !formHasField(request, "CustomFormGuideCSS") {
						editor.CustomFormGuideCSS = existing.CustomFormGuideCSS
					}
					if editor.CustomShareHeader == "" && !formHasField(request, "CustomShareHeader") {
						editor.CustomShareHeader = existing.CustomShareHeader
					}
					if editor.CustomShareHeaderCSS == "" && !formHasField(request, "CustomShareHeaderCSS") {
						editor.CustomShareHeaderCSS = existing.CustomShareHeaderCSS
					}
					if editor.CustomShareFooter == "" && !formHasField(request, "CustomShareFooter") {
						editor.CustomShareFooter = existing.CustomShareFooter
					}
					if editor.CustomShareFooterCSS == "" && !formHasField(request, "CustomShareFooterCSS") {
						editor.CustomShareFooterCSS = existing.CustomShareFooterCSS
					}
					if editor.CustomDetailTitle == "" && !formHasField(request, "CustomDetailTitle") {
						editor.CustomDetailTitle = existing.CustomDetailTitle
					}
					if editor.CustomDetailTitleCSS == "" && !formHasField(request, "CustomDetailTitleCSS") {
						editor.CustomDetailTitleCSS = existing.CustomDetailTitleCSS
					}
					if editor.CustomDetailDescription == "" && !formHasField(request, "CustomDetailDescription") {
						editor.CustomDetailDescription = existing.CustomDetailDescription
					}
					if editor.CustomDetailDescriptionCSS == "" && !formHasField(request, "CustomDetailDescriptionCSS") {
						editor.CustomDetailDescriptionCSS = existing.CustomDetailDescriptionCSS
					}
					if editor.CustomCardTitle == "" && !formHasField(request, "CustomCardTitle") {
						editor.CustomCardTitle = existing.CustomCardTitle
					}
					if editor.CustomCardTitleCSS == "" && !formHasField(request, "CustomCardTitleCSS") {
						editor.CustomCardTitleCSS = existing.CustomCardTitleCSS
					}
					if editor.CustomCardDescription == "" && !formHasField(request, "CustomCardDescription") {
						editor.CustomCardDescription = existing.CustomCardDescription
					}
					if editor.CustomCardDescriptionCSS == "" && !formHasField(request, "CustomCardDescriptionCSS") {
						editor.CustomCardDescriptionCSS = existing.CustomCardDescriptionCSS
					}
					// ApplyTemplatesToShares is a bool, so absence can't be detected by
					// a zero-value check (unchecked and omitted both decode to false).
					// The full edit form always sends the field (hidden false companion),
					// so a missing field means a partial update: preserve the opt-in
					// rather than silently turning it off.
					if !formHasField(request, "ApplyTemplatesToShares") {
						editor.ApplyTemplatesToShares = existing.ApplyTemplatesToShares
					}
					if !formHasField(request, "CustomEntityPickerResult") {
						editor.CustomEntityPickerResult = existing.CustomEntityPickerResult
					}
					if !formHasField(request, "CustomEntityPickerResultCSS") {
						editor.CustomEntityPickerResultCSS = existing.CustomEntityPickerResultCSS
					}
					if editor.CustomMRQLResult == "" && !formHasField(request, "CustomMRQLResult") {
						editor.CustomMRQLResult = existing.CustomMRQLResult
					}
					if editor.CustomMRQLResultCSS == "" && !formHasField(request, "CustomMRQLResultCSS") {
						editor.CustomMRQLResultCSS = existing.CustomMRQLResultCSS
					}
					if editor.CustomCSS == "" && !formHasField(request, "CustomCSS") {
						editor.CustomCSS = existing.CustomCSS
					}
					if editor.MetaSchema == "" && !formHasField(request, "MetaSchema") {
						editor.MetaSchema = existing.MetaSchema
					}
				}
			}
		}

		noteType, err := effectiveCtx.CreateOrUpdateNoteType(&editor)

		if err != nil {
			redirectTarget := "/noteType/new"
			if editor.ID != 0 {
				redirectTarget = fmt.Sprintf("/noteType/edit?id=%d", editor.ID)
			}
			http_utils.HandleFormErrorWithStatus(writer, request, redirectTarget, err, request.PostForm, updateErrorStatus(err, http.StatusBadRequest))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/noteType?id="+strconv.Itoa(int(noteType.ID))) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(noteType)
	}
}

func GetRemoveNoteTypeHandler(ctx contracts.NoteTypeDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.NoteTypeDeleter)

		id, err := getEntityIDStrict(request)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if id == 0 {
			http_utils.HandleError(fmt.Errorf("missing or invalid note type ID"), writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.DeleteNoteType(id)
		if err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/noteTypes") {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(&models.NoteType{ID: id})
	}
}

func GetAddTagsToNotesHandler(ctx contracts.BulkNoteTagEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.BulkEditQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = ctx.BulkAddTagsToNotes(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/notes") {
			writeJSONOk(writer)
		}
	}
}

func GetRemoveTagsFromNotesHandler(ctx contracts.BulkNoteTagEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.BulkEditQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = ctx.BulkRemoveTagsFromNotes(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/notes") {
			writeJSONOk(writer)
		}
	}
}

func GetAddGroupsToNotesHandler(ctx contracts.BulkNoteGroupEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.BulkEditQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = ctx.BulkAddGroupsToNotes(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/notes") {
			writeJSONOk(writer)
		}
	}
}

func GetAddMetaToNotesHandler(ctx contracts.BulkNoteMetaEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.BulkEditMetaQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = ctx.BulkAddMetaToNotes(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/notes") {
			writeJSONOk(writer)
		}
	}
}

func GetBulkDeleteNotesHandler(ctx contracts.NoteDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.NoteDeleter)

		var editor = query_models.BulkQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if len(editor.ID) == 0 {
			http_utils.HandleError(fmt.Errorf("at least one note ID is required"), writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.BulkDeleteNotes(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/notes") {
			writeJSONOk(writer)
		}
	}
}

// GetMassEditNotesHandler is the one mass-edit entry point for notes.
// On success it answers a browser form post with the same redirect the other
// bulk buttons give, and everything else with the MassEditResult body.
func GetMassEditNotesHandler(ctx contracts.MassNoteEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.MassNoteEditor)

		var query query_models.MassEditQuery
		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		result, err := effectiveCtx.MassEditNotes(&query)
		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/notes") {
			writer.Header().Set("Content-Type", constants.JSON)
			_ = json.NewEncoder(writer).Encode(result)
		}
	}
}
