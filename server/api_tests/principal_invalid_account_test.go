package api_tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/models"
)

// invalidAccountFixture seeds a group the account is meant to be confined to, an
// unrelated group with a note and a resource in it, and an account with a token.
type invalidAccountFixture struct {
	tc      *TestContext
	user    *models.User
	headers map[string]string
}

func newInvalidAccountFixture(t *testing.T, role models.Role) invalidAccountFixture {
	t.Helper()
	tc := setupAuthEnv(t)
	root := models.Group{Name: "invalid-account-root"}
	outside := models.Group{Name: "invalid-account-outside"}
	require.NoError(t, tc.DB.Create(&root).Error)
	require.NoError(t, tc.DB.Create(&outside).Error)
	outsideID := outside.ID
	require.NoError(t, tc.DB.Create(&models.Note{Name: "secret-outside-note", OwnerId: &outsideID}).Error)
	require.NoError(t, tc.DB.Create(&models.Resource{Name: "secret-outside-resource", OwnerId: &outsideID, ResourceCategoryId: tc.AppCtx.DefaultResourceCategoryID}).Error)

	user, err := tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "invalid-account", Password: "password1", Role: role, ScopeGroupId: &root.ID,
	})
	require.NoError(t, err)
	token, _, err := tc.AppCtx.CreateApiToken(user.ID, "invalid", nil)
	require.NoError(t, err)
	return invalidAccountFixture{
		tc:      tc,
		user:    user,
		headers: map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json", "Accept": "application/json"},
	}
}

// rawUserUpdate writes a users column the way a restore or a direct SQL edit
// would: past every application check, with foreign keys off (the harness pins
// one connection, so the pragma holds for the statement).
func rawUserUpdate(t *testing.T, tc *TestContext, sql string, args ...any) {
	t.Helper()
	require.NoError(t, tc.DB.Exec("PRAGMA foreign_keys = OFF").Error)
	require.NoError(t, tc.DB.Exec(sql, args...).Error)
	require.NoError(t, tc.DB.Exec("PRAGMA foreign_keys = ON").Error)
}

func requireNoOutsideRows(t *testing.T, label string, code int, body string) {
	t.Helper()
	require.NotContains(t, body, "secret-outside", "%s (%d) leaked an out-of-scope row: %s", label, code, body)
}

// An account row whose role is not one of the four known roles must not
// authenticate as an unscoped reader (#142). A mistyped, legacy or empty role is
// refused at authentication.
func TestInvalidRoleAccountIsNotAuthenticated(t *testing.T) {
	for _, role := range []string{"Guest", "viewer", ""} {
		t.Run("role="+role, func(t *testing.T) {
			f := newInvalidAccountFixture(t, models.RoleGuest)
			rawUserUpdate(t, f.tc, "UPDATE users SET role = ?, scope_group_id = NULL WHERE id = ?", role, f.user.ID)

			for _, path := range []string{"/v1/notes", "/v1/resources", "/v1/groups", "/v1/auth/me"} {
				rr := doReq(f.tc, http.MethodGet, path, f.headers, nil, nil)
				require.Equal(t, http.StatusUnauthorized, rr.Code, "%s: %s", path, rr.Body.String())
				requireNoOutsideRows(t, path, rr.Code, rr.Body.String())
			}
			body, _ := json.Marshal(map[string]any{"query": `type = "note"`})
			rr := doReq(f.tc, http.MethodPost, "/v1/mrql", f.headers, nil, bytes.NewReader(body))
			require.Equal(t, http.StatusUnauthorized, rr.Code, rr.Body.String())
			requireNoOutsideRows(t, "mrql", rr.Code, rr.Body.String())
		})
	}
}

// A user whose scope group id is 0 is refused at authentication, and sees
// nothing on any read path: MRQL must not read 0 as "not confined" (#142).
func TestScopeGroupZeroDeniesMRQL(t *testing.T) {
	f := newInvalidAccountFixture(t, models.RoleUser)
	rawUserUpdate(t, f.tc, "UPDATE users SET scope_group_id = 0 WHERE id = ?", f.user.ID)

	rr0 := doReq(f.tc, http.MethodGet, "/v1/auth/me", f.headers, nil, nil)
	require.Equal(t, http.StatusUnauthorized, rr0.Code, rr0.Body.String())

	for _, path := range []string{"/v1/notes", "/v1/resources", "/v1/groups", "/v1/search?q=secret"} {
		rr := doReq(f.tc, http.MethodGet, path, f.headers, nil, nil)
		requireNoOutsideRows(t, path, rr.Code, rr.Body.String())
	}
	for _, query := range []string{`type = "note"`, `type = "resource"`, `type = "group"`, `name ~ "secret"`} {
		body, _ := json.Marshal(map[string]any{"query": query})
		for _, endpoint := range []string{"/v1/mrql", "/v1/mrql/export?format=json"} {
			rr := doReq(f.tc, http.MethodPost, endpoint, f.headers, nil, bytes.NewReader(body))
			requireNoOutsideRows(t, endpoint+" "+query, rr.Code, rr.Body.String())
		}
	}

	saved, err := f.tc.AppCtx.CreateSavedMRQLQuery("zero-scope-saved", `type = "note"`, "")
	require.NoError(t, err)
	rr := doReq(f.tc, http.MethodPost, "/v1/mrql/saved/run?id="+itoa(int(saved.ID)), f.headers, nil, nil)
	requireNoOutsideRows(t, "saved run", rr.Code, rr.Body.String())
}

// Password login must not mint a session for an account whose stored role is not
// a known one: every later request would be refused (R1-9).
func TestInvalidRoleAccountCannotLogIn(t *testing.T) {
	f := newInvalidAccountFixture(t, models.RoleGuest)
	rawUserUpdate(t, f.tc, "UPDATE users SET role = 'viewer', scope_group_id = NULL WHERE id = ?", f.user.ID)

	rr := doReq(f.tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil,
		bytes.NewReader([]byte(`{"username":"invalid-account","password":"password1"}`)))
	require.Equal(t, http.StatusUnauthorized, rr.Code, rr.Body.String())
	var sessions, signedIn int64
	require.NoError(t, f.tc.DB.Model(&models.Session{}).Where("user_id = ?", f.user.ID).Count(&sessions).Error)
	require.Zero(t, sessions)
	require.NoError(t, f.tc.DB.Model(&models.LogEntry{}).Where("message = ?", "Signed in").Count(&signedIn).Error)
	require.Zero(t, signedIn)
}

// An editor or admin row carrying a scope group (zero included) is not
// group-limited: it reads the whole library through MRQL like any editor, and its
// writes are not refused as an account change.
func TestStoredScopeDoesNotConfineUnscopedRoles(t *testing.T) {
	for _, role := range []models.Role{models.RoleEditor, models.RoleAdmin} {
		t.Run(string(role), func(t *testing.T) {
			f := newInvalidAccountFixture(t, role)
			rawUserUpdate(t, f.tc, "UPDATE users SET scope_group_id = 0 WHERE id = ?", f.user.ID)
			body, _ := json.Marshal(map[string]any{"query": `type = "note"`})
			rr := doReq(f.tc, http.MethodPost, "/v1/mrql", f.headers, nil, bytes.NewReader(body))
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			require.Contains(t, rr.Body.String(), "secret-outside-note")
			rr = doReq(f.tc, http.MethodPost, "/v1/tag", f.headers, nil, bytes.NewReader([]byte(`{"Name":"stored-scope-tag"}`)))
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		})
	}
}
