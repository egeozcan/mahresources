package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// TestShareResource_DeduplicatedHashDoesNotLeakPrivateResourceMetadata ensures
// that when a shared note's resource shares a content hash with an earlier
// private resource, /s/{token}/resource/{hash} serves the shared note's own
// resource (and never leaks the private resource's filename or ContentType).
func TestShareResource_DeduplicatedHashDoesNotLeakPrivateResourceMetadata(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	const sharedHash = "deduphash0000000000000000000000000000001"
	const payload = "<html><body>shared bytes</body></html>"
	require.NoError(t, afero.WriteFile(tc.Fs, "/dedup/file.bin", []byte(payload), 0o644))

	// Earlier private resource (lower ID) with the same content hash, a secret
	// filename, and an inline-safe ContentType that must NOT be used for the share.
	privateRes := &models.Resource{
		Name:        "SECRET-2026-TAX-RETURN.html",
		Hash:        sharedHash,
		Location:    "/dedup/file.bin",
		ContentType: "text/plain",
	}
	require.NoError(t, tc.DB.Create(privateRes).Error)

	// Shared note's own resource with the same hash but its own name and type.
	publicRes := &models.Resource{
		Name:        "public-download.html",
		Hash:        sharedHash,
		Location:    "/dedup/file.bin",
		ContentType: "text/html",
	}
	require.NoError(t, tc.DB.Create(publicRes).Error)

	note := tc.CreateDummyNote("dedup-share-note")
	require.NoError(t, tc.DB.Model(note).Association("Resources").Append(publicRes))
	token := shareNote(t, tc, note.ID)

	rr := shareGet(t, shareRouter, "/s/"+token+"/resource/"+sharedHash)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	cd := rr.Header().Get("Content-Disposition")
	assert.Contains(t, cd, "public-download.html", "must serve the shared note's resource filename")
	assert.NotContains(t, cd, "SECRET-2026-TAX-RETURN", "must not leak unrelated private resource filename")
	assert.Contains(t, rr.Header().Get("Content-Security-Policy"), "sandbox", "active resource type must stay sandboxed")
	assert.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
}

// TestShareResource_OutOfScopeAttachedNoteResourceRefused ensures that even if
// an out-of-scope resource was attached to note.Resources, a scoped sharer's
// share link cannot serve it (nor serve a deduplicated copy of its hash).
func TestShareResource_OutOfScopeAttachedNoteResourceRefused(t *testing.T) {
	f := newScopedRefEnv(t, true)
	shareRouter := setupShareServer(t, f.tc)

	// Another resource inside scope that happens to have the same hash as outsideRes
	// is NOT attached to the note, so matching the out-of-scope attached resource
	// must NOT fall back to serving by hash.
	unrelatedInside := &models.Resource{
		Name:        "unrelated-inside.bin",
		Hash:        scopedRefOutsideHash,
		Location:    "/inside/visible.bin",
		ContentType: "application/octet-stream",
		OwnerId:     &f.root.ID,
	}
	require.NoError(t, f.tc.DB.Create(unrelatedInside).Error)

	note := &models.Note{Name: "scoped-attached-res", OwnerId: &f.root.ID}
	require.NoError(t, f.tc.DB.Create(note).Error)
	require.NoError(t, f.tc.DB.Model(note).Association("Resources").Append(f.outsideRes))

	token, err := f.scoped().ShareNote(note.ID)
	require.NoError(t, err)

	rr := shareGet(t, shareRouter, "/s/"+token+"/resource/"+scopedRefOutsideHash)
	assert.Equal(t, http.StatusNotFound, rr.Code, "out-of-scope attached resource must not be served")
	assert.NotContains(t, rr.Body.String(), scopedRefOutsideBytes)
}

