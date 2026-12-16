package application_context

import (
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
