package api_handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"mahresources/contracts"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
)

// displayParamsTag names the conversion's output parameters (long edge 2560,
// JPEG 85). It is part of the ETag, so changing either makes a copy that
// revalidates (the "private, no-cache" responses) fetch a fresh body. It does
// not reach a copy cached as immutable: that one is never revalidated and its
// URL (?v=<hash>) does not carry the tag, so a change to the conversion's
// parameters needs the URL to change too.
const displayParamsTag = "disp1-2560-q85"

// GetResourceDisplayHandler serves GET /v1/resource/display: a resource's (or one
// of its versions') file converted to a JPEG or PNG a browser decodes, for the
// types it may not (TIFF, HEIC/HEIF, PSD, JPEG XL, JPEG 2000, BMP, AVIF).
//
// The scoped lookup runs before anything else, so a principal outside the
// resource's subtree gets the same 404 whether or not it holds a matching
// validator. Caching mirrors cacheStoredFiles and the rule in
// GetResourceContentHandler: without sign-in a copy whose URL names the file's
// hash (?v=) is kept for good; with it every reuse revalidates here, because a
// browser's cache spans accounts and a copy served without asking would reach the
// next account past the guard.
func GetResourceDisplayHandler(ctx contracts.ResourceDisplayConverter) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var query query_models.ResourceDisplayQuery
		if err := tryFillStructValuesFromRequest(&query, request); err != nil {
			writeDisplayError(writer, request, fmt.Errorf("invalid parameters: %w", err), http.StatusBadRequest)
			return
		}
		if query.ID == 0 {
			writeDisplayError(writer, request, errors.New("id is required"), http.StatusBadRequest)
			return
		}

		src, err := ctx.ResolveDisplaySource(query.ID, query.VersionId)
		if err != nil {
			writeDisplayError(writer, request, err, http.StatusNotFound)
			return
		}

		cacheControl := "private, no-cache"
		if !ctx.AuthEnabled() && query.V != "" && query.V == src.Hash {
			cacheControl = "private, max-age=31536000, immutable"
		}
		etag := ""
		if src.Hash != "" {
			etag = `"` + displayParamsTag + "-" + src.Hash + `"`
		}
		if etag != "" && ifNoneMatchHits(request.Header.Values("If-None-Match"), etag) {
			writer.Header().Set("ETag", etag)
			writer.Header().Set("Cache-Control", cacheControl)
			writer.WriteHeader(http.StatusNotModified)
			return
		}

		img, err := ctx.ConvertForDisplay(request.Context(), src)
		if err != nil {
			if request.Context().Err() != nil {
				return
			}
			writeDisplayError(writer, request, err, http.StatusInternalServerError)
			return
		}

		h := writer.Header()
		h.Set("Content-Type", img.ContentType)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Original-Width", strconv.Itoa(img.OriginalWidth))
		h.Set("X-Original-Height", strconv.Itoa(img.OriginalHeight))
		h.Set("Access-Control-Expose-Headers", "X-Original-Width, X-Original-Height")
		h.Set("Cache-Control", cacheControl)
		if etag != "" {
			h.Set("ETag", etag)
		}
		h.Set("Content-Length", strconv.Itoa(len(img.Data)))
		_, _ = writer.Write(img.Data)
	}
}

// writeDisplayError answers a refusal. None of them is cached: a 422 may clear
// when ImageMagick is installed, and a 404 must not outlive the resource's
// visibility to the account.
func writeDisplayError(writer http.ResponseWriter, request *http.Request, err error, fallbackStatus int) {
	status := fallbackStatus
	var de *contracts.DisplayError
	if errors.As(err, &de) {
		status = de.Status
	}
	writer.Header().Set("Cache-Control", "no-store")
	http_utils.HandleError(err, writer, request, status)
}
