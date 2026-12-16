package api_handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// uploadErrorDetail describes a single error from a multi-file upload request.
type uploadErrorDetail struct {
	Error      string `json:"error"`
	ResourceID uint   `json:"existingResourceId,omitempty"`
}

func GetResourcesHandler(ctx contracts.ResourceReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		page := http_utils.GetPageParameter(request)
		var query query_models.ResourceSearchQuery

		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		perPage := int64(constants.MaxResultsPerPage)
		if query.MaxResults > 0 {
			perPage = int64(query.MaxResults)
		}
		offset := (page - 1) * perPage

		resources, err := ctx.GetResources(int(offset), constants.MaxResultsPerPage, &query)

		if err != nil {
			if isMRQLFilterError(err) {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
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
		}

		http_utils.SetPaginationHeaders(writer, int(page), int(perPage), -1)
		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(resources)
	}
}

func GetResourceHandler(ctx contracts.ResourceReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.EntityIdQuery

		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		resource, err := ctx.GetResource(query.ID)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusNotFound)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(resource)
	}
}

// SuggestedTagsResponse is the envelope returned by GetSuggestedTagsHandler.
// Exported so the OpenAPI registry can derive its schema.
type SuggestedTagsResponse struct {
	Suggestions []contracts.SuggestedTag `json:"suggestions"`
}

// GetSuggestedTagsHandler returns context-aware tag suggestions for a single
// resource. Always 200 with a (possibly empty) array on success; 400 on a
// missing/zero id; 404 when the resource is not found or not visible under the
// caller's scope.
func GetSuggestedTagsHandler(ctx contracts.ResourceSuggestionReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.EntityIdQuery

		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if query.ID == 0 {
			http_utils.HandleError(errors.New("resource id required"), writer, request, http.StatusBadRequest)
			return
		}

		suggestions, err := ctx.GetSuggestedTags(query.ID, 0)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusNotFound)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(SuggestedTagsResponse{Suggestions: suggestions})
	}
}

func GetResourceContentHandler(ctx contracts.ResourceReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.EntityIdQuery
		var detailsQuery query_models.ResourceSearchQuery
		var resource *models.Resource

		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			// If an ID was explicitly provided but failed to parse, it's a Bad Request.
			if request.URL.Query().Has("id") || formHasField(request, "id") {
				http_utils.HandleError(fmt.Errorf("invalid value for \"id\": must be a valid number"), writer, request, http.StatusBadRequest)
				return
			}
		}

		if query.ID == 0 {
			if err := tryFillStructValuesFromRequest(&detailsQuery, request); err != nil {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}

			if isEmptyResourceSearchQuery(&detailsQuery) {
				http_utils.HandleError(errors.New("resource ID or search criteria required"), writer, request, http.StatusBadRequest)
				return
			}

			resources, err := ctx.GetResources(0, 1, &detailsQuery)

			if err != nil || len(resources) != 1 {
				http_utils.HandleError(errors.New("no suitable resource found"), writer, request, http.StatusNotFound)
				return
			}

			resource = &resources[0]
		} else {
			var err error
			resource, err = ctx.GetResource(query.ID)

			if err != nil {
				http_utils.HandleError(err, writer, request, http.StatusNotFound)
				return
			}
		}

		storage := "files"

		if resource.StorageLocation != nil && *resource.StorageLocation != "" {
			storage = *resource.StorageLocation
		}

		// A URL carrying the resource's current hash (?v=, which every view
		// link the app and its plugins build carries) names one exact content,
		// so where it leads can be cached: a later image open, a lightbox page
		// or the Ketchup editor then goes straight to the file, which
		// cacheStoredFiles lets the browser keep. A day rather than for good,
		// which bounds how long a browser follows a pointer whose resource was
		// since deleted.
		//
		// Only without sign-in. With it, a kept redirect would skip the check of
		// this resource above on every later open by whoever is signed in on
		// that browser, leaving the raw file guard, which knows a path and not
		// a resource, as the only check.
		if v := request.URL.Query().Get("v"); v != "" && v == resource.Hash {
			if p := auth.PrincipalFromContext(request.Context()); p != nil && p.SuperUser {
				writer.Header().Set("Cache-Control", "private, max-age=86400")
			}
		}
		http.Redirect(writer, request, path.Join("/", storage, resource.GetCleanLocation()), http.StatusFound)
	}
}

