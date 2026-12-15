package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gorilla/mux"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/server"
)

// The share server's note-app routes and app-only share page
// (docs/plans/2026-12-14-note-apps.md, "Visitor surface"). Enabled grants are put
// in place through the store helpers; the owner routes that do it for real come
// in a later milestone.

type shareApp struct {
	t       *testing.T
	tc      *TestContext
	h       http.Handler
	note    *models.Note
	block   models.NoteBlock
	token   string
	grantID map[string]uint
}

func appContentJSON(title, html string) []byte {
	b, _ := json.Marshal(map[string]string{"title": title, "html": html})
	return b
}

func rsvpGrant(group uint, max int) application_context.AppGrant {
	five := 80
	return application_context.AppGrant{Name: "rsvps", Kind: application_context.AppKindCollection, Label: "RSVPs",
		Collection: &application_context.AppCollectionConfig{
			GroupID: group, TitleField: "name",
			Permissions: []string{application_context.AppPermList, application_context.AppPermCreate},
			ListScope:   application_context.AppScopeOwn, EditScope: application_context.AppScopeOwn, MaxEntries: max,
			Fields: []application_context.AppField{
				{Name: "name", Type: application_context.AppFieldString, Required: true, MaxLength: &five},
				{Name: "email", Type: application_context.AppFieldString, Private: true, MaxLength: &five},
			},
		}}
}

// newShareApp shares a note holding one app block. published puts the code in
// place; grants are stored enabled and approved for it.
func newShareApp(t *testing.T, tc *TestContext, title, html string, published bool, grants ...application_context.AppGrant) *shareApp {
	t.Helper()
	note := tc.CreateDummyNote("App note " + title)
	return addShareApp(t, tc, note, title, html, published, grants...)
}

func addShareApp(t *testing.T, tc *TestContext, note *models.Note, title, html string, published bool, grants ...application_context.AppGrant) *shareApp {
	t.Helper()
	a := &shareApp{t: t, tc: tc, note: note, h: server.NewShareServer(tc.AppCtx).Handler(), grantID: map[string]uint{}}
	content := appContentJSON(title, html)
	a.block = models.NoteBlock{NoteID: note.ID, Type: "app", Position: "m" + strconv.Itoa(int(note.ID)) + title, Content: content}
	require.NoError(t, tc.DB.Create(&a.block).Error)
	var err error
	a.token, err = tc.AppCtx.ShareNote(note.ID)
	require.NoError(t, err)
	if published {
		a.publish(content)
	}
	if len(grants) > 0 {
		a.setGrants(grants...)
	}
	return a
}

func (a *shareApp) publish(content []byte) string {
	hash, err := block_types.AppContentHashFromJSON(content)
	require.NoError(a.t, err)
	require.NoError(a.t, application_context.UpsertNoteAppPublished(a.tc.DB, a.block.ID, hash, content, nil))
	return hash
}

func (a *shareApp) setGrants(grants ...application_context.AppGrant) {
	t := a.t
	require.NoError(t, application_context.ReplaceNoteAppGrants(a.tc.DB, a.block.ID, grants))
	var pub models.NoteAppPublished
	require.NoError(t, a.tc.DB.Where("block_id = ?", a.block.ID).First(&pub).Error)
	require.NoError(t, a.tc.DB.Model(&models.NoteAppGrant{}).Where("block_id = ?", a.block.ID).
		Updates(map[string]any{"state": models.NoteAppGrantEnabled, "approved_content_hash": pub.ContentHash}).Error)
}

func (a *shareApp) path(suffix string) string {
	return fmt.Sprintf("/s/%s/app/%d/%s", a.token, a.block.ID, suffix)
}

func (a *shareApp) do(req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, req)
	return w
}

func (a *shareApp) get(path string) *httptest.ResponseRecorder {
	return a.do(httptest.NewRequest(http.MethodGet, path, nil))
}

func (a *shareApp) post(path, contentType, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return a.do(req)
}

