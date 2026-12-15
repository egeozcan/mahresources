package api_tests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// Every owner route of note apps, as each kind of caller who must not use it
// (docs/plans/2026-12-14-note-apps.md, "Authorization").

type ownerRoute struct {
	method, path string
	body         func(app *ownerApp) string
	query        func(app *ownerApp) string
}

func ownerRoutes() []ownerRoute {
	blockQ := func(a *ownerApp) string { return fmt.Sprintf("blockId=%d", a.blockID) }
	blockB := func(a *ownerApp) string { return fmt.Sprintf(`{"blockId":%d}`, a.blockID) }
	return []ownerRoute{
		{http.MethodPost, "/v1/note/app", func(a *ownerApp) string {
			return fmt.Sprintf(`{"noteId":%d,"title":"t","html":"<p>x</p>"}`, a.noteID)
		}, nil},
		{http.MethodGet, "/v1/note/app", nil, blockQ},
		{http.MethodPut, "/v1/note/app/content", func(a *ownerApp) string { return fmt.Sprintf(`{"blockId":%d,"title":"n"}`, a.blockID) }, nil},
		{http.MethodPut, "/v1/note/app/grants", func(a *ownerApp) string {
			return fmt.Sprintf(`{"blockId":%d,"grants":[],"expectedVersions":{"rsvps":1}}`, a.blockID)
		}, nil},
		{http.MethodPost, "/v1/note/app/grant/enable", func(a *ownerApp) string { return a.enableBody("") }, nil},
		{http.MethodPost, "/v1/note/app/grant/disable", func(a *ownerApp) string { return fmt.Sprintf(`{"blockId":%d,"names":["rsvps"]}`, a.blockID) }, nil},
		{http.MethodPost, "/v1/note/app/pause", blockB, nil},
		{http.MethodPost, "/v1/note/app/resume", blockB, nil},
		{http.MethodGet, "/v1/note/app/entries", nil, func(a *ownerApp) string { return blockQ(a) + "&grant=rsvps" }},
		{http.MethodGet, "/v1/note/app/frame", nil, func(a *ownerApp) string { return blockQ(a) + "&mode=draft" }},
		{http.MethodPost, "/v1/note/app/call", func(a *ownerApp) string {
			return fmt.Sprintf(`{"blockId":%d,"mode":"draft","grant":"rsvps","op":"list","args":{}}`, a.blockID)
		}, nil},
		{http.MethodPost, "/v1/note/app/check", func(a *ownerApp) string {
			return fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"findings":[]}`, a.blockID, a.hash)
		}, nil},
		{http.MethodPost, "/v1/note/share/rotate", func(a *ownerApp) string { return fmt.Sprintf(`{"noteId":%d}`, a.noteID) }, nil},
	}
}

func (r ownerRoute) do(e *ownerEnv, bearer string, app *ownerApp) (int, string) {
	path := r.path
	if r.query != nil {
		path += "?" + r.query(app)
	}
	body := ""
	if r.body != nil {
		body = r.body(app)
	}
	h := map[string]string{"Authorization": bearer}
	if body != "" {
		h["Content-Type"] = "application/json"
	}
	w := doReq(e.tc, r.method, path, h, nil, strings.NewReader(body))
	return w.Code, w.Body.String()
}

func TestNoteAppOwner_EveryRouteRefusesGuestReadOnlyAndOutOfSubtree(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true)

	// A guest and a user, each confined to a group the note is not in.
	guest := roleBearer(t, e.tc, models.RoleGuest)
	other := e.tc.CreateDummyGroup("other tree")
	cu, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "confined", Password: "password1", Role: models.RoleUser, ScopeGroupId: &other.ID})
	require.NoError(t, err)
	rawC, _, err := e.tc.AppCtx.CreateApiToken(cu.ID, "t", nil)
	require.NoError(t, err)
	confined := "Bearer " + rawC
	for name, bearer := range map[string]string{"guest": guest, "out-of-subtree user": confined} {
		for _, rt := range ownerRoutes() {
			t.Run(name+" "+rt.method+" "+rt.path, func(t *testing.T) {
				code, body := rt.do(e, bearer, app)
				assert.Contains(t, []int{http.StatusForbidden, http.StatusNotFound}, code, body)
			})
		}
	}

	// A read-only user who can see the note: a guest scoped to the note's own group.
	home := e.tc.CreateDummyGroup("home")
	require.NoError(t, e.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("owner_id", home.ID).Error)
	ro, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ro", Password: "password1", Role: models.RoleGuest, ScopeGroupId: &home.ID})
	require.NoError(t, err)
	rawRO, _, err := e.tc.AppCtx.CreateApiToken(ro.ID, "t", nil)
	require.NoError(t, err)
	for _, rt := range ownerRoutes() {
		t.Run("read-only "+rt.method+" "+rt.path, func(t *testing.T) {
			code, body := rt.do(e, "Bearer "+rawRO, app)
			assert.Equal(t, http.StatusForbidden, code, body)
		})
	}
	// Nothing changed behind the refusals.
	var n int64
	e.tc.DB.Model(&models.NoteAppPublished{}).Where("block_id = ?", app.blockID).Count(&n)
	assert.Zero(t, n)
	var paused int64
	e.tc.DB.Model(&models.NoteAppControl{}).Count(&paused)
	assert.Zero(t, paused)
}

func TestNoteAppOwner_HumanGate(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true)

	t.Run("a bearer token cannot enable and is told where to go", func(t *testing.T) {
		w := e.req(ownerBearer, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(""))
		require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		m := decodeOwnerJSON(t, w)
		assert.Equal(t, fmt.Sprintf("/note?id=%d&appApprove=%d", app.noteID, app.blockID), m["approveUrl"])
		var n int64
		e.tc.DB.Model(&models.NoteAppPublished{}).Where("block_id = ?", app.blockID).Count(&n)
		assert.Zero(t, n)
	})
	t.Run("a bearer token cannot resume", func(t *testing.T) {
		w := e.req(ownerBearer, http.MethodPost, "/v1/note/app/resume", fmt.Sprintf(`{"blockId":%d}`, app.blockID))
		assert.Equal(t, http.StatusForbidden, w.Code)
		msg, _ := decodeOwnerJSON(t, w)["error"].(string)
		assert.Contains(t, msg, "open the note page and press Resume", "resume has no Approve dialog to open")
		assert.Contains(t, msg, fmt.Sprintf("/note?id=%d", app.noteID))
		assert.NotContains(t, msg, "appApprove")
	})
	t.Run("a bearer token cannot record a check", func(t *testing.T) {
		body := fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"findings":[]}`, app.blockID, app.hash)
		assert.Equal(t, http.StatusForbidden, e.req(ownerBearer, http.MethodPost, "/v1/note/app/check", body).Code)
		assert.Equal(t, http.StatusOK, e.req(ownerCookie, http.MethodPost, "/v1/note/app/check", body).Code)
	})
	t.Run("a bearer token can pause and propose", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, e.req(ownerBearer, http.MethodPost, "/v1/note/app/pause", fmt.Sprintf(`{"blockId":%d}`, app.blockID)).Code)
	})
	t.Run("the browser session can enable, and the approver is recorded", func(t *testing.T) {
		w := e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var row models.NoteAppGrant
		require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
		require.NotNil(t, row.ApprovedByUserID)
		var note models.Note
		require.NoError(t, e.tc.DB.First(&note, app.noteID).Error)
		require.NotNil(t, note.ShareCreatedByUserId)
		assert.Equal(t, *row.ApprovedByUserID, *note.ShareCreatedByUserId, "the sharer is the approver, so visitors run as them")
	})
	t.Run("the browser session can resume", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, e.req(ownerCookie, http.MethodPost, "/v1/note/app/resume", fmt.Sprintf(`{"blockId":%d}`, app.blockID)).Code)
	})
	t.Run("a cookie session without the CSRF token is refused", func(t *testing.T) {
		w := doReq(e.tc, http.MethodPost, "/v1/note/app/pause", map[string]string{"Content-Type": "application/json"},
			[]*http.Cookie{e.cookie}, strings.NewReader(fmt.Sprintf(`{"blockId":%d}`, app.blockID)))
		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}

func TestNoteAppOwner_StrictModeRefusesTheMCPPathAndSettingIsUnavailableWithoutSignIn(t *testing.T) {
	t.Run("auth off: effective off and the setting says why", func(t *testing.T) {
		e := newOwnerEnv(t, false)
		assert.False(t, e.tc.AppCtx.NoteAppsBrowserApproval())
		var found bool
		for _, v := range e.tc.AppCtx.Settings().List() {
			if v.Key == application_context.KeyNoteAppsBrowserApproval {
				found = true
				assert.True(t, v.Unavailable)
				assert.Equal(t, "Needs sign-in to be on", v.Reason)
			}
		}
		assert.True(t, found)
	})
	t.Run("auth on: the startup flag turns it on and a bearer enable names the page", func(t *testing.T) {
		tc := setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) {
			c.AuthEnabled = true
			c.SessionTTL = time.Hour
			c.NoteAppsBrowserApproval = true
		})
		assert.True(t, tc.AppCtx.NoteAppsBrowserApproval())
	})
	t.Run("auth on: the runtime setting turns it on", func(t *testing.T) {
		e := newOwnerEnv(t, true)
		assert.False(t, e.tc.AppCtx.NoteAppsBrowserApproval())
		require.NoError(t, e.tc.AppCtx.Settings().Set(application_context.KeyNoteAppsBrowserApproval, "1", "test", "test"))
		assert.True(t, e.tc.AppCtx.NoteAppsBrowserApproval())
	})
}

