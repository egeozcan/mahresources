package api_handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"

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
	baseCT := baseContentType(request.Header.Get("Content-type"))
	if (baseCT == constants.UrlEncodedForm || baseCT == constants.MultiPartForm) && request.PostForm != nil {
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

func baseContentType(header string) string {
	base, _, _ := strings.Cut(header, ";")
	return strings.ToLower(strings.TrimSpace(base))
}

func readAndRestoreBody(request *http.Request) ([]byte, error) {
	if request.Body == nil || request.Body == http.NoBody {
		return nil, nil
	}
	origBody := request.Body
	bodyBytes, err := io.ReadAll(origBody)
	if err != nil {
		return nil, err
	}
	_ = origBody.Close()
	request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	return bodyBytes, nil
}

var queryStructFieldsCache sync.Map // map[reflect.Type]map[string]reflect.Type

func queryStructFields(t reflect.Type) map[string]reflect.Type {
	if cached, ok := queryStructFieldsCache.Load(t); ok {
		return cached.(map[string]reflect.Type)
	}
	fields := make(map[string]reflect.Type)
	seen := make(map[string]struct{})
	collectQueryStructFields(t, fields, seen)
	actual, _ := queryStructFieldsCache.LoadOrStore(t, fields)
	return actual.(map[string]reflect.Type)
}

func collectQueryStructFields(t reflect.Type, out map[string]reflect.Type, seen map[string]struct{}) {
	var embedded []reflect.Type
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tagName, _, _ := strings.Cut(f.Tag.Get("schema"), ",")
		if tagName == "-" {
			if !f.Anonymous && f.IsExported() {
				seen[query_models.CanonicalFoldKey(f.Name)] = struct{}{}
			}
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Ptr {
			ft = ft.Elem()
		}
		if f.Anonymous && tagName == "" && ft.Kind() == reflect.Struct {
			embedded = append(embedded, ft)
			continue
		}
		if !f.IsExported() {
			continue
		}
		names := []string{query_models.CanonicalFoldKey(f.Name)}
		if tagName != "" {
			tagFold := query_models.CanonicalFoldKey(tagName)
			if tagFold != names[0] {
				names = append(names, tagFold)
			}
		}
		for _, n := range names {
			if _, exists := seen[n]; exists {
				continue
			}
			seen[n] = struct{}{}
			out[n] = ft
		}
	}
	for _, et := range embedded {
		collectQueryStructFields(et, out, seen)
	}
}

func resolvesToStructField(structType reflect.Type, key string) bool {
	if structType == nil || key == "" {
		return false
	}
	if !strings.Contains(key, ".") {
		_, ok := queryStructFields(structType)[query_models.CanonicalFoldKey(key)]
		return ok
	}
	cur := structType
	for _, seg := range strings.Split(key, ".") {
		for cur.Kind() == reflect.Ptr {
			cur = cur.Elem()
		}
		switch cur.Kind() {
		case reflect.Struct:
			ft, ok := queryStructFields(cur)[query_models.CanonicalFoldKey(seg)]
			if !ok {
				return false
			}
			cur = ft
		case reflect.Slice:
			elem := cur.Elem()
			for elem.Kind() == reflect.Ptr {
				elem = elem.Elem()
			}
			if elem.Kind() != reflect.Struct {
				return false
			}
			n, err := strconv.ParseInt(seg, 10, 0)
			if err != nil || n < 0 {
				return false
			}
			cur = elem
		default:
			return false
		}
	}
	return true
}

// urlValuesTargetStruct reports whether any key in values resolves to a
// decodable field/path on dst (including MetaQuery and embedded structs).
// Non-DTO parameters such as page, offset, limit, or v return false.
func urlValuesTargetStruct(dst any, values url.Values) bool {
	if dst == nil || len(values) == 0 {
		return false
	}
	t := reflect.TypeOf(dst)
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	for k := range values {
		if resolvesToStructField(t, k) {
			return true
		}
	}
	return false
}

// rejectGETBodyWithURLParams rejects GET/HEAD requests that carry a decoded
// request body (JSON, urlencoded form, or multipart form) while also supplying
// URL query parameters targeting dst. Used by handlers such as /v1/resource/view
// that conditionally decode a second struct.
func rejectGETBodyWithURLParams(request *http.Request, dst any) error {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return nil
	}
	baseCT := baseContentType(request.Header.Get("Content-type"))
	if baseCT != constants.JSON && baseCT != constants.UrlEncodedForm && baseCT != constants.MultiPartForm {
		return nil
	}
	bodyBytes, err := readAndRestoreBody(request)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(bodyBytes)) == 0 {
		return nil
	}
	switch baseCT {
	case constants.UrlEncodedForm:
		formValues, err := query_models.ParseQueryStrict(string(bodyBytes))
		if err != nil {
			return err
		}
		if len(formValues) == 0 {
			return nil
		}
	case constants.MultiPartForm:
		if request.MultipartForm == nil || len(request.MultipartForm.Value) == 0 {
			return nil
		}
	}
	urlValues, err := query_models.ParseQueryStrict(request.URL.RawQuery)
	if err != nil {
		return err
	}
	if urlValuesTargetStruct(dst, urlValues) {
		return fmt.Errorf("%w: cannot combine parameters in both URL query and request body", query_models.ErrInvalidQueryString)
	}
	return nil
}

