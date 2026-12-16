package api_tests

import (
	"bytes"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/models"
	"mahresources/plugin_system"
	"mahresources/server"
	"mahresources/server/api_handlers"
)

func multipartFields(t *testing.T, fields map[string]string) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		require.NoError(t, mw.WriteField(k, v))
	}
	require.NoError(t, mw.Close())
	return buf.String(), mw.FormDataContentType()
}

func scopedAccessFlag(t *testing.T, tc *TestContext, name string) bool {
	t.Helper()
	var state models.PluginState
	require.NoError(t, tc.DB.Where("plugin_name = ?", name).First(&state).Error)
	return state.AllowScopedPrincipals
}

// The plugin admin handlers write through the unbound context, so only the
// middleware and the handler's own recheck stand between a parked multipart
// request and the mutation. The query string names the plugin and the setting,
// so a handler that ignores a failed form parse would still act on it. A route
// that is not an upload has its whole body read first and the account judged
// once after, so the pause before the rest of the body, shorter or longer than
// the streaming interval, changes nothing: the demoted admin is answered 403.
func TestParkedPluginScopedAccessIsRefusedAfterDemotion(t *testing.T) {
	for name, pause := range map[string]time.Duration{
		"short pause": 0,
		"long pause":  server.AccountRecheckInterval + 200*time.Millisecond,
	} {
		t.Run(name, func(t *testing.T) {
			tc := setupScheduleEnv(t, "recheckplug")
			unpinConnections(t, tc)
			parkedID, parked := adminBearerWithID(t, tc, "parked-admin")
			_, other := adminBearerWithID(t, tc, "other-admin")
			require.False(t, scopedAccessFlag(t, tc, "recheckplug"))

			body, ct := multipartFields(t, map[string]string{"allowed": "true"})
			send := parkRequestAs(t, tc, http.MethodPost, parked, "/v1/plugin/scopedAccess?name=recheckplug&allowed=true", ct, body[:20])
			time.Sleep(pause)
			adminPost(t, tc, other, "/v1/user", fmt.Sprintf(`{"id":%d,"role":"user"}`, parkedID))
			rec := send(body[20:])

			require.Equal(t, http.StatusForbidden, rec.Code, "parked scopedAccess: %s", rec.Body.String())
			require.False(t, scopedAccessFlag(t, tc, "recheckplug"), "the parked request changed plugin access")
		})
	}
}

// The same for a disabled account (401) and for the plugin disable route, which
// is not an upload either.
func TestParkedPluginDisableIsRefusedAfterTheAccountIsDisabled(t *testing.T) {
	tc := setupScheduleEnv(t, "recheckplug")
	unpinConnections(t, tc)
	parkedID, parked := adminBearerWithID(t, tc, "parked-admin")
	_, other := adminBearerWithID(t, tc, "other-admin")
	enabledBefore := tc.AppCtx.PluginManager().IsEnabled("recheckplug")

	body, ct := multipartFields(t, map[string]string{"note": "x"})
	send := parkRequestAs(t, tc, http.MethodPost, parked, "/v1/plugin/disable?name=recheckplug", ct, body[:20])
	adminPost(t, tc, other, "/v1/user", fmt.Sprintf(`{"id":%d,"disabled":true}`, parkedID))
	rec := send(body[20:])

	require.Equal(t, http.StatusUnauthorized, rec.Code, "parked disable: %s", rec.Body.String())
	require.Equal(t, enabledBefore, tc.AppCtx.PluginManager().IsEnabled("recheckplug"), "the parked request changed the plugin's state")
}