// GetResourceUploadHandler wires the /v1/resource POST endpoint.
//
// BH-034: maxUploadSize is read at request time (closure over a getter) so
// tests and live configuration updates both take effect without re-wiring
// the router. 0 = unlimited (legacy behaviour). Over-limit requests surface
// as ParseMultipartForm errors and map to HTTP 400.
func GetResourceUploadHandler(ctx contracts.ResourceCreator, maxUploadSize func() int64) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.ResourceCreator)

		var remoteCreator = query_models.ResourceFromRemoteCreator{}

		limit := int64(0)
		if maxUploadSize != nil {
			limit = maxUploadSize()
		}
		if err := tryFillStructValuesFromRequestWithLimit(&remoteCreator, writer, request, limit); err != nil {
			// The body streams, so the account may have changed while it arrived.
			if !writeAccountError(writer, request, err) {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			}
			return
		}
		// The last read may have landed inside the recheck interval; settle the
		// account once more before anything is stored.
		if !accountStillValid(writer, request) {
			return
		}

		if remoteCreator.URL != "" {
			res, err := effectiveCtx.AddRemoteResource(request.Context(), &remoteCreator)

			if err != nil {
				http_utils.HandleFormError(writer, request, "/resource/new", err, request.PostForm)
				return
			}

			if http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", res.ID)) {
				return
			}

			writer.Header().Set("Content-Type", constants.JSON)
			_ = json.NewEncoder(writer).Encode(res)

			return
		}

		// BH-023: thread PathName (alt-fs key) from the decoded form into the creator.
		creator := query_models.ResourceCreator{ResourceQueryBase: remoteCreator.ResourceQueryBase, PathName: remoteCreator.PathName}

		if request.MultipartForm == nil || request.MultipartForm.File == nil {
			http_utils.HandleFormError(writer, request, "/resource/new", fmt.Errorf("no multipart form data found"), request.PostForm)
			return
		}

		files := request.MultipartForm.File["resource"]

		if len(files) == 0 {
			http_utils.HandleFormError(writer, request, "/resource/new", fmt.Errorf("no files found to save"), request.PostForm)
			return
		}

		var resources = make([]*models.Resource, len(files))
		var uploadErrors []error

		for i := range files {
			func(i int) {
				file, err := files[i].Open()

				if err != nil {
					uploadErrors = append(uploadErrors, err)
					return
				}

				defer file.Close()

				name := files[i].Filename

				// Copy the creator for each file so AddResource's mutations
				// (plugin hooks, OriginalName defaulting) don't leak between files
				fileCreator := creator

				res, err := effectiveCtx.AddResource(file, name, &fileCreator)
				resources[i] = res

				if err != nil {
					uploadErrors = append(uploadErrors, err)
				}
			}(i)
		}

		if len(uploadErrors) > 0 {
			// An account change outranks the per-file outcome: the whole request
			// is refused, not reported as a failed save.
			for _, err := range uploadErrors {
				if writeAccountError(writer, request, err) {
					return
				}
			}
			var details []uploadErrorDetail
			var messages []string
			allConflict := true

			allBadRequest := true
			for _, err := range uploadErrors {
				detail := uploadErrorDetail{Error: err.Error()}
				var resErr *application_context.ResourceExistsError
				var imgErr *application_context.InvalidImageError
				if errors.As(err, &resErr) {
					detail.ResourceID = resErr.ResourceID
					allBadRequest = false
				} else if errors.As(err, &imgErr) {
					allConflict = false
					// allBadRequest stays true
				} else {
					allConflict = false
					allBadRequest = false
				}
				details = append(details, detail)
				messages = append(messages, err.Error())
			}

			// Finding 103: "following errors were encountered: …" is broken
			// grammar, and a lone failure does not need a preamble at all.
			messageText := strings.Join(messages, ", ")
			aggregateError := errors.New(messageText)
			if len(messages) > 1 {
				aggregateError = fmt.Errorf("%d of %d files could not be saved: %v",
					len(messages), len(files), messageText)
			}

			statusCode := http.StatusInternalServerError
			if allConflict {
				statusCode = http.StatusConflict
			} else if allBadRequest {
				statusCode = http.StatusBadRequest
			}

			// Structured JSON response for API / fetch callers
			if !http_utils.RequestAcceptsHTML(request) {
				writer.Header().Set("Content-Type", constants.JSON)
				writer.WriteHeader(statusCode)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"error":   aggregateError.Error(),
					"details": details,
				})
				return
			}

			// HTML clients (standard form uploads) get PRG back to the create
			// form. When exactly one upload was rejected as a duplicate, the
			// colliding resource travels with it so the banner can link to it
			// instead of printing a bare id (finding 103).
			redirectTarget := "/resource/new"
			if len(details) == 1 && details[0].ResourceID != 0 {
				redirectTarget = fmt.Sprintf("/resource/new?errorResourceId=%d", details[0].ResourceID)
			}
			http_utils.HandleFormError(writer, request, redirectTarget, aggregateError, request.PostForm)
			return
		}

		var redirectUrl string

		if len(files) == 1 {
			redirectUrl = fmt.Sprintf("/resource?id=%v", resources[0].ID)
		} else {
			redirectUrl = fmt.Sprintf("/group?id=%v", remoteCreator.OwnerId)
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, redirectUrl) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(resources)
	}
}

