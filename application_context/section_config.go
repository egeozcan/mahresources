package application_context

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxSectionConfigDepth is the deepest nesting of objects and arrays a Section
// Config may have, counting the top-level object as depth 1. The edit page
// serializes the stored value with JSON.stringify, which throws a RangeError
// on nesting in the thousands.
const maxSectionConfigDepth = 64

// ValidateSectionConfig checks a carrier's Section Config before it is stored
// (issue #154). It was stored exactly as submitted, and the edit page's
// sectionConfigForm.js merges the stored value into its defaults, where a
// "__proto__" key reached Object.prototype in the browser of whoever opened
// the page. Only the exact empty string is the empty value (the writers test
// SectionConfig == "", so whitespace-only must not pass as one): it is valid
// and means "keep the current one" on update and "defaults" on create; so is
// JSON null. Anything else must be a JSON object with no "__proto__" key at
// any depth. The check walks the JSON tokens instead of decoding into a value:
// decoding collapses duplicate member names before they can be checked (a
// "__proto__" inside a superseded member would stay in the stored text) and
// rejects number literals outside float64 range that the stored text may carry
// in extension fields. The value must be exactly one JSON value. Number
// literals that do not parse to a finite float64 (1e400) are refused, because
// the browser serializes them as null and group export cannot decode them, and
// nesting deeper than maxSectionConfigDepth is refused. Text that is not valid
// UTF-8 is refused first: the decoder would replace the bad bytes with U+FFFD
// while the original bytes were stored.
func ValidateSectionConfig(raw string) error {
	if raw == "" {
		return nil
	}
	if !utf8.ValidString(raw) {
		return errors.New("section config is not valid UTF-8")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	first, err := dec.Token()
	if err != nil {
		return fmt.Errorf("section config is not valid JSON: %w", err)
	}
	if first == nil {
		return requireEndOfSectionConfig(dec)
	}
	if d, ok := first.(json.Delim); !ok || d != '{' {
		return errors.New("section config must be a JSON object")
	}
	// expectKey[i] is true while frame i is an object waiting for a member name.
	isObject := []bool{true}
	expectKey := []bool{true}
	for len(isObject) > 0 {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("section config is not valid JSON: %w", err)
		}
		top := len(isObject) - 1
		if isObject[top] && expectKey[top] {
			if d, ok := tok.(json.Delim); ok && d == '}' {
				isObject, expectKey = isObject[:top], expectKey[:top]
				markValueDone(isObject, expectKey)
				continue
			}
			if key, ok := tok.(string); ok {
				if key == "__proto__" {
					return errors.New(`section config may not contain a "__proto__" key`)
				}
				expectKey[top] = false
			}
			continue
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				if len(isObject) >= maxSectionConfigDepth {
					return fmt.Errorf("section config is nested deeper than %d levels", maxSectionConfigDepth)
				}
				isObject = append(isObject, d == '{')
				expectKey = append(expectKey, d == '{')
				continue
			case '}', ']':
				isObject, expectKey = isObject[:top], expectKey[:top]
				markValueDone(isObject, expectKey)
				continue
			}
		}
		if n, ok := tok.(json.Number); ok {
			if f, err := strconv.ParseFloat(n.String(), 64); err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
				return fmt.Errorf("section config contains a number outside the finite float64 range: %s", n)
			}
		}
		markValueDone(isObject, expectKey)
	}
	return requireEndOfSectionConfig(dec)
}

// markValueDone records that the innermost frame finished a value: an object
// frame then waits for its next member name.
func markValueDone(isObject, expectKey []bool) {
	if n := len(isObject); n > 0 && isObject[n-1] {
		expectKey[n-1] = true
	}
}

func requireEndOfSectionConfig(dec *json.Decoder) error {
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return errors.New("section config must be a single JSON value")
		}
		return fmt.Errorf("section config is not valid JSON: %w", err)
	}
	return nil
}
