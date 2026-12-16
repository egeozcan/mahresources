package api_tests

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mahresources/models"
)

// #113, the parse counterpart of TestImportApply_ParkedRequestCannotOutliveConfinement:
// POST /v1/groups/import/parse binds its principal before it reads the upload.
// An account confined while the body was parked must have its parse refused by
// the request's account re-check, not run on the stale, unconfined binding.
func TestImportParse_ParkedRequestCannotOutliveConfinement(t *testing.T) {
	tc := setupAuthEnv(t)
	installJobControlPlane(t, tc)
	admin := roleBearer(t, tc, models.RoleAdmin)
	bearer, userID := plainUserBearer(t, tc, "import-parse-confined")
	scope := &models.Group{Name: "import-parse-confined-scope"}
	if err := tc.DB.Create(scope).Error; err != nil {
		t.Fatalf("create scope group: %v", err)
	}

	body, contentType := importMultipartForTest(t, importTarForTest(t))
	raw := body.String()
	pr, pw := io.Pipe()
	req := httptest.NewRequest(http.MethodPost, "/v1/groups/import/parse", pr)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", bearer)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tc.Router.ServeHTTP(rec, req)
	}()
	write := func(chunk string) {
		t.Helper()
		wrote := make(chan error, 1)
		go func() {
			_, err := pw.Write([]byte(chunk))
			wrote <- err
		}()
		select {
		case err := <-wrote:
			if err != nil {
				t.Fatalf("write parked body: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("the handler never read the parked body")
		}
	}
	// An unbuffered pipe write returns once the handler has read it, so the
	// handler has bound its principal and is waiting for the rest.
	write(raw[:2])

	adminPost(t, tc, admin, "/v1/user", fmt.Sprintf(`{"id":%d,"role":"user","scopeGroupId":%d}`, userID, scope.ID))
	write(raw[2:])
	_ = pw.Close()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the parked parse never completed")
	}

	// The request's account re-check (#162) refuses the parked write before
	// the handler admits it, so no parse Job runs on the stale binding.
	if rec.Code != http.StatusForbidden {
		t.Fatalf("the parked parse answered %d, want 403: %s", rec.Code, rec.Body.String())
	}
}
