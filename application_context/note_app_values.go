package application_context

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mahresources/application_context/validation"
)

// Visitor field values: validation on the way in, projection on the way out,
// and the generated description (docs/plans/2026-12-14-note-apps.md, "Fields").
//
// Keys are matched exactly against the declared names. Nothing is folded: a key
// that matches only after case or Unicode folding is unknown.

var appEmailRE = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// appBidiOrControl reports a character a stored value may never hold: a control
// character, or a bidi override or isolate (display spoofing). nl allows \n.
func appBadRune(r rune, allowNewline bool) bool {
	if r == '\n' {
		return !allowNewline
	}
	if unicode.IsControl(r) {
		return true
	}
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

// validateAppValue checks one decoded JSON value against a declared field and
// returns the clean value (a string, float64 or bool), or the message to show
// next to the field.
func validateAppValue(f AppField, v any) (any, string) {
	switch f.Type {
	case AppFieldString, AppFieldText:
		s, ok := v.(string)
		if !ok {
			return nil, "Must be text."
		}
		for _, r := range s {
			if appBadRune(r, f.Type == AppFieldText) {
				return nil, "Contains characters that aren't allowed."
			}
		}
		max := AppDefaultStringLen
		if f.Type == AppFieldText {
			max = AppDefaultTextLen
		}
		if f.MaxLength != nil {
			max = *f.MaxLength
		}
		if utf8.RuneCountInString(s) > max {
			return nil, fmt.Sprintf("At most %d characters.", max)
		}
		if s != "" && f.Format == "email" && !appEmailRE.MatchString(s) {
			return nil, "Enter a valid email address."
		}
		return s, ""
	case AppFieldNumber:
		n, ok := v.(float64)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, "Must be a number."
		}
		if f.Integer && n != math.Trunc(n) {
			return nil, "Must be a whole number."
		}
		if f.Min != nil && n < *f.Min {
			return nil, "At least " + formatAppNumber(*f.Min) + "."
		}
		if f.Max != nil && n > *f.Max {
			return nil, "At most " + formatAppNumber(*f.Max) + "."
		}
		return n, ""
	case AppFieldBoolean:
		b, ok := v.(bool)
		if !ok {
			return nil, "Must be true or false."
		}
		return b, ""
	case AppFieldEnum:
		s, ok := v.(string)
		if ok {
			for _, o := range f.Options {
				if o == s {
					return s, ""
				}
			}
		}
		return nil, "Choose one of: " + strings.Join(f.Options, ", ") + "."
	case AppFieldDate:
		s, ok := v.(string)
		if ok {
			if t, err := time.Parse("2006-01-02", s); err == nil && t.Format("2006-01-02") == s {
				return s, ""
			}
		}
		return nil, "Use the format YYYY-MM-DD."
	}
	return nil, "Not a field this form accepts."
}

// appFieldIsBlank reports a value a required field may not hold.
func appFieldIsBlank(v any) bool {
	if v == nil {
		return true
	}
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) == ""
}

// decodeAppFieldValues validates the `fields` object of a create or update.
// A create needs every required field; an update is partial, and an explicit
// null on a non-required field removes the stored key (the returned value is
// nil). It returns the clean values by field name, or one message per field.
func decodeAppFieldValues(c *AppCollectionConfig, raw json.RawMessage, create bool) (map[string]any, map[string]string) {
	fieldErrs := map[string]string{}
	var errs AppGrantErrors
	obj, ok := decodeExactObject(raw, nil, "fields", &errs)
	if !ok {
		for _, e := range errs {
			key := strings.TrimPrefix(e.Path, "fields.")
			if key == e.Path {
				key = "fields"
			}
			msg := e.Message
			if strings.HasSuffix(msg, "duplicate key") {
				msg = "Given more than once."
			}
			fieldErrs[key] = msg
		}
		return nil, fieldErrs
	}
	values := map[string]any{}
	for name, rawVal := range obj {
		f := c.Field(name)
		if f == nil {
			fieldErrs[name] = "Not a field this form accepts."
			continue
		}
		var v any
		if err := json.Unmarshal(rawVal, &v); err != nil {
			fieldErrs[name] = "Not a valid value."
			continue
		}
		if v == nil {
			if f.Required {
				fieldErrs[name] = "Required."
				continue
			}
			values[name] = nil
			continue
		}
		clean, msg := validateAppValue(*f, v)
		if msg != "" {
			fieldErrs[name] = msg
			continue
		}
		if f.Required && appFieldIsBlank(clean) {
			fieldErrs[name] = "Required."
			continue
		}
		values[name] = clean
	}
	if create {
		for _, f := range c.Fields {
			if _, given := obj[f.Name]; !given && f.Required {
				fieldErrs[f.Name] = "Required."
			}
		}
	}
	// The title field becomes the note's name: it goes through the same
	// sanitizing the note-name path applies, so a bad value is a field error and
	// not an opaque create failure.
	if tv, given := values[c.TitleField]; given && tv != nil {
		if _, bad := fieldErrs[c.TitleField]; !bad {
			s, _ := tv.(string)
			if strings.TrimSpace(s) == "" {
				fieldErrs[c.TitleField] = "Can't be blank."
			} else if err := ValidateEntityName(s, "note"); err != nil {
				fieldErrs[c.TitleField] = "Contains characters that aren't allowed."
			}
		}
	}
	if len(fieldErrs) > 0 {
		return nil, fieldErrs
	}
	return values, nil
}

