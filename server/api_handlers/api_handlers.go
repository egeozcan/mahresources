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

// valuesHaveParamFold reports whether urlValues or (for form-encoded requests)
// request.PostForm supplied the named parameter in any casing, and whether any
// supplied value is non-empty.
func valuesHaveParamFold(urlValues url.Values, request *http.Request, name string) (present bool, anyNonEmpty bool) {
	for k, vals := range urlValues {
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
	return present, anyNonEmpty
}

// jsonObjectHasKeyFold reports whether data is a JSON object containing a
// top-level key matching name case-insensitively (e.g. "id", "ID", "Id").
func jsonObjectHasKeyFold(data []byte, name string) bool {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	for k := range raw {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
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

// decodeGETRequest enforces strict, fail-closed decoding for GET/HEAD requests:
//  1. URL query syntax/limits are always validated first, regardless of Content-Type.
//  2. Content-Type is checked before reading request.Body so ignored content types
//     are never buffered (draining only when bodyIsBounded).
//  3. Bodyless GET/HEAD requests always decode URL query parameters even when a
//     client sends a JSON, urlencoded, or multipart Content-Type header.
//  4. GET/HEAD requests with a non-empty JSON or form body reject URL query
//     parameters that target dst (preventing silent bypass of URL filters such
//     as ?NamePrefix=/other/ by a {} body), while still allowing non-DTO
//     pagination/cache parameters (e.g. ?page=1, ?offset=0&limit=10, ?v=...).
//
// It returns the decoded JSON body bytes (when a non-empty JSON body was used)
// and the strictly parsed URL query values so callers can inspect them in one pass.
func decodeGETRequest(dst any, request *http.Request) (jsonBody []byte, urlValues url.Values, err error) {
	urlValues, err = query_models.ParseQueryStrict(request.URL.RawQuery)
	if err != nil {
		return nil, nil, err
	}

	baseCT := baseContentType(request.Header.Get("Content-type"))
	switch baseCT {
	case constants.JSON:
		bodyBytes, err := readAndRestoreBody(request)
		if err != nil {
			return nil, nil, err
		}
		if len(bytes.TrimSpace(bodyBytes)) > 0 {
			if urlValuesTargetStruct(dst, urlValues) {
				return nil, nil, fmt.Errorf("%w: cannot combine parameters in both URL query and request body", query_models.ErrInvalidQueryString)
			}
			// KAN-22: No JSON body size limit is by design. Mahresources is a personal information
			// management application designed to run on private/internal networks with no authentication
			// layer. All users are trusted, and large JSON payloads are expected for bulk operations.
			if err := json.Unmarshal(bodyBytes, dst); err != nil {
				return nil, nil, err
			}
			return bodyBytes, urlValues, nil
		}

	case constants.UrlEncodedForm:
		bodyBytes, err := readAndRestoreBody(request)
		if err != nil {
			return nil, nil, err
		}
		if len(bytes.TrimSpace(bodyBytes)) > 0 {
			formValues, err := query_models.ParseQueryStrict(string(bodyBytes))
			if err != nil {
				return nil, nil, err
			}
			if len(formValues) > 0 {
				if urlValuesTargetStruct(dst, urlValues) {
					return nil, nil, fmt.Errorf("%w: cannot combine parameters in both URL query and request body", query_models.ErrInvalidQueryString)
				}
				request.PostForm = formValues
				if err := decoder.Decode(dst, formValues); err != nil {
					return nil, nil, err
				}
				query_models.FillMetaQueryFromValues(formValues, dst)
				return nil, urlValues, nil
			}
		}

	case constants.MultiPartForm:
		bodyBytes, err := readAndRestoreBody(request)
		if err != nil {
			return nil, nil, err
		}
		if len(bytes.TrimSpace(bodyBytes)) > 0 {
			if request.MultipartForm == nil {
				if err := request.ParseMultipartForm(int64(32) << 20); err != nil {
					return nil, nil, err
				}
				request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
			formValues := url.Values(request.MultipartForm.Value)
			if len(formValues) > 0 {
				if urlValuesTargetStruct(dst, urlValues) {
					return nil, nil, fmt.Errorf("%w: cannot combine parameters in both URL query and request body", query_models.ErrInvalidQueryString)
				}
				request.PostForm = formValues
				if err := decoder.Decode(dst, formValues); err != nil {
					return nil, nil, err
				}
				query_models.FillMetaQueryFromValues(formValues, dst)
				return nil, urlValues, nil
			}
		}

	default:
		if bodyIsBounded(request) && request.Body != nil {
			if _, err := io.Copy(io.Discard, request.Body); err != nil {
				return nil, nil, err
			}
		}
	}

	if err := decoder.Decode(dst, urlValues); err != nil {
		return nil, nil, err
	}
	// gorilla/schema converter doesn't work for slice fields; parse manually
	query_models.FillMetaQueryFromValues(urlValues, dst)
	return nil, urlValues, nil
}

func tryFillStructValuesFromGETRequest(dst any, request *http.Request) error {
	_, _, err := decodeGETRequest(dst, request)
	return err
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
