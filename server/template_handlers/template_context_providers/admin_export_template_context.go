package template_context_providers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/v8"
)

// AdminExportContextProvider returns the Pongo2 context for /admin/export.
// Pre-selected group IDs can be passed via the ?groups=ID,ID query string
// (used by the groups-list bulk-selection redirect in Task 17).
func AdminExportContextProvider(_ any) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		baseContext := StaticTemplateCtx(request)
		return pongo2.Context{
			"pageTitle":           "Export Groups",
			"hideSidebar":         true,
			"preselectedGroupIds": preselectedGroupIDs(request.URL.Query().Get("groups")),
		}.Update(baseContext)
	}
}

// preselectedGroupIDs keeps only the positive integer IDs of a comma-separated
// ?groups= value, joined with commas. The template places the result inside a
// JS string in x-data (issue #151), and the only legitimate producer
// (partials/bulkActions/exportGroups.tpl) sends nothing else.
func preselectedGroupIDs(raw string) string {
	var ids []string
	for _, part := range strings.Split(raw, ",") {
		id, err := strconv.ParseUint(strings.TrimSpace(part), 10, 64)
		if err == nil && id > 0 {
			ids = append(ids, strconv.FormatUint(id, 10))
		}
	}
	return strings.Join(ids, ",")
}
