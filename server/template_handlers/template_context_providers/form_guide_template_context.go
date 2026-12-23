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
// nothing. The getters used here load the row alone: the ones for the carrier's
// own page also load its members, which for a note type is every note.
func FormGuideContextProvider(context FormGuidePageContext) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		base := pongo2.Context{"guideCarrier": nil}
		id64, err := strconv.ParseUint(request.URL.Query().Get("id"), 10, 64)
		if err != nil || id64 == 0 {
			return base
		}
		ids := []uint{uint(id64)}

		switch request.URL.Query().Get("type") {
		case "group":
			if c, err := context.GetCategoriesWithIds(&ids, 1); err == nil && len(c) == 1 {
				base["guideCarrier"] = &c[0]
			}
		case "resource":
			if c, err := context.GetResourceCategoriesWithIds(&ids, 1); err == nil && len(c) == 1 {
				base["guideCarrier"] = &c[0]
			}
		case "note":
			if c, err := context.GetNoteTypesWithIds(ids); err == nil && len(c) == 1 {
				base["guideCarrier"] = &c[0]
			}
		}
		return base
	}
}
