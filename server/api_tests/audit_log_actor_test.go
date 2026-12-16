package api_tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server"
)

// lastLog returns the newest log entry matching the filter, failing when none
// does.
func lastLog(t *testing.T, tc *TestContext, where string, args ...any) models.LogEntry {
	t.Helper()
	var entry models.LogEntry
	err := tc.DB.Where(where, args...).Order("id desc").First(&entry).Error
	require.NoError(t, err, "no log entry where %s %v", where, args)
	return entry
}

func requireActor(t *testing.T, entry models.LogEntry, id uint, username string) {
	t.Helper()
	require.NotNil(t, entry.UserID, "entry %d (%s %s) names no account", entry.ID, entry.Action, entry.Message)
	require.Equal(t, id, *entry.UserID, "entry %d (%s %s)", entry.ID, entry.Action, entry.Message)
	require.Equal(t, username, entry.Username, "entry %d (%s %s)", entry.ID, entry.Action, entry.Message)
}

// The activity log names the account behind each change, and records sign-ins,
// sign-outs, rejected logins, account administration, API tokens, plugin
// administration and settings changes (#110).
func TestAuditLogNamesTheActingAccount(t *testing.T) {
	tc := setupScheduleEnv(t, "auditplug")
	// Disabling a plugin revokes its command work, which needs the runtime.
	require.NoError(t, tc.AppCtx.StartPluginCommands(context.Background(), pluginCommandHistorySettings{
		root: t.TempDir(), commandPath: t.TempDir(),
	}))
	t.Cleanup(func() { require.NoError(t, tc.AppCtx.StopPluginCommands()) })
	// The harness leaves the settings auditor unset; main.go sets this one.
	tc.AppCtx.Settings().SetAuditor(application_context.NewContextAuditor(tc.AppCtx))
	admin := roleBearer(t, tc, models.RoleAdmin)

	// An admin creates alice, an admin too.
	rr := doReq(tc, http.MethodPost, "/v1/users", map[string]string{
		"Accept": "application/json", "Content-Type": "application/json", "Authorization": admin,
	}, nil, strings.NewReader(`{"username":"alice","password":"alicepw12","role":"admin"}`))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	aliceID := userIDByName(t, tc, "alice")
	adminID := userIDByName(t, tc, "rb_admin")
	created := lastLog(t, tc, "entity_type = ? AND action = ? AND entity_id = ?", "user", models.LogActionCreate, aliceID)
	requireActor(t, created, adminID, "rb_admin")
	require.NotContains(t, string(created.Details), "alicepw12")
	require.NotContains(t, strings.ToLower(string(created.Details)), "hash")

	// A rejected login is a warning naming the attempted username and no account.
	rr = doReq(tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil,
		strings.NewReader(`{"username":"alice","password":"wrong-password"}`))
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	rejected := lastLog(t, tc, "action = ?", models.LogActionLogin)
	require.Equal(t, models.LogLevelWarning, rejected.Level)
	require.Equal(t, "alice", rejected.EntityName)
	require.Nil(t, rejected.UserID)
	require.NotContains(t, string(rejected.Details), "wrong-password")

	// A successful login names alice.
	login := doReq(tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil,
		strings.NewReader(`{"username":"alice","password":"alicepw12"}`))
	require.Equal(t, http.StatusOK, login.Code, login.Body.String())
	cookie := sessionCookie(t, login)
	signedIn := lastLog(t, tc, "action = ?", models.LogActionLogin)
	require.Equal(t, models.LogLevelInfo, signedIn.Level)
	requireActor(t, signedIn, aliceID, "alice")

	// alice mints a token through the API and acts with it, behind a forged
	// X-Forwarded-For. The entries still name alice.
	csrf := csrfFor(t, tc, cookie)
	rr = doReq(tc, http.MethodPost, "/v1/account/tokens", map[string]string{
		"Accept": "application/json", "Content-Type": "application/json", "X-CSRF-Token": csrf,
	}, []*http.Cookie{cookie}, strings.NewReader(`{"name":"audit"}`))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var minted struct {
		Token string `json:"token"`
		ID    uint   `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &minted))
	requireActor(t, lastLog(t, tc, "entity_type = ? AND action = ? AND entity_id = ?", "api_token", models.LogActionCreate, minted.ID), aliceID, "alice")

	alice := "Bearer " + minted.Token
	const forged = "203.0.113.99"
	asAlice := func(method, path, contentType, body string) {
		t.Helper()
		h := map[string]string{"Accept": "application/json", "Authorization": alice, "X-Forwarded-For": forged}
		if contentType != "" {
			h["Content-Type"] = contentType
		}
		rr := doReq(tc, method, path, h, nil, strings.NewReader(body))
		require.Equal(t, http.StatusOK, rr.Code, "%s %s: %s", method, path, rr.Body.String())
	}

	// User administration: create bob, then change his role.
	asAlice(http.MethodPost, "/v1/users", "application/json", `{"username":"bob","password":"bobpw1234","role":"user"}`)
	bobID := userIDByName(t, tc, "bob")
	requireActor(t, lastLog(t, tc, "entity_type = ? AND action = ? AND entity_id = ?", "user", models.LogActionCreate, bobID), aliceID, "alice")
	asAlice(http.MethodPost, "/v1/user", "application/json", fmt.Sprintf(`{"id":%d,"role":"editor"}`, bobID))
	roleChange := lastLog(t, tc, "entity_type = ? AND action = ? AND entity_id = ?", "user", models.LogActionUpdate, bobID)
	requireActor(t, roleChange, aliceID, "alice")
	require.NotEqual(t, forged, roleChange.IPAddress, "X-Forwarded-For is ignored without TRUST_PROXY_HEADERS")
	var changes struct {
		Changes map[string]struct {
			From any `json:"from"`
			To   any `json:"to"`
		} `json:"changes"`
	}
	require.NoError(t, json.Unmarshal(roleChange.Details, &changes))
	require.Equal(t, "user", changes.Changes["role"].From)
	require.Equal(t, "editor", changes.Changes["role"].To)
	require.NotContains(t, changes.Changes, "username", "only changed fields are listed")

	// An admin password reset records that the password changed, never the password.
	asAlice(http.MethodPost, "/v1/user", "application/json", fmt.Sprintf(`{"id":%d,"password":"bobnewpw99"}`, bobID))
	reset := lastLog(t, tc, "entity_type = ? AND action = ? AND entity_id = ?", "user", models.LogActionUpdate, bobID)
	requireActor(t, reset, aliceID, "alice")
	require.Contains(t, string(reset.Details), `"passwordChanged":true`)
	require.NotContains(t, string(reset.Details), "bobnewpw99")

	// Plugin administration.
	asAlice(http.MethodPost, "/v1/plugin/enable", "application/x-www-form-urlencoded", "name=auditplug")
	enabled := lastLog(t, tc, "entity_type = ? AND entity_name = ?", "plugin", "auditplug")
	requireActor(t, enabled, aliceID, "alice")
	require.Equal(t, "Enabled plugin", enabled.Message)
	asAlice(http.MethodPost, "/v1/plugin/scopedAccess", "application/x-www-form-urlencoded", "name=auditplug&allowed=true")
	scoped := lastLog(t, tc, "entity_type = ? AND entity_name = ?", "plugin", "auditplug")
	requireActor(t, scoped, aliceID, "alice")
	require.Contains(t, string(scoped.Details), `"allowScopedPrincipals":true`)
	asAlice(http.MethodPost, "/v1/plugin/disable", "application/x-www-form-urlencoded", "name=auditplug")
	disabled := lastLog(t, tc, "entity_type = ? AND entity_name = ?", "plugin", "auditplug")
	requireActor(t, disabled, aliceID, "alice")
	require.Equal(t, "Disabled plugin", disabled.Message)

	// Content writes.
	asAlice(http.MethodPost, "/v1/note", "application/json", `{"Name":"audited note"}`)
	note := lastLog(t, tc, "entity_type = ? AND action = ?", "note", models.LogActionCreate)
	requireActor(t, note, aliceID, "alice")
	asAlice(http.MethodPost, "/v1/note", "application/json", fmt.Sprintf(`{"ID":%d,"Name":"audited note 2"}`, *note.EntityID))
	requireActor(t, lastLog(t, tc, "entity_type = ? AND action = ?", "note", models.LogActionUpdate), aliceID, "alice")
	asAlice(http.MethodPost, fmt.Sprintf("/v1/note/delete?Id=%d", *note.EntityID), "", "")
	requireActor(t, lastLog(t, tc, "entity_type = ? AND action = ?", "note", models.LogActionDelete), aliceID, "alice")

	// A runtime setting.
	asAlice(http.MethodPut, "/v1/admin/settings/max_upload_size", "application/json", `{"value":"1048576","reason":"audit"}`)
	setting := lastLog(t, tc, "entity_type = ? AND entity_name = ?", "runtime_setting", "max_upload_size")
	requireActor(t, setting, aliceID, "alice")

	// Revoking the token.
	asAlice(http.MethodPost, fmt.Sprintf("/v1/account/tokens/delete?id=%d", minted.ID), "", "")
	requireActor(t, lastLog(t, tc, "entity_type = ? AND action = ? AND entity_id = ?", "api_token", models.LogActionDelete, minted.ID), aliceID, "alice")

	// The log can be filtered by account.
	rr = doReq(tc, http.MethodGet, "/v1/logs?username=alice", map[string]string{"Accept": "application/json", "Authorization": admin}, nil, nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var listed struct {
		Logs []models.LogEntry `json:"logs"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &listed))
	require.NotEmpty(t, listed.Logs)
	for _, e := range listed.Logs {
		require.Equal(t, "alice", e.Username)
	}
	rr = doReq(tc, http.MethodGet, fmt.Sprintf("/v1/logs?userId=%d", adminID), map[string]string{"Accept": "application/json", "Authorization": admin}, nil, nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	listed.Logs = nil
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &listed))
	require.NotEmpty(t, listed.Logs)
	for _, e := range listed.Logs {
		require.NotNil(t, e.UserID)
		require.Equal(t, adminID, *e.UserID)
	}

	// The list and detail pages show the account.
	page := doReq(tc, http.MethodGet, "/logs?Username=alice", map[string]string{"Accept": "text/html", "Authorization": admin}, nil, nil)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), fmt.Sprintf(`href="/logs?UserID=%d"`, aliceID))
	detail := doReq(tc, http.MethodGet, fmt.Sprintf("/log?id=%d", setting.ID), map[string]string{"Accept": "text/html", "Authorization": admin}, nil, nil)
	require.Equal(t, http.StatusOK, detail.Code)
	require.Contains(t, detail.Body.String(), fmt.Sprintf("(#%d)", aliceID))

	// Signing out names alice.
	rr = doReq(tc, http.MethodPost, "/v1/auth/logout", map[string]string{"X-CSRF-Token": csrf}, []*http.Cookie{cookie}, nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	requireActor(t, lastLog(t, tc, "action = ?", models.LogActionLogout), aliceID, "alice")

	// A write with no request behind it names no account.
	tag, err := tc.AppCtx.CreateTag(&query_models.TagCreator{Name: "context-less"})
	require.NoError(t, err)
	contextless := lastLog(t, tc, "entity_type = ? AND action = ? AND entity_id = ?", "tag", models.LogActionCreate, tag.ID)
	require.Nil(t, contextless.UserID)
	require.Empty(t, contextless.Username)
}

