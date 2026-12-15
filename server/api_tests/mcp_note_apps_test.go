package api_tests

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
	"mahresources/server/mcpserver"
)

// The note app tools end to end (docs/plans/2026-12-14-note-apps.md, "Agent
// surface (MCP)"): a scripted agent builds the two apps the guide teaches, once
// as a client that can show the confirmation and once as one that cannot.

type appSession struct {
	t    *testing.T
	ce   *confirmEnv
	cs   *mcp.ClientSession
	seen *[]string
}

func newAppSession(t *testing.T, ce *confirmEnv, o clientOpts) *appSession {
	t.Helper()
	seen := &[]string{}
	if o.answer != nil && o.seen == nil {
		o.seen = seen
	} else if o.seen != nil {
		seen = o.seen
	}
	o.bearer = ce.env.bearer
	return &appSession{t: t, ce: ce, cs: ce.env.connect(t, o), seen: seen}
}

// call runs a tool and returns the decoded JSON answer.
func (s *appSession) call(name string, args map[string]any) map[string]any {
	s.t.Helper()
	res := callTool(s.t, s.cs, name, args)
	require.False(s.t, res.IsError, name+": "+resultText(res))
	var m map[string]any
	require.NoError(s.t, json.Unmarshal([]byte(resultText(res)), &m), resultText(res))
	return m
}

// fail runs a tool that must be refused and returns the error text.
func (s *appSession) fail(name string, args map[string]any) string {
	s.t.Helper()
	res := callTool(s.t, s.cs, name, args)
	require.True(s.t, res.IsError, name+" succeeded: "+resultText(res))
	return resultText(res)
}

func grantPairs(m map[string]any) []any {
	var out []any
	for _, g := range m["grants"].([]any) {
		gm := g.(map[string]any)
		out = append(out, map[string]any{"id": gm["id"], "version": gm["version"]})
	}
	return out
}

func parseGrants(t *testing.T, raw string) []any {
	t.Helper()
	var g []any
	require.NoError(t, json.Unmarshal([]byte(raw), &g))
	return g
}

func rsvpApp() (html string, grants []any) {
	return mcpserver.AppGuideExample("rsvp.html"), nil
}

func dashboardGrants(t *testing.T, scope uint) []any {
	raw := strings.Replace(mcpserver.AppGuideExample("dashboard.grants.json"), `"scopeGroupId": 42`, fmt.Sprintf(`"scopeGroupId": %d`, scope), 1)
	require.NotContains(t, raw, "42")
	return parseGrants(t, raw)
}

func (ce *confirmEnv) seedTodos(scope uint) {
	ce.t.Helper()
	db := ce.env.tc.DB
	tag := &models.Tag{Name: "todo"}
	require.NoError(ce.t, db.Create(tag).Error)
	for i, pri := range []string{"high", "low", "high"} {
		n := &models.Note{Name: fmt.Sprintf("Task %d", i+1), OwnerId: &scope, Meta: []byte(fmt.Sprintf(`{"priority":%q}`, pri))}
		require.NoError(ce.t, db.Create(n).Error)
		require.NoError(ce.t, db.Model(n).Association("Tags").Append(tag))
	}
}

func lintWarnings(m map[string]any) []any {
	l, _ := m["lint"].(map[string]any)
	w, _ := l["warnings"].([]any)
	return w
}

