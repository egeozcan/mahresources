package api_tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// The visitor matrix (docs/plans/2026-12-14-note-apps.md, "Verification per
// criterion", 1): every visitor route x every token state x every grant state x
// paused or not, each cell asserting the exact status and error code. The bodies
// take the test context from visitorEnvSetup, so the Postgres wrappers
// (note_apps_visitor_pg_test.go) run the same cells against Postgres.

// visitorRoute is one cell's request.
type visitorRoute struct {
	name string
	// grant and op are a /call body; frame and health ignore them.
	grant, op string
}

var visitorRoutes = []visitorRoute{
	{name: "frame"},
	{name: "health"},
	{name: "info", grant: "", op: "info"},
	{name: "list", grant: "rsvps", op: "list"},
	{name: "create", grant: "rsvps", op: "create"},
	{name: "update", grant: "rsvps", op: "update"},
	{name: "delete", grant: "rsvps", op: "delete"},
	{name: "query", grant: "tasks", op: "query"},
}

// Grant states a visitor can meet. previous-sharer exists only with sign-in on.
const (
	gsEnabled        = "enabled"
	gsPending        = "pending"
	gsDisabled       = "disabled"
	gsRemoved        = "removed"
	gsStaleCode      = "approved-for-old-code"
	gsPreviousSharer = "approved-by-a-previous-sharer"
)

var matrixSeq atomic.Uint64

func newVisitorTC(t *testing.T, authOn bool) *TestContext {
	t.Helper()
	mutate := func(c *application_context.MahresourcesConfig) {
		shareEnabledConfig(c)
		if authOn {
			c.AuthEnabled = true
			c.SessionTTL = time.Hour
		}
	}
	var tc *TestContext
	if visitorEnvSetup != nil {
		tc = visitorEnvSetup(t, mutate)
	} else {
		tc = setupTestEnvWithConfig(t, mutate)
	}
	tc.AppCtx.MarkShareServerListening()
	if authOn {
		_, err := tc.AppCtx.EnsureAdminUser("admin", "adminpw1")
		require.NoError(t, err)
	}
	return tc
}

func userIDByName(t *testing.T, tc *TestContext, name string) uint {
	t.Helper()
	var u models.User
	require.NoError(t, tc.DB.Where("username = ?", name).First(&u).Error)
	return u.ID
}

// matrixGrants is the app every cell runs against: a form that can list, create,
// update and delete, and a dashboard query.
func matrixGrants(group uint) []application_context.AppGrant {
	form := rsvpGrant(group, 50)
	form.Collection.Permissions = []string{application_context.AppPermList, application_context.AppPermCreate,
		application_context.AppPermUpdate, application_context.AppPermDelete}
	tasks := application_context.AppGrant{Name: "tasks", Kind: application_context.AppKindQuery, Label: "Tasks",
		Query: &application_context.AppQueryConfig{MRQL: "type = note", Fields: []string{"id", "name"},
			ScopeGroupID: group, Limit: 50, Total: true}}
	return []application_context.AppGrant{form, tasks}
}

type matrixApp struct {
	*shareApp
	authOn bool
	sharer uint
	other  uint
}

// newMatrixApp is a shared note with a published app whose two grants are
// enabled and approved for the published code (and, with sign-in on, by the
// sharer).
func newMatrixApp(t *testing.T, tc *TestContext, authOn bool, title string) *matrixApp {
	t.Helper()
	g := tc.CreateDummyGroup("entries " + title)
	a := &matrixApp{shareApp: newShareApp(t, tc, title, `<p>matrix</p>`, true, matrixGrants(g.ID)...), authOn: authOn}
	if authOn {
		a.sharer = userIDByName(t, tc, "admin")
		other, err := tc.AppCtx.CreateUser(&application_context.UserInput{Username: "prev-" + title, Password: "password1", Role: models.RoleAdmin})
		require.NoError(t, err)
		a.other = other.ID
		require.NoError(t, tc.DB.Model(&models.Note{}).Where("id = ?", a.note.ID).Update("share_created_by_user_id", a.sharer).Error)
		require.NoError(t, tc.DB.Model(&models.NoteAppGrant{}).Where("block_id = ?", a.block.ID).Update("approved_by_user_id", a.sharer).Error)
	}
	return a
}