// TestShareServer_HardenedHeadersCacheControlAndRobotsTxt pins the public-exposure
// headers, Cache-Control policies, and /robots.txt opt-out.
func TestShareServer_HardenedHeadersCacheControlAndRobotsTxt(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	note := tc.CreateDummyNote("hardened-headers-note")
	token := shareNote(t, tc, note.ID)

	rr := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, rr.Code)

	h := rr.Header()
	assert.Equal(t, "noindex, nofollow", h.Get("X-Robots-Tag"))
	assert.Equal(t, "same-origin", h.Get("Cross-Origin-Opener-Policy"))
	assert.Equal(t, "camera=(), microphone=(), geolocation=()", h.Get("Permissions-Policy"))
	assert.Equal(t, "no-store", h.Get("Cache-Control"))
	csp := h.Get("Content-Security-Policy")
	assert.Contains(t, csp, "object-src 'none'")
	assert.Contains(t, csp, "base-uri 'none'")
	assert.Contains(t, csp, "form-action 'none'")
	assert.Contains(t, csp, "frame-ancestors 'none'")

	robots := shareGet(t, shareRouter, "/robots.txt")
	require.Equal(t, http.StatusOK, robots.Code)
	assert.Equal(t, "User-agent: *\nDisallow: /\n", robots.Body.String())
	assert.Equal(t, "noindex, nofollow", robots.Header().Get("X-Robots-Tag"))
}

// TestShareServer_BlockStateBadBodyDoesNotLeakInternalError verifies that bad
// payloads return a safe fixed 400 error message rather than echoing Go/JSON
// decoder internals.
func TestShareServer_BlockStateBadBodyDoesNotLeakInternalError(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)
	token, blockID := createSharedTodosBlock(t, tc, "bad-body-note")

	rr := postShareBlockState(shareRouter, token, blockID, "application/json", []byte(`{"checked": 12345}`))
	assert.Equal(t, http.StatusBadRequest, rr.Code)
	assert.Equal(t, "Invalid request body\n", rr.Body.String())
	assert.NotContains(t, rr.Body.String(), "cannot unmarshal")
}

// TestShareServer_CalendarColorAndStateProjection verifies that non-hex colors
// in legacy/imported calendar blocks are stripped and extraneous state keys do
// not reach the public page or calendar API response.
func TestShareServer_CalendarColorAndStateProjection(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	note := tc.CreateDummyNote("calendar-projection-note")
	token := shareNote(t, tc, note.ID)

	content := []byte(`{"calendars":[{"id":"c1","name":"Injected","color":"red; background:url(https://evil.example/x)","source":{"type":"resource","resourceId":999999}},{"id":"c2","name":"Good","color":"#3b82f6","source":{"type":"resource","resourceId":999999}}]}`)
	state := []byte(`{"view":"month","secretInternalKey":"SHOULD-NOT-LEAK"}`)
	block := &models.NoteBlock{
		NoteID:   note.ID,
		Type:     "calendar",
		Position: "a",
		Content:  content,
		State:    state,
	}
	require.NoError(t, tc.DB.Create(block).Error)

	page := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, page.Code)
	body := page.Body.String()
	assert.Contains(t, body, "#3b82f6", "valid hex color kept")
	assert.NotContains(t, body, "evil.example", "invalid non-hex color must be dropped")
	assert.NotContains(t, body, "SHOULD-NOT-LEAK", "extraneous calendar state keys must be dropped")
}