// appTitleFromValue is the note name for a validated title value.
func appTitleFromValue(v any) string {
	s, _ := v.(string)
	clean, err := validation.SanitizeEntityName(s)
	if err != nil {
		return strings.TrimSpace(s)
	}
	return clean
}

// projectAppValue returns a stored Meta value as the field's declared type, or
// nil when it no longer fits (the owner may have edited it in the normal UI).
func projectAppValue(f AppField, v any) any {
	if v == nil {
		return nil
	}
	clean, msg := validateAppValue(f, v)
	if msg != "" {
		return nil
	}
	return clean
}

// appMetaMap decodes a note's Meta to a top-level map ({} when it is not one).
func appMetaMap(raw []byte) map[string]any {
	m := map[string]any{}
	if len(raw) == 0 {
		return m
	}
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// appValueText is a value as description text.
func appValueText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return formatAppNumber(x)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// encodeAppDescriptionText keeps letters, digits, combining marks and the plain
// space (Unicode L, N and M, in any script) literally and writes every other
// character as an HTML numeric entity, line breaks included. Format and control
// characters are dropped. None of the kept characters can start markup in
// markdown, a mention, a shortcode or a template: "<" is &#60;, "[" is &#91;,
// "{" is &#123;, "@" is &#64;, and the browser shows the original characters.
func encodeAppDescriptionText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == ' ' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r):
			b.WriteRune(r)
		case r == '\n':
			b.WriteString("&#10;")
		case unicode.Is(unicode.Cf, r) || unicode.IsControl(r):
			// dropped: bidi overrides, zero-width joiners, other controls
		default:
			b.WriteString("&#")
			b.WriteString(strconv.Itoa(int(r)))
			b.WriteString(";")
		}
	}
	return b.String()
}

// appGeneratedDescription is the entry note's description: one
// "<field name>: <value>" line per searchable, non-private field that has a
// value, in declaration order, each its own paragraph, all encoded by
// encodeAppDescriptionText. A grant with no searchable fields has no generated
// description ("" means leave the description as it is).
func appGeneratedDescription(c *AppCollectionConfig, meta map[string]any) string {
	var lines []string
	for _, f := range c.Fields {
		if !f.Searchable || f.Private {
			continue
		}
		v := projectAppValue(f, meta[f.Name])
		if v == nil {
			continue
		}
		lines = append(lines, encodeAppDescriptionText(f.Name)+": "+encodeAppDescriptionText(appValueText(v)))
	}
	return strings.Join(lines, "\n\n")
}

// appDescriptionFieldsDropped reports that a field whose value the old config
// wrote into entry descriptions (searchable and not private) no longer does in
// the new one: it was removed, made private, or lost searchable. The stored
// descriptions still carry its value until they are regenerated.
func appDescriptionFieldsDropped(old, new *AppCollectionConfig) bool {
	still := map[string]bool{}
	for _, f := range new.Fields {
		still[f.Name] = f.Searchable && !f.Private
	}
	for _, f := range old.Fields {
		if f.Searchable && !f.Private && !still[f.Name] {
			return true
		}
	}
	return false
}

func appHasSearchable(c *AppCollectionConfig) bool {
	for _, f := range c.Fields {
		if f.Searchable && !f.Private {
			return true
		}
	}
	return false
}
