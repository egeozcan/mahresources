package template_context_providers

import (
	"fmt"
	"github.com/flosch/pongo2/v8"
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/mrql"
	"mahresources/server/http_utils"
	"mahresources/server/template_handlers/template_entities"
	"net/http"
	"strconv"
	"strings"
)

// loadNoteList reads the rows of a list page, their count and their tags. An
// error in one of them returns none.
func loadNoteList(context NotePageContext, query *query_models.NoteQuery, offset, limit int, withNotes bool) (notes []models.Note, count int64, tags []application_context.PopularTag, err error) {
	if withNotes {
		if notes, err = context.GetNotes(offset, limit, query); err != nil {
			return nil, 0, nil, err
		}
	}
	if count, err = context.GetNoteCount(query); err != nil {
		return nil, 0, nil, err
	}
	if tags, err = context.GetPopularNoteTags(query); err != nil {
		return nil, 0, nil, err
	}
	return notes, count, tags, nil
}

func NoteListContextProvider(context NotePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		page := http_utils.GetPageParameter(request)
		resultsPerPage := getResultsPerPage(request, constants.MaxResultsPerPage)
		offset := (page - 1) * int64(resultsPerPage)
		var query query_models.NoteQuery
		err := decoder.Decode(&query, request.URL.Query())
		query_models.FillMetaQueryFromRequest(request, &query)
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// Package 5 filter bar: fail closed on a bad MRQL expression.
		mrqlError := ""
		if fe := context.CheckMRQLFilter(mrql.EntityNote, query.MRQL); fe != nil {
			mrqlError = fe.Error()
		}

		cards := make([]models.Note, 0)
		var noteCount int64
		var popularTags []application_context.PopularTag
		if mrqlError == "" {
			var notes []models.Note
			notes, noteCount, popularTags, err = loadNoteList(context, &query, int(offset), resultsPerPage, true)
			if mrqlError = mrqlFilterErrorText(err); err != nil && mrqlError == "" {
				return addErrContext(err, baseContext)
			}

			// BH-038: strip ShareToken (and Blocks, which the list card never needs)
			// from the list payload before it reaches the template. partials/note.tpl
			// serializes `entity|json` into every card's Alpine x-data attribute;
			// leaving ShareToken in place leaked plaintext tokens into the rendered
			// HTML of /notes, and via the same provider /notes.json. A shallow copy
			// is taken per note so the upstream GORM session isn't mutated.
			for _, n := range notes {
				copy := n
				hasShare := copy.ShareToken != nil && *copy.ShareToken != ""
				copy.ShareToken = nil
				copy.Blocks = nil
				copy.HasShare = hasShare
				cards = append(cards, copy)
			}
		}
		if mrqlError != "" {
			popularTags = []application_context.PopularTag{}
		}

		// WS6 68/146: an out-of-range ?page= redirects to the last real page
		// instead of rendering blank under a footer that offers pages it has.
		if redirect := outOfRangePageRedirect(request, noteCount, resultsPerPage, page); redirect != nil {
			return redirect
		}

		pagination, err := template_entities.GeneratePagination(request.URL.String(), noteCount, resultsPerPage, int(page))

		if err != nil {
			return addErrContext(err, baseContext)
		}

		tags, err := context.GetTagsWithIds(&query.Tags, 0)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		groups, err := context.GetGroupsWithIds(&query.Groups)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		owners, err := context.GetGroupsWithIds(&[]uint{query.OwnerId})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		singleTypeID := query_models.SingleTaxonomy(query.NoteTypeId, query.NoteTypeIds)
		noteTypes, err := context.GetNoteTypesWithIds([]uint{singleTypeID})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// listHeaderCarrier is the single note type the list is filtered to (or nil).
		// It drives the shared customListHeader.tpl partial, which renders the note
		// type's CustomListHeader slot against the note type itself.
		var listHeaderCarrier *models.NoteType
		if singleTypeID != 0 && len(noteTypes) == 1 {
			listHeaderCarrier = &noteTypes[0]
		}

		noteIDs := make([]uint, 0, len(cards))
		for i := range cards {
			noteIDs = append(noteIDs, cards[i].ID)
		}

		return pongo2.Context{
			"pageTitle":  "Notes",
			"notes":      cards,
			"groups":     groups,
			"owners":     owners,
			"pagination": pagination,
			// The mass-edit panel's "edit all N results" reads this.
			"totalCount":          noteCount,
			"massEditEntity":      "note",
			"massEditMetaKeysUrl": "/v1/notes/meta/keys",
			"mrqlError":           mrqlError,
			"tags":                tags,
			"popularTags":         popularTags,
			"noteTypes":           noteTypes,
			"listTaxonomyID":      singleTypeID,
			"listHeaderCarrier":   listHeaderCarrier,
			"parsedQuery":         query,
			"action": template_entities.Entry{
				Name: "Create",
				Url:  "/note/new",
			},
			"sortMetaSupported": true,
			"sortValues": createSortCols([]SortColumn{
				{Name: "Created", Value: "created_at"},
				{Name: "Name", Value: "name"},
				{Name: "Updated", Value: "updated_at"},
			}, query.SortBy),
			"displayOptions": getPathExtensionOptions(request.URL, &[]*SelectOption{
				{Title: "List", Link: "/notes"},
				{Title: "Timeline", Link: "/notes/timeline"},
				{Title: "Calendar", Link: "/notes/calendar"},
			}),
		}.Update(batchConflictContext(context, models.SchemaEntityNote, noteIDs)).Update(baseContext)
	}
}

