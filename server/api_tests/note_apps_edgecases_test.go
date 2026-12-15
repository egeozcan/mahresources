package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/server"
)

// Edge cases from docs/plans/2026-12-14-note-apps.md ("Edge cases (each gets a
// test)") that the dispatcher, visitor and owner tests do not already pin. They
// run on SQLite here and on Postgres in note_apps_owner_pg_test.go.

// visitorOf is a share-server client for an app an ownerEnv created.
func (e *ownerEnv) visitorOf(app *ownerApp, token string) *shareApp {
	return &shareApp{t: e.t, tc: e.tc, h: server.NewShareServer(e.tc.AppCtx).Handler(), token: token,
		block: models.NoteBlock{ID: app.blockID, NoteID: app.noteID}, grantID: map[string]uint{}}
}

func (e *ownerEnv) problemOf(app *ownerApp) string {
	e.t.Helper()
	m := decodeOwnerJSON(e.t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))
	p, _ := m["grants"].([]any)[0].(map[string]any)["problem"].(string)
	return p
}

// A different sharer. ShareNote on a shared note returns the existing token and
// does not re-stamp the sharer, so the sharer changes only through Rotate, an
// unshare then a share, or the takeover when a person approves.
func TestNoteAppEdge_ShareNoteOnASharedNoteKeepsTheSharer(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true)
	first, err := e.tc.AppCtx.WithPrincipal(nil).ShareNote(app.noteID)
	require.NoError(t, err)
	editor, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ed-restamp", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	require.NoError(t, e.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("share_created_by_user_id", editor.ID).Error)

	// Another account shares the already shared note: same token, same sharer.
	admin := userIDByName(t, e.tc, "admin")
	again, err := e.tc.AppCtx.WithPrincipal(principalOf(t, e.tc, admin)).ShareNote(app.noteID)
	require.NoError(t, err)
	assert.Equal(t, first, again)
	var note models.Note
	require.NoError(t, e.tc.DB.First(&note, app.noteID).Error)
	require.NotNil(t, note.ShareCreatedByUserId)
	assert.Equal(t, editor.ID, *note.ShareCreatedByUserId, "ShareNote does not re-stamp")
}

// Rotating as another account makes that account the sharer, and the previous
// approval stops serving until the new sharer approves.
func TestNoteAppEdge_RotateByAnotherAccountNeedsANewApproval(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true)
	w := e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var note models.Note
	require.NoError(t, e.tc.DB.First(&note, app.noteID).Error)
	first := e.visitorOf(app, *note.ShareToken)
	assert.Equal(t, http.StatusOK, first.call("rsvps", "create", `{"fields":{"name":"Ada"}}`).Code)

	// An editor rotates the link.
	_, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ed-rot", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	editorToken := roleBearerNamed(t, e.tc, "ed-rot")
	rot := doReq(e.tc, http.MethodPost, "/v1/note/share/rotate", map[string]string{"Authorization": editorToken, "Content-Type": "application/json"}, nil,
		strings.NewReader(fmt.Sprintf(`{"noteId":%d}`, app.noteID)))
	require.Equal(t, http.StatusOK, rot.Code, rot.Body.String())
	newToken := decodeOwnerJSON(t, rot)["shareToken"].(string)

	assert.Equal(t, http.StatusNotFound, first.call("rsvps", "list", `{}`).Code, "the old link is dead at once")
	second := e.visitorOf(app, newToken)
	res := second.call("rsvps", "list", `{}`)
	assert.Equal(t, http.StatusForbidden, res.Code, "the editor shared it, the admin approved it: nothing serves")
	assert.Equal(t, application_context.NoteAppForbidden, errCode(t, res))
	m := decodeOwnerJSON(t, e.req(ownerCookie, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))
	assert.Equal(t, "pending", m["grants"].([]any)[0].(map[string]any)["state"], "the sharer changed, so the approval was withdrawn")

	// The admin approves again, which makes the admin the sharer; the new link
	// works. The takeover raised the grant's version, so the admin reads it first.
	e.reread(ownerCookie, app)
	w = e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, e.tc.DB.First(&note, app.noteID).Error)
	second = e.visitorOf(app, *note.ShareToken)
	assert.Equal(t, http.StatusOK, second.call("rsvps", "create", `{"fields":{"name":"Eve"}}`).Code)
}

