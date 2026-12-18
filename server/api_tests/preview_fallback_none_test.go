package api_tests

import (
	"net/http"
	"strconv"
	"testing"

	"mahresources/models"
)

// fallback=none lets a caller draw its own placeholder: a resource with no
// preview answers 404 (and, like the placeholder redirect, is never cached)
// instead of the 307 to the generic file placeholder.
func TestPreviewFallbackNoneAnswers404InsteadOfPlaceholder(t *testing.T) {
	tc := SetupTestEnv(t)
	res := &models.Resource{Name: "coverless", Hash: "fallbacknonehash", ContentType: "audio/mpeg", Location: "missing/coverless.mp3"}
	if err := tc.DB.Create(res).Error; err != nil {
		t.Fatal(err)
	}
	base := "/v1/resource/preview?id=" + strconv.Itoa(int(res.ID)) + "&width=600"

	plain := tc.MakeRequest(http.MethodGet, base, nil)
	if plain.Code != http.StatusTemporaryRedirect || plain.Header().Get("Location") != "/public/placeholders/file.jpg" {
		t.Fatalf("without the flag: %d %q, want the placeholder redirect", plain.Code, plain.Header().Get("Location"))
	}

	none := tc.MakeRequest(http.MethodGet, base+"&fallback=none", nil)
	if none.Code != http.StatusNotFound {
		t.Fatalf("fallback=none: %d, want 404", none.Code)
	}
	if got := none.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
	if none.Header().Get("Etag") != "" {
		t.Errorf("a 404 must not carry an ETag, got %q", none.Header().Get("Etag"))
	}

	stale := previewGet(tc, base+"&fallback=none", `"v2-anything"`)
	if stale.Code != http.StatusNotFound {
		t.Fatalf("a stale If-None-Match still gets the 404, got %d", stale.Code)
	}
}
