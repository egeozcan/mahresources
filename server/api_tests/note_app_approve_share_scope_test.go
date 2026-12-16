package api_tests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
)

// #156: Approve + Share on a note that is already shared. The share server
// resolves the note as the recorded sharer (ShareReaderFor), so a token is that
// account's reach. Approve+Share either takes the share over in its own
// transaction (the sharer becomes the approver, the token now resolves under the
// approver's scope) or hands the token back only to a principal ShareTokenFor
// would disclose it to.

const (
	approveScopeOutsideHash = "0a11ce0a11ce0a11ce0a11ce0a11ce0a11ce0a11"
	approveScopeOutsideName = "APPROVE-OUTSIDE-SECRET.bin"
)

type approveScopeEnv struct {
	*ownerEnv
	app               *ownerApp
	root              *models.Group
	scoped, adminUser *models.User
	scopedCk          *http.Cookie
	scopedCSRF        string
	outsideRes        *models.Resource
}

func newApproveScopeEnv(t *testing.T) *approveScopeEnv {
	t.Helper()
	e := newOwnerEnv(t, true)
	e.tc.AppCtx.MarkShareServerListening()
	f := &approveScopeEnv{ownerEnv: e}
	f.root = e.tc.CreateDummyGroup("approve-scope-root")
	f.app = e.createApp(ownerBearer, ownerHTML, true)
	// The note and the grant's group sit inside the scoped user's subtree.
	require.NoError(t, e.tc.DB.Model(&models.Note{}).Where("id = ?", f.app.noteID).Update("owner_id", f.root.ID).Error)
	require.NoError(t, e.tc.DB.Model(&models.Group{}).Where("id = ?", f.app.group).Update("owner_id", f.root.ID).Error)

	outside := e.tc.CreateDummyGroup("approve-scope-outside")
	f.outsideRes = &models.Resource{Name: approveScopeOutsideName, Hash: approveScopeOutsideHash, Location: "/outside/x.bin", ContentType: "application/octet-stream", OwnerId: &outside.ID}
	require.NoError(t, e.tc.DB.Create(f.outsideRes).Error)

	var err error
	f.scoped, err = e.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "approve-scoped", Password: "password1", Role: models.RoleUser, ScopeGroupId: &f.root.ID})
	require.NoError(t, err)
	require.NoError(t, e.tc.DB.Where("username = ?", "admin").First(&f.adminUser).Error)

	login := doReq(e.tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil,
		strings.NewReader(`{"username":"approve-scoped","password":"password1"}`))
	require.Equal(t, http.StatusOK, login.Code, login.Body.String())
	f.scopedCk = sessionCookie(t, login)
	f.scopedCSRF = csrfFor(t, e.tc, f.scopedCk)
	return f
}

func (f *approveScopeEnv) approveAsScoped(extra string) *approveScopeResp {
	w := doReq(f.tc, http.MethodPost, "/v1/note/app/grant/enable",
		map[string]string{"Content-Type": "application/json", "X-CSRF-Token": f.scopedCSRF}, []*http.Cookie{f.scopedCk},
		strings.NewReader(f.app.enableBody(extra)))
	return &approveScopeResp{Code: w.Code, Body: w.Body.String()}
}

type approveScopeResp struct {
	Code int
	Body string
}

func (f *approveScopeEnv) shareAs(u *models.User) string {
	token, err := f.tc.AppCtx.WithPrincipal(auth.FromUser(u)).ShareNote(f.app.noteID)
	require.NoError(f.t, err)
	return token
}

func (f *approveScopeEnv) note() models.Note {
	var n models.Note
	require.NoError(f.t, f.tc.DB.First(&n, f.app.noteID).Error)
	return n
}