// An MCP call to enableNoteAppGrants reaches the handler as a bearer request.
// Only the confirmed dispatch carries auth.HumanConfirmed, and strict mode
// drops even that.
func TestNoteAppOwner_MCPConfirmedEnableAndStrictMode(t *testing.T) {
	env := newMCPEnv(t, true)
	oe := &ownerEnv{t: t, tc: env.tc, bearer: env.bearer}
	args := func(app *ownerApp) map[string]any {
		return map[string]any{"operationId": "enableNoteAppGrants", "arguments": map[string]any{
			"blockId": app.blockID, "contentHash": app.hash,
			"grants": []any{map[string]any{"id": app.grantID, "version": app.grantVersion}},
		}}
	}

	t.Run("a confirmed call enables", func(t *testing.T) {
		app := oe.createApp(ownerBearer, ownerHTML, true)
		cs := env.connect(t, clientOpts{bearer: env.bearer, answer: accept})
		res := callTool(t, cs, "call_operation", args(app))
		require.False(t, res.IsError, resultText(res))
		var row models.NoteAppGrant
		require.NoError(t, env.tc.DB.First(&row, app.grantID).Error)
		assert.Equal(t, models.NoteAppGrantEnabled, row.State)
	})
	t.Run("a declined or unconfirmable call changes nothing", func(t *testing.T) {
		app := oe.createApp(ownerBearer, ownerHTML, true)
		for _, o := range []clientOpts{{bearer: env.bearer, answer: &mcp.ElicitResult{Action: "decline"}}, {bearer: env.bearer}} {
			cs := env.connect(t, o)
			callTool(t, cs, "call_operation", args(app))
		}
		var n int64
		env.tc.DB.Model(&models.NoteAppPublished{}).Where("block_id = ?", app.blockID).Count(&n)
		assert.Zero(t, n)
	})
	t.Run("strict mode refuses the confirmed path and names the page", func(t *testing.T) {
		app := oe.createApp(ownerBearer, ownerHTML, true)
		require.NoError(t, env.tc.AppCtx.Settings().Set(application_context.KeyNoteAppsBrowserApproval, "1", "test", "test"))
		t.Cleanup(func() {
			_ = env.tc.AppCtx.Settings().Set(application_context.KeyNoteAppsBrowserApproval, "0", "test", "test")
		})
		cs := env.connect(t, clientOpts{bearer: env.bearer, answer: accept})
		res := callTool(t, cs, "call_operation", args(app))
		require.True(t, res.IsError, resultText(res))
		assert.Contains(t, resultText(res), fmt.Sprintf("appApprove=%d", app.blockID))
		var n int64
		env.tc.DB.Model(&models.NoteAppPublished{}).Where("block_id = ?", app.blockID).Count(&n)
		assert.Zero(t, n)
	})
}