func TestMCPNoteApps_ElicitingClientBuildsBothApps(t *testing.T) {
	ce := newConfirmEnv(t)
	s := newAppSession(t, ce, clientOpts{answer: accept})

	guide := resultText(callTool(t, s.cs, "app_guide", map[string]any{}))
	assert.Contains(t, guide, "mah.create")

	// --- the RSVP collection app, from the guide's own example ---
	rsvp := s.call("create_app", map[string]any{
		"title": "Party", "name": "Party app",
		"html":   mcpserver.AppGuideExample("rsvp.html"),
		"grants": parseGrants(t, mcpserver.AppGuideExample("rsvp.grants.json")),
	})
	assert.Empty(t, lintWarnings(rsvp), "the guide's RSVP example must lint clean")
	render := rsvp["render"].(map[string]any)
	assert.NotEmpty(t, render["controls"])
	assert.Empty(t, render["problems"])
	blockID := rsvp["blockId"]
	g0 := rsvp["grants"].([]any)[0].(map[string]any)
	assert.Equal(t, "pending", g0["state"])

	// the draft path needs no approval
	draft := s.call("app_call", map[string]any{"blockId": blockID, "grant": "rsvps", "op": "list", "args": map[string]any{}})
	require.NotNil(t, draft)

	// the single confirmation
	got := s.call("approve_app_grants", map[string]any{
		"blockId": blockID, "contentHash": rsvp["contentHash"], "grants": grantPairs(rsvp), "share": true,
	})
	require.Len(t, *s.seen, 1, "exactly one elicitation for the whole app")
	assert.Equal(t, true, got["shared"])
	assert.Contains(t, got["shareUrl"], "/s/")
	assert.LessOrEqual(t, len((*s.seen)[0]), 8<<10)

	// a published create inserts a real entry, which the owner lists
	created := s.call("app_call", map[string]any{
		"blockId": blockID, "grant": "rsvps", "op": "create", "mode": "published",
		"args": map[string]any{"fields": map[string]any{"name": "Ada", "going": "yes", "guests": 2}},
	})
	require.NotNil(t, created)
	entries := s.call("list_app_entries", map[string]any{"blockId": blockID, "grant": "rsvps"})
	assert.Contains(t, mustJSON(entries), "Ada")

	// --- the dashboard query app ---
	scope := ce.env.tc.CreateDummyGroup("Tasks")
	ce.seedTodos(scope.ID)
	dash := s.call("create_app", map[string]any{
		"title": "Dashboard", "name": "Dashboard app",
		"html":   mcpserver.AppGuideExample("dashboard.html"),
		"grants": dashboardGrants(t, scope.ID),
	})
	assert.Empty(t, lintWarnings(dash), "the guide's dashboard example must lint clean")
	got = s.call("approve_app_grants", map[string]any{
		"blockId": dash["blockId"], "contentHash": dash["contentHash"], "grants": grantPairs(dash), "share": true,
	})
	require.Len(t, *s.seen, 2, "one more elicitation, for the second app only")
	assert.Equal(t, true, got["shared"])
	q := s.call("app_call", map[string]any{
		"blockId": dash["blockId"], "grant": "open_tasks", "op": "query", "mode": "published", "args": map[string]any{"params": map[string]any{"q": ""}},
	})
	assert.Contains(t, mustJSON(q), "Task 1")
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

const minimalHTML = `<h3>Guests</h3><label for="n">Name</label><input id="n"><button type="button">Go</button><p role="status" id="s"></p>` +
	`<script>mah.ready(function(){ mah.create('rsvps', {fields:{name:'x'}}); });</script>`

func collectionGrant(group any, mutate func(cfg map[string]any)) []any {
	cfg := map[string]any{
		"groupId": group, "titleField": "name", "permissions": []any{"create", "list"},
		"listScope": "own", "editScope": "own", "maxEntries": 50,
		"fields": []any{
			map[string]any{"name": "name", "type": "string", "required": true, "maxLength": 80},
			map[string]any{"name": "email", "type": "string", "format": "email", "maxLength": 200, "private": true},
		},
	}
	if mutate != nil {
		mutate(cfg)
	}
	return []any{map[string]any{"name": "rsvps", "kind": "collection", "label": "RSVPs", "config": cfg}}
}

func TestMCPNoteApps_ValidationErrorsNameThePathAndRecover(t *testing.T) {
	ce := newConfirmEnv(t)
	s := newAppSession(t, ce, clientOpts{answer: accept})
	scope := ce.env.tc.CreateDummyGroup("Scope")

	app := s.call("create_app", map[string]any{"title": "T", "name": "T app", "html": minimalHTML, "grants": []any{}})
	block := app["blockId"]
	versions := map[string]any{}

	// collection: a private field as the title
	bad := collectionGrant(scope.ID, func(c map[string]any) { c["titleField"] = "email" })
	msg := s.fail("propose_app_grants", map[string]any{"blockId": block, "grants": bad, "expectedVersions": versions})
	assert.Contains(t, msg, "grants[0].config.titleField", msg)
	good := s.call("propose_app_grants", map[string]any{
		"blockId": block, "grants": collectionGrant(scope.ID, nil), "expectedVersions": versions,
	})
	assert.NotEmpty(t, good["grants"])

	// query: an undeclared $param
	qgrant := func(mrql string) []any {
		g := collectionGrant(scope.ID, nil)
		return append(g, map[string]any{"name": "open", "kind": "query", "label": "Open", "config": map[string]any{
			"mrql": mrql, "params": []any{map[string]any{"name": "q", "type": "string", "maxLength": 20, "default": ""}},
			"fields": []any{"id", "name"}, "scopeGroupId": scope.ID, "limit": 20,
		}})
	}
	cur := map[string]any{"rsvps": 1}
	msg = s.fail("propose_app_grants", map[string]any{
		"blockId": block, "grants": qgrant(`type = note AND name ~ $missing`), "expectedVersions": cur,
	})
	assert.Contains(t, msg, "missing", msg)
	assert.Contains(t, msg, "grants[1]", msg)
	fixed := s.call("propose_app_grants", map[string]any{
		"blockId": block, "grants": qgrant(`type = note AND name ~ $q`), "expectedVersions": cur,
	})
	assert.NotEmpty(t, fixed["draftContentHash"])
	assert.Empty(t, *s.seen, "validation never elicits")
}

func TestMCPNoteApps_GetAppFirstReadAndTakenOffline(t *testing.T) {
	ce := newConfirmEnv(t)
	s := newAppSession(t, ce, clientOpts{answer: accept})
	app := s.call("create_app", map[string]any{
		"title": "T", "name": "T app", "html": mcpserver.AppGuideExample("rsvp.html"),
		"grants": parseGrants(t, mcpserver.AppGuideExample("rsvp.grants.json")),
	})
	view := s.call("get_app", map[string]any{"blockId": app["blockId"]})
	assert.Nil(t, view["check"])
	health := view["health"].(map[string]any)
	assert.NotNil(t, health["counters"])
	assert.NotNil(t, health["recentErrors"])
	assert.Contains(t, mustJSON(view["nextSteps"]), "Runtime behaviour is unverified")
	assert.Equal(t, true, view["canApproveHere"])

	s.call("approve_app_grants", map[string]any{
		"blockId": app["blockId"], "contentHash": app["contentHash"], "grants": grantPairs(app),
	})

	// widening an enabled grant takes it offline, and the answer says so first
	cfgGrants := parseGrants(t, mcpserver.AppGuideExample("rsvp.grants.json"))
	cfg := cfgGrants[0].(map[string]any)["config"].(map[string]any)
	cfg["groupId"] = view["grants"].([]any)[0].(map[string]any)["config"].(map[string]any)["groupId"]
	cfg["permissions"] = []any{"create", "list", "update"}
	res := callTool(t, s.cs, "propose_app_grants", map[string]any{
		"blockId": app["blockId"], "grants": cfgGrants, "expectedVersions": map[string]any{"rsvps": 1},
	})
	require.False(t, res.IsError, resultText(res))
	text := resultText(res)
	assert.Less(t, strings.Index(text, `"takenOffline"`), strings.Index(text, `"grants"`), text)
}

func TestMCPNoteApps_NonElicitingClientIsPointedAtTheUI(t *testing.T) {
	ce := newConfirmEnv(t)
	s := newAppSession(t, ce, clientOpts{}) // cannot elicit
	app := s.call("create_app", map[string]any{
		"title": "T", "name": "T app", "html": mcpserver.AppGuideExample("rsvp.html"),
		"grants": parseGrants(t, mcpserver.AppGuideExample("rsvp.grants.json")),
	})
	assert.Contains(t, app["approveUrl"], "http", "approveUrl is absolute")
	view := s.call("get_app", map[string]any{"blockId": app["blockId"]})
	assert.Equal(t, false, view["canApproveHere"])
	assert.Contains(t, strings.Join(stringsOf(view["nextSteps"]), "\n"), view["approveUrl"].(string))

	msg := s.fail("approve_app_grants", map[string]any{
		"blockId": app["blockId"], "contentHash": app["contentHash"], "grants": grantPairs(app), "share": true,
	})
	assert.Contains(t, msg, "appApprove=1", msg)
	var state string
	require.NoError(t, ce.env.tc.DB.Model(&models.NoteAppGrant{}).Select("state").Where("block_id = ?", uint(app["blockId"].(float64))).Scan(&state).Error)
	assert.Equal(t, models.NoteAppGrantPending, state)

	// an old-protocol client that elicits is refused the same way
	old := newAppSession(t, ce, clientOpts{answer: accept, protocol: mcpLegacy})
	old.fail("approve_app_grants", map[string]any{
		"blockId": app["blockId"], "contentHash": app["contentHash"], "grants": grantPairs(app),
	})
	assert.Empty(t, *old.seen)

	// decline and cancel leave the grants pending
	for _, action := range []string{"decline", "cancel"} {
		d := newAppSession(t, ce, clientOpts{answer: &mcp.ElicitResult{Action: action}})
		res := callTool(t, d.cs, "approve_app_grants", map[string]any{
			"blockId": app["blockId"], "contentHash": app["contentHash"], "grants": grantPairs(app),
		})
		assert.Contains(t, resultText(res), "nothing was changed")
		assert.Len(t, *d.seen, 1)
	}
	require.NoError(t, ce.env.tc.DB.Model(&models.NoteAppGrant{}).Select("state").Where("block_id = ?", uint(app["blockId"].(float64))).Scan(&state).Error)
	assert.Equal(t, models.NoteAppGrantPending, state)
}

func TestMCPNoteApps_StaleApprovalRecoversAndEditsKeepVisitorsOnOldCode(t *testing.T) {
	ce := newConfirmEnv(t)
	s := newAppSession(t, ce, clientOpts{answer: accept})
	app := s.call("create_app", map[string]any{
		"title": "T", "name": "T app", "html": mcpserver.AppGuideExample("rsvp.html"),
		"grants": parseGrants(t, mcpserver.AppGuideExample("rsvp.grants.json")),
	})
	// the draft changes between get_app and approve
	s.call("update_app", map[string]any{"blockId": app["blockId"], "html": strings.Replace(mcpserver.AppGuideExample("rsvp.html"), "<h3>", "<h3>Our ", 1)})
	msg := s.fail("approve_app_grants", map[string]any{
		"blockId": app["blockId"], "contentHash": app["contentHash"], "grants": grantPairs(app),
	})
	assert.Contains(t, msg, "get_app", msg)
	assert.Empty(t, *s.seen, "a stale call fails before any elicitation")

	view := s.call("get_app", map[string]any{"blockId": app["blockId"]})
	s.call("approve_app_grants", map[string]any{
		"blockId": app["blockId"], "contentHash": view["draftContentHash"], "grants": grantPairs(view), "share": true,
	})
	require.Len(t, *s.seen, 1)
	firstPublished := s.call("get_app", map[string]any{"blockId": app["blockId"]})["publishedContentHash"]
	assert.Equal(t, view["draftContentHash"], firstPublished)

	// editing after approval changes the draft, not what visitors run
	s.call("update_app", map[string]any{"blockId": app["blockId"], "html": mcpserver.AppGuideExample("rsvp.html") + "<p>More</p>"})
	again := s.call("get_app", map[string]any{"blockId": app["blockId"]})
	assert.Equal(t, firstPublished, again["publishedContentHash"])
	assert.NotEqual(t, again["draftContentHash"], again["publishedContentHash"])
}

func TestMCPNoteApps_ShareURLFollowsTheRuntimeSetting(t *testing.T) {
	ce := newConfirmEnv(t)
	s := newAppSession(t, ce, clientOpts{answer: accept})
	scope := ce.env.tc.CreateDummyGroup("Scope")
	app := s.call("create_app", map[string]any{"title": "T", "name": "T app", "html": minimalHTML, "grants": collectionGrant(scope.ID, nil)})

	first := s.call("approve_app_grants", map[string]any{
		"blockId": app["blockId"], "contentHash": app["contentHash"], "grants": grantPairs(app), "share": true,
	})
	rel, _ := first["shareUrl"].(string)
	assert.True(t, strings.HasPrefix(rel, "/s/"), "unset public URL gives a relative shareUrl: %q", rel)
	assert.Contains(t, first["shareUrlGuess"], ":18391/s/")

	require.NoError(t, ce.env.tc.AppCtx.Settings().Set("share_public_url", "https://notes.example.com", "test", "test"))
	rot := s.call("rotate_share_link", map[string]any{"noteId": app["noteId"]})
	assert.True(t, strings.HasPrefix(rot["shareUrl"].(string), "https://notes.example.com/s/"), "%v", rot["shareUrl"])
	assert.Nil(t, rot["shareUrlGuess"])
}

func TestMCPNoteApps_ShareNoteAndCallOperationAreTheSameThing(t *testing.T) {
	ce := newConfirmEnv(t)
	note := ce.env.tc.CreateDummyNote("Plain")
	var a, b []string
	s1 := newAppSession(t, ce, clientOpts{answer: accept, seen: &a})
	s1.call("share_note", map[string]any{"noteId": note.ID})
	note2 := ce.env.tc.CreateDummyNote("Plain")
	s2 := newAppSession(t, ce, clientOpts{answer: accept, seen: &b})
	res := callTool(t, s2.cs, "call_operation", map[string]any{"operationId": "shareNote", "arguments": map[string]any{"noteId": note2.ID}})
	require.False(t, res.IsError, resultText(res))
	require.Len(t, a, 1)
	require.Len(t, b, 1)
	assert.Equal(t, strings.ReplaceAll(a[0], fmt.Sprintf(`{"noteId":%d}`, note.ID), "ARGS"), strings.ReplaceAll(b[0], fmt.Sprintf(`{"noteId":%d}`, note2.ID), "ARGS"))
}

func TestMCPNoteApps_CallOperationReachesTheNewRoutes(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	var seen []string
	cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	res := callTool(t, cs, "call_operation", map[string]any{"operationId": "getNoteApp", "arguments": map[string]any{"blockId": app.blockID}})
	require.False(t, res.IsError, resultText(res))
	res = callTool(t, cs, "call_operation", enableCall(app, map[string]any{"share": true}))
	require.False(t, res.IsError, resultText(res))
	assert.Len(t, seen, 1)
	res = callTool(t, cs, "call_operation", map[string]any{"operationId": "rotateNoteShare", "arguments": map[string]any{"noteId": app.noteID}})
	require.False(t, res.IsError, resultText(res))
	assert.Len(t, seen, 2, "rotate asks for confirmation")
}

func TestMCPNoteApps_FiveHundredTwelveKiBAppFitsTheBodyLimitAndTheMessage(t *testing.T) {
	ce := newConfirmEnv(t)
	s := newAppSession(t, ce, clientOpts{answer: accept})
	pad := strings.Repeat("a", 512<<10-len(minimalHTML)-len("<!---->"))
	html := minimalHTML + "<!--" + pad + "-->"
	require.LessOrEqual(t, len(html), 512<<10)
	scope := ce.env.tc.CreateDummyGroup("Scope")
	app := s.call("create_app", map[string]any{"title": "Big", "name": "Big", "html": html, "grants": collectionGrant(scope.ID, nil)})
	s.call("approve_app_grants", map[string]any{"blockId": app["blockId"], "contentHash": app["contentHash"], "grants": grantPairs(app)})
	require.Len(t, *s.seen, 1)
	assert.LessOrEqual(t, len((*s.seen)[0]), 8<<10)
}

func stringsOf(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// update_app takes the draft hash the agent read from get_app. A stale hash is
// refused with the current one and changes nothing, so two agents (or an agent
// and a person) cannot silently overwrite each other.
func TestMCPNoteApps_UpdateAppRefusesAStaleBaseHash(t *testing.T) {
	ce := newConfirmEnv(t)
	s := newAppSession(t, ce, clientOpts{answer: accept})
	app := s.call("create_app", map[string]any{"title": "T", "name": "T app", "html": minimalHTML, "grants": []any{}})
	read := s.call("get_app", map[string]any{"blockId": app["blockId"]})["draftContentHash"]

	first := s.call("update_app", map[string]any{"blockId": app["blockId"], "html": minimalHTML + "<p>one</p>", "baseHash": read})
	msg := s.fail("update_app", map[string]any{"blockId": app["blockId"], "html": minimalHTML + "<p>two</p>", "baseHash": read})
	assert.Contains(t, msg, "stale", msg)
	assert.Contains(t, msg, first["contentHash"], "the refusal carries the current hash")
	view := s.call("get_app", map[string]any{"blockId": app["blockId"]})
	assert.Equal(t, first["contentHash"], view["draftContentHash"])
	assert.Contains(t, view["html"], "<p>one</p>")
	assert.NotContains(t, view["html"], "<p>two</p>")

	// With the current hash it applies.
	s.call("update_app", map[string]any{"blockId": app["blockId"], "html": minimalHTML + "<p>three</p>", "baseHash": first["contentHash"]})
}