// A reset whose body is not an absent one must not fall through to the reset.
func TestSettingResetWithMalformedBodyIsRefused(t *testing.T) {
	tc := setupAuthEnv(t)
	admin := roleBearer(t, tc, models.RoleAdmin)
	h := map[string]string{"Accept": "application/json", "Content-Type": "application/json", "Authorization": admin}
	rr := doReq(tc, http.MethodPut, "/v1/admin/settings/max_upload_size", h, nil, strings.NewReader(`{"value":"1048576"}`))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	rr = doReq(tc, http.MethodDelete, "/v1/admin/settings/max_upload_size", h, nil, strings.NewReader(`{"reason":`))
	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	require.Equal(t, int64(1048576), tc.AppCtx.Settings().MaxUploadSize(), "a malformed reset body reset the setting")

	// An absent body is still a reset.
	rr = doReq(tc, http.MethodDelete, "/v1/admin/settings/max_upload_size", h, nil, nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.NotEqual(t, int64(1048576), tc.AppCtx.Settings().MaxUploadSize())
}

// A refused import parse stages nothing and submits no Job.
func TestRefusedImportParseStagesNothingAndSubmitsNoJob(t *testing.T) {
	tc := setupAuthEnv(t)
	unpinConnections(t, tc)
	parkedID, parked := adminBearerWithID(t, tc, "parked-admin")
	_, other := adminBearerWithID(t, tc, "other-admin")
	filesBefore := listFiles(t, tc.AppCtx.GetDefaultFs())
	var jobsBefore int64
	require.NoError(t, tc.DB.Model(&models.Job{}).Count(&jobsBefore).Error)

	body, ct := makeMultipartUpload(t, "file", "export.tar", bytes.Repeat([]byte("x"), 4096), nil)
	raw := body.String()
	send := parkRequestAs(t, tc, http.MethodPost, parked, "/v1/groups/import/parse", ct, raw[:20])
	adminPost(t, tc, other, "/v1/user", fmt.Sprintf(`{"id":%d,"role":"user"}`, parkedID))
	rec := send(raw[20:])

	require.Equal(t, http.StatusForbidden, rec.Code, "import parse: %s", rec.Body.String())
	require.Equal(t, filesBefore, listFiles(t, tc.AppCtx.GetDefaultFs()), "a refused parse staged an archive")
	var jobsAfter int64
	require.NoError(t, tc.DB.Model(&models.Job{}).Count(&jobsAfter).Error)
	require.Equal(t, jobsBefore, jobsAfter, "a refused parse submitted a Job")
}

// refusingDisable reports a fixed error from the disable.
type refusingDisable struct {
	*application_context.MahresourcesContext
	err error
}

func (d refusingDisable) SetPluginEnabled(string, bool) error { return d.err }

func disableAuditEntries(t *testing.T, tc *TestContext, name string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, tc.DB.Model(&models.LogEntry{}).
		Where("entity_type = ? AND entity_name = ? AND message = ?", "plugin", name, "Disabled plugin").Count(&n).Error)
	return n
}

// The audit records what the operation reported, not what IsEnabled looks like
// afterwards: a refusal is not a disable.
func TestPluginDisableAuditFollowsTheOperationOutcome(t *testing.T) {
	tc := setupScheduleEnv(t, "outcomeplug")
	call := func(err error) {
		h := api_handlers.GetPluginDisableHandler(refusingDisable{tc.AppCtx, err})
		req := httptest.NewRequest(http.MethodPost, "/v1/plugin/disable?name=outcomeplug", nil)
		req.Header.Set("Accept", "application/json")
		h(httptest.NewRecorder(), req)
	}

	call(fmt.Errorf("plugin %q: %w", "outcomeplug", plugin_system.ErrLoadInProgress))
	require.Zero(t, disableAuditEntries(t, tc, "outcomeplug"), "an in-flight enable refusal was audited as a disable")

	call(errors.New("some other refusal"))
	require.Zero(t, disableAuditEntries(t, tc, "outcomeplug"))

	call(fmt.Errorf("%w: %w", application_context.ErrPluginDisabledCleanupIncomplete, errors.New("revoke failed")))
	require.EqualValues(t, 1, disableAuditEntries(t, tc, "outcomeplug"), "a completed disable with incomplete cleanup is audited")

	call(nil)
	require.EqualValues(t, 2, disableAuditEntries(t, tc, "outcomeplug"))
}
