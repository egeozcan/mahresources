package application_context

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ValidateSectionConfig checks a carrier's Section Config before it is stored
// (issue #154). It was stored exactly as submitted, and the edit page's
// sectionConfigForm.js merges the stored value into its defaults, where a
// "__proto__" key reached Object.prototype in the browser of whoever opened
// the page. Only the exact empty string is the empty value (the writers test
// SectionConfig == "", so whitespace-only must not pass as one): it is valid
// and means "keep the current one" on update and "defaults" on create; so is
// JSON null. Anything else must be a JSON object with no "__proto__" key at
// any depth.
func ValidateSectionConfig(raw string) error {
	if raw == "" {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return fmt.Errorf("section config is not valid JSON: %w", err)
	}
	if v == nil {
		return nil
	}
	if _, ok := v.(map[string]any); !ok {
		return errors.New("section config must be a JSON object")
	}
	if hasProtoKey(v) {
		return errors.New(`section config may not contain a "__proto__" key`)
	}
	return nil
}

func hasProtoKey(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if k == "__proto__" || hasProtoKey(child) {
				return true
			}
		}
	case []any:
		for _, child := range t {
			if hasProtoKey(child) {
				return true
			}
		}
	}
	return false
}
