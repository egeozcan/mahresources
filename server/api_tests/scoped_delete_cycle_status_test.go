package api_tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mahresources/models"
)

// ErrScopedDeleteCycle (the stored hierarchy loops through the group a
// group-limited account deletes) answers 409, single and bulk.
func TestScopedDeleteCycleAnswers409(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(map[bool]string{false: "single", true: "bulk"}[bulk], func(t *testing.T) {
			tc := setupAuthEnv(t)
			r := &models.Group{Name: "cyc-root"}
			c := &models.Group{Name: "cyc-child"}
			for _, g := range []*models.Group{r, c} {
				if err := tc.DB.Create(g).Error; err != nil {
					t.Fatal(err)
				}
			}
			tc.DB.Model(&models.Group{}).Where("id = ?", c.ID).Update("owner_id", r.ID)
			tc.DB.Model(&models.Group{}).Where("id = ?", r.ID).Update("owner_id", c.ID)

			bearer := scopedUserBearer(t, tc, r.ID)
			var rr *httptest.ResponseRecorder
			if bulk {
				h := map[string]string{"Accept": "application/json", "Content-Type": "application/json", "Authorization": bearer}
				rr = doReq(tc, http.MethodPost, "/v1/groups/delete", h, nil, strings.NewReader(fmt.Sprintf(`{"ID":[%d]}`, c.ID)))
			} else {
				h := map[string]string{"Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded", "Authorization": bearer}
				rr = doReq(tc, http.MethodPost, "/v1/group/delete", h, nil, strings.NewReader(url.Values{"ID": {fmt.Sprint(c.ID)}}.Encode()))
			}
			if rr.Code != http.StatusConflict {
				t.Fatalf("scoped delete over a cyclic ancestry = %d %s, want 409", rr.Code, rr.Body.String())
			}
			var n int64
			tc.DB.Model(&models.Group{}).Where("id = ?", c.ID).Count(&n)
			if n != 1 {
				t.Fatal("C was deleted despite the refusal")
			}
		})
	}
}