func (a *shareApp) call(grant, op, args string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"grant":%q,"op":%q,"args":%s}`, grant, op, args)
	return a.post(a.path("call"), "application/json", body, cookies...)
}

func errCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return body.Error.Code
}

// visitorEnvSetup, when set, builds the share-enabled test context (the
// Postgres wrappers set it); nil means SQLite.
var visitorEnvSetup func(t *testing.T, mutate func(*application_context.MahresourcesConfig)) *TestContext

func shareEnabledConfig(c *application_context.MahresourcesConfig) {
	c.SharePort = "18399"
	c.ShareBindAddress = "127.0.0.1"
}

func newShareAppEnv(t *testing.T) *TestContext {
	if visitorEnvSetup != nil {
		tc := visitorEnvSetup(t, shareEnabledConfig)
		tc.AppCtx.MarkShareServerListening()
		return tc
	}
	return setupShareEnabledTestEnv(t)
}

// ---- frame -------------------------------------------------------------------

func TestShareApp_FrameServesPublishedCodeWithTheFrameHeaders(t *testing.T) {
	tc := newShareAppEnv(t)
	a := newShareApp(t, tc, "Poll", `<p id="x">hello frame</p>`, true)

	w := a.get(a.path("frame"))
	require.Equal(t, http.StatusOK, w.Code)
	h := w.Header()
	assert.Equal(t, "sandbox allow-scripts allow-forms; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'", h.Get("Content-Security-Policy"))
	assert.Empty(t, h.Get("X-Frame-Options"), "the share page must be able to embed it")
	assert.Equal(t, "no-cache", h.Get("Cache-Control"))
	assert.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", h.Get("Referrer-Policy"))
	assert.NotEmpty(t, h.Get("ETag"))
	body := w.Body.String()
	assert.Contains(t, body, `<main id="app" aria-label="Poll"><p id="x">hello frame</p></main>`)
	assert.Contains(t, body, `<html lang="en">`)
	assert.Contains(t, body, "window.mah")

	// A revalidation with the tag is a 304 with the same headers and no body.
	req := httptest.NewRequest(http.MethodGet, a.path("frame"), nil)
	req.Header.Set("If-None-Match", h.Get("ETag"))
	w2 := a.do(req)
	assert.Equal(t, http.StatusNotModified, w2.Code)
	assert.Empty(t, w2.Body.String())
	assert.Equal(t, "no-cache", w2.Header().Get("Cache-Control"))
}

func TestShareApp_FrameServesPublishedNotDraftAndFixedPageUntilPublished(t *testing.T) {
	tc := newShareAppEnv(t)
	a := newShareApp(t, tc, "Draftable", `<p>published-code</p>`, true)
	// The owner edits the draft; visitors keep the published code.
	require.NoError(t, tc.DB.Model(&models.NoteBlock{}).Where("id = ?", a.block.ID).
		Update("content", appContentJSON("Draftable", `<p>DRAFT-CODE</p>`)).Error)
	body := a.get(a.path("frame")).Body.String()
	assert.Contains(t, body, "published-code")
	assert.NotContains(t, body, "DRAFT-CODE")

	// Never published: a fixed page with no script and none of the draft.
	b := newShareApp(t, tc, "Fresh", `<p>UNPUBLISHED-CODE</p>`, false)
	w := b.get(b.path("frame"))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "This app hasn&#39;t been published yet.")
	assert.NotContains(t, w.Body.String(), "UNPUBLISHED-CODE")
	assert.NotContains(t, w.Body.String(), "<script")
	assert.Contains(t, w.Header().Get("Content-Security-Policy"), "frame-ancestors 'self'")
}

func TestShareApp_DeadTokensAndWrongBlocksGet404OnEveryRoute(t *testing.T) {
	tc := newShareAppEnv(t)
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true, rsvpGrant(tc.CreateDummyGroup("g").ID, 5))
	other := newShareApp(t, tc, "Other", `<p>y</p>`, true)
	plain := tc.CreateDummyNote("plain")
	plainBlock := models.NoteBlock{NoteID: plain.ID, Type: "text", Position: "a", Content: []byte(`{"text":"t"}`)}
	require.NoError(t, tc.DB.Create(&plainBlock).Error)
	plainToken, err := tc.AppCtx.ShareNote(plain.ID)
	require.NoError(t, err)

	type target struct{ name, prefix string }
	targets := []target{
		{"garbage token", fmt.Sprintf("/s/garbage/app/%d/", a.block.ID)},
		{"another note's block", fmt.Sprintf("/s/%s/app/%d/", a.token, other.block.ID)},
		{"a non-app block", fmt.Sprintf("/s/%s/app/%d/", plainToken, plainBlock.ID)},
		{"unknown block", fmt.Sprintf("/s/%s/app/999999/", a.token)},
		{"non-numeric block", fmt.Sprintf("/s/%s/app/abc/", a.token)},
	}
	for _, tg := range targets {
		for _, route := range []struct{ method, suffix string }{{"GET", "frame"}, {"POST", "call"}, {"POST", "health"}} {
			req := httptest.NewRequest(route.method, tg.prefix+route.suffix, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			w := a.do(req)
			assert.Equal(t, http.StatusNotFound, w.Code, "%s %s%s", route.method, tg.name, route.suffix)
			assert.Equal(t, "not_found", errCode(t, w))
		}
	}

	// Revoked and rotated tokens die at once on all three routes.
	old := a.token
	require.NoError(t, tc.AppCtx.UnshareNote(a.note.ID))
	for _, route := range []struct{ method, suffix string }{{"GET", "frame"}, {"POST", "call"}, {"POST", "health"}} {
		req := httptest.NewRequest(route.method, fmt.Sprintf("/s/%s/app/%d/%s", old, a.block.ID, route.suffix), strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		assert.Equal(t, http.StatusNotFound, a.do(req).Code, "unshared %s", route.suffix)
	}
}

func TestShareApp_FrameLoadsAreRateLimited(t *testing.T) {
	tc := newShareAppEnv(t)
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true)
	var last *httptest.ResponseRecorder
	for i := 0; i < 130; i++ {
		last = a.get(a.path("frame"))
		if last.Code == http.StatusTooManyRequests {
			break
		}
	}
	require.Equal(t, http.StatusTooManyRequests, last.Code, "a frame load costs one call of the 120 a minute")
	assert.NotEmpty(t, last.Header().Get("Retry-After"))
	assert.Contains(t, last.Body.String(), "Too many requests from your connection. Try again in")
	assert.Contains(t, last.Header().Get("Content-Security-Policy"), "frame-ancestors 'self'")
	assert.Empty(t, last.Header().Get("X-Frame-Options"))

	// A different token has its own budget, and garbage tokens never reach the limiter.
	b := newShareApp(t, tc, "Other", `<p>y</p>`, true)
	assert.Equal(t, http.StatusOK, b.get(b.path("frame")).Code)
}

func TestShareApp_TwoAppsWithOneTitleGetDistinctLabels(t *testing.T) {
	tc := newShareAppEnv(t)
	note := tc.CreateDummyNote("Two apps")
	a1 := addShareApp(t, tc, note, "Poll", `<p>one</p>`, true)
	a2 := addShareApp(t, tc, note, "Poll", `<p>two</p>`, true)
	assert.Contains(t, a1.get(a1.path("frame")).Body.String(), `aria-label="Poll"`)
	f2 := a2.get(a2.path("frame"))
	assert.Contains(t, f2.Body.String(), `aria-label="Poll (2)"`)
	assert.NotEqual(t, a1.get(a1.path("frame")).Header().Get("ETag"), f2.Header().Get("ETag"))

	page := a1.get("/s/" + a1.token).Body.String()
	assert.Contains(t, page, `<section class="note-app" aria-label="Poll"`)
	assert.Contains(t, page, `<section class="note-app" aria-label="Poll (2)"`)
	assert.Contains(t, page, `title="Poll (2)"`)
	assert.Contains(t, page, `aria-label="Messages from Poll (2)"`)
}

// ---- call --------------------------------------------------------------------

func TestShareApp_CallIsJSONOnlyAndCapped(t *testing.T) {
	tc := newShareAppEnv(t)
	g := tc.CreateDummyGroup("entries")
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true, rsvpGrant(g.ID, 5))

	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data", ""} {
		w := a.post(a.path("call"), ct, `{"grant":"rsvps","op":"info"}`)
		assert.Equal(t, http.StatusUnsupportedMediaType, w.Code, ct)
	}
	form := url.Values{"grant": {"rsvps"}, "op": {"list"}}.Encode()
	assert.Equal(t, http.StatusUnsupportedMediaType, a.post(a.path("call"), "application/x-www-form-urlencoded", form).Code)

	// JSON with a charset parameter is fine.
	assert.Equal(t, http.StatusOK, a.post(a.path("call"), "application/json; charset=utf-8", `{"grant":"","op":"info"}`).Code)

	// Exactly 64 KiB passes the cap (and then fails as invalid args), one byte over is too large.
	pad := func(n int) string {
		return `{"grant":"rsvps","op":"list","args":{"page":1},"x":"` + strings.Repeat("a", n) + `"}`
	}
	over := a.post(a.path("call"), "application/json", pad(64<<10))
	assert.Equal(t, http.StatusRequestEntityTooLarge, over.Code)
	assert.Equal(t, "too_large", errCode(t, over))
	under := a.post(a.path("call"), "application/json", pad(100))
	assert.Equal(t, http.StatusUnprocessableEntity, under.Code, "an unknown envelope key is refused, not folded")
	assert.Equal(t, "invalid", errCode(t, under))

	// Exact keys: a folded key is unknown.
	for _, body := range []string{`{"Grant":"rsvps","op":"list"}`, `{"grant":"rsvps","OP":"list"}`, `{"grant":"rsvps","op":"list","op":"list"}`, `{"grant":"rsvps"}`, `[1]`, `not json`} {
		w := a.post(a.path("call"), "application/json", body)
		assert.Equal(t, http.StatusUnprocessableEntity, w.Code, body)
	}
}

func TestShareApp_CallSetsTheVisitorCookieOnTheFirstCreateAndOwnsIt(t *testing.T) {
	tc := newShareAppEnv(t)
	g := tc.CreateDummyGroup("entries")
	grant := rsvpGrant(g.ID, 5)
	grant.Collection.Permissions = []string{application_context.AppPermList, application_context.AppPermCreate, application_context.AppPermUpdate}
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true, grant)

	w := a.call("rsvps", "create", `{"fields":{"name":"Ada","email":"ada@example.com"}}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var created struct {
		Entry struct {
			ID     string         `json:"id"`
			Fields map[string]any `json:"fields"`
		} `json:"entry"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	assert.NotContains(t, created.Entry.Fields, "email", "a private field never comes back")

	cookies := w.Result().Cookies()
	require.Len(t, cookies, 1)
	c := cookies[0]
	assert.Equal(t, application_context.NoteAppVisitorCookieName, c.Name)
	assert.True(t, application_context.ValidNoteAppVisitorValue(c.Value))
	assert.True(t, c.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite)
	assert.Equal(t, "/s/"+a.token+"/", c.Path)
	assert.Equal(t, 31536000, c.MaxAge)
	assert.False(t, c.Secure, "plain http and an http share URL")

	// The same response's cookie already owns the entry: update works with it...
	upd := a.call("rsvps", "update", fmt.Sprintf(`{"id":%q,"fields":{"name":"Ada L"}}`, created.Entry.ID), c)
	assert.Equal(t, http.StatusOK, upd.Code, upd.Body.String())
	assert.Empty(t, upd.Result().Cookies(), "a known visitor gets no new cookie")
	// ...and with nobody else's.
	other := a.call("rsvps", "update", fmt.Sprintf(`{"id":%q,"fields":{"name":"Eve"}}`, created.Entry.ID))
	assert.Equal(t, http.StatusNotFound, other.Code)

	// A malformed cookie value is ignored and replaced.
	bad := a.call("rsvps", "list", `{}`, &http.Cookie{Name: application_context.NoteAppVisitorCookieName, Value: "short"})
	require.Len(t, bad.Result().Cookies(), 1)
	assert.True(t, application_context.ValidNoteAppVisitorValue(bad.Result().Cookies()[0].Value))

	// info says whether the cookie was known before the request.
	info := a.call("", "info", `{}`, c)
	assert.Contains(t, info.Body.String(), `"visitorKnown":true`)
	assert.Contains(t, a.call("", "info", `{}`).Body.String(), `"visitorKnown":false`)
}

func TestShareApp_CallRefusalsAreJSONWithTheRightStatus(t *testing.T) {
	tc := newShareAppEnv(t)
	g := tc.CreateDummyGroup("entries")
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true, rsvpGrant(g.ID, 5))

	cases := []struct {
		name, grant, op, args string
		status                int
		code                  string
	}{
		{"unknown grant", "nope", "list", `{}`, 403, "forbidden"},
		{"permission not granted", "rsvps", "delete", `{"id":"x"}`, 403, "forbidden"},
		{"unknown op", "rsvps", "drop", `{}`, 422, "invalid"},
		{"undeclared field", "rsvps", "create", `{"fields":{"name":"A","admin":true}}`, 422, "invalid"},
	}
	for _, c := range cases {
		w := a.call(c.grant, c.op, c.args)
		assert.Equal(t, c.status, w.Code, c.name+": "+w.Body.String())
		assert.Equal(t, c.code, errCode(t, w), c.name)
		assert.NotContains(t, w.Body.String(), "reason", c.name)
	}
	// Pausing refuses every data call; the frame still loads.
	require.NoError(t, application_context.SetNoteAppPaused(tc.DB, a.block.ID, true, nil))
	assert.Equal(t, http.StatusForbidden, a.call("rsvps", "list", `{}`).Code)
	assert.Equal(t, http.StatusOK, a.get(a.path("frame")).Code)
	page := a.get("/s/" + a.token).Body.String()
	assert.Contains(t, page, "Paused:")
	assert.Contains(t, page, `data-app-state="paused"`)
}

// ---- health ------------------------------------------------------------------

func TestShareApp_HealthStoresOnlyFixedCodes(t *testing.T) {
	tc := newShareAppEnv(t)
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true)

	ok := a.post(a.path("health"), "application/json", `{"scriptErrors":[{"class":"TypeError","line":12,"col":3},{"class":"SECRET text","line":1,"col":1}],"a11y":[{"rule":"label","count":2},{"rule":"made-up","count":1}],"refused":{"rate_limited":4,"free text here":1}}`)
	require.Equal(t, http.StatusNoContent, ok.Code, ok.Body.String())
	assert.Empty(t, ok.Body.String(), "never echoes anything")

	var row models.NoteAppHealth
	require.NoError(t, tc.DB.Where("block_id = ?", a.block.ID).First(&row).Error)
	stored := string(row.Counters) + string(row.RecentErrors)
	assert.NotContains(t, stored, "SECRET")
	assert.NotContains(t, stored, "free text")
	assert.NotContains(t, stored, "made-up")
	var c struct {
		ScriptErrors map[string]int `json:"scriptErrors"`
		A11y         map[string]int `json:"a11y"`
		Refused      map[string]int `json:"refused"`
	}
	require.NoError(t, json.Unmarshal(row.Counters, &c))
	assert.Equal(t, 1, c.ScriptErrors["TypeError"])
	assert.Equal(t, 1, c.ScriptErrors["other"])
	assert.Equal(t, 2, c.A11y["label"])
	assert.Equal(t, 1, c.A11y["other"])
	assert.Equal(t, 4, c.Refused["rate_limited"])
	assert.Equal(t, 1, c.Refused["other"])
	var firstRecent []map[string]any
	require.NoError(t, json.Unmarshal(row.RecentErrors, &firstRecent))
	require.NotEmpty(t, firstRecent)
	assert.EqualValues(t, 12, firstRecent[0]["line"], "Postgres jsonb reformats the text, so compare the value")

	// A second report adds to the counters and does not repeat a recent tuple.
	a.post(a.path("health"), "application/json", `{"scriptErrors":[{"class":"TypeError","line":12,"col":3}]}`)
	require.NoError(t, tc.DB.Where("block_id = ?", a.block.ID).First(&row).Error)
	require.NoError(t, json.Unmarshal(row.Counters, &c))
	assert.Equal(t, 2, c.ScriptErrors["TypeError"])
	var recent []map[string]any
	require.NoError(t, json.Unmarshal(row.RecentErrors, &recent))
	assert.Len(t, recent, 2)
}

func TestShareApp_HealthRefusals(t *testing.T) {
	tc := newShareAppEnv(t)
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true)

	assert.Equal(t, http.StatusUnsupportedMediaType, a.post(a.path("health"), "text/plain", `{}`).Code)
	big := `{"refused":{"forbidden":1},"pad":"` + strings.Repeat("a", 4<<10) + `"}`
	assert.Equal(t, http.StatusRequestEntityTooLarge, a.post(a.path("health"), "application/json", big).Code)
	for _, body := range []string{`{"scriptErrors":[{"class":"TypeError","line":1.5,"col":1}]}`, `{"unknown":1}`,
		`{"scriptErrors":[{"class":"TypeError","line":1,"col":1,"msg":"x"}]}`, `{"refused":{"forbidden":-1}}`} {
		assert.Equal(t, http.StatusUnprocessableEntity, a.post(a.path("health"), "application/json", body).Code, body)
	}

	// A paused app, and one never published, answer 204 and store nothing.
	require.NoError(t, application_context.SetNoteAppPaused(tc.DB, a.block.ID, true, nil))
	assert.Equal(t, http.StatusNoContent, a.post(a.path("health"), "application/json", `{"refused":{"forbidden":1}}`).Code)
	b := newShareApp(t, tc, "Fresh", `<p>x</p>`, false)
	assert.Equal(t, http.StatusNoContent, b.post(b.path("health"), "application/json", `{"refused":{"forbidden":1}}`).Code)
	var n int64
	tc.DB.Model(&models.NoteAppHealth{}).Count(&n)
	assert.Zero(t, n)

	// Its own budget: 30 a minute per token.
	c := newShareApp(t, tc, "Budget", `<p>x</p>`, true)
	var last int
	for i := 0; i < 35; i++ {
		last = c.post(c.path("health"), "application/json", `{"refused":{"forbidden":1}}`).Code
		if last == http.StatusTooManyRequests {
			break
		}
	}
	assert.Equal(t, http.StatusTooManyRequests, last)
}

// ---- app-only share page -------------------------------------------------------

type appOnlyFixture struct {
	*shareApp
	resource *models.Resource
	blocks   map[string]models.NoteBlock
}

const (
	secretDescription = "SECRET-DESCRIPTION-TEXT"
	secretTextBlock   = "SECRET-TEXT-BLOCK <script>window.__pwned=1</script>"
)

// newAppOnlyFixture is a shared note with an approved app plus a block of every
// kind a visitor could be shown, a description with a shortcode and an attached
// HTML file.
func newAppOnlyFixture(t *testing.T, tc *TestContext, withApp bool) *appOnlyFixture {
	t.Helper()
	note := tc.CreateDummyNote("App only note")
	require.NoError(t, tc.DB.Model(note).Update("description", secretDescription+` [mrql query="type = note"]`).Error)
	f := &appOnlyFixture{blocks: map[string]models.NoteBlock{}}
	// The file exists, so a route that forgot the guard would serve it.
	require.NoError(t, afero.WriteFile(tc.Fs, "/x/page.html", []byte("<script>alert(1)</script>"), 0o644))
	res := &models.Resource{Name: "page.html", Hash: "htmlhash0001", Location: "/x/page.html", ContentType: "text/html"}
	require.NoError(t, tc.DB.Create(res).Error)
	require.NoError(t, tc.DB.Model(note).Association("Resources").Append(res))
	f.resource = res

	pos := 0
	add := func(typ, content string) {
		pos++
		b := models.NoteBlock{NoteID: note.ID, Type: typ, Position: fmt.Sprintf("a%02d", pos), Content: []byte(content), State: []byte("{}")}
		require.NoError(t, tc.DB.Create(&b).Error)
		f.blocks[typ] = b
	}
	add("text", fmt.Sprintf(`{"text":%q}`, secretTextBlock))
	add("heading", `{"text":"SECRET-HEADING","level":2}`)
	add("gallery", fmt.Sprintf(`{"resourceIds":[%d]}`, res.ID))
	add("table", `{"columns":[{"id":"c","label":"SECRET-COLUMN"}],"rows":[{"c":"SECRET-CELL"}]}`)
	add("todos", `{"items":[{"id":"t","label":"SECRET-TODO"}]}`)
	add("divider", `{}`)
	add("references", `{"groupIds":[]}`)
	add("calendar", `{"calendars":[]}`)

	if withApp {
		f.shareApp = addShareApp(t, tc, note, "Poll", `<p>x</p>`, true)
	} else {
		f.shareApp = &shareApp{t: t, tc: tc, note: note, h: server.NewShareServer(tc.AppCtx).Handler()}
		var err error
		f.token, err = tc.AppCtx.ShareNote(note.ID)
		require.NoError(t, err)
	}
	return f
}

var secrets = []string{secretDescription, "SECRET-TEXT-BLOCK", "window.__pwned", "SECRET-HEADING", "SECRET-COLUMN",
	"SECRET-CELL", "SECRET-TODO", "page.html", "htmlhash0001", "mrql"}

func TestShareApp_AppNoteShowsOnlyItsApps(t *testing.T) {
	tc := newShareAppEnv(t)
	f := newAppOnlyFixture(t, tc, true)
	w := f.get("/s/" + f.token)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "App only note")
	assert.Contains(t, body, `<iframe class="note-app-frame" title="Poll" sandbox="allow-scripts allow-forms" data-src="/s/`+f.token+`/app/`)
	for _, s := range secrets {
		assert.NotContains(t, body, s)
	}
	assert.NotContains(t, body, "<x>", "no app code on the host page")
	assert.NotContains(t, body, "<p>x</p>")
	assert.Contains(t, body, `<main id="content" tabindex="-1"`)
	assert.Contains(t, body, `href="#content"`)

	// The attached HTML file is not served.
	assert.Equal(t, http.StatusNotFound, f.get("/s/"+f.token+"/resource/htmlhash0001").Code)

	// The same note without its app renders as it does today.
	g := newAppOnlyFixture(t, tc, false)
	plain := g.get("/s/" + g.token).Body.String()
	assert.Contains(t, plain, "SECRET-TEXT-BLOCK")
	assert.Contains(t, plain, "SECRET-HEADING")
	assert.Contains(t, plain, "SECRET-CELL")
	assert.Contains(t, plain, "SECRET-TODO")
	assert.NotContains(t, plain, "note-app")
}