// Blocks don't move: no route carries a block to another note, and grants are
// keyed by block id.
func TestNoteAppEdge_BlocksDoNotMove(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)
	other := e.tc.CreateDummyNote("another note")

	content := fmt.Sprintf(`{"content":{"title":"Party","html":"<p>moved</p>","noteId":%d}}`, other.ID)
	for _, path := range []string{
		fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", app.blockID, other.ID),
		fmt.Sprintf("/v1/note/block?id=%d&noteId=%d", app.blockID, app.noteID),
	} {
		w := e.req(ownerNoAuth, http.MethodPut, path, content)
		if strings.HasSuffix(path, fmt.Sprint(other.ID)) {
			assert.Equal(t, http.StatusBadRequest, w.Code, "a block that does not belong to the named note is refused: %s", w.Body.String())
		}
		var block models.NoteBlock
		require.NoError(t, e.tc.DB.First(&block, app.blockID).Error)
		assert.Equal(t, app.noteID, block.NoteID, "%s left the block where it was", path)
	}
	var grant models.NoteAppGrant
	require.NoError(t, e.tc.DB.First(&grant, app.grantID).Error)
	assert.Equal(t, app.blockID, grant.BlockID)
	assert.Equal(t, models.NoteAppGrantEnabled, grant.State)

	// Neither the app routes nor the block routes will take another note's block.
	w := e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/blocks?noteId=%d", other.ID), "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), `"type":"app"`)
}

// A scoped sharer can share a note that has an app block: an app references no
// entities, so checkBlockReferencesInScope has nothing to refuse. The same user
// is refused for a gallery that reaches outside the scope, which shows the
// scoped path ran.
func TestNoteAppEdge_ScopedSharerCanShareAnAppNote(t *testing.T) {
	// Sharing needs a share server, which the plain owner env does not run.
	tc := newVisitorTC(t, true)
	e := &ownerEnv{t: t, tc: tc, bearer: roleBearer(t, tc, models.RoleAdmin)}
	e.cookie, e.csrf = loginCookieAndCSRF(t, tc)
	home := e.tc.CreateDummyGroup("home")
	app := e.createApp(ownerBearer, ownerHTML, true)
	require.NoError(t, e.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("owner_id", home.ID).Error)

	u, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "scoped-sharer", Password: "password1", Role: models.RoleUser, ScopeGroupId: &home.ID})
	require.NoError(t, err)
	raw, _, err := e.tc.AppCtx.CreateApiToken(u.ID, "t", nil)
	require.NoError(t, err)
	bearer := "Bearer " + raw
	share := func(noteID uint) *httptest.ResponseRecorder {
		return doReq(e.tc, http.MethodPost, fmt.Sprintf("/v1/note/share?noteId=%d", noteID), map[string]string{"Authorization": bearer}, nil, strings.NewReader(""))
	}
	w := share(app.noteID)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "shareToken")

	// Control: a gallery pointing outside the scope is refused for the same user.
	outside := &models.Resource{Name: "outside.png", Hash: "outsidehash0001", Location: "/x/outside.png", ContentType: "image/png"}
	require.NoError(t, e.tc.DB.Create(outside).Error)
	gal := e.tc.CreateDummyNote("gallery note")
	require.NoError(t, e.tc.DB.Model(gal).Update("owner_id", home.ID).Error)
	e.tc.CreateDummyBlock(gal.ID, "gallery", fmt.Sprintf(`{"resourceIds":[%d]}`, outside.ID), "a")
	assert.Equal(t, http.StatusForbidden, share(gal.ID).Code, "the scoped check is live")
}