// An administrator who demotes their own account still gets an audit entry for
// it: the entry describes a committed change, so the request's account binding
// (which refuses writes once the account changed) must not refuse it.
func TestAuditEntrySurvivesDemotingYourself(t *testing.T) {
	tc := setupAuthEnv(t)
	_ = roleBearer(t, tc, models.RoleAdmin) // keeps an admin after the demotion
	selfID, self := adminBearerWithID(t, tc, "self-demoter")
	adminPost(t, tc, self, "/v1/user", fmt.Sprintf(`{"id":%d,"role":"user"}`, selfID))
	entry := lastLog(t, tc, "entity_type = ? AND action = ? AND entity_id = ?", "user", models.LogActionUpdate, selfID)
	requireActor(t, entry, selfID, "self-demoter")
	require.Contains(t, string(entry.Details), `"to":"user"`)
}

// A rejected login on the public route names nobody even when the request
// already carries a principal, and a logout names the session's own account and
// is logged only once the session was revoked (R1-11, R1-12).
func TestRejectedLoginAndLogoutNameTheRightAccount(t *testing.T) {
	tc := setupAuthEnv(t)
	adminBearerHeader := roleBearer(t, tc, models.RoleAdmin)
	_, err := tc.AppCtx.CreateUser(&application_context.UserInput{Username: "carol", Password: "carolpw12", Role: models.RoleEditor})
	require.NoError(t, err)
	carolID := userIDByName(t, tc, "carol")

	rr := doReq(tc, http.MethodPost, "/v1/auth/login", map[string]string{
		"Content-Type": "application/json", "Authorization": adminBearerHeader,
	}, nil, strings.NewReader(`{"username":"carol","password":"wrong-password"}`))
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	rejected := lastLog(t, tc, "action = ? AND level = ?", models.LogActionLogin, models.LogLevelWarning)
	require.Nil(t, rejected.UserID, "a rejected login inherited the request's principal")
	require.Empty(t, rejected.Username)

	login := doReq(tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil,
		strings.NewReader(`{"username":"carol","password":"carolpw12"}`))
	require.Equal(t, http.StatusOK, login.Code, login.Body.String())
	cookie := sessionCookie(t, login)
	csrf := csrfFor(t, tc, cookie)

	// carol's cookie beside the admin's bearer token: the entry names carol.
	rr = doReq(tc, http.MethodPost, "/v1/auth/logout", map[string]string{
		"Accept": "application/json", "X-CSRF-Token": csrf, "Authorization": adminBearerHeader,
	}, []*http.Cookie{cookie}, nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	out := lastLog(t, tc, "action = ?", models.LogActionLogout)
	requireActor(t, out, carolID, "carol")
	var sessions int64
	require.NoError(t, tc.DB.Model(&models.Session{}).Where("user_id = ?", carolID).Count(&sessions).Error)
	require.Zero(t, sessions)
}

func rejectedLoginRows(t *testing.T, tc *TestContext) []models.LogEntry {
	t.Helper()
	var rows []models.LogEntry
	require.NoError(t, tc.DB.Where("action = ? AND level = ?", models.LogActionLogin, models.LogLevelWarning).Order("id asc").Find(&rows).Error)
	return rows
}

func rejectLogin(t *testing.T, tc *TestContext, username string) {
	t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":"wrong-password"}`, username)
	rr := doReq(tc, http.MethodPost, "/v1/auth/login", map[string]string{"Content-Type": "application/json"}, nil, strings.NewReader(body))
	require.Equal(t, http.StatusUnauthorized, rr.Code)
}

// With the default configuration (login throttling off) repeated refusals of
// one username from one address write one row per minute, and the next row
// reports how many were folded in (#110).
func TestRejectedLoginAuditIsBoundedByDefault(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	prev := server.RejectedLoginClock
	server.RejectedLoginClock = func() time.Time { return now }
	t.Cleanup(func() { server.RejectedLoginClock = prev })

	tc := setupAuthEnv(t)
	before := len(rejectedLoginRows(t, tc))
	for i := 0; i < 50; i++ {
		rejectLogin(t, tc, "mallory")
	}
	rows := rejectedLoginRows(t, tc)
	require.Len(t, rows, before+1)
	require.Empty(t, rows[before].EntityName, "mallory has no account, so the username is not stored")

	now = now.Add(61 * time.Second)
	rejectLogin(t, tc, "mallory")
	rows = rejectedLoginRows(t, tc)
	require.Len(t, rows, before+2)
	require.JSONEq(t, `{"suppressedSinceLastEntry":49}`, string(rows[before+1].Details))
	require.Contains(t, rows[before+1].Message, "49")
}

func TestRejectedLoginAuditGlobalCap(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	prev := server.RejectedLoginClock
	server.RejectedLoginClock = func() time.Time { return now }
	t.Cleanup(func() { server.RejectedLoginClock = prev })

	tc := setupAuthEnv(t)
	before := len(rejectedLoginRows(t, tc))
	for i := 0; i < 70; i++ {
		rejectLogin(t, tc, fmt.Sprintf("probe%d", i))
	}
	require.Len(t, rejectedLoginRows(t, tc), before+60)

	now = now.Add(61 * time.Second)
	rejectLogin(t, tc, "probe-after")
	rows := rejectedLoginRows(t, tc)
	require.Len(t, rows, before+61)
	require.JSONEq(t, `{"suppressedOtherAttempts":10}`, string(rows[before+60].Details))
}

// SQLite does not enforce users.username's size, so a long name can exist; the
// audit rows keep it whole and the exact username filter finds them (R2-13).
func TestAuditKeepsAFullLengthUsername(t *testing.T) {
	tc := setupAuthEnv(t)
	long := strings.Repeat("u", 150)
	require.NoError(t, tc.DB.Create(&models.User{Username: long, PasswordHash: "x", Role: models.RoleAdmin}).Error)
	bearer := roleBearerNamed(t, tc, long)
	rr := doReq(tc, http.MethodPost, "/v1/tag", map[string]string{
		"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer,
	}, nil, strings.NewReader(`{"name":"long-name-audit"}`))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	rr = doReq(tc, http.MethodGet, "/v1/logs?username="+long, map[string]string{"Accept": "application/json", "Authorization": bearer}, nil, nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "long-name-audit")
}

// People paste passwords into the username field. A refused sign-in for a
// username no account has records no username at all; one for an existing
// account names that account by its stored username and id (#110 review).
func TestRejectedLoginStoresOnlyExistingUsernames(t *testing.T) {
	tc := setupAuthEnv(t)
	_, err := tc.AppCtx.CreateUser(&application_context.UserInput{Username: "dave", Password: "davepw1234", Role: models.RoleUser})
	require.NoError(t, err)
	daveID := userIDByName(t, tc, "dave")

	rejectLogin(t, tc, "Hunter2-pasted-password!")
	unknown := lastLog(t, tc, "action = ? AND level = ?", models.LogActionLogin, models.LogLevelWarning)
	require.Empty(t, unknown.EntityName, "an unknown username was stored")
	require.Nil(t, unknown.EntityID)
	require.Contains(t, unknown.Message, "unknown username")
	var leaked int64
	require.NoError(t, tc.DB.Model(&models.LogEntry{}).Where("entity_name LIKE ? OR message LIKE ? OR CAST(details AS TEXT) LIKE ?",
		"%Hunter2%", "%Hunter2%", "%Hunter2%").Count(&leaked).Error)
	require.Zero(t, leaked, "the attempted username reached the log")

	rejectLogin(t, tc, "dave")
	known := lastLog(t, tc, "action = ? AND level = ?", models.LogActionLogin, models.LogLevelWarning)
	require.Equal(t, "dave", known.EntityName)
	require.NotNil(t, known.EntityID)
	require.Equal(t, daveID, *known.EntityID)
	require.Nil(t, known.UserID, "a refused sign-in names no acting account")
}