func GetResourceAddLocalHandler(ctx contracts.ResourceCreator) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.ResourceCreator)

		var creator = query_models.ResourceFromLocalCreator{}

		if err := tryFillStructValuesFromRequest(&creator, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		res, err := effectiveCtx.AddLocalResource(creator.Name, &creator)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusBadRequest))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", res.ID)) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(res)
	}
}

func GetResourceAddRemoteHandler(ctx contracts.ResourceCreator) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.ResourceCreator)

		var creator = query_models.ResourceFromRemoteCreator{}

		if err := tryFillStructValuesFromRequest(&creator, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		// Check for background parameter - if true, queue for background download
		// Support both "background" and "Background" keys, and values "true", "1", or any truthy string
		bgVal := request.FormValue("background")
		if bgVal == "" {
			bgVal = request.FormValue("Background")
		}
		if bgVal == "" {
			bgVal = request.URL.Query().Get("background")
		}
		background := bgVal == "true" || bgVal == "1" || bgVal == "True" || bgVal == "TRUE"

		if background {
			if queueCtx, ok := effectiveCtx.(DownloadSubmitter); ok {
				// A group-limited principal could otherwise ask for data outside its
				// subtree by naming an out-of-scope owner/group (or a new top-level
				// group via GroupName). The worker binds the submitter when it creates
				// the resource and would refuse it then, after the transfer; validate
				// the target here, before enqueuing, fail-closed — mirroring
				// /v1/download/submit. GroupVisible
				// is always true for unscoped/admin/auth-off callers, so this is a
				// no-op for them. (The synchronous path below runs on the scoped ctx,
				// where the scope create callback already rejects out-of-subtree owners.)
				if actionScopeRestricted(principalFor(request)) {
					if creator.GroupName != "" {
						http_utils.HandleError(fmt.Errorf("group-limited accounts cannot create a group via download; target an existing group in your scope"), writer, request, http.StatusForbidden)
						return
					}
					if creator.OwnerId == 0 || !queueCtx.GroupVisible(creator.OwnerId) {
						http_utils.HandleError(fmt.Errorf("download target group is outside your permitted scope"), writer, request, http.StatusForbidden)
						return
					}
					for _, g := range creator.Groups {
						if !queueCtx.GroupVisible(g) {
							http_utils.HandleError(fmt.Errorf("download target group is outside your permitted scope"), writer, request, http.StatusForbidden)
							return
						}
					}
				}

				// Tag each job with the submitter (nil for the auth-off super-user)
				// so the worker attributes the created resource to them and the queue
				// surfaces it only to that user (and admins). Set at enqueue, before
				// processing starts, so there is no attribution race.
				//
				// Submitted through the same door as /v1/download/submit, so the
				// durable Job is accepted before the transfer runs. Handing the URL
				// to the queue directly ran the download with no Job behind it, and
				// the create form's "Download in background" never reached the Jobs
				// panel or /jobs.
				owner := principalOwnerID(principalFor(request))
				body, status, err := submitRemoteDownloadBatch(queueCtx, &creator, owner)
				if err != nil {
					http_utils.HandleError(err, writer, request, status)
					return
				}

				// Redirect HTML clients to appropriate page
				redirectURL := "/resources"
				if creator.OwnerId != 0 {
					redirectURL = fmt.Sprintf("/group?id=%d", creator.OwnerId)
				}
				if http_utils.RedirectIfHTMLAccepted(writer, request, redirectURL) {
					return
				}

				writer.Header().Set("Content-Type", constants.JSON)
				writer.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(writer).Encode(body)
				return
			}
		}

		res, err := effectiveCtx.AddRemoteResource(request.Context(), &creator)

		if err != nil {
			http_utils.HandleFormError(writer, request, "/resource/new", err, request.PostForm)
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", res.ID)) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(res)
	}
}