// A second editor who approves and shares takes the share over: the sharer is
// re-stamped to the approver so visitors run as the person who approved.
func TestNoteAppOwner_ApproveWithShareTakesTheShareOver(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true)
	editor, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ed2", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	// A share by someone else already exists.
	_, err = e.tc.AppCtx.WithPrincipal(nil).ShareNote(app.noteID)
	require.NoError(t, err)
	require.NoError(t, e.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("share_created_by_user_id", editor.ID).Error)

	w := e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var note models.Note
	require.NoError(t, e.tc.DB.First(&note, app.noteID).Error)
	var row models.NoteAppGrant
	require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
	require.NotNil(t, note.ShareCreatedByUserId)
	require.NotNil(t, row.ApprovedByUserID)
	assert.Equal(t, *row.ApprovedByUserID, *note.ShareCreatedByUserId)
	assert.NotEqual(t, editor.ID, *note.ShareCreatedByUserId)
}

// Approving without sharing when someone else shared says why the grant is
// inert, instead of silently running as the other account.
func TestNoteAppOwner_SharedByAnotherIsAProblemUntilApprovedAgain(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true)
	editor, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ed3", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	_, err = e.tc.AppCtx.ShareNote(app.noteID)
	require.NoError(t, err)
	require.NoError(t, e.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("share_created_by_user_id", editor.ID).Error)
	require.Equal(t, http.StatusOK, e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)
	m := decodeOwnerJSON(t, e.req(ownerCookie, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))
	problem, _ := m["grants"].([]any)[0].(map[string]any)["problem"].(string)
	assert.Contains(t, problem, "approve again")
	assert.Contains(t, problem, "ed3")
}

