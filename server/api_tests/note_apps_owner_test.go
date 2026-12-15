package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/block_types"
)

// The owner REST surface of note apps (docs/plans/2026-12-14-note-apps.md,
// "Owner surface"), driven over HTTP.

// ownerAuth is how a request authenticates.
type ownerAuth int

const (
	ownerNoAuth ownerAuth = iota // the server runs with sign-in off
	ownerBearer                  // an admin API token
	ownerCookie                  // the admin's browser session, with CSRF
)

type ownerEnv struct {
	t      *testing.T
	tc     *TestContext
	bearer string
	cookie *http.Cookie
	csrf   string
}

// ownerEnvSetup, when set, builds the test context (the Postgres wrappers set
// it); nil means SQLite.
var ownerEnvSetup func(t *testing.T, mutate func(*application_context.MahresourcesConfig)) *TestContext

func newOwnerEnv(t *testing.T, authOn bool) *ownerEnv {
	t.Helper()
	e := &ownerEnv{t: t}
	if ownerEnvSetup != nil {
		e.tc = ownerEnvSetup(t, func(c *application_context.MahresourcesConfig) {
			if authOn {
				c.AuthEnabled = true
				c.SessionTTL = time.Hour
			}
		})
		if !authOn {
			return e
		}
		_, err := e.tc.AppCtx.EnsureAdminUser("admin", "adminpw1")
		require.NoError(t, err)
	} else if !authOn {
		e.tc = SetupTestEnv(t)
		return e
	} else {
		e.tc = setupAuthEnv(t)
	}
	e.bearer = roleBearer(t, e.tc, models.RoleAdmin)
	e.cookie, e.csrf = loginCookieAndCSRF(t, e.tc)
	return e
}

func (e *ownerEnv) req(a ownerAuth, method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	h := map[string]string{}
	var cookies []*http.Cookie
	if body != "" {
		h["Content-Type"] = "application/json"
	}
	switch a {
	case ownerBearer:
		h["Authorization"] = e.bearer
	case ownerCookie:
		cookies = []*http.Cookie{e.cookie}
		h["X-CSRF-Token"] = e.csrf
	}
	var r *strings.Reader
	if body != "" {
		r = strings.NewReader(body)
	} else {
		r = strings.NewReader("")
	}
	return doReq(e.tc, method, path, h, cookies, r)
}

func decodeOwnerJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &m), w.Body.String())
	return m
}

func ownerGrantJSON(group uint, label string, perms ...string) string {
	if len(perms) == 0 {
		perms = []string{"list", "create"}
	}
	p, _ := json.Marshal(perms)
	return fmt.Sprintf(`{"name":"rsvps","kind":"collection","label":%q,"config":{"groupId":%d,"titleField":"name","permissions":%s,`+
		`"listScope":"own","editScope":"own","maxEntries":100,"fields":[{"name":"name","type":"string","required":true,"maxLength":80}]}}`, label, group, p)
}

// createApp creates an app with the rsvps grant and returns ids and versions.
type ownerApp struct {
	noteID, blockID uint
	hash            string
	grantID         uint
	grantVersion    uint
	group           uint
}

func (e *ownerEnv) createApp(a ownerAuth, html string, withGrant bool) *ownerApp {
	e.t.Helper()
	g := e.tc.CreateDummyGroup("Party")
	grants := "[]"
	if withGrant {
		grants = "[" + ownerGrantJSON(g.ID, "RSVPs") + "]"
	}
	body := fmt.Sprintf(`{"name":"Party app","title":"Party","html":%q,"grants":%s}`, html, grants)
	w := e.req(a, http.MethodPost, "/v1/note/app", body)
	require.Equal(e.t, http.StatusCreated, w.Code, w.Body.String())
	m := decodeOwnerJSON(e.t, w)
	app := &ownerApp{noteID: uint(m["noteId"].(float64)), blockID: uint(m["blockId"].(float64)), hash: m["contentHash"].(string), group: g.ID}
	if gs, _ := m["grants"].([]any); len(gs) > 0 {
		g0 := gs[0].(map[string]any)
		app.grantID, app.grantVersion = uint(g0["id"].(float64)), uint(g0["version"].(float64))
		assert.Equal(e.t, "pending", g0["state"])
	}
	return app
}