// A note with an app shares nothing but the app on every legacy route: a route
// added later that forgets the guard fails here.
func TestShareApp_EveryLegacyTokenRoute404sForAnAppNote(t *testing.T) {
	tc := newShareAppEnv(t)
	f := newAppOnlyFixture(t, tc, true)
	router := server.NewShareServer(tc.AppCtx).Router()

	checked := 0
	require.NoError(t, router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		path, err := route.GetPathTemplate()
		if err != nil || !strings.HasPrefix(path, "/s/{token}/") || strings.HasPrefix(path, "/s/{token}/app/") {
			return nil
		}
		methods, _ := route.GetMethods()
		require.NotEmpty(t, methods, path)
		for _, blockType := range []string{"text", "gallery", "table", "todos", "calendar", "references", "heading", "divider"} {
			concrete := strings.NewReplacer(
				"{token}", f.token,
				"{blockId}", strconv.Itoa(int(f.blocks[blockType].ID)),
				"{hash}", "htmlhash0001",
			).Replace(path)
			for _, m := range methods {
				req := httptest.NewRequest(m, concrete+"?start=2026-01-01&end=2026-01-31", strings.NewReader(`{"done":["t"]}`))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				f.h.ServeHTTP(w, req)
				assert.Equal(t, http.StatusNotFound, w.Code, "%s %s", m, concrete)
				checked++
			}
		}
		return nil
	}))
	assert.GreaterOrEqual(t, checked, 3*8, "the walk must have found the legacy routes (state, calendar events, resource)")
}