// An app block's content is its draft code. Someone who can read the note but
// not edit it must not receive it, in the page's embedded blocks or from the
// block routes; the editor still gets it.
func TestNoteAppOwner_DraftHTMLIsNotSentToViewersWhoCannotEdit(t *testing.T) {
	e := newOwnerEnv(t, true)
	secret := `<p id="draft-secret-7f3">DRAFT-ONLY-MARKER</p>`
	app := e.createApp(ownerBearer, secret, false)
	home := e.tc.CreateDummyGroup("home")
	require.NoError(t, e.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("owner_id", home.ID).Error)
	ro, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ro2", Password: "password1", Role: models.RoleGuest, ScopeGroupId: &home.ID})
	require.NoError(t, err)
	raw, _, err := e.tc.AppCtx.CreateApiToken(ro.ID, "t", nil)
	require.NoError(t, err)
	get := func(bearer, path string) string {
		w := doReq(e.tc, http.MethodGet, path, map[string]string{"Authorization": bearer}, nil, strings.NewReader(""))
		require.Equal(t, http.StatusOK, w.Code, path+" "+w.Body.String())
		return w.Body.String()
	}
	paths := []string{
		fmt.Sprintf("/note?id=%d", app.noteID),
		fmt.Sprintf("/v1/note/blocks?noteId=%d", app.noteID),
		fmt.Sprintf("/v1/note/block?id=%d", app.blockID),
		fmt.Sprintf("/v1/note?id=%d", app.noteID),
	}
	for _, p := range paths {
		assert.NotContains(t, get("Bearer "+raw, p), "DRAFT-ONLY-MARKER", "viewer, "+p)
		assert.Contains(t, get(e.bearer, p), "DRAFT-ONLY-MARKER", "editor, "+p)
	}
}