// TestShareServer_CalendarDateRangeValidationAndFetchCoalescing verifies that
// invalid/oversized calendar date ranges are rejected and concurrent misses on
// a cold ICS cache coalesce into a single outbound HTTP fetch.
func TestShareServer_CalendarDateRangeValidationAndFetchCoalescing(t *testing.T) {
	var upstreamHits atomic.Int32
	gate := make(chan struct{})
	icsBody := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\nBEGIN:VEVENT\r\nUID:e1\r\nDTSTART:20260615T100000Z\r\nDTEND:20260615T110000Z\r\nSUMMARY:Coalesced\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		<-gate
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = w.Write([]byte(icsBody))
	}))
	defer upstream.Close()

	tc := setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) {
		c.SharePort = "18399"
		c.ShareBindAddress = "127.0.0.1"
		c.AllowPrivateFetch = []string{"127.0.0.1"}
	})
	tc.AppCtx.MarkShareServerListening()
	shareRouter := setupShareServer(t, tc)

	note := tc.CreateDummyNote("cal-range-coalesce")
	token := shareNote(t, tc, note.ID)
	content, _ := json.Marshal(map[string]any{
		"calendars": []map[string]any{{
			"id": "c1", "name": "Feed", "color": "#3b82f6",
			"source": map[string]any{"type": "url", "url": upstream.URL + "/feed.ics"},
		}},
	})
	block := createBlock(t, tc, note.ID, "calendar", "a", content)

	// Reversed range and overly wide range are rejected before fetching.
	badRev := shareGet(t, shareRouter, fmt.Sprintf("/s/%s/block/%d/calendar/events?start=2026-06-30&end=2026-06-01", token, block.ID))
	assert.Equal(t, http.StatusBadRequest, badRev.Code)
	badWide := shareGet(t, shareRouter, fmt.Sprintf("/s/%s/block/%d/calendar/events?start=2000-01-01&end=2099-12-31", token, block.ID))
	assert.Equal(t, http.StatusBadRequest, badWide.Code)
	assert.Zero(t, upstreamHits.Load(), "rejected ranges must not trigger upstream fetches")

	// Launch 8 concurrent requests on a cold cache: upstream must see only 1 hit.
	const n = 8
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/s/%s/block/%d/calendar/events?start=2026-06-01&end=2026-06-30", token, block.ID), nil)
			req.RemoteAddr = fmt.Sprintf("198.51.100.%d:4000", idx+1)
			rr := httptest.NewRecorder()
			shareRouter.ServeHTTP(rr, req)
			codes[idx] = rr.Code
			if rr.Code == http.StatusOK {
				assert.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
			}
		}(i)
	}
	require.Eventually(t, func() bool { return upstreamHits.Load() >= 1 }, 2*time.Second, 10*time.Millisecond)
	close(gate)
	wg.Wait()

	for i, code := range codes {
		assert.Equal(t, http.StatusOK, code, "request %d", i)
	}
	assert.Equal(t, int32(1), upstreamHits.Load(), "concurrent cache misses must coalesce into one upstream fetch")
}

// TestShareServer_NoteTemplatesScopedAndResourcePathsStripped verifies that
// opted-in NoteType templates run with the sharer's scoped reader and never
// expose server storage paths or out-of-scope attached resources via [property].
func TestShareServer_NoteTemplatesScopedAndResourcePathsStripped(t *testing.T) {
	f := newScopedRefEnv(t, true)
	shareRouter := setupShareServer(t, f.tc)

	// Put root under a parent group outside the scoped user's subtree so
	// unscoped ResolveRootScopeID would walk past root.
	above := &models.Group{Name: "ABOVE-SUBTREE"}
	require.NoError(t, f.tc.DB.Create(above).Error)
	require.NoError(t, f.tc.DB.Model(f.root).Update("owner_id", above.ID).Error)

	nt := &models.NoteType{
		Name:                   "ShareTemplateScope",
		ApplyTemplatesToShares: true,
		CustomHeader:           `RES0=[property path="Resources.0.Name"] LOC0=[property path="Resources.0.Location"] RES1=[property path="Resources.1.Name"] ROOT=[link to="root"]`,
	}
	require.NoError(t, f.tc.DB.Create(nt).Error)

	note := &models.Note{Name: "ScopedTplNote", OwnerId: &f.root.ID, NoteTypeId: &nt.ID}
	require.NoError(t, f.tc.DB.Create(note).Error)
	require.NoError(t, f.tc.DB.Model(note).Association("Resources").Append(f.insideRes, f.outsideRes))

	token, err := f.scoped().ShareNote(note.ID)
	require.NoError(t, err)

	rr := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, rr.Code)
	body := rr.Body.String()
	assert.Contains(t, body, "RES0="+scopedRefInsideName, "in-scope resource name still available")
	assert.NotContains(t, body, "/inside/visible.bin", "server filesystem Location must be stripped")
	assert.NotContains(t, body, scopedRefOutsideName, "out-of-scope attached resource must not reach template")
	assert.NotContains(t, body, fmt.Sprintf("/group?id=%d", above.ID), "root link must not escape sharer's subtree")
}

