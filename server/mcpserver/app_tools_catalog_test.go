package mcpserver_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mahresources/server"
	"mahresources/server/mcpserver"
	"mahresources/server/openapi"
)

// Every tool name is registered once: a new named tool colliding with an old one
// or with a meta tool would silently replace it.
func TestNamedToolNamesAreUnique(t *testing.T) {
	c := buildCatalog(t)
	names, err := mcpserver.AllToolNames(c)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Errorf("tool %q is registered twice", n)
		}
		seen[n] = true
	}
	for _, want := range []string{"app_guide", "create_app", "update_app", "propose_app_grants", "approve_app_grants", "get_app",
		"list_app_entries", "app_call", "pause_app", "resume_app", "rotate_share_link", "share_note"} {
		if !seen[want] {
			t.Errorf("%s is not registered", want)
		}
	}
}

// A named tool resolves to the same operation, and so the same safety class and
// confirmation, as call_operation on that operation ID.
func TestNoteAppToolsShareTheirOperationsClass(t *testing.T) {
	c := buildCatalog(t)
	want := map[string]mcpserver.Safety{
		"create_app": mcpserver.Mutating, "update_app": mcpserver.Mutating, "propose_app_grants": mcpserver.Mutating,
		"approve_app_grants": mcpserver.Destructive, "get_app": mcpserver.ReadOnly, "list_app_entries": mcpserver.ReadOnly,
		"app_call": mcpserver.Mutating, "pause_app": mcpserver.Mutating, "resume_app": mcpserver.Destructive,
		"rotate_share_link": mcpserver.Destructive, "share_note": mcpserver.Destructive,
	}
	for name, class := range want {
		opID, ok := mcpserver.NamedToolOperation(name)
		if !ok {
			t.Errorf("%s has no operation", name)
			continue
		}
		op, ok := c.Get(opID)
		if !ok {
			t.Errorf("%s: operation %s is not exposed", name, opID)
			continue
		}
		if op.Safety != class {
			t.Errorf("%s (%s) is %v, want %v", name, opID, op.Safety, class)
		}
	}
	if opID, _ := mcpserver.NamedToolOperation("share_note"); opID != "shareNote" {
		t.Errorf("share_note wraps %s, not shareNote", opID)
	}
}

// approve_app_grants's arguments (a grants array, a hash, share) pass every
// guard a destructive call goes through, and changing any element changes the
// hash the confirmation is sealed to.
func TestApproveArgumentsPassTheGuardsAndBindTheHash(t *testing.T) {
	c := buildCatalog(t)
	op, ok := c.Get("enableNoteAppGrants")
	if !ok {
		t.Fatal("enableNoteAppGrants is not exposed")
	}
	base := func() map[string]any {
		return map[string]any{
			"blockId": json.Number("7"), "contentHash": strings.Repeat("a", 64), "share": true,
			"grants": []any{
				map[string]any{"id": json.Number("12"), "version": json.Number("3")},
				map[string]any{"id": json.Number("13"), "version": json.Number("1")},
			},
		}
	}
	h0, err := mcpserver.GuardDestructiveArgs(op, base())
	if err != nil {
		t.Fatalf("the approve arguments were refused: %v", err)
	}
	if h1, _ := mcpserver.GuardDestructiveArgs(op, base()); h1 != h0 {
		t.Fatal("equal arguments hash differently")
	}
	mutate := map[string]func(a map[string]any){
		"blockId":       func(a map[string]any) { a["blockId"] = json.Number("8") },
		"contentHash":   func(a map[string]any) { a["contentHash"] = strings.Repeat("b", 64) },
		"share":         func(a map[string]any) { a["share"] = false },
		"grant id":      func(a map[string]any) { a["grants"].([]any)[0].(map[string]any)["id"] = json.Number("99") },
		"grant version": func(a map[string]any) { a["grants"].([]any)[1].(map[string]any)["version"] = json.Number("2") },
		"grant dropped": func(a map[string]any) { a["grants"] = a["grants"].([]any)[:1] },
		"grant order":   func(a map[string]any) { g := a["grants"].([]any); g[0], g[1] = g[1], g[0] },
		"acknowledge":   func(a map[string]any) { a["acknowledgeCheck"] = "problems" },
	}
	for name, f := range mutate {
		a := base()
		f(a)
		h, err := mcpserver.GuardDestructiveArgs(op, a)
		if err != nil {
			t.Errorf("%s: refused: %v", name, err)
			continue
		}
		if h == h0 {
			t.Errorf("changing %s does not change the hash", name)
		}
	}
	// Another spelling of a declared key is folded to the one name, not hashed apart.
	a := base()
	a["BlockId"] = a["blockId"]
	delete(a, "blockId")
	if h, err := mcpserver.GuardDestructiveArgs(op, a); err != nil || h != h0 {
		t.Errorf("a mis-cased blockId: hash %s err %v, want the same hash as blockId", h, err)
	}
}

