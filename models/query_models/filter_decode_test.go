package query_models

import (
	"errors"
	"net/url"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRejectConflictingScalarParams(t *testing.T) {
	t.Run("case-variant conflicting string params rejected", func(t *testing.T) {
		vals := url.Values{
			"NamePrefix": {"/foo/"},
			"namePrefix": {"/bar/"},
		}
		err := RejectConflictingScalarParams(&ResourceSearchQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
		assert.Contains(t, err.Error(), "NamePrefix")
	})

	t.Run("case-variant conflicting MRQL rejected", func(t *testing.T) {
		vals := url.Values{
			"MRQL": {`name~"foo"`},
			"mrql": {`name~"bar"`},
		}
		err := RejectConflictingScalarParams(&ResourceSearchQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("case-variant conflicting ID rejected", func(t *testing.T) {
		vals := url.Values{
			"ID": {"1"},
			"id": {"2"},
		}
		err := RejectConflictingScalarParams(&EntityIdQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("empty vs non-empty case-variant rejected", func(t *testing.T) {
		vals := url.Values{
			"NamePrefix": {""},
			"namePrefix": {"/foo/"},
		}
		err := RejectConflictingScalarParams(&ResourceSearchQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("same-key conflicting non-bool scalar rejected", func(t *testing.T) {
		vals := url.Values{
			"NamePrefix": {"/foo/", "/bar/"},
		}
		err := RejectConflictingScalarParams(&ResourceSearchQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("identical values across case-variant keys allowed", func(t *testing.T) {
		vals := url.Values{
			"NamePrefix": {"/foo/"},
			"namePrefix": {"/foo/"},
		}
		assert.NoError(t, RejectConflictingScalarParams(&ResourceSearchQuery{}, vals))
	})

	t.Run("same-key repeated bool allowed for HTML checkbox hidden companion", func(t *testing.T) {
		vals := url.Values{
			"Untagged": {"false", "true"},
		}
		assert.NoError(t, RejectConflictingScalarParams(&ResourceSearchQuery{}, vals))

		// Pointer-to-bool field also allows same-key hidden companion pattern.
		ptrVals := url.Values{
			"keepAsVersionIdentical": {"false", "true"},
		}
		assert.NoError(t, RejectConflictingScalarParams(&ResourceReductionCreator{}, ptrVals))
	})

	t.Run("case-variant conflicting bool rejected", func(t *testing.T) {
		vals := url.Values{
			"Untagged": {"false"},
			"untagged": {"true"},
		}
		err := RejectConflictingScalarParams(&ResourceSearchQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))

		ptrVals := url.Values{
			"KeepAsVersionIdentical": {"false"},
			"keepAsVersionIdentical": {"true"},
		}
		err = RejectConflictingScalarParams(&ResourceReductionCreator{}, ptrVals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("mixed-case conflicting slice fields rejected", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			dst  any
			vals url.Values
		}{
			{
				name: "Tags vs tags",
				dst:  &ResourceSearchQuery{},
				vals: url.Values{"Tags": {"1"}, "tags": {"2"}},
			},
			{
				name: "SortBy vs sortby",
				dst:  &ResourceSearchQuery{},
				vals: url.Values{"SortBy": {"id asc"}, "sortby": {"id desc"}},
			},
			{
				name: "picker id vs ID",
				dst:  &EntityPickerResolveQuery{},
				vals: url.Values{"id": {"1", "2"}, "ID": {"3"}},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := RejectConflictingQueryParams(tc.dst, tc.vals)
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrConflictingQueryParam))
			})
		}
	})

	t.Run("single-spelling repeated slices and identical case-variant slices allowed", func(t *testing.T) {
		vals := url.Values{
			"Tags":   {"1", "2"},
			"SortBy": {"created_at desc", "id desc"},
		}
		assert.NoError(t, RejectConflictingQueryParams(&ResourceSearchQuery{}, vals))

		identicalSliceVals := url.Values{
			"Tags": {"1", "2"},
			"tags": {"1", "2"},
		}
		assert.NoError(t, RejectConflictingQueryParams(&ResourceSearchQuery{}, identicalSliceVals))

		pickerVals := url.Values{
			"id": {"1", "2"},
		}
		assert.NoError(t, RejectConflictingQueryParams(&EntityPickerResolveQuery{}, pickerVals))
	})

	t.Run("Unicode simple case-fold collisions rejected", func(t *testing.T) {
		assert.Equal(t, CanonicalFoldKey("SeriesId"), CanonicalFoldKey("ſeriesId"))
		assert.Equal(t, CanonicalFoldKey("Keep"), CanonicalFoldKey("Keep"))

		// Distinct keys colliding via Latin small letter long s (U+017F).
		err := RejectConflictingQueryParams(&ResourceSearchQuery{}, url.Values{
			"SeriesId": {"1"},
			"ſeriesId": {"2"},
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))

		// Same key repeated with conflicting values using long s (U+017F).
		err = RejectConflictingQueryParams(&ResourceSearchQuery{}, url.Values{
			"ſeriesId": {"1", "2"},
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))

		// Distinct keys colliding via Kelvin sign (U+212A).
		err = RejectConflictingQueryParams(&ResourceSearchQuery{}, url.Values{
			"MetaQuery.0.Key": {"a"},
			"MetaQuery.0.Key": {"b"},
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("nested indexed path case-variant collisions rejected", func(t *testing.T) {
		vals := url.Values{
			"MetaQuery.0.Key":       {"abc"},
			"metaquery.0.key":       {"xyz"},
			"MetaQuery.0.Operation": {"EQ"},
		}
		err := RejectConflictingQueryParams(&ResourceSearchQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))

		// Distinct indices do not collide.
		okVals := url.Values{
			"MetaQuery.0.Key": {"abc"},
			"MetaQuery.1.Key": {"xyz"},
		}
		assert.NoError(t, RejectConflictingQueryParams(&ResourceSearchQuery{}, okVals))
	})

	t.Run("nested numeric index segment collisions rejected (0 vs 00, +0, -0, 01 vs 1)", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			vals url.Values
		}{
			{
				name: "0 vs 00",
				vals: url.Values{
					"MetaQuery.0.Key":  {"a"},
					"MetaQuery.00.Key": {"b"},
				},
			},
			{
				name: "0 vs 00 mixed case",
				vals: url.Values{
					"MetaQuery.0.Key":  {"a"},
					"metaquery.00.key": {"b"},
				},
			},
			{
				name: "+0 vs 0",
				vals: url.Values{
					"MetaQuery.+0.Key": {"a"},
					"MetaQuery.0.Key":  {"b"},
				},
			},
			{
				name: "-0 vs 0",
				vals: url.Values{
					"MetaQuery.-0.Key": {"a"},
					"MetaQuery.0.Key":  {"b"},
				},
			},
			{
				name: "01 vs 1",
				vals: url.Values{
					"MetaQuery.01.Key": {"a"},
					"MetaQuery.1.Key":  {"b"},
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := RejectConflictingQueryParams(&ResourceSearchQuery{}, tc.vals)
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrConflictingQueryParam))
			})
		}

		// Identical values across numeric index variants are deterministic and allowed.
		assert.NoError(t, RejectConflictingQueryParams(&ResourceSearchQuery{}, url.Values{
			"MetaQuery.0.Key":  {"a"},
			"MetaQuery.00.Key": {"a"},
		}))

		// Distinct numeric indices (0 vs 01 -> 0 vs 1) do not collide.
		assert.NoError(t, RejectConflictingQueryParams(&ResourceSearchQuery{}, url.Values{
			"MetaQuery.0.Key":  {"a"},
			"MetaQuery.01.Key": {"b"},
		}))
	})

	t.Run("embedded struct scalar fields checked", func(t *testing.T) {
		vals := url.Values{
			"Name": {"first"},
			"name": {"second"},
		}
		err := RejectConflictingQueryParams(&ResourceEditor{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("schema tag alias checked", func(t *testing.T) {
		vals := url.Values{
			"g1": {"10"},
			"G1": {"20"},
		}
		err := RejectConflictingQueryParams(&CrossGroupCompareQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("unknown presentation and UI keys ignored when dst does not decode them", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			dst  any
			vals url.Values
		}{
			{
				name: "Page vs page on ResourceSearchQuery",
				dst:  &ResourceSearchQuery{},
				vals: url.Values{"NamePrefix": {"/a/"}, "Page": {"1"}, "page": {"2"}},
			},
			{
				name: "Columns vs columns on ResourceSearchQuery",
				dst:  &ResourceSearchQuery{},
				vals: url.Values{"NamePrefix": {"/a/"}, "Columns": {"12"}, "columns": {"13"}},
			},
			{
				name: "TimelineMode vs timelineMode on ResourceSearchQuery",
				dst:  &ResourceSearchQuery{},
				vals: url.Values{"NamePrefix": {"/a/"}, "TimelineMode": {"updated"}, "timelineMode": {"created"}},
			},
			{
				name: "other unknown UI keys and dotted unknown keys on ResourceSearchQuery",
				dst:  &ResourceSearchQuery{},
				vals: url.Values{
					"granularity":   {"monthly"},
					"Granularity":   {"weekly"},
					"anchor":        {"2026-01-01"},
					"Anchor":        {"2026-02-01"},
					"pageSize":      {"10"},
					"PageSize":      {"20"},
					"utm_source":    {"a"},
					"UTM_SOURCE":    {"b"},
					"Unknown.0.Key": {"x"},
					"unknown.0.key": {"y"},
				},
			},
			{
				name: "unknown keys on ResourceEditor",
				dst:  &ResourceEditor{},
				vals: url.Values{"unknownKey": {"a"}, "UNKNOWNKEY": {"b"}},
			},
			{
				name: "schema-ignored field on ResourceFromRemoteCreator",
				dst:  &ResourceFromRemoteCreator{},
				vals: url.Values{"Headers": {"a"}, "headers": {"b"}},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				assert.NoError(t, RejectConflictingQueryParams(tc.dst, tc.vals))
			})
		}

		// Real ResourceSearchQuery fields still strictly reject conflicts even when
		// accompanied by unknown presentation keys.
		for _, tc := range []struct {
			name string
			vals url.Values
		}{
			{
				name: "NamePrefix conflict alongside Page/page",
				vals: url.Values{"Page": {"1"}, "page": {"2"}, "NamePrefix": {"/a/"}, "namePrefix": {"/b/"}},
			},
			{
				name: "Tags conflict alongside Columns/columns",
				vals: url.Values{"Columns": {"12"}, "columns": {"13"}, "Tags": {"1"}, "tags": {"2"}},
			},
			{
				name: "SeriesId long-s conflict",
				vals: url.Values{"Page": {"1"}, "page": {"2"}, "SeriesId": {"1"}, "ſeriesId": {"2"}},
			},
			{
				name: "MetaQuery numeric index conflict",
				vals: url.Values{"Page": {"1"}, "page": {"2"}, "MetaQuery.0.Key": {"a"}, "MetaQuery.00.Key": {"b"}},
			},
			{
				name: "ResourceCategoryId conflict",
				vals: url.Values{"ResourceCategoryId": {"1"}, "resourcecategoryid": {"2"}},
			},
			{
				name: "MRQL conflict",
				vals: url.Values{"MRQL": {`name~"a"`}, "mrql": {`name~"b"`}},
			},
			{
				name: "SortBy conflict",
				vals: url.Values{"SortBy": {"id asc"}, "sortby": {"id desc"}},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := RejectConflictingQueryParams(&ResourceSearchQuery{}, tc.vals)
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrConflictingQueryParam))
			})
		}

		// Page IS a decoded field on EntityPickerQuery, so Page=1&page=2 MUST still be rejected there.
		err := RejectConflictingQueryParams(&EntityPickerQuery{}, url.Values{
			"Page": {"1"},
			"page": {"2"},
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))

		// Same-key conflicting Page on EntityPickerQuery is also rejected.
		err = RejectConflictingQueryParams(&EntityPickerQuery{}, url.Values{
			"page": {"1", "2"},
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))

		// When dst is nil, all colliding parameter spellings are still rejected.
		err = RejectConflictingQueryParams(nil, url.Values{
			"unknownKey": {"a"},
			"UNKNOWNKEY": {"b"},
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("dotted paths that do not resolve on dst are ignored while valid nested paths still reject", func(t *testing.T) {
		rsqType := reflect.TypeOf(ResourceSearchQuery{})
		for _, tc := range []struct {
			key        string
			wantOK     bool
			wantScalar bool
			wantBool   bool
			wantCanon  string
		}{
			{"NamePrefix", true, true, false, "NamePrefix"},
			{"Untagged", true, true, true, "Untagged"},
			{"NamePrefix.extra", false, false, false, ""},
			{"NamePrefix.", false, false, false, ""},
			{"Tags", true, false, false, "Tags"},
			{"Tags.0", true, true, false, "Tags.0"},
			{"Tags.00", true, true, false, "Tags.0"},
			{"Tags.+0", true, true, false, "Tags.0"},
			{"Tags.-0", true, true, false, "Tags.0"},
			{"Tags.-1", false, false, false, ""},
			{"Tags.foo", false, false, false, ""},
			{"Tags.0.extra", false, false, false, ""},
			{"MetaQuery", true, false, false, "MetaQuery"},
			{"MetaQuery.0", true, false, false, "MetaQuery.0"},
			{"MetaQuery.0.Key", true, true, false, "MetaQuery.0.Key"},
			{"MetaQuery.00.Key", true, true, false, "MetaQuery.0.Key"},
			{"metaquery.00.key", true, true, false, "MetaQuery.0.Key"},
			{"MetaQuery.0.Value", true, false, false, "MetaQuery.0.Value"},
			{"MetaQuery.0.Value.extra", false, false, false, ""},
			{"MetaQuery.0.Key.extra", false, false, false, ""},
			{"MetaQuery.0.NoSuchField", false, false, false, ""},
			{"MetaQuery.foo.Key", false, false, false, ""},
			{"MetaQuery..Key", false, false, false, ""},
			{".NamePrefix", false, false, false, ""},
		} {
			info, ok := resolvesToDecodedPath(rsqType, tc.key)
			assert.Equal(t, tc.wantOK, ok, "key=%q", tc.key)
			if tc.wantOK {
				assert.Equal(t, tc.wantScalar, info.isScalar, "isScalar key=%q", tc.key)
				assert.Equal(t, tc.wantBool, info.isBool, "isBool key=%q", tc.key)
				assert.Equal(t, tc.wantCanon, info.canonicalName, "canonicalName key=%q", tc.key)
			}
		}

		// Maps, arrays, pointer elements, and bool slices are traversed accurately.
		type nestedChild struct {
			Label string
		}
		type compositeDTO struct {
			MapField   map[string]*nestedChild
			ArrayField [2]string
			PtrSlice   []*nestedChild
			BoolSlice  []bool
		}
		compType := reflect.TypeOf(compositeDTO{})
		info, ok := resolvesToDecodedPath(compType, "MapField.anyKey.Label")
		assert.True(t, ok)
		assert.True(t, info.isScalar)
		assert.False(t, info.isBool)
		assert.Equal(t, "MapField.anyKey.Label", info.canonicalName)

		_, ok = resolvesToDecodedPath(compType, "MapField.anyKey.Missing")
		assert.False(t, ok)

		info, ok = resolvesToDecodedPath(compType, "ArrayField.0")
		assert.True(t, ok)
		assert.True(t, info.isScalar)
		assert.False(t, info.isBool)
		assert.Equal(t, "ArrayField.0", info.canonicalName)

		_, ok = resolvesToDecodedPath(compType, "ArrayField.1")
		assert.True(t, ok)
		_, ok = resolvesToDecodedPath(compType, "ArrayField.2")
		assert.False(t, ok)

		info, ok = resolvesToDecodedPath(compType, "PtrSlice.0.Label")
		assert.True(t, ok)
		assert.True(t, info.isScalar)
		assert.False(t, info.isBool)
		assert.Equal(t, "PtrSlice.0.Label", info.canonicalName)

		_, ok = resolvesToDecodedPath(compType, "PtrSlice.0.Label.extra")
		assert.False(t, ok)

		info, ok = resolvesToDecodedPath(compType, "BoolSlice.0")
		assert.True(t, ok)
		assert.True(t, info.isScalar)
		assert.True(t, info.isBool)
		assert.Equal(t, "BoolSlice.0", info.canonicalName)

		// Same-key repeated bool on an indexed bool slice element is allowed.
		assert.NoError(t, RejectConflictingQueryParams(&compositeDTO{}, url.Values{
			"BoolSlice.0": {"false", "true"},
		}))

		// Unresolved dotted keys on real roots must be ignored (no conflict error).
		for _, tc := range []struct {
			name string
			vals url.Values
		}{
			{
				name: "extra segment under scalar NamePrefix",
				vals: url.Values{
					"NamePrefix":       {"/one/"},
					"NamePrefix.extra": {"x"},
					"nameprefix.extra": {"y"},
				},
			},
			{
				name: "non-numeric index under slice Tags",
				vals: url.Values{
					"Tags.foo": {"x"},
					"tags.foo": {"y"},
				},
			},
			{
				name: "negative index under slice Tags",
				vals: url.Values{
					"Tags.-1": {"x"},
					"tags.-1": {"y"},
				},
			},
			{
				name: "unknown nested field under MetaQuery.0",
				vals: url.Values{
					"MetaQuery.0.NoSuchField": {"x"},
					"metaquery.0.nosuchfield": {"y"},
				},
			},
			{
				name: "extra segment under scalar MetaQuery.0.Key",
				vals: url.Values{
					"MetaQuery.0.Key.extra": {"x"},
					"metaquery.0.key.extra": {"y"},
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				assert.NoError(t, RejectConflictingQueryParams(&ResourceSearchQuery{}, tc.vals))
			})
		}

		// Valid nested/indexed paths continue to reject collisions, including
		// same-spelling repeated conflicting values on nested scalar fields
		// and indexed scalar slice elements.
		for _, tc := range []struct {
			name        string
			vals        url.Values
			wantContain string
		}{
			{
				name: "Tags.0 vs Tags.00",
				vals: url.Values{
					"Tags.0":  {"1"},
					"Tags.00": {"2"},
				},
				wantContain: "Tags.0",
			},
			{
				name: "MetaQuery.0.Key vs MetaQuery.00.Key",
				vals: url.Values{
					"MetaQuery.0.Key":  {"a"},
					"MetaQuery.00.Key": {"b"},
				},
				wantContain: "MetaQuery.0",
			},
			{
				name: "same-spelling MetaQuery.0.Key conflict",
				vals: url.Values{
					"MetaQuery.0.Key": {"rating", "status"},
				},
				wantContain: "MetaQuery.0.Key",
			},
			{
				name: "same-spelling lowercase metaquery.00.key conflict",
				vals: url.Values{
					"metaquery.00.key": {"rating", "status"},
				},
				wantContain: "MetaQuery.0.Key",
			},
			{
				name: "same-spelling Tags.0 conflict",
				vals: url.Values{
					"Tags.0": {"1", "2"},
				},
				wantContain: "Tags.0",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := RejectConflictingQueryParams(&ResourceSearchQuery{}, tc.vals)
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrConflictingQueryParam))
				assert.Contains(t, err.Error(), tc.wantContain)
			})
		}

		// Identical repeated values on nested scalar fields / indexed scalar
		// elements are deterministic and allowed.
		assert.NoError(t, RejectConflictingQueryParams(&ResourceSearchQuery{}, url.Values{
			"MetaQuery.0.Key": {"rating", "rating"},
			"Tags.0":          {"1", "1"},
		}))
	})
}

func TestDecodeFiltersRejectConflictingScalarParams(t *testing.T) {
	t.Run("DecodeResourceFilter rejects conflicting NamePrefix, Tags, SeriesId long-s, and MetaQuery path", func(t *testing.T) {
		for _, raw := range []string{
			"NamePrefix=/foo/&namePrefix=/bar/",
			"Tags=1&tags=2",
			"SeriesId=1&ſeriesId=2",
			"MetaQuery.0.Key=abc&metaquery.0.key=xyz&MetaQuery.0.Operation=EQ",
			"NamePrefix=/foo/&MetaQuery.0.Key=a&MetaQuery.00.Key=b",
			"NamePrefix=/foo/&MetaQuery.0.Key=a&metaquery.00.key=b",
			"NamePrefix=/foo/&MetaQuery.%2B0.Key=a&MetaQuery.0.Key=b",
			"NamePrefix=/foo/&MetaQuery.-0.Key=a&MetaQuery.0.Key=b",
			"MetaQuery.0.Key=rating&MetaQuery.0.Key=status",
			"Tags.0=1&Tags.0=2",
		} {
			_, err := DecodeResourceFilter(raw)
			require.Error(t, err, raw)
			assert.True(t, errors.Is(err, ErrConflictingQueryParam), raw)
		}
	})

	t.Run("DecodeResourceFilter allows identical duplicate NamePrefix, nested scalar duplicates, and single-spelling repeated Tags", func(t *testing.T) {
		q, err := DecodeResourceFilter("NamePrefix=/foo/&namePrefix=/foo/&Tags=1&Tags=2&MetaQuery.0.Key=rating&MetaQuery.0.Key=rating")
		require.NoError(t, err)
		assert.Equal(t, "/foo/", q.NamePrefix)
		assert.Equal(t, []uint{1, 2}, q.Tags)
		require.Len(t, q.MetaQuery, 1)
		assert.Equal(t, "rating", q.MetaQuery[0].Key)
	})

	t.Run("DecodeNoteFilter rejects conflicting Name", func(t *testing.T) {
		_, err := DecodeNoteFilter("Name=alpha&name=beta")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("DecodeGroupFilter rejects conflicting Name", func(t *testing.T) {
		_, err := DecodeGroupFilter("Name=alpha&name=beta")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("DecodeEntityPickerFilter rejects conflicting filter parameters", func(t *testing.T) {
		for _, raw := range []string{
			"NamePrefix=/foo/a&namePrefix=/foo/b",
			"Tags=1&tags=2",
			"SeriesId=1&ſeriesId=2",
			"MetaQuery.0.Key=abc&metaquery.0.key=xyz",
			"NamePrefix=/foo/&MetaQuery.0.Key=a&MetaQuery.00.Key=b",
			"MetaQuery.0.Key=rating&MetaQuery.0.Key=status",
			"Tags.0=1&Tags.0=2",
		} {
			_, err := DecodeEntityPickerFilter("resource", raw)
			require.Error(t, err, raw)
			assert.True(t, errors.Is(err, ErrEntityPickerInput), raw)
			assert.True(t, errors.Is(err, ErrConflictingQueryParam), raw)
		}
	})
}

func TestFillMetaQueryFromValuesCaseVariants(t *testing.T) {
	want := []ColumnMeta{{Key: "a", Value: float64(1), Operation: "EQ"}}

	t.Run("lowercase metaquery matches MetaQuery in DecodeResourceFilter", func(t *testing.T) {
		qCanonical, err := DecodeResourceFilter("NamePrefix=/foo/&MetaQuery=a:EQ:1")
		require.NoError(t, err)
		qLower, err := DecodeResourceFilter("NamePrefix=/foo/&metaquery=a:EQ:1")
		require.NoError(t, err)
		qUpper, err := DecodeResourceFilter("NamePrefix=/foo/&METAQUERY=a:EQ:1")
		require.NoError(t, err)

		assert.Equal(t, want, qCanonical.MetaQuery)
		assert.Equal(t, qCanonical.MetaQuery, qLower.MetaQuery)
		assert.Equal(t, qCanonical.MetaQuery, qUpper.MetaQuery)
	})

	t.Run("identical case-variant MetaQuery copies do not duplicate parsed filter", func(t *testing.T) {
		q, err := DecodeResourceFilter("NamePrefix=/foo/&MetaQuery=a:EQ:1&metaquery=a:EQ:1")
		require.NoError(t, err)
		assert.Equal(t, want, q.MetaQuery)
	})

	t.Run("DecodeEntityPickerFilter parses lowercase metaquery identically to MetaQuery", func(t *testing.T) {
		canonicalAny, err := DecodeEntityPickerFilter("resource", "NamePrefix=/foo/&MetaQuery=a:EQ:1")
		require.NoError(t, err)
		lowerAny, err := DecodeEntityPickerFilter("resource", "NamePrefix=/foo/&metaquery=a:EQ:1")
		require.NoError(t, err)

		qCanonical := canonicalAny.(*ResourceSearchQuery)
		qLower := lowerAny.(*ResourceSearchQuery)
		assert.Equal(t, want, qCanonical.MetaQuery)
		assert.Equal(t, qCanonical.MetaQuery, qLower.MetaQuery)
	})
}
