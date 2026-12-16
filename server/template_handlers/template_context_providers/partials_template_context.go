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

// The template places these keys inside JS strings in Alpine expressions
// (issue #163), where HTML autoescape does not protect them. The template
// escapes them for that context (|escapejs), so any value is already safe
// there. The checks below are defence in depth. entity, usage, min and max are
// identifiers and integers. id and elName are accepted as long as they are not
// empty and carry no character that is significant to the JS or HTML contexts
// they land in (quotes, backslash, angle brackets, ampersand, control
// characters, and for id also whitespace, which an HTML id cannot contain).
// Colons, dots, brackets and non-ASCII letters are real ids and field names
// and are kept.
var (
	partialIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	partialKeyFormats = map[string]func(string) bool{
		"entity": partialIdentifier.MatchString,
		"usage":  partialIdentifier.MatchString,
		"id":     func(s string) bool { return isPartialToken(s, false) },
		"elName": func(s string) bool { return isPartialToken(s, true) },
		"min":    isPartialInt,
		"max":    isPartialInt,
	}
)

// isPartialToken reports whether s is usable as an element id (allowSpace
// false) or a form field name (allowSpace true).
func isPartialToken(s string, allowSpace bool) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case strings.ContainsRune("'\"`\\<>&", r), unicode.IsControl(r):
			return false
		case unicode.IsSpace(r) && !(allowSpace && r == ' '):
			return false
		}
	}
	return true
}

func isPartialInt(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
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
			if valid, ok := partialKeyFormats[key]; ok && (len(values) != 1 || !valid(values[0])) {
				continue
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