// ---- exposure --------------------------------------------------------------------

var shareItemMark = regexp.MustCompile(`data-share-item="([^"]+)"`)

func pageMarks(body string) []string {
	var out []string
	for _, m := range shareItemMark.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	sort.Strings(out)
	return out
}

func sortedMarks(e application_context.NoteExposure) []string {
	m := e.Marks()
	sort.Strings(m)
	return m
}

// The share template marks everything it renders, and the set equals what
// SharedNoteExposure decided.
func TestShareApp_PageMarksEqualSharedNoteExposure(t *testing.T) {
	tc := newShareAppEnv(t)
	for _, withApp := range []bool{false, true} {
		f := newAppOnlyFixture(t, tc, withApp)
		note, err := tc.AppCtx.GetNoteByShareToken(f.token)
		require.NoError(t, err)
		exposure := application_context.SharedNoteExposure(note)
		assert.Equal(t, withApp, exposure.AppOnly)
		body := f.get("/s/" + f.token).Body.String()
		assert.Equal(t, sortedMarks(exposure), pageMarks(body), "withApp=%v", withApp)
		if withApp {
			assert.NotEmpty(t, exposure.NotShared)
			var kinds []string
			for _, i := range exposure.NotShared {
				kinds = append(kinds, i.Kind)
			}
			assert.Contains(t, kinds, "description")
			assert.Contains(t, kinds, "block")
			assert.Contains(t, kinds, "resource")
		} else {
			assert.Contains(t, sortedMarks(exposure), "resource:"+strconv.Itoa(int(f.resource.ID)), "a gallery image is a shown resource")
		}
	}
}

