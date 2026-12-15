package api_tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// Sharing a note turns on every enabled app grant approved by the sharer, so
// with sign-in on it needs the same human step as enabling (finding 1).

func newShareGateEnv(t *testing.T) *confirmEnv {
	t.Helper()
	ce := newConfirmEnv(t)
	ce.oe.cookie, ce.oe.csrf = loginCookieAndCSRF(t, ce.env.tc)
	return ce
}

// enabledApp creates an app and enables its grant from the browser session,
// without sharing, so the note is unshared and holds an enabled grant.
func (ce *confirmEnv) enabledApp() *ownerApp {
	ce.t.Helper()
	app := ce.app()
	w := ce.oe.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(""))
	require.Equal(ce.t, http.StatusOK, w.Code, w.Body.String())
	require.False(ce.t, ce.shared(app.noteID))
	return app
}

func shareURL(noteID uint) string { return fmt.Sprintf("/v1/note/share?noteId=%d", noteID) }

func TestNoteAppShareGate_REST(t *testing.T) {
	t.Run("a bearer token cannot share a note holding an enabled grant and is told where to go", func(t *testing.T) {
		ce := newShareGateEnv(t)
		app := ce.enabledApp()
		w := ce.oe.req(ownerBearer, http.MethodPost, shareURL(app.noteID), "")
		require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		m := decodeOwnerJSON(t, w)
		assert.Contains(t, m["error"], "note page")
		assert.Contains(t, m["approveUrl"], fmt.Sprintf("/note?id=%d", app.noteID))
		assert.False(t, ce.shared(app.noteID), "nothing was shared behind the refusal")
	})
	t.Run("a bearer token can share a note whose grants are all pending", func(t *testing.T) {
		ce := newShareGateEnv(t)
		app := ce.app()
		w := ce.oe.req(ownerBearer, http.MethodPost, shareURL(app.noteID), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.True(t, ce.shared(app.noteID))
	})
	t.Run("a bearer token can share a note with no app", func(t *testing.T) {
		ce := newShareGateEnv(t)
		note := ce.env.tc.CreateDummyNote("plain")
		w := ce.oe.req(ownerBearer, http.MethodPost, shareURL(note.ID), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	})
	t.Run("the browser session can share it", func(t *testing.T) {
		ce := newShareGateEnv(t)
		app := ce.enabledApp()
		w := ce.oe.req(ownerCookie, http.MethodPost, shareURL(app.noteID), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.True(t, ce.shared(app.noteID))
	})
	t.Run("asking again for an already shared note changes nothing and needs no person", func(t *testing.T) {
		ce := newShareGateEnv(t)
		app := ce.enabledApp()
		require.Equal(t, http.StatusOK, ce.oe.req(ownerCookie, http.MethodPost, shareURL(app.noteID), "").Code)
		assert.Equal(t, http.StatusOK, ce.oe.req(ownerBearer, http.MethodPost, shareURL(app.noteID), "").Code)
	})
}

func TestNoteAppShareGate_RotateTakeover(t *testing.T) {
	ce := newShareGateEnv(t)
	app := ce.enabledApp()
	// Someone else shared the note, so the admin's approval is inert until the
	// admin becomes the sharer.
	other, err := ce.env.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ed9", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	tok := "tok-takeover"
	require.NoError(t, ce.env.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).
		Updates(map[string]any{"share_token": tok, "share_created_by_user_id": other.ID}).Error)
	body := fmt.Sprintf(`{"noteId":%d}`, app.noteID)

	w := ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/share/rotate", body)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Contains(t, decodeOwnerJSON(t, w)["approveUrl"], fmt.Sprintf("/note?id=%d", app.noteID))
	var note models.Note
	require.NoError(t, ce.env.tc.DB.First(&note, app.noteID).Error)
	assert.Equal(t, tok, *note.ShareToken, "the refused rotation changed nothing")

	assert.Equal(t, http.StatusOK, ce.oe.req(ownerCookie, http.MethodPost, "/v1/note/share/rotate", body).Code)
	// Now the admin is the sharer: rotating again takes nothing over.
	assert.Equal(t, http.StatusOK, ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/share/rotate", body).Code)
}

func TestNoteAppShareGate_MCP(t *testing.T) {
	shareArgs := func(noteID uint) map[string]any {
		return map[string]any{"operationId": "shareNote", "arguments": map[string]any{"noteId": noteID}}
	}
	t.Run("a confirmed call shares", func(t *testing.T) {
		ce := newShareGateEnv(t)
		app := ce.enabledApp()
		cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept})
		res := callTool(t, cs, "call_operation", shareArgs(app.noteID))
		require.False(t, res.IsError, resultText(res))
		assert.True(t, ce.shared(app.noteID))
	})
	t.Run("strict mode refuses with the note page and asks nobody", func(t *testing.T) {
		ce := newShareGateEnv(t)
		app := ce.enabledApp()
		require.NoError(t, ce.env.tc.AppCtx.Settings().Set(application_context.KeyNoteAppsBrowserApproval, "1", "test", "test"))
		var seen []string
		cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
		res := callTool(t, cs, "call_operation", shareArgs(app.noteID))
		require.True(t, res.IsError, resultText(res))
		assert.Contains(t, resultText(res), fmt.Sprintf("/note?id=%d", app.noteID))
		assert.Empty(t, seen)
		assert.False(t, ce.shared(app.noteID))

		// A note with nothing enabled shares as before, even in strict mode.
		plain := ce.app()
		res = callTool(t, cs, "call_operation", shareArgs(plain.noteID))
		require.False(t, res.IsError, resultText(res))
		assert.True(t, ce.shared(plain.noteID))
	})
}

// An approval prepared while a grant was on must not turn it back on after the
// grant was disabled, or reset to pending by stopping the share (finding 2).
func TestNoteAppOwner_RevokingAGrantInvalidatesEarlierApprovals(t *testing.T) {
	approveOld := func(e *ownerEnv, app *ownerApp) *httptest.ResponseRecorder {
		return e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(""))
	}
	t.Run("disable", func(t *testing.T) {
		e := newOwnerEnv(t, false)
		app := e.createApp(ownerNoAuth, ownerHTML, true)
		require.Equal(t, http.StatusOK, approveOld(e, app).Code)
		w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/disable", fmt.Sprintf(`{"blockId":%d,"names":["rsvps"]}`, app.blockID))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		w = approveOld(e, app)
		assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		var row models.NoteAppGrant
		require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
		assert.Equal(t, models.NoteAppGrantDisabled, row.State)
	})
	t.Run("stopping the share", func(t *testing.T) {
		e := newOwnerEnv(t, false)
		app := e.createApp(ownerNoAuth, ownerHTML, true)
		require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`)).Code)
		require.NoError(t, e.tc.AppCtx.UnshareNote(app.noteID))
		w := approveOld(e, app)
		assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	})
}

// The human gate must not speak before the scope check: a confined account
// asking to share a note outside its subtree gets the 404 any other route gives,
// not a 403 that names the note page and so confirms an enabled grant exists.
func TestNoteAppShareGate_OutOfScopeNoteIsNotFoundNotForbidden(t *testing.T) {
	ce := newShareGateEnv(t)
	app := ce.enabledApp()
	other := ce.env.tc.CreateDummyGroup("elsewhere")
	cu, err := ce.env.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "confined-sharer", Password: "password1", Role: models.RoleUser, ScopeGroupId: &other.ID})
	require.NoError(t, err)
	raw, _, err := ce.env.tc.AppCtx.CreateApiToken(cu.ID, "t", nil)
	require.NoError(t, err)
	confined := &ownerEnv{t: t, tc: ce.env.tc, bearer: "Bearer " + raw}

	w := confined.req(ownerBearer, http.MethodPost, shareURL(app.noteID), "")
	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "approveUrl")
	assert.NotContains(t, w.Body.String(), "note page")
	missing := confined.req(ownerBearer, http.MethodPost, shareURL(app.noteID+1000), "")
	assert.Equal(t, missing.Code, w.Code, "an outside note answers like a missing one")
	assert.False(t, ce.shared(app.noteID))
}