const ownerHTML = `<label for="n">Name</label><input id="n"><button>Go</button><p role="status"></p><script>mah.create('rsvps',{name:'x'})</script>`

// reread takes the first grant's current version, as a person approving after
// the app changed underneath them does: an approval pins the version it was
// shown, so one prepared before a takeover or a disable is stale by design.
func (e *ownerEnv) reread(auth ownerAuth, a *ownerApp) {
	e.t.Helper()
	w := e.req(auth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", a.blockID), "")
	require.Equal(e.t, http.StatusOK, w.Code, w.Body.String())
	g := decodeOwnerJSON(e.t, w)["grants"].([]any)[0].(map[string]any)
	a.grantVersion = uint(g["version"].(float64))
}

func (a *ownerApp) enableBody(extra string) string {
	return fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"grants":[{"id":%d,"version":%d}]%s}`, a.blockID, a.hash, a.grantID, a.grantVersion, extra)
}

func TestNoteAppOwner_CreateGetEnableFlow(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)

	w := e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	m := decodeOwnerJSON(t, w)
	assert.Equal(t, ownerHTML, m["html"], "GET returns the draft html")
	assert.Equal(t, app.hash, m["draftContentHash"])
	assert.Equal(t, "", m["publishedContentHash"])
	assert.Equal(t, false, m["shared"])
	grants := m["grants"].([]any)
	require.Len(t, grants, 1)
	g := grants[0].(map[string]any)
	assert.Equal(t, "pending", g["state"])
	assert.NotEmpty(t, g["summary"])
	assert.Contains(t, m["approveUrl"], fmt.Sprintf("/note?id=%d&appApprove=%d", app.noteID, app.blockID))
	assert.NotEmpty(t, m["nextSteps"])

	t.Run("stale content hash is 409", func(t *testing.T) {
		body := strings.Replace(app.enableBody(""), app.hash, strings.Repeat("0", 64), 1)
		w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", body)
		assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		var n int64
		e.tc.DB.Model(&models.NoteAppPublished{}).Where("block_id = ?", app.blockID).Count(&n)
		assert.Zero(t, n, "a refused approval publishes nothing")
	})
	t.Run("stale grant version is 409 and rolls back", func(t *testing.T) {
		body := fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"grants":[{"id":%d,"version":%d}]}`, app.blockID, app.hash, app.grantID, app.grantVersion+7)
		w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", body)
		assert.Equal(t, http.StatusConflict, w.Code)
		var n int64
		e.tc.DB.Model(&models.NoteAppPublished{}).Where("block_id = ?", app.blockID).Count(&n)
		assert.Zero(t, n)
	})
	t.Run("unknown key is refused", func(t *testing.T) {
		w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"state":"enabled"`))
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
	t.Run("enable publishes and enables, with the approver NULL while sign-in is off", func(t *testing.T) {
		w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(""))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var row models.NoteAppGrant
		require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
		assert.Equal(t, models.NoteAppGrantEnabled, row.State)
		assert.Equal(t, app.hash, row.ApprovedContentHash)
		assert.Nil(t, row.ApprovedByUserID)
		assert.Equal(t, "RSVPs", row.ApprovedLabel)
		var pub models.NoteAppPublished
		require.NoError(t, e.tc.DB.Where("block_id = ?", app.blockID).First(&pub).Error)
		assert.Equal(t, app.hash, pub.ContentHash)

		m := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))
		assert.Equal(t, app.hash, m["publishedContentHash"])
	})
	t.Run("an edit after approval does not change what visitors run", func(t *testing.T) {
		w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/content", fmt.Sprintf(`{"blockId":%d,"title":"Party 2"}`, app.blockID))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var pub models.NoteAppPublished
		require.NoError(t, e.tc.DB.Where("block_id = ?", app.blockID).First(&pub).Error)
		assert.Equal(t, app.hash, pub.ContentHash)
		assert.NotEqual(t, app.hash, decodeOwnerJSON(t, w)["contentHash"])
	})
}

func TestNoteAppOwner_ContentBaseHash(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	put := func(body string) *httptest.ResponseRecorder {
		return e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/content", body)
	}
	draftHash := func() string {
		return decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))["draftContentHash"].(string)
	}
	before := draftHash()

	t.Run("the hash the editor read lets the save through", func(t *testing.T) {
		w := put(fmt.Sprintf(`{"blockId":%d,"title":"Edited","baseHash":%q}`, app.blockID, before))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.NotEqual(t, before, decodeOwnerJSON(t, w)["contentHash"])
	})
	t.Run("a stale hash is a 409 that names the cause and writes nothing", func(t *testing.T) {
		current := draftHash()
		w := put(fmt.Sprintf(`{"blockId":%d,"title":"Overwrites","baseHash":%q}`, app.blockID, before))
		require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		body := decodeOwnerJSON(t, w)
		assert.Equal(t, "stale", body["error"])
		assert.Contains(t, body["message"], "changed")
		assert.Equal(t, current, draftHash(), "a refused save must not touch the draft")
		view := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))
		assert.Equal(t, "Edited", view["title"])
	})
	t.Run("no baseHash keeps the old last-write-wins behaviour", func(t *testing.T) {
		w := put(fmt.Sprintf(`{"blockId":%d,"title":"Blind write"}`, app.blockID))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	})
	t.Run("a baseHash that is not a string is a 400", func(t *testing.T) {
		w := put(fmt.Sprintf(`{"blockId":%d,"title":"x","baseHash":7}`, app.blockID))
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})
}

func TestNoteAppOwner_ContentLintAndSize(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/content", fmt.Sprintf(`{"blockId":%d,"html":"<input id=x>"}`, app.blockID))
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "lint")
	huge := strings.Repeat("a", block_types.AppMaxHTMLBytes+1)
	w = e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/content", fmt.Sprintf(`{"blockId":%d,"html":%q}`, app.blockID, huge))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
	// The generic block route answers the same lint refusal.
	w = e.req(ownerNoAuth, http.MethodPut, fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", app.blockID, app.noteID), `{"content":{"title":"t","html":"<input id=x>"}}`)
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
}

func TestNoteAppOwner_PutGrantsNarrowingWideningAndVersions(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)
	put := func(grant string, versions string, dry bool) *httptest.ResponseRecorder {
		return e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants",
			fmt.Sprintf(`{"blockId":%d,"grants":[%s],"expectedVersions":%s,"dryRun":%t}`, app.blockID, grant, versions, dry))
	}
	state := func() (string, uint) {
		var row models.NoteAppGrant
		require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
		return row.State, row.Version
	}
	ver := func(v uint) string { return fmt.Sprintf(`{"rsvps":%d}`, v) }
	_, v := state()

	t.Run("a missing expectedVersions entry is 409", func(t *testing.T) {
		w := put(ownerGrantJSON(app.group, "RSVPs"), `{}`, false)
		assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	})
	t.Run("a stale version is 409", func(t *testing.T) {
		w := put(ownerGrantJSON(app.group, "RSVPs"), ver(v+3), false)
		assert.Equal(t, http.StatusConflict, w.Code)
	})
	t.Run("an unknown grant key is refused with a JSON path", func(t *testing.T) {
		bad := strings.Replace(ownerGrantJSON(app.group, "RSVPs"), `"kind"`, `"state":"enabled","kind"`, 1)
		w := put(bad, ver(v), false)
		assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), "grants[0]")
	})
	t.Run("dry run writes nothing and creates no group", func(t *testing.T) {
		var before, after int64
		e.tc.DB.Model(&models.Group{}).Count(&before)
		wide := strings.Replace(ownerGrantJSON(app.group, "RSVPs", "list", "create", "update"), fmt.Sprintf(`"groupId":%d`, app.group), `"groupId":"new"`, 1)
		w := put(wide, ver(v), true)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		m := decodeOwnerJSON(t, w)
		g := m["grants"].([]any)[0].(map[string]any)
		assert.NotEmpty(t, g["willCreateGroup"])
		assert.Equal(t, []any{"rsvps"}, m["takenOffline"])
		e.tc.DB.Model(&models.Group{}).Count(&after)
		assert.Equal(t, before, after)
		st, vv := state()
		assert.Equal(t, models.NoteAppGrantEnabled, st)
		assert.Equal(t, v, vv)
	})
	t.Run("a label-only change is neutral: still enabled, version up", func(t *testing.T) {
		w := put(ownerGrantJSON(app.group, "Guest list"), ver(v), false)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		st, vv := state()
		assert.Equal(t, models.NoteAppGrantEnabled, st)
		assert.Equal(t, v+1, vv)
		v = vv
	})
	t.Run("narrowing keeps enabled", func(t *testing.T) {
		w := put(ownerGrantJSON(app.group, "Guest list", "list"), ver(v), false)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, "narrowed", decodeOwnerJSON(t, w)["grants"].([]any)[0].(map[string]any)["change"])
		st, vv := state()
		assert.Equal(t, models.NoteAppGrantEnabled, st)
		v = vv
	})
	t.Run("widening goes pending and is reported as takenOffline", func(t *testing.T) {
		w := put(ownerGrantJSON(app.group, "Guest list", "list", "create", "update"), ver(v), false)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		m := decodeOwnerJSON(t, w)
		assert.Equal(t, []any{"rsvps"}, m["takenOffline"])
		st, _ := state()
		assert.Equal(t, models.NoteAppGrantPending, st)
	})
	t.Run("removing a grant needs its version", func(t *testing.T) {
		_, v := state()
		w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants", fmt.Sprintf(`{"blockId":%d,"grants":[],"expectedVersions":{"rsvps":%d}}`, app.blockID, v))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, []any{"rsvps"}, decodeOwnerJSON(t, w)["removed"])
	})
}

func TestNoteAppOwner_GroupIdNewCreatesADedicatedGroup(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	var before int64
	e.tc.DB.Model(&models.Group{}).Count(&before)
	grant := strings.Replace(ownerGrantJSON(1, "RSVPs"), `"groupId":1`, `"groupId":"new"`, 1)
	w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants", fmt.Sprintf(`{"blockId":%d,"grants":[%s],"expectedVersions":{}}`, app.blockID, grant))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var after int64
	e.tc.DB.Model(&models.Group{}).Count(&after)
	assert.Equal(t, before+1, after)
	var row models.NoteAppGrant
	require.NoError(t, e.tc.DB.Where("block_id = ?", app.blockID).First(&row).Error)
	assert.NotContains(t, string(row.Config), `"new"`)
}

func TestNoteAppOwner_A11yProblemsBlockUntilAcknowledged(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	check := fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"findings":[{"rule":"button-name","kind":"structural","message":"x"},{"rule":"color-contrast","kind":"contrast"}]}`, app.blockID, app.hash)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/check", check).Code)

	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(""))
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Equal(t, "a11y_problems", decodeOwnerJSON(t, w)["error"])

	w = e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"acknowledgeCheck":"problems"`))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// A check for a hash that is no longer the draft's is refused.
	stale := fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"findings":[]}`, app.blockID, strings.Repeat("a", 64))
	assert.Equal(t, http.StatusConflict, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/check", stale).Code)
}

