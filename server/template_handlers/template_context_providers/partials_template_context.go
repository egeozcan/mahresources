package template_context_providers

import (
	"net/http"
	"regexp"
	"strconv"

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
// escapes them for that context, and a value that is not shaped like what the
// first-party callers send is dropped here as well.
var (
	partialIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	partialFieldName  = regexp.MustCompile(`^[A-Za-z0-9_.\-\[\]]+$`)
	partialKeyFormats = map[string]func(string) bool{
		"entity": partialIdentifier.MatchString,
		"usage":  partialIdentifier.MatchString,
		"id":     partialFieldName.MatchString,
		"elName": partialFieldName.MatchString,
		"min":    isPartialInt,
		"max":    isPartialInt,
	}
)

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
