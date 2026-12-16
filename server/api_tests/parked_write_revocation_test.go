package api_tests

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

// accountChange is an admin's change to the account that holds a parked
// request, sent between the request's authorization and its body.
type accountChange struct {
	name string
	path string
	body func(id uint, scope uint) string
	// status is what the parked request is refused with: 403 while the account
	// still authenticates (role or scope changed), 401 once it no longer does.
	status int
}

var revokingChanges = []accountChange{
	{"demoted to user", "/v1/user", func(id, _ uint) string { return fmt.Sprintf(`{"id":%d,"role":"user"}`, id) }, http.StatusForbidden},
	{"demoted to scoped guest", "/v1/user", func(id, scope uint) string {
		return fmt.Sprintf(`{"id":%d,"role":"guest","scopeGroupId":%d}`, id, scope)
	}, http.StatusForbidden},
	{"disabled", "/v1/user", func(id, _ uint) string { return fmt.Sprintf(`{"id":%d,"disabled":true}`, id) }, http.StatusUnauthorized},
	{"deleted", "/v1/user/delete?id=%d", nil, http.StatusUnauthorized},
}

func applyAccountChange(t *testing.T, tc *TestContext, admin string, c accountChange, id, scope uint) {
	t.Helper()
	if c.body == nil {
		adminPost(t, tc, admin, fmt.Sprintf(c.path, id), "")
		return
	}
	adminPost(t, tc, admin, c.path, c.body(id, scope))
}

func countRows(t *testing.T, tc *TestContext, model any, where string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, tc.DB.Model(model).Where(where, args...).Count(&n).Error)
	return n
}

// An admin's POST /v1/users, parked before its body, must not create an account
// once the admin was demoted, disabled or deleted (#162).
func TestParkedCreateUserIsRefusedAfterRevocation(t *testing.T) {
	for _, change := range revokingChanges {
		t.Run(change.name, func(t *testing.T) {
			tc := setupAuthEnv(t)
			scope := &models.Group{Name: "parked-scope"}
			require.NoError(t, tc.DB.Create(scope).Error)
			parkedID, parked := adminBearerWithID(t, tc, "parked-admin")
			_, other := adminBearerWithID(t, tc, "other-admin")

			send := parkPost(t, tc, parked, "/v1/users")
			applyAccountChange(t, tc, other, change, parkedID, scope.ID)
			rec := send(`"username":"backdoor","password":"password1","role":"admin"}`)

			require.Equal(t, change.status, rec.Code, "parked create: %s", rec.Body.String())
			require.Equal(t, int64(0), countRows(t, tc, &models.User{}, "username = ?", "backdoor"))
		})
	}
}

// An editor's parked capWrite request must not write once the account was
// demoted, disabled or deleted (#162).
func TestParkedTagCreateIsRefusedAfterRevocation(t *testing.T) {
	for _, change := range revokingChanges {
		if change.name == "demoted to user" {
			continue // a user may still create tags
		}
		t.Run(change.name, func(t *testing.T) {
			tc := setupAuthEnv(t)
			scope := &models.Group{Name: "parked-scope"}
			require.NoError(t, tc.DB.Create(scope).Error)
			editor := roleBearer(t, tc, models.RoleEditor)
			editorID := userIDByName(t, tc, "rb_editor")
			_, admin := adminBearerWithID(t, tc, "other-admin")

			send := parkPost(t, tc, editor, "/v1/tag")
			applyAccountChange(t, tc, admin, change, editorID, scope.ID)
			rec := send(`"Name":"parked-tag"}`)

			require.Equal(t, change.status, rec.Code, "parked tag: %s", rec.Body.String())
			require.Equal(t, int64(0), countRows(t, tc, &models.Tag{}, "name = ?", "parked-tag"))
		})
	}
}

// A change that leaves role, scope and enabled state alone does not refuse the
// parked request.
func TestParkedWritesSurviveAnUnrelatedAccountChange(t *testing.T) {
	tc := setupAuthEnv(t)
	parkedID, parked := adminBearerWithID(t, tc, "parked-admin")
	_, other := adminBearerWithID(t, tc, "other-admin")

	send := parkPost(t, tc, parked, "/v1/users")
	adminPost(t, tc, other, "/v1/user", fmt.Sprintf(`{"id":%d,"displayName":"Renamed"}`, parkedID))
	rec := send(`"username":"legit","password":"password1","role":"editor"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, int64(1), countRows(t, tc, &models.User{}, "username = ?", "legit"))

	send = parkPost(t, tc, parked, "/v1/tag")
	adminPost(t, tc, other, "/v1/user", fmt.Sprintf(`{"id":%d,"displayName":"Renamed again"}`, parkedID))
	rec = send(`"Name":"legit-tag"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

// An upload streams to its handler, so the account is re-read as its bytes
// arrive and once more after the body was parsed (#162). Both the short
// interval, where the late read itself is refused, and the default one, where
// the handler's own recheck after parsing refuses, answer 401 and store nothing.
func TestParkedUploadIsRefusedAfterTheAccountIsDisabled(t *testing.T) {
	t.Run("body read refused", func(t *testing.T) {
		shortenRecheckInterval(t)
		parkedUploadIsRefused(t, true)
	})
	t.Run("recheck after parsing refused", func(t *testing.T) { parkedUploadIsRefused(t, false) })
}

func parkedUploadIsRefused(t *testing.T, storageUntouched bool) {
	tc := setupAuthEnv(t)
	unpinConnections(t, tc)
	filesBefore := listFiles(t, tc.Fs)
	user := roleBearer(t, tc, models.RoleUser)
	userID := userIDByName(t, tc, "rb_user")
	_, admin := adminBearerWithID(t, tc, "other-admin")

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	require.NoError(t, mw.WriteField("Name", "parked-upload"))
	part, err := mw.CreateFormFile("resource", "parked.txt")
	require.NoError(t, err)
	_, err = part.Write([]byte("parked upload body"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	raw := body.String()

	send := parkPostAs(t, tc, user, "/v1/resource", mw.FormDataContentType(), raw[:10])
	adminPost(t, tc, admin, "/v1/user", fmt.Sprintf(`{"id":%d,"disabled":true}`, userID))
	rec := send(raw[10:])

	require.Equal(t, http.StatusUnauthorized, rec.Code, "parked upload: %s", rec.Body.String())
	require.Equal(t, int64(0), countRows(t, tc, &models.Resource{}, "name = ?", "parked-upload"))
	if storageUntouched {
		require.Equal(t, filesBefore, listFiles(t, tc.Fs), "a refused upload left bytes in storage")
	}
}