func TestShareApp_ExposureCoversTypeTemplateHeader(t *testing.T) {
	tc := newShareAppEnv(t)
	nt := &models.NoteType{Name: "Templated", CustomHeader: "<b>HEADER-OUT</b>", ApplyTemplatesToShares: true}
	require.NoError(t, tc.DB.Create(nt).Error)
	note := tc.CreateDummyNote("Templated note")
	require.NoError(t, tc.DB.Model(note).Update("note_type_id", nt.ID).Error)

	plain := &shareApp{t: t, tc: tc, note: note, h: server.NewShareServer(tc.AppCtx).Handler()}
	var err error
	plain.token, err = tc.AppCtx.ShareNote(note.ID)
	require.NoError(t, err)
	body := plain.get("/s/" + plain.token).Body.String()
	assert.Contains(t, body, "HEADER-OUT")
	n, _ := tc.AppCtx.GetNoteByShareToken(plain.token)
	assert.Equal(t, sortedMarks(application_context.SharedNoteExposure(n)), pageMarks(body))

	// With an app on it, the template is not shown whatever ApplyTemplatesToShares says.
	a := addShareApp(t, tc, note, "Poll", `<p>x</p>`, true)
	app := a.get("/s/" + a.token).Body.String()
	assert.NotContains(t, app, "HEADER-OUT")
	assert.NotContains(t, app, "custom-note-header")
	n, _ = tc.AppCtx.GetNoteByShareToken(a.token)
	e := application_context.SharedNoteExposure(n)
	assert.Equal(t, sortedMarks(e), pageMarks(app))
	var kinds []string
	for _, i := range e.NotShared {
		kinds = append(kinds, i.Kind)
	}
	assert.Contains(t, kinds, "header")
}