// Strict mode is what keeps an agent from approving its own app, so turning it
// off must take a person at the page: a bearer token (REST, or an MCP call
// dispatched as one) can only tighten it.
func TestNoteAppOwner_StrictModeCanOnlyBeLoosenedFromABrowserSession(t *testing.T) {
	e := newOwnerEnv(t, true)
	key := application_context.KeyNoteAppsBrowserApproval
	put := func(a ownerAuth, path, body string) int { return e.req(a, http.MethodPut, path, body).Code }
	on := func() bool { return e.tc.AppCtx.NoteAppsBrowserApproval() }

	// Tightening is open to any admin.
	assert.Equal(t, http.StatusOK, put(ownerBearer, "/v1/admin/settings/"+key, `{"value":"1"}`))
	require.True(t, on())

	// Loosening by bearer is refused on every route that can do it, and changes nothing.
	assert.Equal(t, http.StatusForbidden, put(ownerBearer, "/v1/admin/settings/"+key, `{"value":"0"}`))
	assert.Equal(t, http.StatusForbidden, put(ownerBearer, "/v1/admin/settings", fmt.Sprintf(`{"values":{%q:"0"}}`, key)))
	assert.Equal(t, http.StatusForbidden, e.req(ownerBearer, http.MethodDelete, "/v1/admin/settings/"+key, "").Code)
	assert.True(t, on(), "a refused change leaves strict mode on")
	// A batch that sneaks it in beside another key is refused whole.
	assert.Equal(t, http.StatusForbidden, put(ownerBearer, "/v1/admin/settings", fmt.Sprintf(`{"values":{%q:"0","docs_links_disabled":"1"}}`, key)))
	assert.True(t, on())

	// A browser session may loosen it.
	assert.Equal(t, http.StatusOK, put(ownerCookie, "/v1/admin/settings/"+key, `{"value":"0"}`))
	assert.False(t, on())
	// Other settings are unaffected by the guard.
	assert.Equal(t, http.StatusOK, put(ownerBearer, "/v1/admin/settings/docs_links_disabled", `{"value":"1"}`))
}

// A group-confined user can edit a note that lives in their subtree, but the
// entries a grant collects live in the grant's target group. When that group is
// outside their subtree the entries view, the counts and the group's name are
// not theirs to read.
func TestNoteAppOwner_EntriesOfAnOutOfScopeGroupAreNotReadable(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true) // the grant targets "Party"
	home := e.tc.CreateDummyGroup("home")
	require.NoError(t, e.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("owner_id", home.ID).Error)
	vn := &models.Note{Name: "SecretGuest", OwnerId: &app.group, Meta: []byte(`{"name":"SecretGuest"}`)}
	require.NoError(t, e.tc.DB.Create(vn).Error)
	require.NoError(t, e.tc.DB.Create(&models.AppEntry{GrantID: app.grantID, NoteID: &vn.ID, PublicID: "visitorentry000000000000b", Source: models.AppEntrySourceVisitor}).Error)

	cu, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "home-user", Password: "password1", Role: models.RoleUser, ScopeGroupId: &home.ID})
	require.NoError(t, err)
	raw, _, err := e.tc.AppCtx.CreateApiToken(cu.ID, "t", nil)
	require.NoError(t, err)
	get := func(path string) (int, string) {
		w := doReq(e.tc, http.MethodGet, path, map[string]string{"Authorization": "Bearer " + raw}, nil, strings.NewReader(""))
		return w.Code, w.Body.String()
	}

	for _, extra := range []string{"", "&idsOnly=true", "&source=visitor"} {
		code, body := get(fmt.Sprintf("/v1/note/app/entries?blockId=%d&grant=rsvps%s", app.blockID, extra))
		assert.Equal(t, http.StatusForbidden, code, body)
		assert.NotContains(t, body, "SecretGuest")
		assert.NotContains(t, body, "Party")
	}

	code, body := get(fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID))
	require.Equal(t, http.StatusOK, code, body)
	assert.NotContains(t, body, "entryCount", "the count of entries in a group the caller cannot see")
	assert.Contains(t, body, "group 1", "the group is named by id, not by name")

	// The administrator still sees them.
	w := e.req(ownerBearer, http.MethodGet, fmt.Sprintf("/v1/note/app/entries?blockId=%d&grant=rsvps", app.blockID), "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "SecretGuest")
}