func GetResourceEditHandler(ctx contracts.ResourceEditReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.ResourceEditReader)

		var editor = query_models.ResourceEditor{}
		var sentFields map[string]bool

		// For JSON requests, buffer the body so we can detect which fields
		// were explicitly included (distinguishing absent vs. empty).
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

		// Pre-populate unset fields from the existing resource so partial
		// updates don't clear them. For JSON, use sentFields to distinguish
		// absent vs explicitly empty. For form-encoded, use formHasField.
		if editor.ID != 0 {
			existing, getErr := effectiveCtx.GetResource(editor.ID)
			if getErr == nil {
				fieldWasSent := func(field string) bool {
					if sentFields != nil {
						return sentFields[field]
					}
					return formHasField(request, field)
				}
				if editor.Name == "" {
					editor.Name = existing.Name
				}
				if editor.Description == "" && !fieldWasSent("Description") {
					editor.Description = existing.Description
				}
				if editor.Meta == "" {
					editor.Meta = string(existing.Meta)
				}
				if editor.OriginalName == "" {
					editor.OriginalName = existing.OriginalName
				}
				if editor.OriginalLocation == "" {
					editor.OriginalLocation = existing.OriginalLocation
				}
				if editor.Category == "" {
					editor.Category = existing.Category
				}
				if editor.ContentCategory == "" {
					editor.ContentCategory = existing.ContentCategory
				}
				if editor.OwnerId == 0 && existing.OwnerId != nil && !formHasField(request, "OwnerId") {
					editor.OwnerId = *existing.OwnerId
				}
				if editor.ResourceCategoryId == 0 && existing.ResourceCategoryId != 0 && !formHasField(request, "ResourceCategoryId") {
					editor.ResourceCategoryId = existing.ResourceCategoryId
				}
				if editor.SeriesId == 0 && editor.SeriesSlug == "" && existing.SeriesID != nil && !formHasField(request, "SeriesId") {
					editor.SeriesId = *existing.SeriesID
				}
				if editor.Tags == nil && len(existing.Tags) > 0 {
					editor.Tags = make([]uint, len(existing.Tags))
					for i, t := range existing.Tags {
						editor.Tags[i] = t.ID
					}
				}
				if editor.Groups == nil && len(existing.Groups) > 0 {
					editor.Groups = make([]uint, len(existing.Groups))
					for i, g := range existing.Groups {
						editor.Groups[i] = g.ID
					}
				}
				if editor.Notes == nil && len(existing.Notes) > 0 {
					editor.Notes = make([]uint, len(existing.Notes))
					for i, n := range existing.Notes {
						editor.Notes[i] = n.ID
					}
				}
			}
		}

		res, err := effectiveCtx.EditResource(&editor)

		if err != nil {
			if http_utils.RequestAcceptsHTML(request) {
				redirectTarget := "/resource/new"
				if editor.ID != 0 {
					redirectTarget = fmt.Sprintf("/resource/edit?id=%d", editor.ID)
				}
				http_utils.HandleFormError(writer, request, redirectTarget, err, request.PostForm)
			} else {
				http_utils.HandleError(err, writer, request, errorStatusCode(err))
			}
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/resource?id="+strconv.Itoa(int(res.ID))) {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(res)
	}
}