// arrange puts both grants in the named state.
func (a *matrixApp) arrange(state string) {
	t, db := a.t, a.tc.DB
	grants := db.Model(&models.NoteAppGrant{}).Where("block_id = ?", a.block.ID)
	switch state {
	case gsEnabled:
	case gsPending, gsDisabled:
		require.NoError(t, grants.Update("state", state).Error)
	case gsRemoved:
		require.NoError(t, application_context.ReplaceNoteAppGrants(db, a.block.ID, nil))
	case gsStaleCode:
		require.NoError(t, grants.Update("approved_content_hash", "approved-for-an-older-code").Error)
	case gsPreviousSharer:
		require.NoError(t, grants.Update("approved_by_user_id", a.other).Error)
	default:
		t.Fatalf("unknown grant state %q", state)
	}
}

func (a *matrixApp) setPaused(paused bool) {
	require.NoError(a.t, application_context.SetNoteAppPaused(a.tc.DB, a.block.ID, paused, nil))
}

// rotate swaps the share token. Sign-in off uses the real owner function; with
// sign-in on there is no acting account in a test context, so the row is swapped
// the way the function does, keeping the sharer.
func (a *matrixApp) rotate() string {
	t := a.t
	if !a.authOn {
		res, e := a.tc.AppCtx.RotateNoteShare(context.Background(), a.note.ID)
		require.Nil(t, e)
		return res.ShareToken
	}
	token := fmt.Sprintf("rotated%025d", a.note.ID)
	require.NoError(t, a.tc.DB.Model(&models.Note{}).Where("id = ?", a.note.ID).Update("share_token", token).Error)
	return token
}

// visitorState is what one pass of the cells learns as it goes: the entry the
// create cell made and the cookie that owns it.
type visitorState struct {
	entryID string
	cookie  *http.Cookie
}

const placeholderEntryID = "aaaaaaaaaaaaaaaaaaaaaaaaaa"

func (a *matrixApp) cell(token string, r visitorRoute, st *visitorState) *httptest.ResponseRecorder {
	prefix := fmt.Sprintf("/s/%s/app/%d/", token, a.block.ID)
	switch r.name {
	case "frame":
		return a.get(prefix + "frame")
	case "health":
		return a.post(prefix+"health", "application/json", `{"refused":{"forbidden":1}}`)
	}
	args := `{}`
	switch r.name {
	case "create":
		args = `{"fields":{"name":"Ada","email":"ada@example.com"}}`
	case "update":
		id := st.entryID
		if id == "" {
			id = placeholderEntryID
		}
		args = fmt.Sprintf(`{"id":%q,"fields":{"name":"Ada L"}}`, id)
	case "delete":
		id := st.entryID
		if id == "" {
			id = placeholderEntryID
		}
		args = fmt.Sprintf(`{"id":%q}`, id)
	}
	body := fmt.Sprintf(`{"grant":%q,"op":%q,"args":%s}`, r.grant, r.op, args)
	var cookies []*http.Cookie
	if st.cookie != nil {
		cookies = append(cookies, st.cookie)
	}
	return a.post(prefix+"call", "application/json", body, cookies...)
}

// reasons are the internal refusal reasons; none may reach a visitor.
var internalReasons = []string{"token is not current", "no such grant", "grant is pending", "grant is disabled",
	"not approved for the published code", "approved by a different account", "the sharer changed", "paused"}

// want is the status and error code a cell must answer ("" code means success).
type want struct {
	status int
	code   string
}

// liveWant is the expectation for a token that is the note's current one.
func liveWant(r visitorRoute, state string, paused bool) want {
	switch r.name {
	case "frame":
		return want{http.StatusOK, ""}
	case "health":
		return want{http.StatusNoContent, ""}
	}
	if paused || (state != gsEnabled && r.name != "info") {
		return want{http.StatusForbidden, application_context.NoteAppForbidden}
	}
	return want{http.StatusOK, ""}
}