func NoteTimelineContextProvider(context NotePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.NoteQuery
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

		groups, err := context.GetGroupsWithIds(&query.Groups)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		owners, err := context.GetGroupsWithIds(&[]uint{query.OwnerId})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		singleTypeID := query_models.SingleTaxonomy(query.NoteTypeId, query.NoteTypeIds)
		noteTypes, err := context.GetNoteTypesWithIds([]uint{singleTypeID})

		if err != nil {
			return addErrContext(err, baseContext)
		}

		mrqlError := ""
		if fe := context.CheckMRQLFilter(mrql.EntityNote, query.MRQL); fe != nil {
			mrqlError = fe.Error()
		}

		var noteCount int64
		var popularTags []application_context.PopularTag
		if mrqlError == "" {
			_, noteCount, popularTags, err = loadNoteList(context, &query, 0, 0, false)
			if mrqlError = mrqlFilterErrorText(err); err != nil && mrqlError == "" {
				return addErrContext(err, baseContext)
			}
		}
		if mrqlError != "" {
			popularTags = []application_context.PopularTag{}
		}

		var listHeaderCarrier *models.NoteType
		if singleTypeID != 0 && len(noteTypes) == 1 {
			listHeaderCarrier = &noteTypes[0]
		}

		return pongo2.Context{
			"pageTitle":           "Notes - Timeline",
			"totalCount":          noteCount,
			"massEditEntity":      "note",
			"massEditMetaKeysUrl": "/v1/notes/meta/keys",
			"groups":              groups,
			"owners":              owners,
			"mrqlError":           mrqlError,
			"tags":                tags,
			"popularTags":         popularTags,
			"noteTypes":           noteTypes,
			"listHeaderCarrier":   listHeaderCarrier,
			"parsedQuery":         query,
			"action": template_entities.Entry{
				Name: "Create",
				Url:  "/note/new",
			},
			"sortMetaSupported": true,
			"sortValues": createSortCols([]SortColumn{
				{Name: "Created", Value: "created_at"},
				{Name: "Name", Value: "name"},
				{Name: "Updated", Value: "updated_at"},
			}, query.SortBy),
			"displayOptions": getPathExtensionOptions(request.URL, &[]*SelectOption{
				{Title: "List", Link: "/notes"},
				{Title: "Timeline", Link: "/notes/timeline"},
				{Title: "Calendar", Link: "/notes/calendar"},
			}),
		}.Update(baseContext)
	}
}

