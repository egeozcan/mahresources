package api_tests

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A cross-site form can send text/plain or urlencoded bodies without a CORS
// preflight. With sign-in off nothing else stops it, so every owner mutation
// route refuses anything but application/json.
func TestNoteAppOwner_MutationRoutesRefuseNonJSONContentTypes(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	bodies := map[string]string{
		"/v1/note/app":               fmt.Sprintf(`{"title":"X","html":%q}`, ownerHTML),
		"/v1/note/app/grant/enable":  app.enableBody(""),
		"/v1/note/app/grant/disable": fmt.Sprintf(`{"blockId":%d,"names":["rsvps"]}`, app.blockID),
		"/v1/note/app/pause":         fmt.Sprintf(`{"blockId":%d}`, app.blockID),
		"/v1/note/app/resume":        fmt.Sprintf(`{"blockId":%d}`, app.blockID),
		"/v1/note/app/check":         fmt.Sprintf(`{"blockId":%d,"contentHash":%q,"findings":[]}`, app.blockID, app.hash),
		"/v1/note/share/rotate":      fmt.Sprintf(`{"noteId":%d}`, app.noteID),
		"/v1/note/app/content (PUT)": fmt.Sprintf(`{"blockId":%d,"title":"Y"}`, app.blockID),
		"/v1/note/app/grants (PUT)":  fmt.Sprintf(`{"blockId":%d,"grants":[],"expectedVersions":{}}`, app.blockID),
	}
	for path, body := range bodies {
		method := http.MethodPost
		if strings.HasSuffix(path, " (PUT)") {
			method, path = http.MethodPut, strings.TrimSuffix(path, " (PUT)")
		}
		for _, ct := range []string{"text/plain", "text/plain;charset=UTF-8", "application/x-www-form-urlencoded", ""} {
			w := doReq(e.tc, method, path, map[string]string{"Content-Type": ct}, nil, strings.NewReader(body))
			assert.Equal(t, http.StatusUnsupportedMediaType, w.Code, "%s %s with Content-Type %q: %s", method, path, ct, w.Body.String())
		}
	}
	// The form-encoded shape a hostile page would actually send.
	form := url.Values{"blockId": {fmt.Sprint(app.blockID)}}.Encode()
	w := doReq(e.tc, http.MethodPost, "/v1/note/app/pause", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, nil, strings.NewReader(form))
	assert.Equal(t, http.StatusUnsupportedMediaType, w.Code)
	// And nothing changed: the app is still not paused.
	w = e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), "")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), `"paused":true`)
}

// The title is named to an approver and to visitors, so it gets the same
// hidden-character refusal as a grant label, on create and on edit.
func TestNoteAppOwner_TitleWithHiddenCharactersIsRefused(t *testing.T) {
	e := newOwnerEnv(t, false)
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app", fmt.Sprintf(`{"title":"Safe\u202eevil","html":%q}`, ownerHTML))
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "control or formatting")
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	w = e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/content", fmt.Sprintf(`{"blockId":%d,"title":"a\ud834\udd73b"}`, app.blockID))
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
}