func GetResourceThumbnailHandler(ctx contracts.ResourceThumbnailLoader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query = query_models.ResourceThumbnailQuery{}
		err := tryFillStructValuesFromRequest(&query, request)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		resource, err := ctx.GetResource(query.ID)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusNotFound)
			return
		}

		// Include the latest preview row ID so custom-thumbnail uploads or
		// regenerate (clear-thumbnails) actions invalidate any client cache.
		previewVersion := ctx.LatestPreviewVersion(request.Context(), query.ID)
		// The "v2" token versions the format: a pre-fix ETag (issue #152) may
		// belong to a client's cached HTML/SVG body, so it must never match.
		e := fmt.Sprintf(`"v2-%v-%d-%d-%d"`, resource.Hash, query.Width, query.Height, previewVersion)

		writer.Header().Set("Etag", e)
		writer.Header().Set("Cache-Control", "max-age=2592000")

		// A matching condition earns a 304 only once the stored row passes
		// the eligibility gate below; an ineligible row is never "not modified".
		notModified := ifNoneMatchHits(request.Header.Values("If-None-Match"), e)

		// Metadata-only shortcut: when the condition matches and every stored
		// preview row of the resource is a servable raster (none carries the
		// bytes into memory), answer 304 without taking the generation lock or
		// reading a blob. Anything else takes the full path below.
		if notModified && previewVersion > 0 {
			if types, terr := ctx.PreviewContentTypes(request.Context(), query.ID); terr == nil && len(types) > 0 {
				allRaster := true
				for _, ct := range types {
					if !models.IsRasterImageContentType(ct) {
						allRaster = false
						break
					}
				}
				if allRaster {
					writer.WriteHeader(http.StatusNotModified)
					return
				}
			}
		}

		thumbnail, err := ctx.LoadOrCreateThumbnailForResource(query.ID, query.Width, query.Height, request.Context())

		// The app only writes JPEG previews, but group import stored an
		// archive's preview content type verbatim, and this response is
		// served inline on the main origin (issue #152). Serve only a raster
		// image; anything else gets the placeholder.
		if err == nil && thumbnail != nil && !models.IsRasterImageContentType(thumbnail.ContentType) {
			thumbnail = nil
		}

		if err != nil || thumbnail == nil {
			if err != nil {
				fmt.Printf("\n[ERROR]: %v\n", err)
			}
			// A fallback is not the preview the ETag names.
			writer.Header().Del("Etag")
			writer.Header().Set("Cache-Control", "no-cache")
			http.Redirect(writer, request, "/public/placeholders/file.jpg", http.StatusTemporaryRedirect)
			return
		}

		if notModified {
			writer.WriteHeader(http.StatusNotModified)
			return
		}

		writer.Header().Set("Content-Type", models.BaseContentType(thumbnail.ContentType))
		writer.Header().Set("Content-Length", strconv.Itoa(len(thumbnail.Data)))
		_, err = writer.Write(thumbnail.Data)

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}
	}
}

// PostResourceCustomThumbnailHandler accepts a multipart upload (form field
// "thumbnail") and replaces the resource's existing previews with the
// supplied image. The new image is resized down and re-encoded as JPEG. On
// success returns 204; invalid or undecodable images return 400.
func PostResourceCustomThumbnailHandler(
	ctx contracts.ResourceThumbnailWriter,
	maxUploadSize func() int64,
) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Multipart requests can't go through tryFillStructValuesFromRequest
		// for the ID without giving up access to the uploaded file (decoder
		// drains PostForm only). Read the ID directly from the URL query.
		resourceID, err := resourceIDFromRequest(request)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		limit := int64(0)
		if maxUploadSize != nil {
			limit = maxUploadSize()
		}
		if limit > 0 {
			request.Body = http.MaxBytesReader(writer, request.Body, limit)
		}

		if err := request.ParseMultipartForm(32 << 20); err != nil {
			http_utils.HandleError(fmt.Errorf("failed to parse multipart form: %w", err), writer, request, http.StatusBadRequest)
			return
		}

		if request.MultipartForm == nil || request.MultipartForm.File == nil {
			http_utils.HandleError(errors.New("no multipart form data found"), writer, request, http.StatusBadRequest)
			return
		}

		files := request.MultipartForm.File["thumbnail"]
		if len(files) == 0 {
			http_utils.HandleError(errors.New("no thumbnail file supplied (expected form field 'thumbnail')"), writer, request, http.StatusBadRequest)
			return
		}

		file, err := files[0].Open()
		if err != nil {
			http_utils.HandleError(fmt.Errorf("failed to open uploaded thumbnail: %w", err), writer, request, http.StatusBadRequest)
			return
		}
		defer file.Close()

		if err := ctx.SetCustomThumbnail(request.Context(), resourceID, file); err != nil {
			var invalid *application_context.InvalidThumbnailError
			if errors.As(err, &invalid) {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
			// A not-found error means the resource does not exist or is outside the
			// caller's subtree (RBAC) — both surface as 404, never 500.
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", resourceID)) {
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	}
}

