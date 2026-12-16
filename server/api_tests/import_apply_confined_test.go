package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"mahresources/jobs"
	"mahresources/models"
)

// #113, remaining problem 1: POST /v1/imports/{id}/apply binds its principal
// before it reads the body. An account that was unscoped when it opened the
// request and was confined to a group while the body was parked must not have
// its import applied: group import is refused to a group-limited account, and
// applying it on the stale, unconfined binding writes outside the new scope.
func TestImportApply_ParkedRequestCannotOutliveConfinement(t *testing.T) {
	tc := setupAuthEnv(t)
	installJobControlPlane(t, tc)
	admin := roleBearer(t, tc, models.RoleAdmin)
	bearer, userID := plainUserBearer(t, tc, "import-confined")
	scope := &models.Group{Name: "import-confined-scope"}
	if err := tc.DB.Create(scope).Error; err != nil {
		t.Fatalf("create scope group: %v", err)
	}

	handle, canonicalID := submitImportParseForTest(t, tc, map[string]string{"Authorization": bearer})
	waitForCanonicalState(t, tc, canonicalID, "the parse to finish", func(s jobs.Snapshot) bool {
		return s.State == jobs.StateSucceeded
	})

	send := parkPost(t, tc, bearer, "/v1/imports/"+handle+"/apply")
	adminPost(t, tc, admin, "/v1/user", fmt.Sprintf(`{"id":%d,"role":"user","scopeGroupId":%d}`, userID, scope.ID))
	rec := send(`}`)

	if rec.Code == http.StatusAccepted {
		var applied struct {
			CanonicalJobID string `json:"canonicalJobId"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &applied); err != nil || applied.CanonicalJobID == "" {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
		snap := waitForCanonicalState(t, tc, applied.CanonicalJobID, "the apply to settle", func(s jobs.Snapshot) bool {
			return s.State.Terminal() || s.State == jobs.StateBlocked
		})
		if snap.State == jobs.StateSucceeded {
			t.Fatal("the parked apply ran after its account was confined")
		}
	}
	var n int64
	tc.DB.Model(&models.Group{}).Where("name = ?", "BridgeImported").Count(&n)
	if n != 0 {
		t.Fatalf("the parked apply created %d group(s) after its account was confined", n)
	}
}