func TestNoteAppOwner_EnableWithShareSharesInTheSameCall(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	m := decodeOwnerJSON(t, w)
	assert.Equal(t, true, m["shared"])
	assert.True(t, strings.HasPrefix(m["shareUrl"].(string), "/s/"))
	var note models.Note
	require.NoError(t, e.tc.DB.First(&note, app.noteID).Error)
	require.NotNil(t, note.ShareToken)
	assert.Equal(t, "/s/"+*note.ShareToken, m["shareUrl"])
	// The activity log never carries the token.
	var logs []models.LogEntry
	e.tc.DB.Find(&logs)
	for _, l := range logs {
		assert.NotContains(t, l.Message+string(l.Details), *note.ShareToken)
	}
}

func TestNoteAppOwner_DisablePauseResumeAndEntries(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)

	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/pause", fmt.Sprintf(`{"blockId":%d}`, app.blockID))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, true, decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))["paused"])
	w = e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/resume", fmt.Sprintf(`{"blockId":%d}`, app.blockID))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, false, decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))["paused"])

	// A preview write creates a real entry the owner sees, private fields included.
	call := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"create","args":{"fields":{"name":"Ann"}}}`, app.blockID)
	w = e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", call)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w = e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app/entries?blockId=%d&grant=rsvps", app.blockID), "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	m := decodeOwnerJSON(t, w)
	assert.EqualValues(t, 1, m["total"])
	assert.Len(t, m["entries"], 1)

	del := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"delete","args":{"id":"x"}}`, app.blockID)
	assert.Equal(t, http.StatusUnprocessableEntity, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", del).Code)

	w = e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/disable", fmt.Sprintf(`{"blockId":%d,"names":["rsvps"]}`, app.blockID))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var row models.NoteAppGrant
	require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
	assert.Equal(t, models.NoteAppGrantDisabled, row.State)
	// A disabled grant gives the preview nothing.
	assert.NotEqual(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", call).Code)
}

func TestNoteAppOwner_CallModesAndNeverPublished(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	pub := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"list","args":{}}`, app.blockID)
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", pub)
	assert.Equal(t, http.StatusConflict, w.Code, "never published is refused, never served from the draft")
	assert.Contains(t, w.Body.String(), "not published yet")
	draft := fmt.Sprintf(`{"blockId":%d,"mode":"draft","grant":"rsvps","op":"list","args":{}}`, app.blockID)
	w = e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", draft)
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var n int64
	e.tc.DB.Model(&models.AppEntry{}).Count(&n)
	assert.Zero(t, n, "draft mode touches no database")
}

func TestNoteAppOwner_FrameHeadersAndModes(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, `<p>DRAFTCODE</p>`, false)
	w := e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app/frame?blockId=%d&mode=draft", app.blockID), "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "DRAFTCODE")
	assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	assert.Empty(t, w.Header().Get("X-Frame-Options"))
	assert.Contains(t, w.Header().Get("Content-Security-Policy"), "sandbox")
	w = e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app/frame?blockId=%d&mode=published", app.blockID), "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "DRAFTCODE", "published never falls back to the draft")
	assert.Contains(t, w.Body.String(), "published")
}

func TestNoteAppOwner_RotateShare(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/share/rotate", fmt.Sprintf(`{"noteId":%d}`, app.noteID))
	assert.Equal(t, http.StatusConflict, w.Code, "an unshared note cannot rotate")
	old, err := e.tc.AppCtx.ShareNote(app.noteID)
	require.NoError(t, err)
	w = e.req(ownerNoAuth, http.MethodPost, "/v1/note/share/rotate", fmt.Sprintf(`{"noteId":%d}`, app.noteID))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	m := decodeOwnerJSON(t, w)
	assert.NotEqual(t, old, m["shareToken"])
	assert.Equal(t, "/s/"+m["shareToken"].(string), m["shareUrl"])
	var note models.Note
	require.NoError(t, e.tc.DB.First(&note, app.noteID).Error)
	assert.Equal(t, m["shareToken"], *note.ShareToken)
}

func TestNoteAppOwner_UnshareResetsEnabledGrants(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`)).Code)
	state := func() string {
		var row models.NoteAppGrant
		require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
		return row.State
	}
	require.Equal(t, models.NoteAppGrantEnabled, state())
	require.NoError(t, e.tc.AppCtx.UnshareNote(app.noteID))
	assert.Equal(t, models.NoteAppGrantPending, state())

	// Bulk revoke and the DELETE route reset too.
	_, err := e.tc.AppCtx.ShareNote(app.noteID)
	require.NoError(t, err)
	require.NoError(t, e.tc.DB.Model(&models.NoteAppGrant{}).Where("id = ?", app.grantID).Update("state", models.NoteAppGrantEnabled).Error)
	n, err := e.tc.AppCtx.BulkUnshareNotes([]uint{app.noteID})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, models.NoteAppGrantPending, state())
}