func NoteCreateContextProvider(context NotePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		tplContext := pongo2.Context{
			"pageTitle": "Create Note",
		}.Update(StaticTemplateCtx(request))

		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())

		if err != nil || query.ID == 0 {
			var noteQuery query_models.NoteQuery
			err := decoder.Decode(&noteQuery, request.URL.Query())

			initialSchema := ""
			if err == nil {
				tplContext["note"] = noteQuery

				groups, _ := context.GetGroupsWithIds(&noteQuery.Groups)
				tags, _ := context.GetTagsWithIds(&noteQuery.Tags, 0)

				if noteQuery.OwnerId != 0 {
					owner, _ := context.GetGroup(noteQuery.OwnerId)
					tplContext["owner"] = []*models.Group{owner}
				}

				if noteQuery.NoteTypeId != 0 {
					noteTypes, _ := context.GetNoteTypesWithIds([]uint{noteQuery.NoteTypeId})
					tplContext["noteType"] = noteTypes
					if len(noteTypes) > 0 {
						initialSchema = noteTypes[0].MetaSchema
					}
				}

				tplContext["groups"] = groups
				tplContext["tags"] = tags
			}
			tplContext["initialSchema"] = initialSchema
			tplContext["initialMeta"] = resolveSubmittedMeta(request.URL.Query().Get("Meta"), nil)

			return tplContext
		}

		note, err := context.GetNote(query.ID)

		if err != nil {
			return addErrContext(err, tplContext)
		}

		// A reader who cannot edit still reaches this form (GET is capRead), and
		// its JSON variant serializes the note: calendar sources and app drafts
		// are for editors (WithoutEditorContent).
		if !auth.PrincipalFromContext(request.Context()).CanWrite() {
			note = models.NoteWithoutEditorContent(note)
		}

		tplContext["note"] = note
		tplContext["pageTitle"] = "Edit Note"
		tplContext["tags"] = &note.Tags
		tplContext["groups"] = &note.Groups
		tplContext["entitySchemaConflict"] = entityConflictRecord(context, models.SchemaEntityNote, note.ID)

		if note.OwnerId != nil {
			ownerEntity, err := context.GetGroup(*note.OwnerId)

			if err == nil {
				tplContext["owner"] = []*models.Group{ownerEntity}
			}
		}

		initialSchema := ""
		if submittedNTID := http_utils.GetUIntQueryParameter(request, "NoteTypeId", 0); submittedNTID != 0 {
			if noteType, ntErr := context.GetNoteType(submittedNTID); ntErr == nil {
				tplContext["noteType"] = []*models.NoteType{noteType}
				initialSchema = noteType.MetaSchema
			}
		} else if note.NoteTypeId != nil {
			noteType, err := context.GetNoteType(*note.NoteTypeId)
			if err == nil {
				tplContext["noteType"] = []*models.NoteType{noteType}
				initialSchema = noteType.MetaSchema
			}
		}
		tplContext["initialSchema"] = initialSchema
		tplContext["initialMeta"] = resolveSubmittedMeta(request.URL.Query().Get("Meta"), note.Meta)

		return tplContext
	}
}

func NoteContextProvider(context NotePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		note, err := context.GetNote(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// BH-033: only emit an absolute share URL when the operator has
		// explicitly configured SHARE_PUBLIC_URL. The old fallback concatenated
		// ShareBindAddress + SharePort into http://<bind>:<port>, which is wrong
		// for every non-loopback deployment: 127.0.0.1, 0.0.0.0, internal
		// 10.x/192.168.x IPs, container IPs, and internal hostnames all
		// produce URLs that won't resolve for any external recipient. When
		// unset, shareBaseUrl stays empty and the template surfaces a warning
		// so the admin knows why the sidebar is degraded.
		shareEnabled := context.ShareEnabled()
		// Finding 51: ShareEnabled() is false when the share server failed to come
		// up, which correctly hides the Share action — but a note that is *already*
		// shared must still be revocable, and the reader deserves to be told the
		// link is dead rather than watching the whole panel disappear.
		shareConfigured := context.ShareConfigured()
		shareBaseUrl := ""
		shareUrlConfigured := false
		if rawURL := context.Settings().SharePublicURL(); rawURL != "" {
			shareBaseUrl = strings.TrimRight(rawURL, "/")
			shareUrlConfigured = true
		}

		// #107: the share token is a bearer credential, disclosed only to a
		// principal that may share the note (the capability POST /v1/note/share
		// demands). Anyone else gets a copy without it, used for both note and
		// mainEntity so a note type's custom template cannot print it either;
		// HasShare (set by AfterFind) still drives the Shared badge.
		// #156: a group-limited writer is handed an existing token only if it
		// shared the note itself (ShareTokenFor), and otherwise gets the same
		// badge-only share panel. It is still a writer: canWrite, not canShare,
		// decides the note app editor, which needs the link for nothing but the
		// copy control.
		canWrite := auth.PrincipalFromContext(request.Context()).CanWrite()
		canShare := canWrite && (note.ShareToken == nil || context.ShareTokenFor(note) != nil)
		if !canShare {
			stripped := *note
			stripped.ShareToken = nil
			note = &stripped
		}
		if !canWrite {
			// App drafts and calendar sources are for editors (WithoutEditorContent).
			note = models.NoteWithoutEditorContent(note)
		}

		var sectionConfig models.NoteSectionConfig
		displayType := "Note"
		if note.NoteType != nil {
			sectionConfig = models.ResolveNoteSectionConfig(&note.NoteType.SectionConfig)
			if strings.TrimSpace(note.NoteType.Name) != "" {
				displayType = note.NoteType.Name
			}
		} else {
			sectionConfig = models.ResolveNoteSectionConfig(nil)
		}

		return pongo2.Context{
			"pageTitle": displayType + ": " + note.GetName(),
			"prefix":    displayType,
			"note":      note,
			"sc":        sectionConfig,
			"action": template_entities.Entry{
				Name: "Edit",
				Url:  "/note/edit?id=" + strconv.Itoa(int(query.ID)),
			},
			"deleteAction": template_entities.Entry{
				Name: "Delete",
				Url:  fmt.Sprintf("/v1/note/delete?Id=%v", note.ID),
			},
			"mainEntity":           note,
			"mainEntityType":       "note",
			"entitySchemaConflict": entityConflictRecord(context, models.SchemaEntityNote, note.ID),
			"shareEnabled":         shareEnabled,
			"shareConfigured":      shareConfigured,
			"shareBaseUrl":         shareBaseUrl,
			"shareUrlConfigured":   shareUrlConfigured,
			"canShare":             canShare,
			"canWrite":             canWrite,
		}.Update(baseContext)
	}
}

