package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"mahresources/application_context"
	"mahresources/jobs"
	"mahresources/models"
)

// A Retry is refused up front, with the reason, when the download it would start
// targets a group the asker has since lost: accepted, it could only block at
// dispatch with no reason shown, and each Resume would block it again.
func TestRetryOfADownloadWhoseTargetLeftTheAskersScopeIsRefusedWithTheReason(t *testing.T) {
	tc := setupAuthEnv(t)
	installJobControlPlane(t, tc)
	before := &models.Group{Name: "retry-scope-before"}
	after := &models.Group{Name: "retry-scope-after"}
	for _, group := range []*models.Group{before, after} {
		if err := tc.DB.Create(group).Error; err != nil {
			t.Fatalf("create group: %v", err)
		}
	}
	user, err := tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "retry-scope-user", Password: "password1", Role: models.RoleUser, ScopeGroupId: &before.ID,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	raw, _, err := tc.AppCtx.CreateApiToken(user.ID, "t", nil)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + raw, "Accept": "application/json"}

	// A loopback address the fetch policy refuses, so the download fails at once.
	submitted := postJSON(tc, "/v1/download/submit",
		fmt.Sprintf(`{"URL":"http://127.0.0.1:9/retry-scope.bin","OwnerId":%d}`, before.ID), bearer)
	if submitted.Code != http.StatusAccepted {
		t.Fatalf("submit answered %d: %s", submitted.Code, submitted.Body.String())
	}
	var accepted struct {
		Jobs []struct {
			CanonicalJobID string `json:"canonicalJobId"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(submitted.Body.Bytes(), &accepted); err != nil || len(accepted.Jobs) != 1 {
		t.Fatalf("decode submit: %v: %s", err, submitted.Body.String())
	}
	jobID := accepted.Jobs[0].CanonicalJobID
	deadline := time.Now().Add(20 * time.Second)
	var failed jobs.Snapshot
	for time.Now().Before(deadline) {
		failed, err = tc.AppCtx.JobService().Get(jobs.Deps{DB: tc.DB}, jobs.Access{Administrator: true}, jobID)
		if err == nil && failed.State == jobs.StateFailed {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if failed.State != jobs.StateFailed {
		t.Fatalf("the download ended %s, want failed", failed.State)
	}

	if _, err := tc.AppCtx.UpdateUser(user.ID, &application_context.UserUpdate{
		ScopeGroupID: application_context.UserField[*uint]{Set: true, Value: &after.ID},
	}); err != nil {
		t.Fatalf("move the user's scope: %v", err)
	}

	retry := postJSON(tc, "/v1/jobs/"+jobID+"/commands/retry",
		fmt.Sprintf(`{"expectedVersion":%d,"idempotencyKey":"retry-after-scope-loss"}`, failed.Version), bearer)
	if retry.Code != http.StatusConflict {
		t.Fatalf("the retry answered %d, want 409: %s", retry.Code, retry.Body.String())
	}
	if !strings.Contains(retry.Body.String(), "outside your permitted scope") || !strings.Contains(retry.Body.String(), `"code":"refused"`) {
		t.Fatalf("the refusal does not say why: %s", retry.Body.String())
	}
	var successors int64
	if err := tc.DB.Model(&models.JobLink{}).Where("to_job_id = ?", jobID).Count(&successors).Error; err != nil {
		t.Fatalf("count successors: %v", err)
	}
	if successors != 0 {
		t.Fatalf("the refused retry created %d successors", successors)
	}
}

// Issue #184. The legacy retry routes resolve every queue-backed handle to its
// Job, and used to re-read every Job's stored input as a download's, so a failed
// import parse was refused with a 403 blaming a download for every caller. A
// non-download Job goes straight to the Job's own Retry, which applies the Kind's
// command facts: the owner gets a successor, and a confined owner is still
// refused (#126) with no successor.
func TestLegacyRetryRetriesAFailedImportParse(t *testing.T) {
	tc := setupAuthEnv(t)
	installJobControlPlane(t, tc)
	f := buildScopingFixture(t, tc)
	bearer, userID := plainUserBearer(t, tc, "legacy-retry-import-user")
	as := map[string]string{"Accept": "application/json", "Authorization": bearer}

	failedParse := func() (handle, canonicalID string) {
		t.Helper()
		handle, canonicalID = submitImportParseForTest(t, tc, map[string]string{"Authorization": bearer})
		if parsed := waitForCanonicalState(t, tc, canonicalID, "the parse to finish", func(s jobs.Snapshot) bool {
			return s.State.Terminal()
		}); parsed.State != jobs.StateSucceeded {
			t.Fatalf("the parse ended %s (%+v)", parsed.State, parsed.Failure)
		}
		if err := tc.DB.Model(&models.Job{}).Where("id = ?", canonicalID).Updates(map[string]any{
			"state": jobs.StateFailed, "failure_code": "import-parse-failed", "failure_class": jobs.FailureClassInternal,
		}).Error; err != nil {
			t.Fatalf("fail the parse: %v", err)
		}
		return handle, canonicalID
	}
	successors := func(canonicalID string) int64 {
		t.Helper()
		var n int64
		if err := tc.DB.Model(&models.JobLink{}).Where("to_job_id = ? AND type = ?", canonicalID, models.JobLinkRetryOf).Count(&n).Error; err != nil {
			t.Fatalf("count successors: %v", err)
		}
		return n
	}

	handle, canonicalID := failedParse()
	res := postJSON(tc, "/v1/jobs/retry", fmt.Sprintf(`{"id":%q}`, handle), as)
	if res.Code != http.StatusOK {
		t.Fatalf("the owner's legacy Retry of a failed import parse answered %d: %s", res.Code, res.Body.String())
	}
	var body struct {
		CanonicalJobID string `json:"canonicalJobId"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", res.Body.String(), err)
	}
	if body.CanonicalJobID == "" || body.CanonicalJobID == canonicalID || successors(canonicalID) != 1 {
		t.Fatalf("the Retry answered canonicalJobId %q with %d successors of %s, want one new successor",
			body.CanonicalJobID, successors(canonicalID), canonicalID)
	}

	// A failed group export takes the same route.
	exported := postJSON(tc, "/v1/groups/export", fmt.Sprintf(`{"rootGroupIds":[%d],"scope":{"subtree":true}}`, f.rootID), as)
	if exported.Code != http.StatusAccepted {
		t.Fatalf("export submit answered %d: %s", exported.Code, exported.Body.String())
	}
	var export struct {
		JobID          string `json:"jobId"`
		CanonicalJobID string `json:"canonicalJobId"`
	}
	if err := json.Unmarshal(exported.Body.Bytes(), &export); err != nil {
		t.Fatalf("decode %s: %v", exported.Body.String(), err)
	}
	waitForCanonicalState(t, tc, export.CanonicalJobID, "the export to finish", func(s jobs.Snapshot) bool { return s.State.Terminal() })
	if err := tc.DB.Model(&models.Job{}).Where("id = ?", export.CanonicalJobID).Updates(map[string]any{
		"state": jobs.StateFailed, "failure_code": "export-failed", "failure_class": jobs.FailureClassInternal,
	}).Error; err != nil {
		t.Fatalf("fail the export: %v", err)
	}
	if res := postJSON(tc, "/v1/download/retry", fmt.Sprintf(`{"id":%q}`, export.JobID), as); res.Code != http.StatusOK || successors(export.CanonicalJobID) != 1 {
		t.Fatalf("the owner's legacy Retry of a failed export answered %d: %s, with %d successors",
			res.Code, res.Body.String(), successors(export.CanonicalJobID))
	}

	handle, canonicalID = failedParse()
	if _, err := tc.AppCtx.UpdateUser(userID, &application_context.UserUpdate{
		ScopeGroupID: application_context.UserField[*uint]{Set: true, Value: &f.rootID},
	}); err != nil {
		t.Fatalf("confine the owner: %v", err)
	}
	for _, route := range []string{"/v1/jobs/retry", "/v1/download/retry"} {
		res := postJSON(tc, route, fmt.Sprintf(`{"id":%q}`, handle), as)
		// The import Kind's command facts withdraw Retry from a confined asker, so
		// the dispatch is refused as an unoffered command: HTTP 409, and the
		// message names the Job and the command, not a download.
		if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "does not offer retry") ||
			strings.Contains(res.Body.String(), "download") {
			t.Errorf("a confined owner's legacy Retry through %s answered %d: %s, want 409 with %q and no mention of a download",
				route, res.Code, res.Body.String(), "does not offer retry")
		}
	}
	if n := successors(canonicalID); n != 0 {
		t.Fatalf("the refused Retries created %d successors", n)
	}
}