func TestNoteAppOwner_BodyLimitsAreOneByteOver(t *testing.T) {
	e := newOwnerEnv(t, false)
	pad := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		method, path string
		limit        int
	}{
		{http.MethodPost, "/v1/note/app", 4 << 20},
		{http.MethodPut, "/v1/note/app/content", 4 << 20},
		{http.MethodPut, "/v1/note/app/grants", 256 << 10},
		{http.MethodPost, "/v1/note/app/call", 64 << 10},
		{http.MethodPost, "/v1/note/app/grant/enable", 16 << 10},
		{http.MethodPost, "/v1/note/app/grant/disable", 16 << 10},
		{http.MethodPost, "/v1/note/app/pause", 16 << 10},
		{http.MethodPost, "/v1/note/app/resume", 16 << 10},
		{http.MethodPost, "/v1/note/app/check", 16 << 10},
		{http.MethodPost, "/v1/note/share/rotate", 16 << 10},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			over := `{"x":"` + pad(c.limit) + `"}`
			require.Greater(t, len(over), c.limit)
			w := e.req(ownerNoAuth, c.method, c.path, over)
			assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, "one byte over the limit")
			under := `{"x":"` + pad(c.limit-20) + `"}`
			w = e.req(ownerNoAuth, c.method, c.path, under)
			assert.NotEqual(t, http.StatusRequestEntityTooLarge, w.Code, "under the limit reaches the handler")
		})
	}
}