// A group-limited approver on a note the admin shared. The response may carry
// the token only because the share was taken over in the same transaction: the
// recorded sharer is now the scoped approver, so /s/<token> resolves block
// references inside the approver's subtree, never the admin's reach.
func TestApproveShare_ScopedApproverOnAdminShareTakesOverBeforeReturningToken(t *testing.T) {
	f := newApproveScopeEnv(t)
	token := f.shareAs(f.adminUser)
	require.NoError(t, f.tc.DB.Create(&models.NoteBlock{NoteID: f.app.noteID, Type: "gallery", Position: "zz",
		Content: []byte(fmt.Sprintf(`{"resourceIds":[%d]}`, f.outsideRes.ID)), State: []byte("{}")}).Error)
	require.NotNil(t, f.note().ShareCreatedByUserId)
	require.Equal(t, f.adminUser.ID, *f.note().ShareCreatedByUserId)

	w := f.approveAsScoped(`,"share":true`)
	require.Equal(t, http.StatusOK, w.Code, w.Body)
	body := w.Body

	n := f.note()
	require.NotNil(t, n.ShareCreatedByUserId)
	assert.Equal(t, f.scoped.ID, *n.ShareCreatedByUserId, "the approver took the share over atomically")
	assert.NotEqual(t, f.adminUser.ID, *n.ShareCreatedByUserId, "the share still resolves as the admin")
	// The token in the response is the one stored, and nothing else.
	require.NotNil(t, n.ShareToken)
	assert.Contains(t, body, `"shareToken":"`+*n.ShareToken+`"`)
	assert.Equal(t, token, *n.ShareToken)
	assert.Contains(t, body, `"shared":true`)

	// The returned token reaches only the approver's subtree.
	page := shareGet(t, setupShareServer(t, f.tc), "/s/"+*n.ShareToken)
	require.Equal(t, http.StatusOK, page.Code, page.Body.String())
	assert.NotContains(t, page.Body.String(), approveScopeOutsideName, "the share page reaches past the approver's scope")
	assert.Equal(t, http.StatusNotFound,
		shareGet(t, setupShareServer(t, f.tc), "/s/"+*n.ShareToken+"/resource/"+approveScopeOutsideHash).Code)
}

// An admin approving takes the share over the same way and gets the token.
func TestApproveShare_AdminApproverGetsTheToken(t *testing.T) {
	f := newApproveScopeEnv(t)
	scopedUserID := f.scoped.ID
	token := f.shareAs(f.scoped)
	require.Equal(t, scopedUserID, *f.note().ShareCreatedByUserId)

	w := f.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", f.app.enableBody(`,"share":true`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	m := decodeOwnerJSON(t, w)
	assert.Equal(t, token, m["shareToken"])
	assert.Equal(t, "/s/"+token, m["shareUrl"])
	n := f.note()
	require.NotNil(t, n.ShareCreatedByUserId)
	assert.Equal(t, f.adminUser.ID, *n.ShareCreatedByUserId)
}

// The scoped approver who is already the recorded sharer: nothing to take over,
// and the token is theirs to see.
func TestApproveShare_ScopedApproverWhoIsTheSharerKeepsTheShare(t *testing.T) {
	f := newApproveScopeEnv(t)
	token := f.shareAs(f.scoped)

	w := f.approveAsScoped(`,"share":true`)
	require.Equal(t, http.StatusOK, w.Code, w.Body)
	assert.Contains(t, w.Body, `"shareToken":"`+token+`"`)
	n := f.note()
	require.NotNil(t, n.ShareCreatedByUserId)
	assert.Equal(t, f.scoped.ID, *n.ShareCreatedByUserId)
	require.NotNil(t, n.ShareToken)
	assert.Equal(t, token, *n.ShareToken, "the token is not rotated")
}

// Sign-in off: the request is the implicit administrator with no principal and
// no user id. Nothing is group-limited, no sharer is recorded or rewritten, and
// the existing token is returned unchanged.
func TestApproveShare_SignInOffReturnsTheExistingTokenWithoutRewritingTheSharer(t *testing.T) {
	e := newOwnerEnv(t, false)
	e.tc.AppCtx.MarkShareServerListening()
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	token, err := e.tc.AppCtx.ShareNote(app.noteID)
	require.NoError(t, err)

	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(`,"share":true`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, token, decodeOwnerJSON(t, w)["shareToken"])
	var n models.Note
	require.NoError(t, e.tc.DB.First(&n, app.noteID).Error)
	assert.Nil(t, n.ShareCreatedByUserId, "no sharer is invented when sign-in is off")
	require.NotNil(t, n.ShareToken)
	assert.Equal(t, token, *n.ShareToken)
}

// GET /v1/note/app builds shareUrl through ShareTokenFor: a scoped user who is
// not the sharer gets no link for an admin's share.
func TestApproveShare_NoteAppGetWithholdsAdminShareFromScopedNonSharer(t *testing.T) {
	f := newApproveScopeEnv(t)
	token := f.shareAs(f.adminUser)
	w := doReq(f.tc, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", f.app.blockID),
		map[string]string{"X-CSRF-Token": f.scopedCSRF}, []*http.Cookie{f.scopedCk}, strings.NewReader(""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), token)
}