// resourceIDFromRequest extracts a positive uint resource ID from either the
// URL query (?id= / ?ID=) or, falling back, the form body. It does NOT consume
// the multipart body so callers can still read file uploads afterwards.
func resourceIDFromRequest(request *http.Request) (uint, error) {
	q := request.URL.Query()
	raw := q.Get("id")
	if raw == "" {
		raw = q.Get("ID")
	}
	if raw == "" && request.Form != nil {
		raw = request.Form.Get("id")
	}
	if raw == "" {
		return 0, errors.New("resource id is required")
	}
	parsed, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || parsed == 0 {
		return 0, errors.New("resource id must be a positive integer")
	}
	return uint(parsed), nil
}

// DeleteResourceCustomThumbnailHandler removes all stored previews for the
// resource so that the next thumbnail request regenerates them automatically.
func DeleteResourceCustomThumbnailHandler(
	ctx contracts.ResourceThumbnailWriter,
) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		resourceID, err := resourceIDFromRequest(request)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if err := ctx.ClearThumbnails(request.Context(), resourceID); err != nil {
			// A not-found error means the resource does not exist or is outside the
			// caller's subtree (RBAC) — both surface as 404, never 500.
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", resourceID)) {
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	}
}

func GetRemoveResourceHandler(ctx contracts.ResourceDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.ResourceDeleter)

		var query = query_models.EntityIdQuery{}

		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if query.ID == 0 {
			http_utils.HandleError(fmt.Errorf("missing or invalid resource ID"), writer, request, http.StatusBadRequest)
			return
		}

		if err := effectiveCtx.DeleteResource(query.ID); err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		if http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(&models.Resource{ID: query.ID})
	}
}

func GetResourceMetaKeysHandler(ctx contracts.ResourceMetaReader) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		keys, err := ctx.ResourceMetaKeys()

		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		writer.Header().Set("Cache-Control", "max-age=259200")
		_ = json.NewEncoder(writer).Encode(keys)
	}
}

func GetAddTagsToResourcesHandler(ctx contracts.BulkResourceTagEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.BulkResourceTagEditor)

		var editor = query_models.BulkEditQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.BulkAddTagsToResources(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			writeJSONOk(writer)
		}
	}
}

func GetAddGroupsToResourcesHandler(ctx contracts.BulkResourceGroupEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.BulkResourceGroupEditor)

		var editor = query_models.BulkEditQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.BulkAddGroupsToResources(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			writeJSONOk(writer)
		}
	}
}

func GetRemoveTagsFromResourcesHandler(ctx contracts.BulkResourceTagEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.BulkResourceTagEditor)

		var editor = query_models.BulkEditQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.BulkRemoveTagsFromResources(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			writeJSONOk(writer)
		}
	}
}

func GetReplaceTagsOfResourcesHandler(ctx contracts.BulkResourceTagEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.BulkResourceTagEditor)

		var editor = query_models.BulkEditQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.BulkReplaceTagsFromResources(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			writeJSONOk(writer)
		}
	}
}

func GetAddMetaToResourcesHandler(ctx contracts.BulkResourceMetaEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.BulkResourceMetaEditor)

		var editor = query_models.BulkEditMetaQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.BulkAddMetaToResources(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			writeJSONOk(writer)
		}
	}
}

func GetBulkDeleteResourcesHandler(ctx contracts.BulkResourceDeleter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.BulkResourceDeleter)

		var editor = query_models.BulkQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if len(editor.ID) == 0 {
			http_utils.HandleError(fmt.Errorf("at least one resource ID is required"), writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.BulkDeleteResources(&editor)

		if err != nil {
			http_utils.HandleError(err, writer, request, errorStatusCode(err))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			writeJSONOk(writer)
		}
	}
}