func TestNoteAppOwner_ProblemTextsForInertGrants(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`)).Code)
	problem := func() any {
		m := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))
		return m["grants"].([]any)[0].(map[string]any)["problem"]
	}
	assert.Nil(t, problem())
	require.NoError(t, e.tc.DB.Delete(&models.Group{}, app.group).Error)
	assert.Contains(t, problem(), "group")
	// Stale approval: the published hash moves on.
	require.NoError(t, e.tc.DB.Model(&models.NoteAppPublished{}).Where("block_id = ?", app.blockID).Update("content_hash", strings.Repeat("b", 64)).Error)
	assert.Contains(t, problem(), "older code")
}

func TestNoteAppOwner_StoredGrantsRoundTripThroughTheValidator(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	m := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))
	g := m["grants"].([]any)[0].(map[string]any)
	raw, _ := json.Marshal([]map[string]any{{"name": g["name"], "kind": g["kind"], "label": g["label"], "config": g["config"]}})
	_, errs := application_context.ValidateAppGrants(e.tc.AppCtx.NoteAppGrantEnv(), application_context.AppGrantValidation{NoteID: app.noteID, BlockID: app.blockID}, raw)
	assert.Empty(t, errs, "a GET's grants can be PUT back unchanged")
}

func TestNoteAppOwner_TenAppBlocksPerNote(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	for i := 1; i < 10; i++ {
		w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app", fmt.Sprintf(`{"noteId":%d,"title":"A%d","html":"<p>x</p>"}`, app.noteID, i))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	}
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app", fmt.Sprintf(`{"noteId":%d,"title":"A11","html":"<p>x</p>"}`, app.noteID))
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
}

// The generic block route (which the block picker uses) counts toward the same
// cap as create_app, in both directions.
func TestNoteAppOwner_TenAppBlocksPerNoteViaTheGenericBlockRoute(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	generic := func(i int) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"noteId":%d,"type":"app","content":{"title":"G%d","html":"<p>x</p>"}}`, app.noteID, i)
		return e.req(ownerNoAuth, http.MethodPost, "/v1/note/block", body)
	}
	for i := 1; i < 10; i++ {
		w := generic(i)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	}
	w := generic(11)
	assert.GreaterOrEqual(t, w.Code, 400, w.Body.String())
	assert.Contains(t, w.Body.String(), "at most 10 app blocks")
	w = e.req(ownerNoAuth, http.MethodPost, "/v1/note/app", fmt.Sprintf(`{"noteId":%d,"title":"A11","html":"<p>x</p>"}`, app.noteID))
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
	var n int64
	require.NoError(t, e.tc.DB.Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", app.noteID, "app").Count(&n).Error)
	assert.EqualValues(t, 10, n)
}