func NoteTypeListContextProvider(context NotePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		page := http_utils.GetPageParameter(request)
		offset := (page - 1) * constants.MaxResultsPerPage
		var query query_models.NoteTypeQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		noteTypes, err := context.GetNoteTypes(&query, int(offset), constants.MaxResultsPerPage)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		noteTypesCount, err := context.GetNoteTypesCount(&query)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// WS6 68/146: an out-of-range ?page= redirects to the last real page
		// instead of rendering blank under a footer that offers pages it has.
		if redirect := outOfRangePageRedirect(request, noteTypesCount, constants.MaxResultsPerPage, page); redirect != nil {
			return redirect
		}

		pagination, err := template_entities.GeneratePagination(request.URL.String(), noteTypesCount, constants.MaxResultsPerPage, int(page))

		if err != nil {
			return addErrContext(err, baseContext)
		}

		return pongo2.Context{
			"pageTitle":  "Note Types",
			"noteTypes":  noteTypes,
			"pagination": pagination,
			"action": template_entities.Entry{
				Name: "Add",
				Url:  "/noteType/new",
			},
		}.Update(baseContext)
	}
}

func NoteTypeCreateContextProvider(context NotePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		tplContext := pongo2.Context{
			"pageTitle": "Create Note Type",
		}.Update(StaticTemplateCtx(request))

		var query query_models.EntityIdQuery
		if err := decoder.Decode(&query, request.URL.Query()); err != nil {
			return addErrContext(err, tplContext)
		}

		if query.ID == 0 {
			return tplContext
		}

		noteType, err := context.GetNoteType(query.ID)

		if err != nil {
			return addErrContext(err, tplContext)
		}

		tplContext["pageTitle"] = "Edit Note Type"
		tplContext["noteType"] = noteType
		tplContext.Update(carrierConflictContext(context, models.TemplateCarrierNoteType, noteType.ID, auth.PrincipalFromContext(request.Context()).CanEditorWrite()))

		return tplContext
	}
}

func NoteTypeContextProvider(context NotePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		var query query_models.EntityIdQuery
		err := decoder.Decode(&query, request.URL.Query())
		baseContext := StaticTemplateCtx(request)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		noteType, err := context.GetNoteType(query.ID)

		if err != nil {
			return addErrContext(err, baseContext)
		}

		// Fetch a bounded page of notes that use this type (plus a true total)
		// rather than rendering the unbounded preloaded association.
		noteQuery := &query_models.NoteQuery{NoteTypeId: noteType.ID}
		notes, err := context.GetNotes(0, constants.MaxResultsPerPage, noteQuery)
		if err != nil {
			return addErrContext(err, baseContext)
		}

		notesTotal, err := context.GetNoteCount(noteQuery)
		if err != nil {
			return addErrContext(err, baseContext)
		}

		noteIDs := make([]uint, 0, len(notes))
		for i := range notes {
			noteIDs = append(noteIDs, notes[i].ID)
		}

		return pongo2.Context{
			"pageTitle":  "Note Type: " + noteType.Name,
			"prefix":     "Note Type",
			"noteType":   noteType,
			"notes":      notes,
			"notesTotal": notesTotal,
			"action": template_entities.Entry{
				Name: "Edit",
				Url:  "/noteType/edit?id=" + strconv.Itoa(int(query.ID)),
			},
			"secondaryAction": template_entities.Entry{
				Name: "History",
				Url:  "/noteType/revisions?id=" + strconv.Itoa(int(query.ID)),
			},
			"deleteAction": template_entities.Entry{
				Name: "Delete",
				Url:  fmt.Sprintf("/v1/note/noteType/delete?Id=%v", noteType.ID),
			},
			"mainEntity":     noteType,
			"mainEntityType": "noteType",
		}.Update(batchConflictContext(context, models.SchemaEntityNote, noteIDs)).
			Update(carrierConflictContext(context, models.TemplateCarrierNoteType, noteType.ID, auth.PrincipalFromContext(request.Context()).CanEditorWrite())).
			Update(baseContext)
	}
}