func (a *matrixApp) check(label string, r visitorRoute, w *httptest.ResponseRecorder, exp want, state string, paused bool) {
	t := a.t
	assert.Equal(t, exp.status, w.Code, "%s: %s: %s", label, r.name, w.Body.String())
	body := w.Body.String()
	if exp.code != "" {
		assert.Equal(t, exp.code, errCode(t, w), "%s: %s", label, r.name)
		if exp.status == http.StatusNotFound {
			assert.Empty(t, w.Result().Cookies(), "%s: %s: a dead link mints no visitor cookie", label, r.name)
		}
	}
	if r.name == "frame" || r.name == "health" {
		// A refused frame is JSON; a served one is HTML. Neither says why.
		if exp.code != "" {
			assert.Contains(t, w.Header().Get("Content-Type"), "application/json", "%s: %s", label, r.name)
		}
	}
	if r.name != "frame" {
		for _, reason := range internalReasons {
			assert.NotContains(t, body, reason, "%s: %s leaks an internal reason", label, r.name)
		}
	}
	// A private field's name and value never appear in anything a visitor gets.
	if exp.code == "" && r.name != "frame" {
		assert.NotContains(t, body, "ada@example.com", "%s: %s: a private value", label, r.name)
		if r.name != "info" { // info declares the field, flagged private, so the app can build its form
			assert.NotContains(t, body, `"email"`, "%s: %s: a private key", label, r.name)
		}
	}
	if exp.status == http.StatusOK && r.name == "info" {
		var info struct {
			Grants []map[string]any `json:"grants"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &info), body)
		wantGrants := 0
		if state == gsEnabled && !paused {
			wantGrants = 2
		}
		assert.Len(t, info.Grants, wantGrants, "%s: info lists exactly the grants that serve", label)
	}
}

// walkLive runs every cell against a token that is current and asserts the
// state's expectations. It records what create made so update and delete can
// act on it.
func (a *matrixApp) walkLive(label, token, state string, paused bool) {
	st := &visitorState{}
	for _, r := range visitorRoutes {
		w := a.cell(token, r, st)
		exp := liveWant(r, state, paused)
		a.check(label, r, w, exp, state, paused)
		if r.name == "create" && w.Code == http.StatusOK {
			var created struct {
				Entry struct {
					ID string `json:"id"`
				} `json:"entry"`
			}
			require.NoError(a.t, json.Unmarshal(w.Body.Bytes(), &created))
			st.entryID = created.Entry.ID
			cs := w.Result().Cookies()
			require.Len(a.t, cs, 1, "%s: the first create sets the visitor cookie", label)
			st.cookie = cs[0]
		}
	}
}

// walkDead runs every cell against a token that is not the note's current one:
// 404 not_found on all of them, whatever the grants and the pause flag say.
func (a *matrixApp) walkDead(label, token string) {
	st := &visitorState{cookie: &http.Cookie{Name: application_context.NoteAppVisitorCookieName, Value: strings.Repeat("a", 43)}}
	for _, r := range visitorRoutes {
		w := a.cell(token, r, st)
		a.check(label, r, w, want{http.StatusNotFound, application_context.NoteAppNotFound}, "", false)
	}
}

func runVisitorMatrix(t *testing.T, authOn bool) {
	tc := newVisitorTC(t, authOn)
	states := []string{gsEnabled, gsPending, gsDisabled, gsRemoved, gsStaleCode}
	if authOn {
		states = append(states, gsPreviousSharer)
	}
	for _, state := range states {
		for _, paused := range []bool{false, true} {
			title := fmt.Sprintf("%s-paused=%v", state, paused)
			t.Run(title, func(t *testing.T) {
				a := newMatrixApp(t, tc, authOn, fmt.Sprintf("Matrix %d", matrixSeq.Add(1)))
				a.arrange(state)
				a.setPaused(paused)
				live := a.token

				// A valid token.
				a.walkLive("valid token", live, state, paused)

				// A garbage token resolves to nothing, whatever it looks like.
				for _, bad := range []string{"garbage", "null", strings.Repeat("a", 500), "AAAA-BBBB"} {
					a.walkDead("garbage token "+bad[:min(len(bad), 8)], bad)
				}

				// Rotated away: the old link dies at once on every route, the new
				// one carries exactly the same state.
				fresh := a.rotate()
				require.NotEqual(t, live, fresh)
				a.walkDead("rotated-away token", live)
				a.walkLive("rotated-in token", fresh, state, paused)

				// Unshared: the link that was current is dead on every route too.
				require.NoError(t, tc.AppCtx.UnshareNote(a.note.ID))
				a.walkDead("unshared (old) token", live)
				a.walkDead("unshared (rotated) token", fresh)
			})
		}
	}

	t.Run("never shared", func(t *testing.T) {
		g := tc.CreateDummyGroup("never shared entries")
		note := tc.CreateDummyNote("never shared")
		a := &matrixApp{shareApp: addShareApp(t, tc, note, "Never", `<p>x</p>`, true, matrixGrants(g.ID)...), authOn: authOn}
		// addShareApp shared the note; take the share away without ever using it
		// so the app has grants, published code and no token at all.
		require.NoError(t, tc.AppCtx.UnshareNote(note.ID))
		require.NoError(t, tc.DB.Model(&models.NoteAppGrant{}).Where("block_id = ?", a.block.ID).
			Update("state", models.NoteAppGrantEnabled).Error)
		for _, token := range []string{"anything", "null", "undefined", strings.Repeat("0", 32)} {
			a.walkDead("never-shared note, token "+token[:min(len(token), 8)], token)
		}
	})
}

func TestVisitorMatrix_SignInOff(t *testing.T) { runVisitorMatrix(t, false) }
func TestVisitorMatrix_SignInOn(t *testing.T)  { runVisitorMatrix(t, true) }

// A route walk with every block type: only an app block of the shared note
// answers on the app routes, and every other block (and another note's app
// block) is a 404 on all three.
func runVisitorWrongBlockWalk(t *testing.T) {
	tc := newShareAppEnv(t)
	f := newAppOnlyFixture(t, tc, true)
	other := newShareApp(t, tc, "Other", `<p>y</p>`, true)

	ids := map[string]uint{"another note's app block": other.block.ID, "no such block": 987654}
	for typ, b := range f.blocks {
		ids["block of type "+typ] = b.ID
	}
	require.GreaterOrEqual(t, len(ids), 10)
	for name, id := range ids {
		prefix := fmt.Sprintf("/s/%s/app/%d/", f.token, id)
		for _, rt := range []struct{ method, suffix string }{{"GET", "frame"}, {"POST", "call"}, {"POST", "health"}} {
			req := httptest.NewRequest(rt.method, prefix+rt.suffix, strings.NewReader(`{"grant":"","op":"info"}`))
			req.Header.Set("Content-Type", "application/json")
			w := f.do(req)
			assert.Equal(t, http.StatusNotFound, w.Code, "%s %s%s", name, rt.method, rt.suffix)
			assert.Equal(t, "not_found", errCode(t, w), name)
		}
	}
	// The same note's own app block answers.
	assert.Equal(t, http.StatusOK, f.get(f.path("frame")).Code)

	// The share server's old block-state route refuses an app block, and no state
	// can be written through it.
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/s/%s/block/%d/state", f.token, f.block.ID), strings.NewReader(`{"done":["x"]}`))
	req.Header.Set("Content-Type", "application/json")
	assert.Equal(t, http.StatusNotFound, f.do(req).Code)
	var stored models.NoteBlock
	require.NoError(t, tc.DB.First(&stored, f.block.ID).Error)
	assert.NotContains(t, string(stored.State), "done")
}

func TestVisitorMatrix_EveryBlockTypeOnEveryAppRoute(t *testing.T) { runVisitorWrongBlockWalk(t) }
