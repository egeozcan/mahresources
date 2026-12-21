package mcpserver_test

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"mahresources/server"
	"mahresources/server/mcpserver"
	"mahresources/server/openapi"
)

func buildCatalog(t *testing.T) *mcpserver.Catalog {
	t.Helper()
	registry := openapi.NewRegistry()
	server.RegisterAPIRoutesWithOpenAPI(registry)
	c, err := mcpserver.BuildCatalog(registry.GenerateSpec())
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	return c
}

// Every operation in the registry has a safety class (BuildCatalog refuses to
// build otherwise), and every name in the safety tables is a real operation,
// so a renamed route cannot silently fall out of its class.
func TestEverySafetyTableEntryNamesARealOperation(t *testing.T) {
	c := buildCatalog(t)
	var stale []string
	for _, id := range mcpserver.ClassifiedOperationIDs() {
		if _, ok := c.Lookup(id); !ok {
			stale = append(stale, id)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Fatalf("safety tables name operations that no longer exist: %v", stale)
	}
}

func TestEveryOperationIsClassified(t *testing.T) {
	c := buildCatalog(t)
	if len(c.All()) < 250 {
		t.Fatalf("catalog has only %d operations; the registry was not read", len(c.All()))
	}
	for _, op := range c.All() {
		if op.Safety < mcpserver.ReadOnly || op.Safety > mcpserver.Excluded {
			t.Errorf("%s has no safety class", op.ID)
		}
	}
}

func TestCredentialIssuanceIsNotExposed(t *testing.T) {
	c := buildCatalog(t)
	for _, id := range []string{"createOwnToken", "changeOwnPassword", "createUser", "updateUser", "login", "logout"} {
		if _, ok := c.Get(id); ok {
			t.Errorf("%s is exposed over MCP", id)
		}
	}
}

func TestEveryDeleteAndMergeIsDestructive(t *testing.T) {
	c := buildCatalog(t)
	for _, op := range c.Exposed() {
		if op.Method == "GET" {
			continue
		}
		lower := op.ID
		isDelete := op.Method == "DELETE" || containsFold(lower, "delete") || containsFold(lower, "merge") ||
			containsFold(lower, "massEdit") || containsFold(lower, "purge")
		if isDelete && op.Safety != mcpserver.Destructive && op.ID != "deleteOwnSetting" {
			t.Errorf("%s (%s %s) looks destructive but is %v", op.ID, op.Method, op.Path, op.Safety)
		}
	}
}

func TestNonJSONResponsesAreLinkedOrInlined(t *testing.T) {
	c := buildCatalog(t)
	want := map[string]mcpserver.ResponseKind{
		"viewResource":           mcpserver.ResponseLink,
		"getVersionFile":         mcpserver.ResponseLink,
		"downloadGroupExport":    mcpserver.ResponseLink,
		"openCanonicalJobOutput": mcpserver.ResponseLink,
		"getResourcePreview":     mcpserver.ResponseImage,
		"getResourceDisplay":     mcpserver.ResponseImage,
		"getVersionThumbnail":    mcpserver.ResponseImage,
		"getRenderedTextBlocks":  mcpserver.ResponseText,
		"listResources":          mcpserver.ResponseJSON,
	}
	for id, kind := range want {
		op, ok := c.Get(id)
		if !ok {
			t.Errorf("%s missing", id)
			continue
		}
		if op.Response != kind {
			t.Errorf("%s response kind = %v, want %v", id, op.Response, kind)
		}
	}
}

func TestInputSchemaCarriesIDQueryParam(t *testing.T) {
	c := buildCatalog(t)
	op, ok := c.Get("getNote")
	if !ok {
		t.Fatal("getNote missing")
	}
	if !requires(op.InputSchema, "id") {
		t.Fatalf("getNote schema does not require id: %v", op.InputSchema)
	}
	del, _ := c.Get("deleteResource")
	if !requires(del.InputSchema, "Id") {
		t.Fatalf("deleteResource schema does not require Id: %v", del.InputSchema)
	}
}

func TestInputSchemaResolvesBodyRefs(t *testing.T) {
	c := buildCatalog(t)
	op, _ := c.Get("mergeResources")
	props := op.InputSchema["properties"].(map[string]any)
	for _, f := range []string{"Winner", "Losers"} {
		if _, ok := props[f]; !ok {
			t.Errorf("mergeResources schema lacks %s: %v", f, props)
		}
	}
	if _, ok := props["$ref"]; ok {
		t.Error("unresolved $ref in schema")
	}
}

func TestMultipartUploadTakesBase64Files(t *testing.T) {
	c := buildCatalog(t)
	op, _ := c.Get("createResource")
	if op.Body == nil || op.Body.ContentType != "multipart/form-data" {
		t.Fatalf("createResource body = %+v", op.Body)
	}
	if !op.Body.FileFields["resource"] {
		t.Fatalf("createResource file fields = %v", op.Body.FileFields)
	}
	props := op.InputSchema["properties"].(map[string]any)
	res := props["resource"].(map[string]any)
	if res["type"] != "array" {
		t.Fatalf("resource arg schema = %v", res)
	}
}

func TestPaginatedListExposesPage(t *testing.T) {
	c := buildCatalog(t)
	op, _ := c.Get("listResources")
	props := op.InputSchema["properties"].(map[string]any)
	if _, ok := props["page"]; !ok {
		t.Fatalf("listResources lacks page: %v", props)
	}
}

func TestResourceNamePrefixExposedInMCPToolSchemas(t *testing.T) {
	c := buildCatalog(t)
	for _, opID := range []string{"listResources", "getResourceTimeline", "viewResource"} {
		op, ok := c.Get(opID)
		if !ok {
			t.Fatalf("%s missing from MCP catalog", opID)
		}
		props, _ := op.InputSchema["properties"].(map[string]any)
		np, ok := props["NamePrefix"].(map[string]any)
		if !ok {
			t.Fatalf("%s input schema lacks NamePrefix: %v", opID, props)
		}
		if np["type"] != "string" {
			t.Errorf("%s NamePrefix type = %v, want string", opID, np["type"])
		}
		desc, _ := np["description"].(string)
		if !containsFold(desc, "exact-case") || !strings.Contains(desc, "%") || !strings.Contains(desc, "_") {
			t.Errorf("%s NamePrefix description = %q, want exact-case and literal %%/_ wildcard semantics", opID, desc)
		}
		for _, token := range []string{"UTF-8", "SQLite", "PostgreSQL"} {
			if !strings.Contains(desc, token) {
				t.Errorf("%s NamePrefix description = %q, missing %q", opID, desc, token)
			}
		}
	}

	viewOp, _ := c.Get("viewResource")
	viewProps, _ := viewOp.InputSchema["properties"].(map[string]any)
	if _, ok := viewProps["id"]; !ok {
		t.Fatalf("viewResource input schema lacks id: %v", viewProps)
	}
	if requires(viewOp.InputSchema, "id") {
		t.Errorf("viewResource must keep id optional when search criteria are used")
	}
	if _, ok := viewProps["MaxResults"]; ok {
		t.Errorf("viewResource must not advertise MaxResults: %v", viewProps["MaxResults"])
	}
	for _, field := range []string{"SortBy", "SeriesId", "ContentTypes", "Untagged", "ShowWithoutOwner", "ShowWithSimilar", "ShowDhashZero", "MRQL"} {
		if _, ok := viewProps[field]; !ok {
			t.Errorf("viewResource input schema lacks %s", field)
		}
	}
	if !containsFold(viewOp.Description, "first matching resource") {
		t.Errorf("viewResource description = %q, want explanation of first matching resource selection", viewOp.Description)
	}

	// listResources keeps MaxResults even though viewResource excludes it.
	listOp, _ := c.Get("listResources")
	listProps, _ := listOp.InputSchema["properties"].(map[string]any)
	if _, ok := listProps["MaxResults"]; !ok {
		t.Errorf("listResources input schema should still advertise MaxResults")
	}
}

func TestViewResourceOpenAPIRedirectAndQueryContract(t *testing.T) {
	checkSpec := func(t *testing.T, label string, spec *openapi3.T) {
		t.Helper()
		item := spec.Paths.Find("/v1/resource/view")
		if item == nil || item.Get == nil {
			t.Fatalf("%s: GET /v1/resource/view missing from OpenAPI spec", label)
		}
		op := item.Get

		var sawNamePrefix bool
		for _, pRef := range op.Parameters {
			if pRef == nil || pRef.Value == nil {
				continue
			}
			p := pRef.Value
			if p.In == "query" && p.Name == "MaxResults" {
				t.Errorf("%s: /v1/resource/view must not advertise MaxResults query param", label)
			}
			if p.In == "query" && p.Name == "NamePrefix" {
				sawNamePrefix = true
				if !containsFold(p.Description, "exact-case") || !strings.Contains(p.Description, "%") || !strings.Contains(p.Description, "_") {
					t.Errorf("%s: NamePrefix description = %q, want exact-case and literal %%/_ wildcard semantics", label, p.Description)
				}
				for _, token := range []string{"UTF-8", "SQLite", "PostgreSQL"} {
					if !strings.Contains(p.Description, token) {
						t.Errorf("%s: NamePrefix description = %q, missing %q", label, p.Description, token)
					}
				}
			}
		}
		if !sawNamePrefix {
			t.Errorf("%s: /v1/resource/view missing NamePrefix query param", label)
		}

		if op.Responses.Value("200") != nil {
			t.Errorf("%s: /v1/resource/view should document 302 redirect, not 200", label)
		}
		resp302 := op.Responses.Value("302")
		if resp302 == nil || resp302.Value == nil {
			t.Fatalf("%s: /v1/resource/view missing 302 response", label)
		}
		locHeader := resp302.Value.Headers["Location"]
		if locHeader == nil || locHeader.Value == nil {
			t.Fatalf("%s: /v1/resource/view 302 response missing Location header", label)
		}
		if strings.TrimSpace(locHeader.Value.Description) == "" {
			t.Errorf("%s: /v1/resource/view 302 Location header has empty description", label)
		}
	}

	registry := openapi.NewRegistry()
	server.RegisterAPIRoutesWithOpenAPI(registry)
	checkSpec(t, "generated spec", registry.GenerateSpec())

	loader := openapi3.NewLoader()
	committedPath := filepath.Join("..", "..", "openapi.yaml")
	committedSpec, err := loader.LoadFromFile(committedPath)
	if err != nil {
		t.Fatalf("load %s: %v", committedPath, err)
	}
	checkSpec(t, "committed openapi.yaml", committedSpec)
}

func requires(schema map[string]any, name string) bool {
	req, _ := schema["required"].([]any)
	for _, r := range req {
		if r == name {
			return true
		}
	}
	return false
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// Handlers that read a field with FormValue only see the query string or a
// form body, never the JSON body MCP sends, so those fields must be declared
// as query parameters.
func TestFormValueFieldsAreQueryParameters(t *testing.T) {
	c := buildCatalog(t)
	for opID, name := range map[string]string{"enablePlugin": "confirm_commands", "addRemoteResource": "background"} {
		op, _ := c.Get(opID)
		found := false
		for _, p := range op.Params {
			if p.Name == name && p.In == "query" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s does not declare %s as a query parameter", opID, name)
		}
	}
}

// A confirmation hook only speaks inside a confirmation, so every hooked
// operation must be a real, destructive one.
func TestConfirmHooksAreOnDestructiveOperations(t *testing.T) {
	c := buildCatalog(t)
	want := "bulkDeleteNotes,deleteBlock,deleteBlockPost,deleteNote,enableNoteAppGrants,putNoteAppGrants,resumeNoteApp,rotateNoteShare,shareNote,unshareNote"
	if got := strings.Join(mcpserver.ConfirmHookOperationIDs(), ","); got != want {
		t.Fatalf("hooks = %s, want %s", got, want)
	}
	for _, id := range mcpserver.ConfirmHookOperationIDs() {
		op, ok := c.Get(id)
		if !ok {
			t.Errorf("%s is not in the catalog", id)
			continue
		}
		// putNoteAppGrants is destructive only with stripPrivateFields (see
		// effectiveSafety), so its hook is checked against those arguments.
		args := map[string]any{}
		if id == "putNoteAppGrants" {
			args["stripPrivateFields"] = true
		}
		if mcpserver.EffectiveSafety(op, args) != mcpserver.Destructive {
			t.Errorf("%s has a confirmation hook but its class is %v", id, op.Safety)
		}
	}
}

// A dry run strips and drops nothing, so it never needs a confirmation; a real
// save that strips private fields or drops entries always does.
func TestPutNoteAppGrantsIsDestructiveOnlyWhenItStripsOrDrops(t *testing.T) {
	c := buildCatalog(t)
	op, _ := c.Get("putNoteAppGrants")
	for _, tc := range []struct {
		args map[string]any
		want mcpserver.Safety
	}{
		{map[string]any{}, mcpserver.Mutating},
		{map[string]any{"stripPrivateFields": false}, mcpserver.Mutating},
		{map[string]any{"stripPrivateFields": true}, mcpserver.Destructive},
		{map[string]any{"stripPrivateFields": true, "dryRun": false}, mcpserver.Destructive},
		{map[string]any{"stripPrivateFields": true, "dryRun": true}, mcpserver.Mutating},
		{map[string]any{"dropEntries": false}, mcpserver.Mutating},
		{map[string]any{"dropEntries": true}, mcpserver.Destructive},
		{map[string]any{"dropEntries": true, "dryRun": true}, mcpserver.Mutating},
	} {
		if got := mcpserver.EffectiveSafety(op, tc.args); got != tc.want {
			t.Errorf("%v: class %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestMCP_MetaQueryPatternAllowsMultilineValues(t *testing.T) {
	c := buildCatalog(t)
	for _, opID := range []string{"listResources", "viewResource"} {
		op, ok := c.Get(opID)
		if !ok {
			t.Fatalf("%s missing from MCP catalog", opID)
		}
		props, _ := op.InputSchema["properties"].(map[string]any)
		mq, ok := props["MetaQuery"].(map[string]any)
		if !ok {
			t.Fatalf("%s input schema lacks MetaQuery: %v", opID, props)
		}
		items, ok := mq["items"].(map[string]any)
		if !ok {
			t.Fatalf("%s MetaQuery lacks items schema: %v", opID, mq)
		}
		pattern, _ := items["pattern"].(string)
		if pattern != "^[^:]+:" {
			t.Fatalf("%s MetaQuery items pattern = %q, want %q", opID, pattern, "^[^:]+:")
		}
		re := regexp.MustCompile(pattern)
		for _, valid := range []string{
			"title:EQ:one\ntwo",
			"color:red",
			"title:",
		} {
			if !re.MatchString(valid) {
				t.Errorf("%s pattern %q failed to match valid MetaQuery %q", opID, pattern, valid)
			}
		}
		for _, invalid := range []string{
			"",
			"no_colon",
			":missing_key",
		} {
			if re.MatchString(invalid) {
				t.Errorf("%s pattern %q unexpectedly matched invalid MetaQuery %q", opID, pattern, invalid)
			}
		}
	}
}