func TestNoteAppOwner_ActivityLogRecordsOwnerActions(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)
	var logs []models.LogEntry
	e.tc.DB.Where("entity_type = ?", "note").Find(&logs)
	var msgs []string
	for _, l := range logs {
		msgs = append(msgs, l.Message)
	}
	assert.Contains(t, strings.Join(msgs, "|"), "Created a note app")
	assert.Contains(t, strings.Join(msgs, "|"), "Approved a note app")
}

// An approval may name no grants: it publishes the code and enables nothing.
func TestNoteAppOwner_EnableWithNoGrantsPublishesOnly(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	body := fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"grants":[]}`, app.blockID, app.hash)
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, true, decodeOwnerJSON(t, w)["published"])
	var pub models.NoteAppPublished
	require.NoError(t, e.tc.DB.Where("block_id = ?", app.blockID).First(&pub).Error)
	assert.Equal(t, app.hash, pub.ContentHash)
	var row models.NoteAppGrant
	require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
	assert.Equal(t, models.NoteAppGrantPending, row.State, "no grant was named, so none was enabled")

	t.Run("a stale hash still refuses an empty list", func(t *testing.T) {
		w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable",
			fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"grants":[]}`, app.blockID, strings.Repeat("0", 64)))
		assert.Equal(t, http.StatusConflict, w.Code)
	})
}

