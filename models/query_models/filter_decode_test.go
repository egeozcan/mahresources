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

	t.Run("slice fields allowed to repeat across cases", func(t *testing.T) {
		vals := url.Values{
			"Tags":   {"1", "2"},
			"tags":   {"3"},
			"SortBy": {"created_at desc"},
			"sortBy": {"name asc"},
		}
		assert.NoError(t, RejectConflictingScalarParams(&ResourceSearchQuery{}, vals))

		// Slice field with schema:"id" alias is not treated as scalar.
		pickerVals := url.Values{
			"id": {"1", "2"},
			"ID": {"3"},
		}
		assert.NoError(t, RejectConflictingScalarParams(&EntityPickerResolveQuery{}, pickerVals))
	})

	t.Run("embedded struct scalar fields checked", func(t *testing.T) {
		vals := url.Values{
			"Name": {"first"},
			"name": {"second"},
		}
		err := RejectConflictingScalarParams(&ResourceEditor{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("schema tag alias checked", func(t *testing.T) {
		vals := url.Values{
			"g1": {"10"},
			"G1": {"20"},
		}
		err := RejectConflictingScalarParams(&CrossGroupCompareQuery{}, vals)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("schema ignored and unknown keys do not reject", func(t *testing.T) {
		vals := url.Values{
			"unknownKey":           {"a"},
			"UNKNOWNKEY":           {"b"},
			"KeepResourceCategory": {"true"},
			"keepResourceCategory": {"false"},
		}
		assert.NoError(t, RejectConflictingScalarParams(&ResourceEditor{}, vals))
	})
}

func TestDecodeFiltersRejectConflictingScalarParams(t *testing.T) {
	t.Run("DecodeResourceFilter rejects conflicting NamePrefix", func(t *testing.T) {
		_, err := DecodeResourceFilter("NamePrefix=/foo/&namePrefix=/bar/")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrConflictingQueryParam))
	})

	t.Run("DecodeResourceFilter allows identical duplicate NamePrefix", func(t *testing.T) {
		q, err := DecodeResourceFilter("NamePrefix=/foo/&namePrefix=/foo/")
		require.NoError(t, err)
		assert.Equal(t, "/foo/", q.NamePrefix)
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
}
