package query_models

import (
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/gorilla/schema"
)

// ErrConflictingQueryParam is returned when a request supplies conflicting
// values for the same scalar parameter (including case-variant spellings like
// NamePrefix=/foo/&namePrefix=/bar/ that gorilla/schema would otherwise decode
// nondeterministically due to Go map iteration order).
var ErrConflictingQueryParam = errors.New("conflicting duplicate query parameter")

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

		names := []string{strings.ToLower(f.Name)}
		if tagName != "" {
			tagLower := strings.ToLower(tagName)
			if tagLower != names[0] {
				names = append(names, tagLower)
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

// RejectConflictingScalarParams rejects url.Values that carry conflicting
// values for any scalar field on dst's struct type.
//
// gorilla/schema matches keys case-insensitively while iterating Go's
// url.Values map in random order, so case-variant duplicates like
// NamePrefix=/foo/&namePrefix=/bar/ decode nondeterministically across calls.
//
// Same-key repeated values for boolean fields (e.g., an HTML hidden
// value="false" paired with a checkbox value="true" using the exact same key)
// are allowed; distinct case-variant keys with conflicting values are always
// rejected, and conflicting values for any non-boolean scalar field are always
// rejected. Identical repeated values (e.g., NamePrefix=/foo/&namePrefix=/foo/)
// are unambiguous and allowed.
func RejectConflictingScalarParams(dst any, values url.Values) error {
	if dst == nil || len(values) == 0 {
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

	type paramGroup struct {
		info     scalarFieldInfo
		keyCount int
		hasVal   bool
		firstVal string
		conflict bool
	}
	groups := make(map[string]*paramGroup)

	for k, vals := range values {
		lower := strings.ToLower(k)
		info, ok := fields[lower]
		if !ok {
			continue
		}
		g := groups[lower]
		if g == nil {
			g = &paramGroup{info: info}
			groups[lower] = g
		}
		g.keyCount++
		for _, v := range vals {
			if !g.hasVal {
				g.firstVal = v
				g.hasVal = true
			} else if v != g.firstVal {
				g.conflict = true
			}
		}
	}

	var conflicting []string
	for _, g := range groups {
		if !g.conflict {
			continue
		}
		if g.info.isBool && g.keyCount == 1 {
			continue
		}
		conflicting = append(conflicting, g.info.canonicalName)
	}
	if len(conflicting) > 0 {
		sort.Strings(conflicting)
		return fmt.Errorf("%w: %s cannot be specified with conflicting values", ErrConflictingQueryParam, conflicting[0])
	}
	return nil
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
	if err := RejectConflictingScalarParams(q, values); err != nil {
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
	if err := RejectConflictingScalarParams(q, values); err != nil {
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
	if err := RejectConflictingScalarParams(q, values); err != nil {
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
