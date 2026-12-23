package template_context_providers

import (
	"net/http"
	"strconv"

	"github.com/flosch/pongo2/v8"
)

// FormGuideContextProvider backs GET /formGuide?type=<group|resource|note>&id=<n>,
// the fragment a create or edit form loads when the reader chooses another
// category: the CustomFormGuide of the Category, ResourceCategory or NoteType
// with that id. An unknown type or id leaves guideCarrier nil, which renders
// nothing.
func FormGuideContextProvider(context FormGuidePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		base := pongo2.Context{"guideCarrier": nil}
		id64, err := strconv.ParseUint(request.URL.Query().Get("id"), 10, 64)
		if err != nil || id64 == 0 {
			return base
		}
		id := uint(id64)

		switch request.URL.Query().Get("type") {
		case "group":
			if c, err := context.GetCategory(id); err == nil {
				base["guideCarrier"] = c
			}
		case "resource":
			if c, err := context.GetResourceCategory(id); err == nil {
				base["guideCarrier"] = c
			}
		case "note":
			if c, err := context.GetNoteType(id); err == nil {
				base["guideCarrier"] = c
			}
		}
		return base
	}
}
