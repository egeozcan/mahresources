package query_models

import (
	"errors"
	"net/url"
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

	t.Run("conflicting parameter spellings rejected even for unknown keys", func(t *testing.T) {
		vals := url.Values{
			"unknownKey": {"a"},
			"UNKNOWNKEY": {"b"},
		}
		err := RejectConflictingQueryParams(&ResourceEditor{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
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
		} {
			_, err := DecodeResourceFilter(raw)
			require.Error(t, err, raw)
			assert.True(t, errors.Is(err, ErrConflictingQueryParam), raw)
		}
	})

	t.Run("DecodeResourceFilter allows identical duplicate NamePrefix and single-spelling repeated Tags", func(t *testing.T) {
		q, err := DecodeResourceFilter("NamePrefix=/foo/&namePrefix=/foo/&Tags=1&Tags=2")
		require.NoError(t, err)
		assert.Equal(t, "/foo/", q.NamePrefix)
		assert.Equal(t, []uint{1, 2}, q.Tags)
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
