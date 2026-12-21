package query_models

import (
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/gorilla/schema"
)

// ErrConflictingQueryParam is returned when a request supplies conflicting
// values for the same query parameter (including case-variant, Unicode
// case-fold, or numeric index-segment spellings like
// NamePrefix=/foo/&namePrefix=/bar/, Tags=1&tags=2, SeriesId=1&ſeriesId=2,
// MetaQuery.0.Key=a&metaquery.0.key=b, or MetaQuery.0.Key=a&MetaQuery.00.Key=b
// that gorilla/schema would otherwise decode nondeterministically due to Go map
// iteration order).
var ErrConflictingQueryParam = errors.New("conflicting duplicate query parameter")

// canonicalPathKey canonicalizes a dotted query parameter key so that any two
// keys gorilla/schema resolves to the same struct field or slice element map to
// the same string. Segment 0 (the top-level field name) is folded with
// CanonicalFoldKey; subsequent segments are parsed as decimal integers when
// possible (matching gorilla/schema's strconv.ParseInt(seg, 10, 0) slice-index
// parsing, so "0", "00", "+0", and "-0" all canonicalize to "0", and "01"
// canonicalizes to "1") and otherwise folded with CanonicalFoldKey.
func canonicalPathKey(s string) string {
	if !strings.Contains(s, ".") {
		return CanonicalFoldKey(s)
	}
	parts := strings.Split(s, ".")
	parts[0] = CanonicalFoldKey(parts[0])
	for i := 1; i < len(parts); i++ {
		if n, err := strconv.ParseInt(parts[i], 10, 0); err == nil {
			parts[i] = strconv.FormatInt(n, 10)
		} else {
			parts[i] = CanonicalFoldKey(parts[i])
		}
	}
	return strings.Join(parts, ".")
}

// CanonicalFoldKey maps s to a canonical string such that
// CanonicalFoldKey(a) == CanonicalFoldKey(b) if and only if
// strings.EqualFold(a, b) for all Unicode strings (including non-ASCII
// simple case-folding equivalents such as 'ſ' U+017F <-> 's'/'S' and
// 'K' U+212A <-> 'k'/'K').
func CanonicalFoldKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		minR := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < minR {
				minR = f
			}
		}
		b.WriteRune(minR)
	}
	return b.String()
}

type scalarFieldInfo struct {
	canonicalName string
	isBool        bool
}

var scalarFieldCache sync.Map // map[reflect.Type]map[string]scalarFieldInfo

