package api_tests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The static report of what an app's code does ("render"), which create, update
// and get return so an agent that cannot open the frame can still check its work.

func TestNoteAppOwner_RenderReportOnCreateGetAndUpdate(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, true)

	get := func() map[string]any {
		w := e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		return decodeOwnerJSON(t, w)
	}
	m := get()
	render := m["render"].(map[string]any)
	controls := render["controls"].([]any)
	require.Len(t, controls, 1)
	assert.Equal(t, "Name", controls[0].(map[string]any)["name"])
	calls := render["calls"].([]any)
	require.Len(t, calls, 1)
	assert.Equal(t, "rsvps", calls[0].(map[string]any)["grant"])
	assert.Empty(t, render["problems"], "create is permitted by the grant")

	// The first read of a never-opened app: empty health, no check, and the step
	// that says runtime behaviour is unverified.
	assert.Nil(t, m["check"])
	health := m["health"].(map[string]any)
	assert.Equal(t, map[string]any{}, health["counters"])
	assert.Equal(t, true, health["untrustedVisitorReports"])
	steps := fmt.Sprint(m["nextSteps"])
	assert.Contains(t, steps, "Runtime behaviour is unverified")

	// A typo'd grant name and an unpermitted operation are problems.
	body := fmt.Sprintf(`{"blockId":%d,"html":%q}`, app.blockID,
		`<label for="n">Name</label><input id="n"><p role="status"></p><script>mah.create('rsvp',{});mah.update('rsvps','x',{})</script>`)
	w := e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/content", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	upd := decodeOwnerJSON(t, w)["render"].(map[string]any)
	problems := fmt.Sprint(upd["problems"])
	assert.Contains(t, problems, `"rsvp"`)
	assert.Contains(t, problems, "update")
	assert.True(t, strings.Contains(fmt.Sprint(get()["render"].(map[string]any)["problems"]), `"rsvp"`))
}

func TestNoteAppOwner_CreateReturnsRender(t *testing.T) {
	e := newOwnerEnv(t, false)
	g := e.tc.CreateDummyGroup("Party")
	body := fmt.Sprintf(`{"name":"R","title":"R","html":%q,"grants":[%s]}`, ownerHTML, ownerGrantJSON(g.ID, "RSVPs"))
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	render := decodeOwnerJSON(t, w)["render"].(map[string]any)
	assert.NotEmpty(t, render["calls"])
}