// Query drift: a query that stopped validating answers unavailable to visitors,
// and the panel says why.
func TestNoteAppEdge_QueryDriftIsUnavailableAndShownInThePanel(t *testing.T) {
	tc := newShareAppEnv(t)
	g := tc.CreateDummyGroup("tasks")
	query := application_context.AppGrant{Name: "tasks", Kind: application_context.AppKindQuery, Label: "Tasks",
		Query: &application_context.AppQueryConfig{MRQL: "type = note", Fields: []string{"id", "name"}, ScopeGroupID: g.ID, Limit: 10}}
	a := newShareApp(t, tc, "Drift", `<p>x</p>`, true, query)
	require.Equal(t, http.StatusOK, a.call("tasks", "query", `{}`).Code)

	// The stored query stops parsing.
	var row models.NoteAppGrant
	require.NoError(t, tc.DB.Where("block_id = ?", a.block.ID).First(&row).Error)
	drifted := strings.Replace(string(row.Config), `type = note`, `type = note AND (`, 1)
	require.NotEqual(t, string(row.Config), drifted)
	require.NoError(t, tc.DB.Model(&models.NoteAppGrant{}).Where("id = ?", row.ID).Update("config", types.JSON(drifted)).Error)

	res := a.call("tasks", "query", `{}`)
	assert.Equal(t, http.StatusServiceUnavailable, res.Code, res.Body.String())
	assert.Equal(t, application_context.NoteAppUnavailable, errCode(t, res))
	assert.NotContains(t, res.Body.String(), "type = note", "the visitor never sees the query")

	e := &ownerEnv{t: t, tc: tc}
	m := decodeOwnerJSON(t, e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", a.block.ID), ""))
	problem, _ := m["grants"].([]any)[0].(map[string]any)["problem"].(string)
	assert.Contains(t, problem, "no longer validates")
}

// Data changes elsewhere: the owner edits and deletes entries in the normal UI;
// list follows, and a value that no longer fits its field comes back as null.
func TestNoteAppEdge_OwnerEditsAndDeletesShowInList(t *testing.T) {
	tc := newShareAppEnv(t)
	g := tc.CreateDummyGroup("entries")
	form := rsvpGrant(g.ID, 10)
	form.Collection.Permissions = []string{application_context.AppPermList, application_context.AppPermCreate}
	form.Collection.Fields = append(form.Collection.Fields,
		application_context.AppField{Name: "going", Type: application_context.AppFieldBoolean},
		application_context.AppField{Name: "guests", Type: application_context.AppFieldNumber})
	a := newShareApp(t, tc, "Edits", `<p>x</p>`, true, form)

	mk := func(name string) (string, *http.Cookie) {
		w := a.callN("rsvps", "create", fmt.Sprintf(`{"fields":{"name":%q,"going":true,"guests":2}}`, name))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		return entryIDOf(t, w), w.Result().Cookies()[0]
	}
	_, cookie := mk("Ada")
	var entry models.Note
	require.NoError(t, tc.DB.Where("owner_id = ? AND name = ?", g.ID, "Ada").First(&entry).Error)
	list := func() []map[string]any {
		w := a.callN("rsvps", "list", `{}`, cookie)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var body struct {
			Entries []map[string]any `json:"entries"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		return body.Entries
	}
	require.Len(t, list(), 1)

	// The owner renames the note and puts values of the wrong type in its Meta.
	require.NoError(t, tc.DB.Model(&entry).Updates(map[string]any{
		"name": "Ada (renamed)", "meta": types.JSON(`{"name":"Ada (renamed)","going":"banana","guests":"many"}`)}).Error)
	got := list()
	require.Len(t, got, 1)
	fields := got[0]["fields"].(map[string]any)
	assert.Equal(t, "Ada (renamed)", fields["name"], "an edit in the normal UI shows")
	assert.Nil(t, fields["going"], "a value that is not a boolean is null")
	assert.Nil(t, fields["guests"], "a value that is not a number is null")

	// The owner deletes the entry note.
	require.NoError(t, tc.AppCtx.DeleteNote(entry.ID))
	assert.Empty(t, list())
}

// Two concurrent saves with the same expectedVersions: exactly one succeeds and
// the rest are 409, on both databases.
func TestNoteAppEdge_ConcurrentPutsWithTheSameVersionsOnlyOneWins(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)
	var row models.NoteAppGrant
	require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)

	const writers = 6
	codes := make([]int, writers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants", fmt.Sprintf(`{"blockId":%d,"grants":[%s],"expectedVersions":{"rsvps":%d}}`,
				app.blockID, ownerGrantJSON(app.group, fmt.Sprintf("Label %d", i)), row.Version))
			codes[i] = w.Code
		}(i)
	}
	close(start)
	wg.Wait()
	ok, stale := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			stale++
		}
	}
	assert.Equal(t, 1, ok, "exactly one save wins: %v", codes)
	assert.Equal(t, writers-1, stale, "the rest are 409: %v", codes)
	var after models.NoteAppGrant
	require.NoError(t, e.tc.DB.First(&after, app.grantID).Error)
	assert.Equal(t, row.Version+1, after.Version)
}

func principalOf(t *testing.T, tc *TestContext, userID uint) *auth.Principal {
	t.Helper()
	var u models.User
	require.NoError(t, tc.DB.First(&u, userID).Error)
	return auth.FromUser(&u)
}

func roleBearerNamed(t *testing.T, tc *TestContext, username string) string {
	t.Helper()
	raw, _, err := tc.AppCtx.CreateApiToken(userIDByName(t, tc, username), "t", nil)
	require.NoError(t, err)
	return "Bearer " + raw
}

// A sharer change must not leave the previous sharer's approvals in place for a
// later change back to revive: A approves and shares, B rotates (A's grants go
// pending), A rotates again, and nothing serves until A approves again.
func TestNoteAppEdge_RotateAwayAndBackDoesNotReviveOldApprovals(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`)).Code)
	_, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ed-away", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	editorToken := roleBearerNamed(t, e.tc, "ed-away")
	body := fmt.Sprintf(`{"noteId":%d}`, app.noteID)

	rot := doReq(e.tc, http.MethodPost, "/v1/note/share/rotate", map[string]string{"Authorization": editorToken, "Content-Type": "application/json"}, nil, strings.NewReader(body))
	require.Equal(t, http.StatusOK, rot.Code, rot.Body.String())
	var row models.NoteAppGrant
	require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
	assert.Equal(t, models.NoteAppGrantPending, row.State, "the previous sharer's approval is withdrawn when the sharer changes")

	back := e.req(ownerCookie, http.MethodPost, "/v1/note/share/rotate", body)
	require.Equal(t, http.StatusOK, back.Code, back.Body.String())
	token := decodeOwnerJSON(t, back)["shareToken"].(string)
	res := e.visitorOf(app, token).call("rsvps", "list", `{}`)
	assert.Equal(t, http.StatusForbidden, res.Code, "the old approval must not come back by rotating back")

	// Approving the version the takeover left is what turns it on again; rotating
	// as the same sharer after that changes nothing about approvals.
	stale := e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`))
	assert.Equal(t, http.StatusConflict, stale.Code, "an approval prepared before the takeover is stale: "+stale.Body.String())
	e.reread(ownerCookie, app)
	require.Equal(t, http.StatusOK, e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`)).Code)
	again := e.req(ownerCookie, http.MethodPost, "/v1/note/share/rotate", body)
	require.Equal(t, http.StatusOK, again.Code, again.Body.String())
	require.NoError(t, e.tc.DB.First(&row, app.grantID).Error)
	assert.Equal(t, models.NoteAppGrantEnabled, row.State)
}