func isScalarKind(k reflect.Kind) bool {
	switch k {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func scalarFieldsForType(t reflect.Type) map[string]scalarFieldInfo {
	if cached, ok := scalarFieldCache.Load(t); ok {
		return cached.(map[string]scalarFieldInfo)
	}
	fields := make(map[string]scalarFieldInfo)
	seen := make(map[string]struct{})
	collectScalarFields(t, fields, seen)
	actual, _ := scalarFieldCache.LoadOrStore(t, fields)
	return actual.(map[string]scalarFieldInfo)
}

func collectScalarFields(t reflect.Type, out map[string]scalarFieldInfo, seen map[string]struct{}) {
	// Collect direct (non-anonymous) fields first so outer fields shadow embedded
	// fields with the same name, matching Go's field promotion rules.
	var embedded []reflect.Type
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tagName, _, _ := strings.Cut(f.Tag.Get("schema"), ",")
		if tagName == "-" {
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

		names := []string{CanonicalFoldKey(f.Name)}
		if tagName != "" {
			tagFold := CanonicalFoldKey(tagName)
			if tagFold != names[0] {
				names = append(names, tagFold)
			}
		}

		if isScalarKind(ft.Kind()) {
			canonical := f.Name
			if tagName != "" {
				canonical = tagName
			}
			info := scalarFieldInfo{
				canonicalName: canonical,
				isBool:        ft.Kind() == reflect.Bool,
			}
			for _, n := range names {
				if _, exists := seen[n]; exists {
					continue
				}
				seen[n] = struct{}{}
				out[n] = info
			}
		} else {
			for _, n := range names {
				seen[n] = struct{}{}
			}
		}
	}

	for _, et := range embedded {
		collectScalarFields(et, out, seen)
	}
}

// RejectConflictingQueryParams rejects url.Values that carry conflicting
// values for the same query parameter.
//
// gorilla/schema matches keys using Unicode simple case-folding
// (strings.EqualFold) and parses dotted slice indices with strconv.ParseInt
// while iterating Go's url.Values map in random order, so differently-spelled
// colliding keys (including scalars like NamePrefix=/foo/&namePrefix=/bar/,
// Unicode fold equivalents like SeriesId=1&ſeriesId=2, slices like
// Tags=1&tags=2 or SortBy=a&sortby=b, and nested/indexed paths like
// MetaQuery.0.Key=a&metaquery.0.key=b or MetaQuery.0.Key=a&MetaQuery.00.Key=b)
// would otherwise decode nondeterministically across calls.
//
// Rules:
//  1. Across ALL keys in values (scalars, slices, nested/indexed paths), if
//     two or more distinct keys share the same canonicalPathKey and do not
//     carry identical value slices, the request is rejected. Identical value
//     slices under colliding spellings (e.g., NamePrefix=/foo/&namePrefix=/foo/,
//     Tags=1&tags=1, MetaQuery.0.Key=a&MetaQuery.00.Key=a) are deterministic
//     and allowed, and repeated values under ONE spelling (e.g., Tags=1&Tags=2,
//     SortBy=created_at desc&SortBy=id desc) work normally.
//  2. For any non-boolean scalar field on dst's struct type (matched via
//     CanonicalFoldKey), repeated conflicting values under the same key (e.g.,
//     NamePrefix=/foo/&NamePrefix=/bar/) are rejected. Same-key repeated values
//     for boolean fields (e.g., an HTML hidden value="false" paired with a
//     checkbox value="true") are allowed.
func RejectConflictingQueryParams(dst any, values url.Values) error {
	if len(values) == 0 {
		return nil
	}

	// Pass 1: Reject distinct colliding parameter spellings (under Unicode
	// simple case-folding and gorilla/schema numeric index parsing) whose value
	// slices differ.
	foldedKeys := make(map[string][]string, len(values))
	for k := range values {
		fold := canonicalPathKey(k)
		foldedKeys[fold] = append(foldedKeys[fold], k)
	}

	var spellingConflicts []string
	for _, keys := range foldedKeys {
		if len(keys) < 2 {
			continue
		}
		sort.Strings(keys)
		firstVals := values[keys[0]]
		for _, k := range keys[1:] {
			if !slices.Equal(firstVals, values[k]) {
				spellingConflicts = append(spellingConflicts, keys[0])
				break
			}
		}
	}
	if len(spellingConflicts) > 0 {
		sort.Strings(spellingConflicts)
		return fmt.Errorf("%w: %s cannot be specified with conflicting parameter spellings", ErrConflictingQueryParam, spellingConflicts[0])
	}

	// Pass 2: Reject same-key repeated conflicting values on non-bool scalar
	// fields of dst.
	if dst == nil {
		return nil
	}
	t := reflect.TypeOf(dst)
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}

	fields := scalarFieldsForType(t)
	if len(fields) == 0 {
		return nil
	}

	var valueConflicts []string
	for k, vals := range values {
		if len(vals) <= 1 {
			continue
		}
		info, ok := fields[CanonicalFoldKey(k)]
		if !ok || info.isBool {
			continue
		}
		first := vals[0]
		for _, v := range vals[1:] {
			if v != first {
				valueConflicts = append(valueConflicts, info.canonicalName)
				break
			}
		}
	}
	if len(valueConflicts) > 0 {
		sort.Strings(valueConflicts)
		return fmt.Errorf("%w: %s cannot be specified with conflicting values", ErrConflictingQueryParam, valueConflicts[0])
	}
	return nil
}

// RejectConflictingScalarParams is an alias for RejectConflictingQueryParams.
func RejectConflictingScalarParams(dst any, values url.Values) error {
	return RejectConflictingQueryParams(dst, values)
}

// filterDecoder decodes a list page's query string into the entity's real
// search DTO. It ignores unknown keys, exactly like the server's own request
// decoders: a filter string may carry keys this package does not know
// (pagination controls, UI state) and refusing the whole edit over one of them
// would be the wrong answer.
var filterDecoder = schema.NewDecoder()

func init() {
	filterDecoder.IgnoreUnknownKeys(true)
	filterDecoder.RegisterConverter(ColumnMeta{}, func(s string) reflect.Value {
		return reflect.ValueOf(ParseMeta(s))
	})
}

// DecodeResourceFilter decodes a raw filter query string (with or without a
// leading "?") into a ResourceSearchQuery.
//
// MaxResults and SortBy are zeroed after the decode, deliberately. They arrive
// on the same list URL but they are pagination and presentation, not predicate:
// leaving MaxResults in place would silently mass-edit only the first
// page-size worth of the matched set.
func DecodeResourceFilter(filter string) (*ResourceSearchQuery, error) {
	values, err := parseFilterValues(filter)
	if err != nil {
		return nil, err
	}
	q := &ResourceSearchQuery{}
	if err := RejectConflictingQueryParams(q, values); err != nil {
		return nil, err
	}
	if err := filterDecoder.Decode(q, values); err != nil {
		return nil, err
	}
	FillMetaQueryFromValues(values, q)
	q.MaxResults = 0
	q.SortBy = nil
	return q, nil
}

// DecodeNoteFilter decodes a raw filter query string into a NoteQuery.
// SortBy is zeroed: presentation, not predicate. See DecodeResourceFilter.
func DecodeNoteFilter(filter string) (*NoteQuery, error) {
	values, err := parseFilterValues(filter)
	if err != nil {
		return nil, err
	}
	q := &NoteQuery{}
	if err := RejectConflictingQueryParams(q, values); err != nil {
		return nil, err
	}
	if err := filterDecoder.Decode(q, values); err != nil {
		return nil, err
	}
	FillMetaQueryFromValues(values, q)
	q.SortBy = nil
	return q, nil
}

// DecodeGroupFilter decodes a raw filter query string into a GroupQuery.
// SortBy is zeroed: presentation, not predicate. See DecodeResourceFilter.
func DecodeGroupFilter(filter string) (*GroupQuery, error) {
	values, err := parseFilterValues(filter)
	if err != nil {
		return nil, err
	}
	q := &GroupQuery{}
	if err := RejectConflictingQueryParams(q, values); err != nil {
		return nil, err
	}
	if err := filterDecoder.Decode(q, values); err != nil {
		return nil, err
	}
	FillMetaQueryFromValues(values, q)
	q.SortBy = nil
	return q, nil
}

func parseFilterValues(filter string) (url.Values, error) {
	return url.ParseQuery(strings.TrimPrefix(filter, "?"))
}
