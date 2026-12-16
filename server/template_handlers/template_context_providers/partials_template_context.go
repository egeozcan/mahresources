package template_context_providers

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/flosch/pongo2/v8"
)

// partialContextKeys is an allow-list of request parameters copied into the
// autocompleter template context. Request data must never share a namespace
// with internal control keys (such as _redirect), the raw-JS inputs the
// template interpolates (parameters, excludeIds, onChange, entityId, addUrl,
// removeUrl), or the StaticTemplateCtx helpers.
var partialContextKeys = []string{
	"profile", "entity", "usage", "selectedItems", "title", "id", "elName",
	"standalone", "min", "max", "placeholder", "categoryDecoration",
}

// The template places these keys in Alpine expressions (issue #163), where
// HTML autoescape does not protect them. The template passes them through the
// unquoted |json filter, which emits a JavaScript string literal, and HTML
// attribute autoescape covers the attribute, so any value is already safe
// where it lands. The checks below
// are defence in depth, limited to what the values must be as data: entity,
// usage, min and max are identifiers and integers; id is an HTML id, which is
// non-empty and holds no ASCII whitespace; elName is a form field name, which
// is non-empty and may hold a horizontal tab. Neither may hold any other
// control character. Quotes, backslashes,
// ampersands, colons, brackets and non-ASCII letters are real ids and field
// names ("R&D", "tags[0].name") and are kept as data.
var (
	partialIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	partialKeyFormats = map[string]func(string) (string, bool){
		"entity": keepIf(partialIdentifier.MatchString),
		"usage":  keepIf(partialIdentifier.MatchString),
		"id":     keepIf(func(s string) bool { return isPartialToken(s, false) }),
		"elName": keepIf(func(s string) bool { return isPartialToken(s, true) }),
		"min":    normalizePartialInt,
		"max":    normalizePartialInt,
	}
)

// isPartialToken reports whether s is usable as an element id (allowSpace
// false) or a form field name (allowSpace true).
func isPartialToken(s string, allowSpace bool) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(allowSpace && r == '\t') {
			return false
		}
		if !allowSpace && (r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r') {
			return false
		}
	}
	return true
}

// keepIf adapts a predicate to a format check that keeps the value as given.
func keepIf(valid func(string) bool) func(string) (string, bool) {
	return func(s string) (string, bool) { return s, valid(s) }
}

// normalizePartialInt trims surrounding whitespace (the template's parseInt
// accepted " 1 ") and requires the rest to be one whole decimal integer. The
// trimmed value is what reaches the template.
func normalizePartialInt(s string) (string, bool) {
	s = strings.TrimSpace(s)
	_, err := strconv.Atoi(s)
	return s, err == nil
}

func PartialContextProvider(_ any) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		result := StaticTemplateCtx(request)
		err := request.ParseForm()

		if err != nil {
			return addErrContext(err, result)
		}

		for _, key := range partialContextKeys {
			values := request.Form[key]
			if format, ok := partialKeyFormats[key]; ok {
				if len(values) != 1 {
					continue
				}
				normalized, valid := format(values[0])
				if !valid {
					continue
				}
				values = []string{normalized}
			}
			switch len(values) {
			case 0:
			case 1:
				result[key] = values[0]
			default:
				result[key] = values
			}
		}

		return result
	}
}
