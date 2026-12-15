package api_tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// Removing a grant (or renaming it, which is a removal and an addition) deletes
// the app_entries rows that tie its entry notes to the app. That is refused
// with 409 grant_has_entries unless the save says dropEntries.
func TestNoteAppOwner_RemovingAGrantWithEntriesNeedsDropEntries(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody("")).Code)
	call := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"create","args":{"fields":{"name":"Ann"}}}`, app.blockID)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", call).Code)
	require.Equal(t, http.StatusOK, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app/call", call).Code)

	put := func(grants, extra string, dry bool) *httptest.ResponseRecorder {
		return e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants",
			fmt.Sprintf(`{"blockId":%d,"grants":%s,"expectedVersions":{"rsvps":%d},"dryRun":%t%s}`, app.blockID, grants, app.grantVersion, dry, extra))
	}
	entries := func() int64 {
		var n int64
		e.tc.DB.Model(&models.AppEntry{}).Count(&n)
		return n
	}
	require.EqualValues(t, 2, entries())

	renamed := "[" + strings.Replace(ownerGrantJSON(app.group, "RSVPs"), `"name":"rsvps"`, `"name":"guests"`, 1) + "]"
	for name, grants := range map[string]string{"removal": "[]", "rename": renamed} {
		for _, dry := range []bool{true, false} {
			w := put(grants, "", dry)
			require.Equal(t, http.StatusConflict, w.Code, "%s dry=%v: %s", name, dry, w.Body.String())
			m := decodeOwnerJSON(t, w)
			assert.Equal(t, "grant_has_entries", m["error"])
			assert.Contains(t, w.Body.String(), "rsvps")
			assert.Contains(t, w.Body.String(), "(2)", "the message names the grant and its entry count")
			assert.EqualValues(t, 2, m["entries"])
		}
	}
	require.EqualValues(t, 2, entries(), "the refused saves changed nothing")

	// A dry run with the flag reports what would be dropped and changes nothing.
	w := put("[]", `,"dropEntries":true`, true)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"drops":[{"grant":"rsvps","entries":2}]`)
	require.EqualValues(t, 2, entries())

	w = put("[]", `,"dropEntries":true`, false)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"drops":[{"grant":"rsvps","entries":2}]`)
	assert.EqualValues(t, 0, entries())
	var notes int64
	e.tc.DB.Model(&models.Note{}).Where("owner_id = ?", app.group).Count(&notes)
	assert.EqualValues(t, 2, notes, "the entry notes themselves stay")
}

func TestNoteAppOwner_RemovingAGrantWithoutEntriesNeedsNoFlag(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)
	w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/grants",
		fmt.Sprintf(`{"blockId":%d,"grants":[],"expectedVersions":{"rsvps":%d}}`, app.blockID, app.grantVersion))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "drops")
}
