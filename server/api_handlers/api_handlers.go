package api_handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"github.com/gorilla/schema"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models/query_models"
)

// strictSchemaDecoder wraps gorilla/schema.Decoder to reject conflicting
// duplicate query parameters (including case-fold variant spellings across
// scalars, slices, and nested paths) before decoding, eliminating Go
// map-iteration nondeterminism.
type strictSchemaDecoder struct {
	*schema.Decoder
}

func (d *strictSchemaDecoder) Decode(dst any, src map[string][]string) error {
	if err := query_models.RejectConflictingQueryParams(dst, url.Values(src)); err != nil {
		return err
	}
	return d.Decoder.Decode(dst, src)
}

var decoder = &strictSchemaDecoder{Decoder: schema.NewDecoder()}

// withRequestContext enables request-aware logging if the context supports it.
// It checks if the context implements RequestContextSetter and returns a
// request-scoped context copy. If not supported, returns the original context.
//
// Usage in handlers:
//
//	effectiveCtx := withRequestContext(ctx, request).(contracts.TagsWriter)
func withRequestContext(ctx any, r *http.Request) any {
	if setter, ok := ctx.(contracts.RequestContextSetter); ok {
		return setter.WithRequest(r)
	}
	return ctx
}

func init() {
	decoder.IgnoreUnknownKeys(true)
	decoder.RegisterConverter(query_models.ColumnMeta{}, func(s string) reflect.Value {
		return reflect.ValueOf(query_models.ParseMeta(s))
	})
}

// formHasField reports whether a form-encoded request explicitly included the
// named field.  The lookup is case-insensitive so that a form field named
// "name" matches a struct field check for "Name" (gorilla/schema is also
// case-insensitive).  For JSON requests it always returns false (JSON
// partial-update semantics rely on zero-value checks instead).
func formHasField(request *http.Request, field string) bool {
	ct := request.Header.Get("Content-type")
	if strings.HasPrefix(ct, constants.UrlEncodedForm) || strings.HasPrefix(ct, constants.MultiPartForm) {
		if request.PostForm != nil {
			for k := range request.PostForm {
				if strings.EqualFold(k, field) {
					return true
				}
			}
		}
	}
	return false
}

// requestHasParamFold reports whether the request supplied the named parameter
// in any casing via URL query parameters or (for form-encoded requests)
// PostForm, and whether any supplied value is non-empty. It parses the raw URL
// query strictly so malformed or over-limit query strings fail closed rather
// than being silently discarded.
func requestHasParamFold(request *http.Request, name string) (present bool, anyNonEmpty bool, err error) {
	values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
	if err != nil {
		return false, false, err
	}
	for k, vals := range values {
		if strings.EqualFold(k, name) {
			present = true
			for _, v := range vals {
				if strings.TrimSpace(v) != "" {
					anyNonEmpty = true
				}
			}
		}
	}
	ct := request.Header.Get("Content-type")
	if (strings.HasPrefix(ct, constants.UrlEncodedForm) || strings.HasPrefix(ct, constants.MultiPartForm)) && request.PostForm != nil {
		for k, vals := range request.PostForm {
			if strings.EqualFold(k, name) {
				present = true
				for _, v := range vals {
					if strings.TrimSpace(v) != "" {
						anyNonEmpty = true
					}
				}
			}
		}
	}
	return present, anyNonEmpty, nil
}

// tryFillStructValuesFromRequestWithLimit wraps request.Body in
// http.MaxBytesReader before delegating to tryFillStructValuesFromRequest.
// BH-034: resource + version uploads must bound the body size to prevent a
// single oversize POST from filling the disk. maxBytes <= 0 means no limit
// (legacy behaviour).
func tryFillStructValuesFromRequestWithLimit(dst any, w http.ResponseWriter, request *http.Request, maxBytes int64) error {
	if maxBytes > 0 {
		request.Body = http.MaxBytesReader(w, request.Body, maxBytes)
	}
	return tryFillStructValuesFromRequest(dst, request)
}

type boundedBodyKey struct{}

// MarkBodyBounded returns r marked as one whose body a route capped (design D14b). A JSON
// decode of such a request reads to the end of the body, so bytes after the value count
// against the cap too. The mark rides on the request's context rather than on a wrapper
// type of the body, so a later wrapper (the global JSON cap) cannot hide it.
func MarkBodyBounded(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), boundedBodyKey{}, true))
}

