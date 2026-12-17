package api_tests

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"mahresources/models"
)

// A native thumbnail-clear form carries the resource id in its urlencoded body
// and the CSRF token beside it. resourceIDFromRequest reads r.Form without
// parsing, so the middleware must leave the body-token path's form parsed, as
// master's PostFormValue did (#98).
func TestCSRF_PreviewClearReadsIDFromBodyForm(t *testing.T) {
	tc := setupAuthEnv(t)
	cookie, token := loginCookieAndCSRF(t, tc)
	cat := &models.ResourceCategory{Name: "clear-cat"}
	if err := tc.DB.Create(cat).Error; err != nil {
		t.Fatal(err)
	}
	res := &models.Resource{Name: "clear-me", ResourceCategoryId: cat.ID}
	if err := tc.DB.Create(res).Error; err != nil {
		t.Fatal(err)
	}
	body := "csrf_token=" + token + "&id=" + strconv.FormatUint(uint64(res.ID), 10)
	rr := doReq(tc, http.MethodPost, "/v1/resource/preview/clear",
		map[string]string{"Content-Type": urlEncoded, "Accept": "application/json"},
		[]*http.Cookie{cookie}, strings.NewReader(body))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rr.Code, rr.Body.String())
	}
}