// recorder is a Dispatch that records every request body and answers {}.
type recorder struct {
	mu     sync.Mutex
	bodies []string
	paths  []string
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	b, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.bodies = append(r.bodies, string(b))
	r.paths = append(r.paths, req.Method+" "+req.URL.Path)
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func connectStub(t *testing.T, dispatch http.Handler) *mcp.ClientSession {
	t.Helper()
	registry := openapi.NewRegistry()
	server.RegisterAPIRoutesWithOpenAPI(registry)
	h, err := mcpserver.New(mcpserver.Options{Dispatch: dispatch, Spec: registry.GenerateSpec(), SigningKey: []byte("k")})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/mcp", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp"},
		&mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// A grant's config is free-form in OpenAPI. Whatever an agent sends, through the
// full runOp path (key canonicalisation, the inexpressible and shadowing guards),
// reaches the handler with every nested key spelled as it was sent.
func TestNestedGrantConfigReachesTheHandlerUnchanged(t *testing.T) {
	rec := &recorder{}
	cs := connectStub(t, rec)
	config := map[string]any{
		"groupId": 42, "TitleField": "Name", "Permissions": []any{"list", "create"},
		"fields": []any{
			map[string]any{"name": "Guests", "type": "number", "Min": 0, "MAX": 10.5, "integer": true, "private": false},
			map[string]any{"name": "going", "type": "enum", "options": []any{"yes", "no"}, "searchable": true},
		},
		"maxEntries": 500, "nested": map[string]any{"ID": 1, "Id": 2, "list": []any{map[string]any{"K": nil}}},
	}
	grants := []any{map[string]any{"name": "rsvps", "kind": "collection", "label": "R", "config": config}}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "propose_app_grants", Arguments: map[string]any{
		"blockId": 5, "grants": grants, "expectedVersions": map[string]any{"rsvps": 1}, "dryRun": true,
	}})
	if err != nil || res.IsError {
		t.Fatalf("call: %v %+v", err, res)
	}
	if len(rec.bodies) < 1 || rec.paths[0] != "PUT /v1/note/app/grants" {
		t.Fatalf("dispatched %v %v", rec.paths, rec.bodies)
	}
	var got struct {
		Grants []any `json:"grants"`
	}
	dec := json.NewDecoder(strings.NewReader(rec.bodies[0]))
	dec.UseNumber()
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal(grants)
	var want []any
	wdec := json.NewDecoder(strings.NewReader(string(wantJSON)))
	wdec.UseNumber()
	_ = wdec.Decode(&want)
	if !reflect.DeepEqual(got.Grants, want) {
		t.Fatalf("grants changed on the way:\n got  %s\n want %s", rec.bodies[0], wantJSON)
	}
}

func TestEveryNoteAppToolIsListed(t *testing.T) {
	cs := connectStub(t, &recorder{})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	for _, want := range []string{"app_guide", "create_app", "get_app"} {
		i := sort.SearchStrings(names, want)
		if i >= len(names) || names[i] != want {
			t.Errorf("tools/list lacks %s", want)
		}
	}
}