func GetMergeResourcesHandler(ctx contracts.ResourceMerger) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.ResourceMerger)

		var editor = query_models.MergeQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = effectiveCtx.MergeResources(editor.Winner, editor.Losers, editor.KeepAsVersion)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusBadRequest))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", editor.Winner)) {
			writeJSONOk(writer)
		}
	}
}

func GetRotateResourceHandler(ctx contracts.ResourceMediaProcessor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.RotateResourceQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = ctx.RotateResource(request.Context(), editor.ID, editor.Degrees)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", editor.ID))
	}
}

func GetCropResourceHandler(ctx contracts.ResourceMediaProcessor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.CropResourceQuery{}

		if err := tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if editor.ID == 0 {
			http_utils.HandleError(errors.New("resource id is required"), writer, request, http.StatusBadRequest)
			return
		}

		if editor.AsNewResource {
			created, err := ctx.CropResourceToNewResource(request.Context(), editor.ID, editor.X, editor.Y, editor.Width, editor.Height, editor.Comment)

			if err != nil {
				// The crop's bytes already exist as a resource. That is a
				// conflict the caller can act on — the message names the id —
				// not the 500 the generic classifier would fall back to.
				status := statusCodeForError(err, http.StatusInternalServerError)
				var existsErr *application_context.ResourceExistsError
				if errors.As(err, &existsErr) {
					status = http.StatusConflict
				}
				http_utils.HandleError(err, writer, request, status)
				return
			}

			if !http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", created.ID)) {
				writer.Header().Set("Content-Type", constants.JSON)
				_ = json.NewEncoder(writer).Encode(map[string]any{"ok": true, "id": created.ID})
			}
			return
		}

		err := ctx.CropResource(request.Context(), editor.ID, editor.X, editor.Y, editor.Width, editor.Height, editor.Comment)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", editor.ID)) {
			writeJSONOk(writer)
		}
	}
}

// GetSaveVideoFrameHandler saves a frame the client captured from a video as a
// new image resource. Multipart: id, time (seconds), frame (PNG or JPEG) and an
// optional comment. A frame whose bytes already exist answers 409 with the
// holder's id in existingId, so the lightbox can link to it.
func GetSaveVideoFrameHandler(ctx contracts.ResourceMediaProcessor, maxUploadSize func() int64) func(http.ResponseWriter, *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		if limit := maxUploadSize(); limit > 0 {
			request.Body = http.MaxBytesReader(writer, request.Body, limit)
		}
		if err := request.ParseMultipartForm(32 << 20); err != nil {
			if !writeAccountError(writer, request, err) {
				http_utils.HandleError(fmt.Errorf("failed to parse multipart form: %w", err), writer, request, http.StatusBadRequest)
			}
			return
		}
		// The body streamed (streamingRecheckRoutes); re-check the account once
		// it is all in, before anything is written.
		if !accountStillValid(writer, request) {
			return
		}

		resourceID, err := strconv.ParseUint(request.FormValue("id"), 10, 64)
		if err != nil || resourceID == 0 {
			http_utils.HandleError(errors.New("resource id is required"), writer, request, http.StatusBadRequest)
			return
		}
		timeSeconds, err := strconv.ParseFloat(request.FormValue("time"), 64)
		if err != nil {
			http_utils.HandleError(errors.New("frame time must be a number of seconds"), writer, request, http.StatusBadRequest)
			return
		}
		frame, _, err := request.FormFile("frame")
		if err != nil {
			http_utils.HandleError(errors.New("a frame image is required (form field 'frame')"), writer, request, http.StatusBadRequest)
			return
		}
		defer frame.Close()

		created, err := ctx.SaveVideoFrameAsResource(uint(resourceID), timeSeconds, frame, request.FormValue("comment"))
		if err != nil {
			var existsErr *application_context.ResourceExistsError
			if errors.As(err, &existsErr) {
				if http_utils.RequestAcceptsHTML(request) {
					http_utils.HandleError(err, writer, request, http.StatusConflict)
					return
				}
				writer.Header().Set("Content-Type", constants.JSON)
				writer.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(writer).Encode(map[string]any{"error": err.Error(), "existingId": existsErr.ResourceID})
				return
			}
			status := statusCodeForError(err, http.StatusInternalServerError)
			var imgErr *application_context.InvalidImageError
			if errors.As(err, &imgErr) {
				status = http.StatusBadRequest
			}
			http_utils.HandleError(err, writer, request, status)
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", created.ID)) {
			writer.Header().Set("Content-Type", constants.JSON)
			_ = json.NewEncoder(writer).Encode(map[string]any{"ok": true, "id": created.ID})
		}
	}
}