// A new block type cannot appear on a share page without appearing in the
// exposure: every registered block type, in one note, renders only what the
// exposure lists.
func TestShareApp_EveryBlockTypeOnTheSharePageIsInTheExposure(t *testing.T) {
	tc := newShareAppEnv(t)
	note := tc.CreateDummyNote("All types")
	for i, bt := range block_types.GetAllBlockTypes() {
		if bt.Type() == "app" {
			continue
		}
		b := models.NoteBlock{NoteID: note.ID, Type: bt.Type(), Position: fmt.Sprintf("b%02d", i),
			Content: []byte(bt.DefaultContent()), State: []byte(bt.DefaultState())}
		require.NoError(t, tc.DB.Create(&b).Error)
	}
	token, err := tc.AppCtx.ShareNote(note.ID)
	require.NoError(t, err)
	h := server.NewShareServer(tc.AppCtx).Handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/s/"+token, nil))
	require.Equal(t, http.StatusOK, w.Code)
	n, err := tc.AppCtx.GetNoteByShareToken(token)
	require.NoError(t, err)
	exposure := application_context.SharedNoteExposure(n)
	assert.Equal(t, sortedMarks(exposure), pageMarks(w.Body.String()))
	for _, b := range n.Blocks {
		assert.True(t, exposure.Has("block:"+strconv.Itoa(int(b.ID))), "block type %s is on the page but not in the exposure", b.Type)
	}
}