// Writes made through the owner's published preview are logged as previews, and
// the entry is marked so the entries dialog can find it.
func TestNoteAppOwner_PreviewWritesAreLoggedAndMarkedAsPreview(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)
	call := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"create","args":{"fields":{"name":"Ann"}}}`, app.blockID)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", call).Code)

	var row models.AppEntry
	require.NoError(t, e.tc.DB.Where("grant_id = ?", app.grantID).First(&row).Error)
	assert.Equal(t, models.AppEntrySourcePreview, row.Source)

	var logs []models.LogEntry
	require.NoError(t, e.tc.DB.Where("message = ?", "Created entry through a note app").Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Contains(t, string(logs[0].Details), `"via":"note-app-preview"`)
	assert.NotContains(t, string(logs[0].Details), `"via":"note-app"`)
}

// The entries view carries what the dialog needs: the group, the declared fields
// with their private flags, which entries are tests, and the ids for a cleanup.
func TestNoteAppOwner_EntriesViewForTheDialog(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	body := fmt.Sprintf(`[{"name":"rsvps","kind":"collection","label":"RSVPs","config":{"groupId":%d,"titleField":"name","permissions":["list","create"],`+
		`"listScope":"own","editScope":"own","maxEntries":100,"fields":[{"name":"name","type":"string","required":true,"maxLength":80},`+
		`{"name":"email","type":"string","maxLength":200,"private":true},{"name":"going","type":"enum","options":["yes","no"],"searchable":true}]}}]`, app.group)
	w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants", fmt.Sprintf(`{"blockId":%d,"grants":%s,"expectedVersions":{}}`, app.blockID, body))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	g := decodeOwnerJSON(t, w)["grants"].([]any)[0].(map[string]any)
	app.grantID, app.grantVersion = uint(g["id"].(float64)), uint(g["version"].(float64))
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)

	// One test entry made through the preview, one visitor entry, one unrelated note in the group.
	call := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"create","args":{"fields":{"name":"Test Ann","email":"ann@example.com","going":"yes"}}}`, app.blockID)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", call).Code)
	vn := &models.Note{Name: "Visitor Bob", OwnerId: &app.group, Meta: []byte(`{"name":"Visitor Bob","email":"bob@example.com","going":"no"}`)}
	require.NoError(t, e.tc.DB.Create(vn).Error)
	require.NoError(t, e.tc.DB.Create(&models.AppEntry{GrantID: app.grantID, NoteID: &vn.ID, PublicID: "visitorentry000000000000a", Source: models.AppEntrySourceVisitor}).Error)

	url := func(extra string) string {
		return fmt.Sprintf("/v1/note/app/entries?blockId=%d&grant=rsvps%s", app.blockID, extra)
	}
	m := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, url(""), ""))
	assert.EqualValues(t, 2, m["total"])
	assert.EqualValues(t, 1, m["previewCount"])
	assert.EqualValues(t, app.group, m["groupId"])
	assert.Equal(t, "Party", m["groupName"])
	assert.Equal(t, "name", m["titleField"])
	assert.Equal(t, false, m["groupHasOtherNotes"], "the group holds only entries")
	fields := m["fields"].([]any)
	require.Len(t, fields, 3)
	email := fields[1].(map[string]any)
	assert.Equal(t, "email", email["name"])
	assert.Equal(t, true, email["private"])
	assert.Equal(t, true, fields[2].(map[string]any)["searchable"])
	var sawPrivate bool
	for _, raw := range m["entries"].([]any) {
		ent := raw.(map[string]any)
		if ent["source"] == "preview" {
			assert.Equal(t, "ann@example.com", ent["fields"].(map[string]any)["email"], "the owner sees private values")
			sawPrivate = true
		}
	}
	assert.True(t, sawPrivate)

	t.Run("source filter", func(t *testing.T) {
		m := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, url("&source=preview"), ""))
		assert.EqualValues(t, 1, m["total"])
		require.Len(t, m["entries"], 1)
		assert.Equal(t, "preview", m["entries"].([]any)[0].(map[string]any)["source"])
		assert.Equal(t, http.StatusBadRequest, e.req(ownerNoAuth, http.MethodGet, url("&source=nope"), "").Code)
	})
	t.Run("ids only", func(t *testing.T) {
		m := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, url("&source=preview&idsOnly=true"), ""))
		ids := m["noteIds"].([]any)
		require.Len(t, ids, 1)
		var ent models.AppEntry
		require.NoError(t, e.tc.DB.Where("source = ?", "preview").First(&ent).Error)
		assert.EqualValues(t, *ent.NoteID, ids[0])
		assert.Nil(t, m["entries"], "no rows come with an ids-only read")
		all := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, url("&idsOnly=true"), ""))
		assert.Len(t, all["noteIds"], 2)
	})
	t.Run("a note in the group that is not an entry is flagged", func(t *testing.T) {
		require.NoError(t, e.tc.DB.Create(&models.Note{Name: "Plain", OwnerId: &app.group}).Error)
		m := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, url(""), ""))
		assert.Equal(t, true, m["groupHasOtherNotes"])
	})
}