// Taking a share over by approving with share also withdraws the approvals the
// previous sharer made on the note's other grants.
func TestNoteAppEdge_ApproveTakeoverWithdrawsTheOldSharersApprovals(t *testing.T) {
	e := newOwnerEnv(t, true)
	app := e.createApp(ownerBearer, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`)).Code)

	second := fmt.Sprintf(`{"noteId":%d,"title":"Second","html":%q,"grants":[%s]}`, app.noteID, ownerHTML, ownerGrantJSON(app.group, "RSVPs 2"))
	w := e.req(ownerBearer, http.MethodPost, "/v1/note/app", second)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	m := decodeOwnerJSON(t, w)
	g2 := m["grants"].([]any)[0].(map[string]any)
	approve := fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"grants":[{"id":%d,"version":%d}],"share":true}`,
		uint(m["blockId"].(float64)), m["contentHash"], uint(g2["id"].(float64)), uint(g2["version"].(float64)))

	_, err := e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "ed-take", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	login := doReq(e.tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil,
		strings.NewReader(`{"username":"ed-take","password":"password1"}`))
	require.Equal(t, http.StatusOK, login.Code, login.Body.String())
	cookie := sessionCookie(t, login)
	res := doReq(e.tc, http.MethodPost, "/v1/note/app/grant/enable",
		map[string]string{"Content-Type": "application/json", "X-CSRF-Token": csrfFor(t, e.tc, cookie)}, []*http.Cookie{cookie}, strings.NewReader(approve))
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())

	var first, other models.NoteAppGrant
	require.NoError(t, e.tc.DB.First(&first, app.grantID).Error)
	require.NoError(t, e.tc.DB.First(&other, uint(g2["id"].(float64))).Error)
	assert.Equal(t, models.NoteAppGrantPending, first.State, "the previous sharer's other approval is withdrawn")
	assert.Equal(t, models.NoteAppGrantEnabled, other.State, "the approval made in this call stands")
}