func GetTrimVideoHandler(ctx contracts.ResourceMediaProcessor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.TrimVideoQuery{}

		if err := tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if editor.ID == 0 {
			http_utils.HandleError(errors.New("resource id is required"), writer, request, http.StatusBadRequest)
			return
		}

		err := ctx.TrimVideo(request.Context(), editor.ID, editor.Start, editor.End, editor.Comment)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", editor.ID)) {
			writeJSONOk(writer)
		}
	}
}

func GetBulkCalculateDimensionsHandler(ctx contracts.ResourceMediaProcessor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.BulkQuery{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		if len(editor.ID) == 0 {
			http_utils.HandleError(fmt.Errorf("at least one resource ID is required"), writer, request, http.StatusBadRequest)
			return
		}

		encounteredErrors := make([]error, 0)

		for _, id := range editor.ID {
			err = ctx.RecalculateResourceDimensions(&query_models.EntityIdQuery{ID: id})

			if err != nil {
				encounteredErrors = append(encounteredErrors, err)
			}
		}

		if len(encounteredErrors) > 0 {
			// Report what actually went wrong instead of collapsing every
			// cause into one opaque 500. A resource whose format simply
			// cannot be measured is a 415, not a server fault (finding 10).
			http_utils.HandleError(
				joinErrors(encounteredErrors),
				writer,
				request,
				aggregateStatusCode(encounteredErrors, http.StatusInternalServerError),
			)
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			writeJSONOk(writer)
		}
	}
}

func GetResourceSetDimensionsHandler(ctx contracts.ResourceMediaProcessor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var editor = query_models.ResourceEditor{}
		var err error

		if err = tryFillStructValuesFromRequest(&editor, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		err = ctx.SetResourceDimensions(editor.ID, editor.Width, editor.Height)

		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		http_utils.RedirectIfHTMLAccepted(writer, request, fmt.Sprintf("/resource?id=%v", editor.ID))
	}
}

// GetMassEditResourcesHandler is the one mass-edit entry point for resources.
// On success it answers a browser form post with the same redirect the other
// bulk buttons give, and everything else with the MassEditResult body.
func GetMassEditResourcesHandler(ctx contracts.MassResourceEditor) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.MassResourceEditor)

		var query query_models.MassEditQuery
		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		result, err := effectiveCtx.MassEditResources(&query)
		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusInternalServerError))
			return
		}

		if !http_utils.RedirectIfHTMLAccepted(writer, request, "/resources") {
			writer.Header().Set("Content-Type", constants.JSON)
			_ = json.NewEncoder(writer).Encode(result)
		}
	}
}

// ifNoneMatchHits reports whether an If-None-Match header (possibly several
// header lines) names the entity tag etag. The field value is scanned for
// complete entity tags (RFC 9110: an optional W/ prefix and a quoted opaque
// tag, which may itself contain commas and asterisks), so a comma inside a
// quoted tag never splits it. Tags are compared weakly (the W/ prefix is
// ignored, as If-None-Match requires), and "*" matches any current
// representation only as the entire field value.
func ifNoneMatchHits(values []string, etag string) bool {
	for _, v := range values {
		if strings.TrimSpace(v) == "*" {
			return true
		}
		for i := 0; i < len(v); {
			switch v[i] {
			case ' ', '\t', ',':
				i++
				continue
			}
			j := i
			if strings.HasPrefix(v[j:], "W/") {
				j += 2
			}
			if j >= len(v) || v[j] != '"' {
				// Not an entity tag: skip to the next list element.
				k := strings.IndexByte(v[i:], ',')
				if k < 0 {
					break
				}
				i += k + 1
				continue
			}
			end := strings.IndexByte(v[j+1:], '"')
			if end < 0 {
				break
			}
			tag := v[j : j+1+end+1]
			if tag == etag {
				return true
			}
			i = j + end + 2
		}
	}
	return false
}