// Removing a collection grant whose entries hold private fields is refused until
// the caller says the private keys may go, and the saved entry notes lose them.
func TestNoteAppOwner_RemovingAGrantWithPrivateEntriesNeedsTheFlag(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	body := fmt.Sprintf(`[{"name":"rsvps","kind":"collection","label":"RSVPs","config":{"groupId":%d,"titleField":"name","permissions":["list","create"],`+
		`"listScope":"own","editScope":"own","maxEntries":100,"fields":[{"name":"name","type":"string","required":true,"maxLength":80},`+
		`{"name":"email","type":"string","maxLength":200,"private":true}]}}]`, app.group)
	w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants", fmt.Sprintf(`{"blockId":%d,"grants":%s,"expectedVersions":{}}`, app.blockID, body))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	g := decodeOwnerJSON(t, w)["grants"].([]any)[0].(map[string]any)
	app.grantID, app.grantVersion = uint(g["id"].(float64)), uint(g["version"].(float64))
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)
	call := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"create","args":{"fields":{"name":"Ann","email":"ann@example.com"}}}`, app.blockID)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", call).Code)

	remove := func(extra string) *httptest.ResponseRecorder {
		return e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants",
			fmt.Sprintf(`{"blockId":%d,"grants":[],"expectedVersions":{"rsvps":%d}%s}`, app.blockID, app.grantVersion, extra))
	}
	w = remove("")
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Equal(t, "private_entries", decodeOwnerJSON(t, w)["error"])
	assert.Contains(t, w.Body.String(), "email")
	var n int64
	e.tc.DB.Model(&models.AppEntry{}).Count(&n)
	assert.EqualValues(t, 1, n, "the refused removal changed nothing")

	// Stripping the private keys is not enough: the removal also drops the
	// entries' link to the app, which is its own flag.
	w = remove(`,"stripPrivateFields":true`)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Equal(t, "grant_has_entries", decodeOwnerJSON(t, w)["error"])
	require.Equal(t, http.StatusOK, remove(`,"stripPrivateFields":true,"dropEntries":true`).Code)
	var note models.Note
	require.NoError(t, e.tc.DB.Where("owner_id = ?", app.group).First(&note).Error)
	assert.NotContains(t, string(note.Meta), "ann@example.com")
	assert.Contains(t, string(note.Meta), "Ann")
}
