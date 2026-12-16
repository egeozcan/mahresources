package application_context

import (
	"strings"
	"testing"

	"mahresources/models"
)

// Issue #154: revision restore and group import validate a carrier through
// validateCarrierFields, so a SectionConfig that the save path refuses must be
// refused there too (restore fails, import clears the field with a warning).
func TestValidateCarrierFieldsRefusesUnsafeSectionConfig(t *testing.T) {
	for _, carrier := range []string{models.TemplateCarrierCategory, models.TemplateCarrierResourceCategory, models.TemplateCarrierNoteType} {
		for _, bad := range []string{`{"__proto__":{"x":1}}`, `{"tags":{"__proto__":{}}}`, `not json`, `[1,2]`} {
			if err := validateCarrierFields(carrier, models.TemplateSnapshot{"SectionConfig": bad}); err == nil {
				t.Errorf("%s: SectionConfig %s was accepted", carrier, bad)
			}
		}
		for _, ok := range []string{`{"tags":false}`, `null`, `{"ownEntities":{"state":"collapsed"}}`} {
			if err := validateCarrierFields(carrier, models.TemplateSnapshot{"SectionConfig": ok}); err != nil {
				t.Errorf("%s: valid SectionConfig %s refused: %v", carrier, ok, err)
			}
		}
	}
}

// Only the exact empty string means "keep the current value" (the writers skip
// SectionConfig == ""), so whitespace-only must be refused or an update would
// store it over the prior layout.
func TestValidateSectionConfigRefusesWhitespaceOnly(t *testing.T) {
	for _, raw := range []string{" ", "\n", "\t ", "  \n"} {
		if err := ValidateSectionConfig(raw); err == nil {
			t.Errorf("whitespace-only %q was accepted", raw)
		}
	}
	if err := ValidateSectionConfig(""); err != nil {
		t.Errorf("empty string refused: %v", err)
	}
}

// The check walks member names before duplicates collapse, accepts number
// literals outside float64 range, and requires exactly one JSON value.
func TestValidateSectionConfigTokenWalk(t *testing.T) {
	refused := []string{
		`{"a":{"__proto__":{}},"a":{}}`,
		`{"a":1,"a":[{"__proto__":1}],"a":2}`,
		`{"__proto__":1}`,
		`{"a":[[{"b":{"__proto__":null}}]]}`,
		`{} {}`,
		`{}x`,
		`null null`,
		`{"a":1}]`,
		`{"a":1`,
		`[]`,
		`"x"`,
		`5`,
		`true`,
	}
	for _, raw := range refused {
		if err := ValidateSectionConfig(raw); err == nil {
			t.Errorf("%s was accepted", raw)
		} else if !strings.HasPrefix(err.Error(), "section config") {
			t.Errorf("%s: error %q does not start with %q", raw, err, "section config")
		}
	}
	accepted := []string{
		`{"n":1e400}`,
		`{"a":{"b":[1,2,{"c":"__proto__"}]},"__proto__x":1,"proto":{}}`,
		`{"tags":false}`,
		`null`,
		` {} `,
		`{"a":[],"b":{}}`,
	}
	for _, raw := range accepted {
		if err := ValidateSectionConfig(raw); err != nil {
			t.Errorf("%s refused: %v", raw, err)
		}
	}
}