func bodyIsBounded(r *http.Request) bool {
	b, _ := r.Context().Value(boundedBodyKey{}).(bool)
	return b
}

func tryFillStructValuesFromRequest(dst any, request *http.Request) error {
	contentTypeHeader := request.Header.Get("Content-type")

	if strings.HasPrefix(contentTypeHeader, constants.JSON) {
		// KAN-22: No JSON body size limit is by design. Mahresources is a personal information
		// management application designed to run on private/internal networks with no authentication
		// layer. All users are trusted, and large JSON payloads are expected for bulk operations.
		if err := json.NewDecoder(request.Body).Decode(dst); err != nil { // KAN-22: no size limit by design — internal network app, all users trusted
			return err
		}
		// The decoder stops at the end of the value. On a route with a limit, whatever
		// follows must fit the limit too, or a valid value plus megabytes of whitespace
		// commits past it; reading on reports the cap.
		if bodyIsBounded(request) {
			if _, err := io.Copy(io.Discard, request.Body); err != nil {
				return err
			}
		}
		return nil
	}

	if strings.HasPrefix(contentTypeHeader, constants.UrlEncodedForm) {
		if err := request.ParseForm(); err != nil {
			return err
		}
		if err := decoder.Decode(dst, request.PostForm); err != nil {
			return err
		}
		values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
		if err != nil {
			return err
		}
		// gorilla/schema converter doesn't work for slice fields; parse manually
		query_models.FillMetaQueryFromValues(values, dst)
		return nil
	}

	if strings.HasPrefix(contentTypeHeader, constants.MultiPartForm) {
		if err := request.ParseMultipartForm(int64(32) << 20); err != nil {
			return err
		}
		if err := decoder.Decode(dst, request.PostForm); err != nil {
			return err
		}
		// The parser stops at the closing boundary. On a route with a limit, an
		// epilogue after it must fit the limit too, or a valid form plus megabytes
		// of padding commits past it; reading on reports the cap.
		if bodyIsBounded(request) {
			if _, err := io.Copy(io.Discard, request.Body); err != nil {
				return err
			}
		}
		values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
		if err != nil {
			return err
		}
		// gorilla/schema converter doesn't work for slice fields; parse manually
		query_models.FillMetaQueryFromValues(values, dst)
		return nil
	}

	// A content type no decoder above reads falls back to the query string and never
	// touches the body. On a route with a limit the body must fit it anyway, or
	// megabytes of padding ride along with a request that still commits; reading on
	// reports the cap.
	if bodyIsBounded(request) && request.Body != nil {
		if _, err := io.Copy(io.Discard, request.Body); err != nil {
			return err
		}
	}

	values, err := query_models.ParseQueryStrict(request.URL.RawQuery)
	if err != nil {
		return err
	}
	if err := decoder.Decode(dst, values); err != nil {
		return err
	}
	// gorilla/schema converter doesn't work for slice fields; parse manually
	query_models.FillMetaQueryFromValues(values, dst)
	return nil
}

// isEmptyResourceSearchQuery returns true when none of the meaningful search
// fields are populated, which means the caller did not provide any criteria to
// narrow down the result set. Non-predicate modifiers (SortBy, MaxResults, and
// IncludeSubgroups without OwnerId) do not count as search criteria.
func isEmptyResourceSearchQuery(q *query_models.ResourceSearchQuery) bool {
	return q.Name == "" && q.NamePrefix == "" && q.ExactName == "" && q.Description == "" &&
		q.ContentType == "" && len(q.ContentTypes) == 0 &&
		q.OwnerId == 0 && q.ResourceCategoryId == 0 && q.SeriesId == 0 &&
		len(q.Groups) == 0 && len(q.Tags) == 0 && len(q.Notes) == 0 && len(q.Ids) == 0 &&
		q.OriginalName == "" && q.OriginalLocation == "" && q.Hash == "" &&
		!q.ShowWithoutOwner && !q.ShowWithSimilar && !q.ShowDhashZero && !q.Untagged &&
		q.MinWidth == 0 && q.MinHeight == 0 && q.MaxWidth == 0 && q.MaxHeight == 0 &&
		len(q.MetaQuery) == 0 &&
		q.CreatedBefore == "" && q.CreatedAfter == "" &&
		q.UpdatedBefore == "" && q.UpdatedAfter == "" &&
		strings.TrimSpace(q.MRQL) == ""
}