// Every block kind a note can hold, plus an app, in one note: a new block type
// that the app-only page forgot to hide would show here.
func TestShareApp_NoBlockTypeLeaksIntoAnAppNote(t *testing.T) {
	tc := newShareAppEnv(t)
	note := tc.CreateDummyNote("App with everything")
	for i, bt := range block_types.GetAllBlockTypes() {
		if bt.Type() == "app" {
			continue
		}
		b := models.NoteBlock{NoteID: note.ID, Type: bt.Type(), Position: fmt.Sprintf("b%02d", i),
			Content: []byte(bt.DefaultContent()), State: []byte(bt.DefaultState())}
		require.NoError(t, tc.DB.Create(&b).Error)
	}
	a := addShareApp(t, tc, note, "Poll", `<p>x</p>`, true)
	body := a.get("/s/" + a.token).Body.String()
	marks := pageMarks(body)
	assert.Equal(t, []string{fmt.Sprintf("block:%d", a.block.ID)}, marks)
}

// The call route spends the rate limit before it reads the app: a visitor who is
// over budget costs the server nothing but the token check. The published code
// can be 512 KiB, so a refused call must not load it.
func TestShareApp_LimitedCallsNeverReadTheApp(t *testing.T) {
	tc := newShareAppEnv(t)
	g := tc.CreateDummyGroup("entries")
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true, rsvpGrant(g.ID, 5))

	var reads atomic.Int64
	require.NoError(t, tc.DB.Callback().Query().Before("gorm:query").Register("count-app-reads", func(db *gorm.DB) {
		if db.Statement != nil && db.Statement.Table == "note_app_published" {
			reads.Add(1)
		}
	}))

	ok := 0
	var limited *httptest.ResponseRecorder
	for i := 0; i < 130 && limited == nil; i++ {
		w := a.call("rsvps", "info", `{}`)
		switch w.Code {
		case http.StatusOK:
			ok++
		case http.StatusTooManyRequests:
			limited = w
		default:
			t.Fatalf("call %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	require.NotNil(t, limited, "120 calls a minute is the budget")
	assert.Equal(t, 120, ok, "each call is counted once")
	assert.NotEmpty(t, limited.Header().Get("Retry-After"))

	before := reads.Load()
	for i := 0; i < 5; i++ {
		assert.Equal(t, http.StatusTooManyRequests, a.call("rsvps", "info", `{}`).Code)
	}
	assert.Equal(t, before, reads.Load(), "a limited call read the published code")
}

// A call that cannot be decoded still costs the server a body read and a decode,
// so it counts against the budget before either happens. Otherwise malformed or
// oversized bodies are free.
func TestShareApp_MalformedCallsCountAgainstTheBudget(t *testing.T) {
	tc := newShareAppEnv(t)
	g := tc.CreateDummyGroup("entries")
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true, rsvpGrant(g.ID, 5))

	bodies := []struct{ contentType, body string }{
		{"application/json", `not json`},
		{"application/json", `{"grant":"rsvps","op":"info","args":{}`},
		{"application/json", strings.Repeat("a", 70<<10)},
		{"text/plain", `{}`},
	}
	for i := 0; i < 120; i++ {
		b := bodies[i%len(bodies)]
		w := a.post(a.path("call"), b.contentType, b.body)
		require.NotEqual(t, http.StatusTooManyRequests, w.Code, "call %d is inside the budget", i)
		require.GreaterOrEqual(t, w.Code, 400, "call %d is refused for its body", i)
	}
	w := a.post(a.path("call"), "application/json", `not json`)
	assert.Equal(t, http.StatusTooManyRequests, w.Code, "malformed bodies spent the 120 calls a minute")
	assert.NotEmpty(t, w.Header().Get("Retry-After"))
	assert.Equal(t, http.StatusTooManyRequests, a.call("rsvps", "info", `{}`).Code, "and the budget is shared with well-formed calls")
}

// A write costs one call and one write: moving the call's spend ahead of the
// decode must not charge it twice.
func TestShareApp_AWriteCostsOneCallAndOneWrite(t *testing.T) {
	tc := newShareAppEnv(t)
	g := tc.CreateDummyGroup("entries")
	a := newShareApp(t, tc, "Poll", `<p>x</p>`, true, rsvpGrant(g.ID, 500))
	created := 0
	for i := 0; i < 25; i++ {
		w := a.call("rsvps", "create", `{"fields":{"name":"x"}}`)
		if w.Code == http.StatusOK {
			created++
		}
	}
	assert.Equal(t, 20, created, "20 writes a minute per address")
	// The 5 refused writes cost calls too: 25 so far, and 95 more reads fit.
	reads := 0
	for i := 0; i < 130; i++ {
		if a.call("rsvps", "info", `{}`).Code == http.StatusOK {
			reads++
		}
	}
	assert.Equal(t, 95, reads, "each write was counted once as a call, not twice")
}