// TestShareServer_RateLimits_BlockStateMissesAndIPv6Masking verifies built-in
// per-IP/64 throttling on todo writes and invalid-token probe floods.
func TestShareServer_RateLimits_BlockStateMissesAndIPv6Masking(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)
	token, blockID := createSharedTodosBlock(t, tc, "ratelimit-note")

	// 1. Anonymous todo writes: rotating within one IPv6 /64 hits the 30/min cap.
	var limited int
	for i := 0; i < 35; i++ {
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/s/%s/block/%d/state", token, blockID), bytes.NewReader([]byte(`{"checked":["a"]}`)))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = fmt.Sprintf("[2001:db8:cafe:1::%x]:5000", i+1)
		rr := httptest.NewRecorder()
		shareRouter.ServeHTTP(rr, req)
		if rr.Code == http.StatusTooManyRequests {
			limited = i + 1
			assert.NotEmpty(t, rr.Header().Get("Retry-After"))
			break
		}
		require.Equal(t, http.StatusOK, rr.Code, "write %d", i+1)
	}
	assert.Equal(t, 31, limited, "31st todo write from same IPv6 /64 must be rate-limited")

	// A different /64 is unaffected.
	reqOther := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/s/%s/block/%d/state", token, blockID), bytes.NewReader([]byte(`{"checked":["b"]}`)))
	reqOther.Header.Set("Content-Type", "application/json")
	reqOther.RemoteAddr = "[2001:db8:cafe:2::1]:5000"
	rrOther := httptest.NewRecorder()
	shareRouter.ServeHTTP(rrOther, reqOther)
	assert.Equal(t, http.StatusOK, rrOther.Code)

	// 2. Invalid-token probe flood: after 60 misses from one IPv6 /64, requests get 429.
	var missLimited int
	for i := 0; i < 65; i++ {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/s/nonexistent-token-%d", i), nil)
		req.RemoteAddr = fmt.Sprintf("[2001:db8:dead:beef::%x]:5000", i+1)
		rr := httptest.NewRecorder()
		shareRouter.ServeHTTP(rr, req)
		if rr.Code == http.StatusTooManyRequests {
			missLimited = i + 1
			assert.NotEmpty(t, rr.Header().Get("Retry-After"))
			break
		}
		require.Equal(t, http.StatusNotFound, rr.Code, "miss %d", i+1)
	}
	assert.Equal(t, 61, missLimited, "61st invalid-token probe from same IPv6 /64 must be rate-limited")
}

// TestShareApp_HealthMalformedCountsAgainstBudgetAndProxySecureCookie verifies
// that non-JSON health spam spends the health budget and that X-Forwarded-Proto:
// https marks mah_v Secure when TrustProxyHeaders is enabled.
func TestShareApp_HealthMalformedCountsAgainstBudgetAndProxySecureCookie(t *testing.T) {
	tc := setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) {
		c.SharePort = "18399"
		c.ShareBindAddress = "127.0.0.1"
		c.TrustProxyHeaders = true
	})
	tc.AppCtx.MarkShareServerListening()
	a := newShareApp(t, tc, "HardenedApp", `<p>x</p>`, true)

	// 1. Non-JSON health requests must still spend the 30/min health budget.
	var last int
	for i := 0; i < 35; i++ {
		last = a.post(a.path("health"), "text/plain", `{}`).Code
		if last == http.StatusTooManyRequests {
			break
		}
	}
	assert.Equal(t, http.StatusTooManyRequests, last, "non-JSON health spam must hit 429")

	// 2. Behind a trusted HTTPS proxy, mah_v gets Secure=true even if SharePublicURL is unset.
	req := httptest.NewRequest(http.MethodPost, a.path("call"), strings.NewReader(`{"grant":"","op":"info","args":{}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := a.do(req)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var found *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == application_context.NoteAppVisitorCookieName {
			found = c
		}
	}
	require.NotNil(t, found, "visitor cookie should be set")
	assert.True(t, found.Secure, "mah_v must be Secure behind trusted HTTPS proxy")
}