// tryFillStructValuesFromGETRequest enforces strict, fail-closed decoding for
// GET/HEAD requests:
//  1. URL query syntax/limits are always validated first, regardless of Content-Type.
//  2. Bodyless GET/HEAD requests always decode URL query parameters even when a
//     client sends a JSON, urlencoded, or multipart Content-Type header.
//  3. GET/HEAD requests with a non-empty JSON or form body reject URL query
//     parameters that target dst (preventing silent bypass of URL filters such
//     as ?NamePrefix=/other/ by a {} body), while still allowing non-DTO
//     pagination/cache parameters (e.g. ?page=1, ?offset=0&limit=10, ?v=...).
func tryFillStructValuesFromGETRequest(dst any, request *http.Request) error {
	urlValues, err := query_models.ParseQueryStrict(request.URL.RawQuery)
	if err != nil {
		return err
	}

	bodyBytes, err := readAndRestoreBody(request)
	if err != nil {
		return err
	}

	hasBody := len(bytes.TrimSpace(bodyBytes)) > 0
	baseCT := baseContentType(request.Header.Get("Content-type"))

	if hasBody {
		switch baseCT {
		case constants.JSON:
			if urlValuesTargetStruct(dst, urlValues) {
				return fmt.Errorf("%w: cannot combine parameters in both URL query and request body", query_models.ErrInvalidQueryString)
			}
			// KAN-22: No JSON body size limit is by design. Mahresources is a personal information
			// management application designed to run on private/internal networks with no authentication
			// layer. All users are trusted, and large JSON payloads are expected for bulk operations.
			return json.Unmarshal(bodyBytes, dst)

		case constants.UrlEncodedForm:
			formValues, err := query_models.ParseQueryStrict(string(bodyBytes))
			if err != nil {
				return err
			}
			if len(formValues) > 0 {
				if urlValuesTargetStruct(dst, urlValues) {
					return fmt.Errorf("%w: cannot combine parameters in both URL query and request body", query_models.ErrInvalidQueryString)
				}
				request.PostForm = formValues
				if err := decoder.Decode(dst, formValues); err != nil {
					return err
				}
				query_models.FillMetaQueryFromValues(formValues, dst)
				return nil
			}

		case constants.MultiPartForm:
			if request.MultipartForm == nil {
				if err := request.ParseMultipartForm(int64(32) << 20); err != nil {
					return err
				}
				request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
			formValues := url.Values(request.MultipartForm.Value)
			if len(formValues) > 0 {
				if urlValuesTargetStruct(dst, urlValues) {
					return fmt.Errorf("%w: cannot combine parameters in both URL query and request body", query_models.ErrInvalidQueryString)
				}
				request.PostForm = formValues
				if err := decoder.Decode(dst, formValues); err != nil {
					return err
				}
				query_models.FillMetaQueryFromValues(formValues, dst)
				return nil
			}
		}
	}

	if err := decoder.Decode(dst, urlValues); err != nil {
		return err
	}
	// gorilla/schema converter doesn't work for slice fields; parse manually
	query_models.FillMetaQueryFromValues(urlValues, dst)
	return nil
}

func tryFillStructValuesFromRequest(dst any, request *http.Request) error {
	if request.Method == http.MethodGet || request.Method == http.MethodHead {
		return tryFillStructValuesFromGETRequest(dst, request)
	}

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
