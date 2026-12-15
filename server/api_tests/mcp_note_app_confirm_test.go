package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// The per-operation confirmation message (docs/plans/2026-12-14-note-apps.md,
// "Agent surface (MCP)", "The hook's interface"): what a person is asked before
// a note app goes live, built by the server from the rows the arguments pin.

const (
	uncheckedLine = "This code has not been run in a browser yet, so it has not been checked for accessibility problems."
	staleSentence = "The app changed after you prepared this approval. Call get_app, review the changes, and approve the current versions."
)

type confirmEnv struct {
	t   *testing.T
	env *mcpEnv
	oe  *ownerEnv
}

func newConfirmEnv(t *testing.T) *confirmEnv {
	t.Helper()
	// Sharing needs a configured share server; nothing listens on the port.
	env := newMCPEnvOn(t, func(t *testing.T, mutate func(*application_context.MahresourcesConfig)) *TestContext {
		setup := setupTestEnvWithConfig
		if ownerEnvSetup != nil { // the Postgres wrappers
			setup = ownerEnvSetup
		}
		return setup(t, func(c *application_context.MahresourcesConfig) {
			c.SharePort = "18391"
			c.ShareBindAddress = "127.0.0.1"
			mutate(c)
		})
	}, true)
	env.tc.AppCtx.MarkShareServerListening()
	return &confirmEnv{t: t, env: env, oe: &ownerEnv{t: t, tc: env.tc, bearer: env.bearer}}
}

func (ce *confirmEnv) app() *ownerApp {
	return ce.oe.createApp(ownerBearer, ownerHTML, true)
}

func enableCall(app *ownerApp, extra map[string]any) map[string]any {
	a := map[string]any{
		"blockId": app.blockID, "contentHash": app.hash,
		"grants": []any{map[string]any{"id": app.grantID, "version": app.grantVersion}},
	}
	for k, v := range extra {
		a[k] = v
	}
	return map[string]any{"operationId": "enableNoteAppGrants", "arguments": a}
}

func (ce *confirmEnv) viewOf(app *ownerApp) map[string]any {
	ce.t.Helper()
	w := ce.oe.req(ownerBearer, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), "")
	require.Equal(ce.t, http.StatusOK, w.Code, w.Body.String())
	return decodeOwnerJSON(ce.t, w)
}

func (ce *confirmEnv) grantState(id uint) string {
	var row models.NoteAppGrant
	require.NoError(ce.t, ce.env.tc.DB.First(&row, id).Error)
	return row.State
}

func (ce *confirmEnv) published(blockID uint) int64 {
	var n int64
	ce.env.tc.DB.Model(&models.NoteAppPublished{}).Where("block_id = ?", blockID).Count(&n)
	return n
}

func (ce *confirmEnv) shared(noteID uint) bool {
	var note models.Note
	require.NoError(ce.t, ce.env.tc.DB.First(&note, noteID).Error)
	return note.ShareToken != nil
}

func (ce *confirmEnv) recordCheck(app *ownerApp, findings string) {
	ce.t.Helper()
	require.NoError(ce.t, application_context.UpsertNoteAppCheck(ce.env.tc.DB, app.blockID, app.hash, json.RawMessage(findings)))
}

func TestMCPNoteAppConfirm_EnableMessageOrderAndEffect(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	first := ce.viewOf(app)["grants"].([]any)[0].(map[string]any)["summary"].(map[string]any)["brief"].(string)

	var seen []string
	cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	res := callTool(t, cs, "call_operation", enableCall(app, map[string]any{"share": true}))
	require.False(t, res.IsError, resultText(res))
	require.Len(t, seen, 1)
	msg := seen[0]

	assert.True(t, strings.HasPrefix(msg, uncheckedLine), msg)
	iCheck := strings.Index(msg, uncheckedLine)
	iGrant := strings.Index(msg, first)
	iShare := strings.Index(msg, "Sharing also makes")
	iPublish := strings.Index(msg, "You are publishing this code. It sees everything visitors type into it.")
	require.True(t, iGrant > 0 && iShare > 0 && iPublish > 0, msg)
	assert.True(t, iCheck < iGrant && iGrant < iShare && iShare < iPublish, msg)
	assert.LessOrEqual(t, len(msg), 8<<10)

	// The confirmed call really enabled it: the human-confirmed flag survived.
	assert.Equal(t, models.NoteAppGrantEnabled, ce.grantState(app.grantID))
	assert.EqualValues(t, 1, ce.published(app.blockID))
	assert.True(t, ce.shared(app.noteID))
}

func TestMCPNoteAppConfirm_CheckLine(t *testing.T) {
	cases := []struct {
		name     string
		findings string
		extra    map[string]any
		prefix   string
		refused  string
	}{
		{name: "no problems", findings: `[]`, prefix: "The draft preview reported no accessibility problems (reported by the app's own page, not verified)."},
		{name: "contrast only does not block", findings: `[{"rule":"color-contrast","kind":"contrast"}]`,
			prefix: "The draft preview reported no structural accessibility problems"},
		{name: "structural problems need the acknowledgement", findings: `[{"rule":"button-name","kind":"structural","message":"A button has no name","line":3}]`,
			refused: "a11y_problems"},
		{name: "acknowledged problems lead the message", findings: `[{"rule":"button-name","kind":"structural","message":"A button has no name","line":3},{"rule":"label","kind":"structural","message":"An input has no label"}]`,
			extra:  map[string]any{"acknowledgeCheck": "problems"},
			prefix: "This app has 2 accessibility problems: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ce := newConfirmEnv(t)
			app := ce.app()
			ce.recordCheck(app, c.findings)
			var seen []string
			cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
			res := callTool(t, cs, "call_operation", enableCall(app, c.extra))
			if c.refused != "" {
				require.True(t, res.IsError, resultText(res))
				assert.Contains(t, resultText(res), c.refused)
				assert.Empty(t, seen, "the person must not be asked about a call that will be refused")
				return
			}
			require.Len(t, seen, 1)
			assert.True(t, strings.HasPrefix(seen[0], c.prefix), seen[0])
			if c.name == "acknowledged problems lead the message" {
				assert.Contains(t, seen[0], "A button has no name")
				assert.Contains(t, seen[0], "Approving publishes it anyway.")
				assert.Contains(t, seen[0], "not verified")
			}
		})
	}
}

func TestMCPNoteAppConfirm_TwentyGrantsFitTheFirstFiveKiBAndTheCap(t *testing.T) {
	ce := newConfirmEnv(t)
	group := ce.env.tc.CreateDummyGroup("Many")
	var grants []string
	for i := 0; i < 20; i++ {
		label := fmt.Sprintf("Grant number %02d %s", i, strings.Repeat("long label ", 16))
		grants = append(grants, fmt.Sprintf(`{"name":"g%02d","kind":"collection","label":%q,"config":{"groupId":%d,"titleField":"name","permissions":["list","create"],`+
			`"listScope":"own","editScope":"own","maxEntries":100,"fields":[{"name":"name","type":"string","required":true,"maxLength":80}]}}`, i, label, group.ID))
	}
	// A large app: the message must stay under the cap whatever the code's size.
	bigHTML := ownerHTML + strings.Repeat("<p>filler line of the large app</p>\n", 12000)
	body := fmt.Sprintf(`{"name":"Many","title":"Many","html":%q,"grants":[%s]}`, bigHTML, strings.Join(grants, ","))
	w := ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/app", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String()[:min(400, w.Body.Len())])
	m := decodeOwnerJSON(t, w)
	blockID := uint(m["blockId"].(float64))

	var refs []any
	for _, g := range m["grants"].([]any) {
		gm := g.(map[string]any)
		refs = append(refs, map[string]any{"id": gm["id"], "version": gm["version"]})
	}
	view := ce.viewOf(&ownerApp{blockID: blockID})
	var firstLines []string
	for _, g := range view["grants"].([]any) {
		firstLines = append(firstLines, g.(map[string]any)["summary"].(map[string]any)["brief"].(string))
	}
	require.Len(t, firstLines, 20)

	var seen []string
	cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	args := map[string]any{"operationId": "enableNoteAppGrants", "arguments": map[string]any{
		"blockId": blockID, "contentHash": m["contentHash"], "grants": refs,
	}}
	callTool(t, cs, "call_operation", args)
	require.Len(t, seen, 1)
	msg := seen[0]
	assert.LessOrEqual(t, len(msg), 8<<10)
	head := msg[:min(5<<10, len(msg))]
	assert.Contains(t, head, uncheckedLine)
	for _, fl := range firstLines {
		assert.LessOrEqual(t, len([]rune(fl)), application_context.AppSummaryBriefMax)
		assert.Contains(t, head, fl)
	}
}

// Whatever the size of a grant's MRQL or the number of grants, every grant the
// person is asked about shows its target group and its fields, or the call is
// refused before anybody is asked.
func TestMCPNoteAppConfirm_EveryGrantKeepsItsGroupAndFieldsOrTheCallIsRefused(t *testing.T) {
	ce := newConfirmEnv(t)
	bigMRQL := `type = note AND name ~ \"` + strings.Repeat("x", 3900) + `\"`
	var grants []string
	var groupNames []string
	for i := 0; i < 20; i++ {
		name := fmt.Sprintf("Scope group %02d", i)
		groupNames = append(groupNames, name)
		group := ce.env.tc.CreateDummyGroup(name)
		mrql := bigMRQL
		if i > 0 {
			mrql = "type = note"
		}
		grants = append(grants, fmt.Sprintf(`{"name":"q%02d","kind":"query","label":%q,"config":{"mrql":"%s","params":[],"fields":["id","name","created"],"scopeGroupId":%d,"limit":10}}`,
			i, strings.Repeat("a long label ", 15), mrql, group.ID))
	}
	body := fmt.Sprintf(`{"name":"Many","title":"Many","html":%q,"grants":[%s]}`, ownerHTML, strings.Join(grants, ","))
	w := ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/app", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String()[:min(600, w.Body.Len())])
	m := decodeOwnerJSON(t, w)
	var refs []any
	for _, g := range m["grants"].([]any) {
		gm := g.(map[string]any)
		refs = append(refs, map[string]any{"id": gm["id"], "version": gm["version"]})
	}

	var seen []string
	cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	res := callTool(t, cs, "call_operation", map[string]any{"operationId": "enableNoteAppGrants", "arguments": map[string]any{
		"blockId": m["blockId"], "contentHash": m["contentHash"], "grants": refs,
	}})
	if len(seen) == 0 {
		// Refused: nobody was asked, and the text points at the browser.
		require.True(t, res.IsError)
		assert.Contains(t, resultText(res), "approve them in the browser")
		return
	}
	msg := seen[0]
	assert.LessOrEqual(t, len(msg), 8<<10)
	for _, name := range groupNames {
		assert.Contains(t, msg, name, "a grant lost its target group")
	}
	assert.GreaterOrEqual(t, strings.Count(msg, "reads: id, name, created"), 20, "a grant lost its field list")
	for i := 0; i < 20; i++ {
		assert.Contains(t, msg, fmt.Sprintf("q%02d:", i), "a grant has no detail block")
	}
}

func TestMCPNoteAppConfirm_StaleStateFailsBeforeAnyElicitation(t *testing.T) {
	t.Run("the code changed after get_app", func(t *testing.T) {
		ce := newConfirmEnv(t)
		app := ce.app()
		w := ce.oe.req(ownerBearer, http.MethodPut, "/v1/note/app/content", fmt.Sprintf(`{"blockId":%d,"title":"Changed"}`, app.blockID))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		now := decodeOwnerJSON(t, w)["contentHash"].(string)

		var seen []string
		cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
		res := callTool(t, cs, "call_operation", enableCall(app, nil))
		require.True(t, res.IsError, resultText(res))
		assert.Empty(t, seen)
		text := resultText(res)
		assert.Contains(t, text, staleSentence)
		assert.Contains(t, text, `"error":"stale"`)
		assert.Contains(t, text, now, "the error names the current hash")
		assert.Equal(t, models.NoteAppGrantPending, ce.grantState(app.grantID))
		assert.Zero(t, ce.published(app.blockID))
	})
	t.Run("a grant moved after get_app", func(t *testing.T) {
		ce := newConfirmEnv(t)
		app := ce.app()
		view := ce.viewOf(app)
		g := view["grants"].([]any)[0].(map[string]any)
		raw, _ := json.Marshal(g["config"])
		put := fmt.Sprintf(`{"blockId":%d,"grants":[{"name":"rsvps","kind":"collection","label":"RSVPs, renamed","config":%s}],"expectedVersions":{"rsvps":%d}}`,
			app.blockID, raw, app.grantVersion)
		require.Equal(t, http.StatusOK, ce.oe.req(ownerBearer, http.MethodPut, "/v1/note/app/grants", put).Code)

		var seen []string
		cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
		res := callTool(t, cs, "call_operation", enableCall(app, nil))
		require.True(t, res.IsError, resultText(res))
		assert.Empty(t, seen)
		text := resultText(res)
		assert.Contains(t, text, staleSentence)
		assert.Contains(t, text, fmt.Sprintf(`"was":%d`, app.grantVersion))
		assert.Equal(t, models.NoteAppGrantPending, ce.grantState(app.grantID))
	})
	t.Run("an unknown block", func(t *testing.T) {
		ce := newConfirmEnv(t)
		var seen []string
		cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
		res := callTool(t, cs, "call_operation", map[string]any{"operationId": "enableNoteAppGrants", "arguments": map[string]any{
			"blockId": 99999, "contentHash": strings.Repeat("a", 64), "grants": []any{},
		}})
		assert.True(t, res.IsError)
		assert.Empty(t, seen)
	})
}

func TestMCPNoteAppConfirm_AnswerIsBoundToTheArguments(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, manual: true})
	state := challengeFor(t, cs, "call_operation", enableCall(app, nil))

	for name, args := range map[string]map[string]any{
		"share added":      enableCall(app, map[string]any{"share": true}),
		"another version":  enableCall(&ownerApp{blockID: app.blockID, hash: app.hash, grantID: app.grantID, grantVersion: app.grantVersion + 1}, nil),
		"another hash":     enableCall(&ownerApp{blockID: app.blockID, hash: strings.Repeat("b", 64), grantID: app.grantID, grantVersion: app.grantVersion}, nil),
		"another grant id": enableCall(&ownerApp{blockID: app.blockID, hash: app.hash, grantID: app.grantID + 1, grantVersion: app.grantVersion}, nil),
		"a11y ack added":   enableCall(app, map[string]any{"acknowledgeCheck": "problems"}),
	} {
		res := retry(t, cs, "call_operation", args, state)
		assert.True(t, res.IsError, name)
		assert.Contains(t, resultText(res), "different caller, operation or arguments", name)
	}
	assert.Equal(t, models.NoteAppGrantPending, ce.grantState(app.grantID))
	assert.Zero(t, ce.published(app.blockID))

	// The genuine retry still works once.
	res := retry(t, cs, "call_operation", enableCall(app, nil), state)
	require.False(t, res.IsError, resultText(res))
	assert.Equal(t, models.NoteAppGrantEnabled, ce.grantState(app.grantID))
}

func TestMCPNoteAppConfirm_DeclineAndCancelChangeNothing(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	for _, action := range []string{"decline", "cancel"} {
		cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: action}})
		res := callTool(t, cs, "call_operation", enableCall(app, map[string]any{"share": true}))
		assert.False(t, res.IsError, action)
		assert.Contains(t, resultText(res), "nothing was changed", action)
	}
	assert.Equal(t, models.NoteAppGrantPending, ce.grantState(app.grantID))
	assert.Zero(t, ce.published(app.blockID))
	assert.False(t, ce.shared(app.noteID))
}

func TestMCPNoteAppConfirm_RefusalShowsTheSameText(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	var seen []string
	elicits := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	callTool(t, elicits, "call_operation", enableCall(app, nil))
	require.Len(t, seen, 1)

	for name, o := range map[string]clientOpts{
		"no elicitation":             {bearer: ce.env.bearer},
		"elicits on an old protocol": {bearer: ce.env.bearer, answer: accept, protocol: mcpLegacy},
	} {
		cs := ce.env.connect(t, o)
		res := callTool(t, cs, "call_operation", enableCall(app, nil))
		require.True(t, res.IsError, name)
		text := resultText(res)
		assert.True(t, strings.HasPrefix(text, seen[0]), "%s: the refusal starts with the hook's text:\n%s", name, text)
		assert.Contains(t, text, "cannot show")
	}
	assert.Equal(t, models.NoteAppGrantPending, ce.grantState(app.grantID))
}

func TestMCPNoteAppConfirm_StrictModeRefusesWithTheApproveURL(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	require.NoError(t, ce.env.tc.AppCtx.Settings().Set(application_context.KeyNoteAppsBrowserApproval, "1", "test", "test"))
	var seen []string
	cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	res := callTool(t, cs, "call_operation", enableCall(app, nil))
	require.True(t, res.IsError, resultText(res))
	assert.Contains(t, resultText(res), fmt.Sprintf("appApprove=%d", app.blockID))
	assert.Contains(t, resultText(res), "http", "the approve link is absolute")
	assert.Empty(t, seen, "strict mode refuses before any elicitation, so the person is never asked to confirm it")
	assert.Equal(t, models.NoteAppGrantPending, ce.grantState(app.grantID))

	// resumeNoteApp is gated the same way.
	seen = nil
	res = callTool(t, cs, "call_operation", map[string]any{"operationId": "resumeNoteApp", "arguments": map[string]any{"blockId": app.blockID}})
	require.True(t, res.IsError, resultText(res))
	assert.Contains(t, resultText(res), "open the note page and press Resume")
	assert.Contains(t, resultText(res), fmt.Sprintf("/note?id=%d", app.noteID))
	assert.NotContains(t, resultText(res), "appApprove", "resume has no Approve dialog to open")
	assert.Empty(t, seen, "resume is refused before any elicitation too")
}

func TestMCPNoteAppConfirm_TakeoverIsStated(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	admin, err := ce.env.tc.AppCtx.GetUserByUsername("admin")
	require.NoError(t, err)
	editor, err := ce.env.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "second-editor", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	raw, _, err := ce.env.tc.AppCtx.CreateApiToken(editor.ID, "t", nil)
	require.NoError(t, err)
	// The admin is the current sharer.
	tok := strings.Repeat("s", 32)
	require.NoError(t, ce.env.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).
		Updates(map[string]any{"share_token": tok, "share_created_by_user_id": admin.ID}).Error)

	var seen []string
	cs := ce.env.connect(t, clientOpts{bearer: "Bearer " + raw, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	callTool(t, cs, "call_operation", enableCall(app, map[string]any{"share": true}))
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "Visitors will act as you (currently admin)")

	// The sharer approving their own app gets no takeover sentence.
	seen = nil
	own := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	callTool(t, own, "call_operation", enableCall(app, map[string]any{"share": true}))
	require.Len(t, seen, 1)
	assert.NotContains(t, seen[0], "Visitors will act as you")
}

func TestMCPNoteAppConfirm_ResumeAndRotateAndShare(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	var seen []string
	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})

	// shareNote with nothing live to expose: the generic preview, no app sentence.
	callTool(t, declining, "call_operation", map[string]any{"operationId": "shareNote", "arguments": map[string]any{"noteId": app.noteID}})
	require.Len(t, seen, 1)
	assert.NotContains(t, seen[0], "Sharing also makes")

	// Approve without sharing, then share: the separate share names what goes live.
	res := callTool(t, accepting, "call_operation", enableCall(app, nil))
	require.False(t, res.IsError, resultText(res))
	first := ce.viewOf(app)["grants"].([]any)[0].(map[string]any)["summary"].(map[string]any)["brief"].(string)
	seen = nil
	callTool(t, declining, "call_operation", map[string]any{"operationId": "shareNote", "arguments": map[string]any{"noteId": app.noteID}})
	require.Len(t, seen, 1)
	assert.True(t, strings.HasPrefix(seen[0], "Sharing also makes these app grants live:"), seen[0])
	assert.Contains(t, seen[0], first)
	assert.False(t, ce.shared(app.noteID))

	// Share, then rotate: the old link's death is stated and the decline keeps it.
	shareRes := callTool(t, accepting, "call_operation", map[string]any{"operationId": "shareNote", "arguments": map[string]any{"noteId": app.noteID}})
	require.False(t, shareRes.IsError, resultText(shareRes))
	var note models.Note
	require.NoError(t, ce.env.tc.DB.First(&note, app.noteID).Error)
	require.NotNil(t, note.ShareToken)
	old := *note.ShareToken

	seen = nil
	callTool(t, declining, "call_operation", map[string]any{"operationId": "rotateNoteShare", "arguments": map[string]any{"noteId": app.noteID}})
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "The old link stops working")
	require.NoError(t, ce.env.tc.DB.First(&note, app.noteID).Error)
	assert.Equal(t, old, *note.ShareToken)
	rot := callTool(t, accepting, "call_operation", map[string]any{"operationId": "rotateNoteShare", "arguments": map[string]any{"noteId": app.noteID}})
	require.False(t, rot.IsError, resultText(rot))
	require.NoError(t, ce.env.tc.DB.First(&note, app.noteID).Error)
	assert.NotEqual(t, old, *note.ShareToken)

	// Pause, then resume: the message says what visitors regain.
	require.Equal(t, http.StatusOK, ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/app/pause", fmt.Sprintf(`{"blockId":%d}`, app.blockID)).Code)
	seen = nil
	callTool(t, declining, "call_operation", map[string]any{"operationId": "resumeNoteApp", "arguments": map[string]any{"blockId": app.blockID}})
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "Visitors regain")
	assert.Contains(t, seen[0], first)
	assert.True(t, ce.viewOf(app)["paused"].(bool))
	resume := callTool(t, accepting, "call_operation", map[string]any{"operationId": "resumeNoteApp", "arguments": map[string]any{"blockId": app.blockID}})
	require.False(t, resume.IsError, resultText(resume))
	assert.False(t, ce.viewOf(app)["paused"].(bool))
}

func TestMCPNoteAppConfirm_DeletingTheLastAppBlockOfASharedNote(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	tc := ce.env.tc
	tc.CreateDummyBlock(app.noteID, "text", `{"text":"one"}`, "b")
	tc.CreateDummyBlock(app.noteID, "text", `{"text":"two"}`, "c")
	res := tc.CreateDummyResource(t, "file.bin")
	var note models.Note
	require.NoError(t, tc.DB.First(&note, app.noteID).Error)
	require.NoError(t, tc.DB.Model(&note).Association("Resources").Append(res))

	args := func(op string) map[string]any {
		return map[string]any{"operationId": op, "arguments": map[string]any{"id": app.blockID, "noteId": app.noteID}}
	}
	line := "This note is shared. Deleting its last app also stops sharing the note."
	var seen []string
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})

	// Not shared: nothing to announce.
	callTool(t, declining, "call_operation", args("deleteBlock"))
	require.Len(t, seen, 1)
	assert.NotContains(t, seen[0], "Deleting its last app")

	require.NoError(t, tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("share_token", strings.Repeat("t", 32)).Error)
	seen = nil
	callTool(t, declining, "call_operation", args("deleteBlock"))
	callTool(t, declining, "call_operation", args("deleteBlockPost"))
	require.Len(t, seen, 2)
	for _, m := range seen {
		assert.True(t, strings.HasPrefix(m, line), m)
	}
	// Both delete operations carry the same line first.
	assert.Equal(t, strings.SplitN(seen[0], "\n", 2)[0], strings.SplitN(seen[1], "\n", 2)[0])
	var n int64
	tc.DB.Model(&models.NoteBlock{}).Where("id = ?", app.blockID).Count(&n)
	assert.EqualValues(t, 1, n, "a declined delete removes nothing")

	// A second app block means the share page keeps its apps-only view: no line.
	second := ce.oe.createAppOn(app.noteID)
	seen = nil
	callTool(t, declining, "call_operation", args("deleteBlock"))
	require.Len(t, seen, 1)
	assert.NotContains(t, seen[0], "Deleting its last app")

	// Confirmed deletes: the first leaves the note shared, the last stops sharing it.
	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept})
	shareToken := func() *string {
		var n models.Note
		require.NoError(t, tc.DB.First(&n, app.noteID).Error)
		return n.ShareToken
	}
	res2 := callTool(t, accepting, "call_operation", map[string]any{"operationId": "deleteBlock", "arguments": map[string]any{"id": second, "noteId": app.noteID}})
	require.False(t, res2.IsError, resultText(res2))
	require.NotNil(t, shareToken())
	res3 := callTool(t, accepting, "call_operation", args("deleteBlock"))
	require.False(t, res3.IsError, resultText(res3))
	require.Nil(t, shareToken(), "deleting the last app stops sharing the note")
}

// privateEntryApp builds an app whose collection has a private field and holds
// one entry, with its grant approved (the note is not shared).
func (ce *confirmEnv) privateEntryApp() *ownerApp {
	ce.t.Helper()
	t := ce.t
	app := ce.oe.createApp(ownerBearer, ownerHTML, false)
	grants := fmt.Sprintf(`[{"name":"rsvps","kind":"collection","label":"RSVPs","config":{"groupId":%d,"titleField":"name","permissions":["list","create"],`+
		`"listScope":"own","editScope":"own","maxEntries":100,"fields":[{"name":"name","type":"string","required":true,"maxLength":80},`+
		`{"name":"email","type":"string","maxLength":200,"private":true}]}}]`, app.group)
	w := ce.oe.req(ownerBearer, http.MethodPut, "/v1/note/app/grants", fmt.Sprintf(`{"blockId":%d,"grants":%s,"expectedVersions":{}}`, app.blockID, grants))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	g := decodeOwnerJSON(t, w)["grants"].([]any)[0].(map[string]any)
	app.grantID, app.grantVersion = uint(g["id"].(float64)), uint(g["version"].(float64))
	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept})
	res := callTool(t, accepting, "call_operation", enableCall(app, nil))
	require.False(t, res.IsError, resultText(res))
	call := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"create","args":{"fields":{"name":"Ann","email":"ann@example.com"}}}`, app.blockID)
	require.Equal(t, http.StatusOK, ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/app/call", call).Code)
	assert.EqualValues(t, 1, ce.viewOf(app)["privateEntryCount"])
	return app
}

// Deleting an app removes the private fields of its entries from their notes,
// so the confirmation says how many entries that touches, shared or not.
func TestMCPNoteAppConfirm_DeletingAnAppNamesThePrivateEntryFields(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.privateEntryApp()
	var seen []string
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	callTool(t, declining, "call_operation", map[string]any{"operationId": "deleteBlock", "arguments": map[string]any{"id": app.blockID, "noteId": app.noteID}})
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "Deleting this app removes the private fields of 1 entry from their notes. The entry notes stay.")
}

// Deleting the note drops its app blocks the same way, so the confirmation of
// deleteNote and of the bulk delete says so, and says the share link dies.
func TestMCPNoteAppConfirm_DeletingANoteNamesTheAppsPrivateFieldsAndShare(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.privateEntryApp()
	plain := ce.env.tc.CreateDummyNote("Plain note")
	var seen []string
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})

	callTool(t, declining, "call_operation", map[string]any{"operationId": "deleteNote", "arguments": map[string]any{"Id": app.noteID}})
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "the private fields of 1 entry will be removed from their notes", seen[0])
	assert.NotContains(t, seen[0], "share link", "an unshared note has no link to lose")

	require.NoError(t, ce.env.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("share_token", strings.Repeat("t", 32)).Error)
	seen = nil
	callTool(t, declining, "call_operation", map[string]any{"operationId": "bulkDeleteNotes", "arguments": map[string]any{"ID": []any{app.noteID, plain.ID}}})
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "the private fields of 1 entry will be removed from their notes", seen[0])
	assert.Contains(t, seen[0], fmt.Sprintf("Note #%d", app.noteID), seen[0])
	assert.Contains(t, seen[0], "share link stops working", seen[0])

	// A note without an app keeps the generic preview alone.
	seen = nil
	callTool(t, declining, "call_operation", map[string]any{"operationId": "deleteNote", "arguments": map[string]any{"Id": plain.ID}})
	require.Len(t, seen, 1)
	assert.NotContains(t, seen[0], "private fields")
	var n int64
	ce.env.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Count(&n)
	assert.EqualValues(t, 1, n, "a declined delete removes nothing")
}

// Unsharing sends every enabled grant back to pending; the confirmation names
// them, because sharing again will not bring them back.
func TestMCPNoteAppConfirm_UnshareNamesTheGrantsThatGoBackToPending(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	var seen []string
	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	res := callTool(t, accepting, "call_operation", enableCall(app, map[string]any{"share": true}))
	require.False(t, res.IsError, resultText(res))
	brief := ce.viewOf(app)["grants"].([]any)[0].(map[string]any)["summary"].(map[string]any)["brief"].(string)

	seen = nil
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	callTool(t, declining, "call_operation", map[string]any{"operationId": "unshareNote", "arguments": map[string]any{"noteId": app.noteID}})
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "go back to pending", seen[0])
	assert.Contains(t, seen[0], "- "+brief, seen[0])
	assert.Equal(t, models.NoteAppGrantEnabled, ce.grantState(app.grantID), "a declined unshare changes nothing")
}

// createAppOn adds a second app block, with no grants, to an existing note.
func (e *ownerEnv) createAppOn(noteID uint) uint {
	e.t.Helper()
	body := fmt.Sprintf(`{"noteId":%d,"title":"Second","html":%q,"grants":[]}`, noteID, ownerHTML)
	w := e.req(ownerBearer, http.MethodPost, "/v1/note/app", body)
	require.Equal(e.t, http.StatusCreated, w.Code, w.Body.String())
	return uint(decodeOwnerJSON(e.t, w)["blockId"].(float64))
}

// Enabling with share on a note that is not shared yet also exposes the grants
// that are already live (here, ones approved earlier without sharing). The
// confirmation names them, as the separate share confirmation does.
func TestMCPNoteAppConfirm_EnableWithShareNamesGrantsAlreadyLive(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	var seen []string
	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	res := callTool(t, accepting, "call_operation", enableCall(app, nil))
	require.False(t, res.IsError, resultText(res))
	first := ce.viewOf(app)["grants"].([]any)[0].(map[string]any)["summary"].(map[string]any)["brief"].(string)
	require.False(t, ce.shared(app.noteID))

	seen = nil
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	call := map[string]any{"operationId": "enableNoteAppGrants", "arguments": map[string]any{
		"blockId": app.blockID, "contentHash": app.hash, "grants": []any{}, "share": true,
	}}
	callTool(t, declining, "call_operation", call)
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "Sharing also makes these app grants live:\n- "+first, seen[0])

	// Without share, or on a note that is already shared, the list is absent.
	seen = nil
	call["arguments"].(map[string]any)["share"] = false
	callTool(t, declining, "call_operation", call)
	require.Len(t, seen, 1)
	assert.NotContains(t, seen[0], "Sharing also makes these app grants live")
}

// A query grant's whole MRQL is in the confirmation, or the call is refused
// before anybody is asked: an approval never covers query text that was cut.
func TestMCPNoteAppConfirm_QueryGrantsShowTheirWholeMRQLOrAreRefused(t *testing.T) {
	create := func(ce *confirmEnv, n int) (blockID any, hash any, refs []any, mrqls []string) {
		var grants []string
		for i := 0; i < n; i++ {
			group := ce.env.tc.CreateDummyGroup(fmt.Sprintf("Big scope %d", i))
			mrql := fmt.Sprintf(`type = note AND name ~ \"%d%s\"`, i, strings.Repeat("x", 4000))
			mrqls = append(mrqls, strings.ReplaceAll(mrql, `\"`, `"`))
			grants = append(grants, fmt.Sprintf(`{"name":"q%02d","kind":"query","label":"Big query","config":{"mrql":"%s","params":[],"fields":["id","name"],"scopeGroupId":%d,"limit":10}}`,
				i, mrql, group.ID))
		}
		body := fmt.Sprintf(`{"name":"Big","title":"Big","html":%q,"grants":[%s]}`, ownerHTML, strings.Join(grants, ","))
		w := ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/app", body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String()[:min(600, w.Body.Len())])
		m := decodeOwnerJSON(t, w)
		for _, g := range m["grants"].([]any) {
			gm := g.(map[string]any)
			refs = append(refs, map[string]any{"id": gm["id"], "version": gm["version"]})
		}
		return m["blockId"], m["contentHash"], refs, mrqls
	}
	enable := func(blockID, hash any, refs []any) map[string]any {
		return map[string]any{"operationId": "enableNoteAppGrants", "arguments": map[string]any{"blockId": blockID, "contentHash": hash, "grants": refs}}
	}

	t.Run("one 4 KiB query is shown whole", func(t *testing.T) {
		ce := newConfirmEnv(t)
		blockID, hash, refs, mrqls := create(ce, 1)
		var seen []string
		cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
		callTool(t, cs, "call_operation", enable(blockID, hash, refs))
		require.Len(t, seen, 1)
		assert.Contains(t, seen[0], mrqls[0])
		assert.Contains(t, seen[0], "group “Big scope 0” (#")
		assert.LessOrEqual(t, len(seen[0]), 8<<10)
	})
	t.Run("three 4 KiB queries are refused without asking", func(t *testing.T) {
		ce := newConfirmEnv(t)
		blockID, hash, refs, _ := create(ce, 3)
		var seen []string
		cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
		res := callTool(t, cs, "call_operation", enable(blockID, hash, refs))
		require.True(t, res.IsError, resultText(res))
		assert.Empty(t, seen, "nobody is asked about queries that cannot be shown whole")
		assert.Contains(t, resultText(res), "approve them in the browser")
		assert.Contains(t, resultText(res), "/note?id=")
		var n int64
		ce.env.tc.DB.Model(&models.NoteAppGrant{}).Where("block_id = ? AND state = ?", blockID, models.NoteAppGrantEnabled).Count(&n)
		assert.EqualValues(t, 0, n)
	})
}

// addGrant adds a second collection grant, "extra", to the app and returns its
// id and version. rsvps keeps its own version, because its config is unchanged.
func (ce *confirmEnv) addExtraGrant(app *ownerApp) (id, version uint) {
	ce.t.Helper()
	extra := fmt.Sprintf(`{"name":"extra","kind":"collection","label":"Extras","config":{"groupId":%d,"titleField":"name","permissions":["list","create"],`+
		`"listScope":"own","editScope":"own","maxEntries":100,"fields":[{"name":"name","type":"string","required":true,"maxLength":80}]}}`, app.group)
	body := fmt.Sprintf(`{"blockId":%d,"grants":[%s,%s],"expectedVersions":{"rsvps":%d}}`,
		app.blockID, ownerGrantJSON(app.group, "RSVPs"), extra, app.grantVersion)
	w := ce.oe.req(ownerBearer, http.MethodPut, "/v1/note/app/grants", body)
	require.Equal(ce.t, http.StatusOK, w.Code, w.Body.String())
	for _, g := range decodeOwnerJSON(ce.t, w)["grants"].([]any) {
		gm := g.(map[string]any)
		if gm["name"] == "extra" {
			return uint(gm["id"].(float64)), uint(gm["version"].(float64))
		}
	}
	ce.t.Fatal("extra grant missing from the response")
	return 0, 0
}

// Approving new code re-pins only the grants it names, so a grant that is live
// for the old code and not chosen stops serving. The confirmation says so
// instead of listing it as live.
func TestMCPNoteAppConfirm_UnchosenGrantsStopServingWhenTheCodeChanges(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	extraID, extraVersion := ce.addExtraGrant(app)
	view := ce.viewOf(app)
	app.hash = view["draftContentHash"].(string)
	var seen []string
	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	both := map[string]any{"grants": []any{
		map[string]any{"id": app.grantID, "version": app.grantVersion},
		map[string]any{"id": extraID, "version": extraVersion},
	}}
	res := callTool(t, accepting, "call_operation", enableCall(app, both))
	require.False(t, res.IsError, resultText(res))
	require.Equal(t, models.NoteAppGrantEnabled, ce.grantState(app.grantID))

	// The code changes; only "extra" is approved again.
	w := ce.oe.req(ownerBearer, http.MethodPut, "/v1/note/app/content", fmt.Sprintf(`{"blockId":%d,"title":"Changed"}`, app.blockID))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	app.hash = decodeOwnerJSON(t, w)["contentHash"].(string)
	rsvpsBrief := ""
	for _, g := range ce.viewOf(app)["grants"].([]any) {
		gm := g.(map[string]any)
		if gm["name"] == "rsvps" {
			rsvpsBrief = gm["summary"].(map[string]any)["brief"].(string)
		}
	}
	require.NotEmpty(t, rsvpsBrief)

	seen = nil
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	only := map[string]any{"grants": []any{map[string]any{"id": extraID, "version": extraVersion}}, "share": true}
	callTool(t, declining, "call_operation", enableCall(app, only))
	require.Len(t, seen, 1)
	msg := seen[0]
	assert.Contains(t, msg, "stop serving", msg)
	assert.Contains(t, msg, "- "+rsvpsBrief, "the grant that stops serving is named")
	assert.NotContains(t, msg, "Sharing also makes these app grants live", "an unchosen grant is not live after this approval")
	assert.Contains(t, msg, "rsvps: create (", "the code's call on a grant this approval leaves off is flagged")
}

// Resuming restores only the grants that would serve: with sign-in on, one
// approved by someone other than the sharer stays off.
func TestMCPNoteAppConfirm_ResumeSkipsGrantsApprovedByAnotherAccount(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	var seen []string
	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	res := callTool(t, accepting, "call_operation", enableCall(app, map[string]any{"share": true}))
	require.False(t, res.IsError, resultText(res))
	editor, err := ce.env.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "other-sharer", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	require.NoError(t, ce.env.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).Update("share_created_by_user_id", editor.ID).Error)
	require.Equal(t, http.StatusOK, ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/app/pause", fmt.Sprintf(`{"blockId":%d}`, app.blockID)).Code)

	seen = nil
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	callTool(t, declining, "call_operation", map[string]any{"operationId": "resumeNoteApp", "arguments": map[string]any{"blockId": app.blockID}})
	require.Len(t, seen, 1)
	assert.NotContains(t, seen[0], "Visitors regain 1 grant", seen[0])
	assert.Contains(t, seen[0], "Visitors regain the page only", seen[0])
	assert.Contains(t, seen[0], "stay off", seen[0])
}

// The activity log says how each approval was made: the person's browser
// session or an MCP call the person confirmed.
func TestNoteAppApprovalLogRecordsTheChannel(t *testing.T) {
	channelOf := func(t *testing.T, tc *TestContext, noteID uint) string {
		t.Helper()
		var logs []models.LogEntry
		require.NoError(t, tc.DB.Where("message = ? AND entity_id = ?", "Approved a note app", noteID).Find(&logs).Error)
		require.Len(t, logs, 1)
		var d map[string]any
		require.NoError(t, json.Unmarshal(logs[0].Details, &d))
		s, _ := d["approvalChannel"].(string)
		return s
	}
	t.Run("mcp confirmation", func(t *testing.T) {
		ce := newConfirmEnv(t)
		app := ce.app()
		accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept})
		res := callTool(t, accepting, "call_operation", enableCall(app, nil))
		require.False(t, res.IsError, resultText(res))
		assert.Equal(t, "mcp-confirmation", channelOf(t, ce.env.tc, app.noteID))
	})
	t.Run("browser session", func(t *testing.T) {
		e := newOwnerEnv(t, true)
		app := e.createApp(ownerCookie, ownerHTML, true)
		w := e.req(ownerCookie, http.MethodPost, "/v1/note/app/grant/enable", app.enableBody(""))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, "browser", channelOf(t, e.tc, app.noteID))
	})
}

// stripPrivateFields removes visitors' private values from their entry notes for
// good, so an agent cannot send it without a person confirming, and the person
// is told how many entries lose which keys.
func TestMCPNoteAppConfirm_StrippingPrivateFieldsNeedsAConfirmation(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.privateEntryApp()
	version := uint(ce.viewOf(app)["grants"].([]any)[0].(map[string]any)["version"].(float64))
	strip := func(extra map[string]any) map[string]any {
		a := map[string]any{"blockId": app.blockID, "grants": []any{}, "expectedVersions": map[string]any{"rsvps": version}}
		for k, v := range extra {
			a[k] = v
		}
		return map[string]any{"operationId": "putNoteAppGrants", "arguments": a}
	}
	entryMeta := func() string {
		var note models.Note
		require.NoError(t, ce.env.tc.DB.Where("owner_id = ?", app.group).First(&note).Error)
		return string(note.Meta)
	}

	var seen []string
	// A client that cannot confirm is refused with the same text, nothing stripped.
	plain := ce.env.connect(t, clientOpts{bearer: ce.env.bearer})
	res := callTool(t, plain, "call_operation", strip(map[string]any{"stripPrivateFields": true, "dropEntries": true}))
	require.True(t, res.IsError, resultText(res))
	assert.Contains(t, resultText(res), "needs a confirmation")
	assert.Contains(t, entryMeta(), "ann@example.com")

	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	callTool(t, declining, "call_operation", strip(map[string]any{"stripPrivateFields": true, "dropEntries": true}))
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "1 entry")
	assert.Contains(t, seen[0], "email")
	assert.Contains(t, seen[0], "rsvps")
	assert.Contains(t, seen[0], "cannot be undone")
	assert.Contains(t, seen[0], "lose their link to the app", "the same save also drops the grant's entries")
	assert.Contains(t, entryMeta(), "ann@example.com", "a declined confirmation strips nothing")

	// A dry run strips nothing and asks nothing.
	seen = nil
	dry := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	res = callTool(t, dry, "call_operation", strip(map[string]any{"stripPrivateFields": true, "dropEntries": true, "dryRun": true}))
	require.False(t, res.IsError, resultText(res))
	assert.Empty(t, seen)
	assert.Contains(t, entryMeta(), "ann@example.com")

	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept})
	res = callTool(t, accepting, "call_operation", strip(map[string]any{"stripPrivateFields": true, "dropEntries": true}))
	require.False(t, res.IsError, resultText(res))
	assert.NotContains(t, entryMeta(), "ann@example.com")
	assert.Contains(t, entryMeta(), "Ann")
}

// Removing a grant that holds entries needs its own flag, and over MCP that flag
// is destructive: the confirmation says how many entries lose their link.
func TestMCPNoteAppConfirm_DroppingEntriesNeedsAConfirmation(t *testing.T) {
	ce := newShareGateEnv(t)
	app := ce.enabledApp()
	call := fmt.Sprintf(`{"blockId":%d,"mode":"published","grant":"rsvps","op":"create","args":{"fields":{"name":"Ann"}}}`, app.blockID)
	require.Equal(t, http.StatusOK, ce.oe.req(ownerBearer, http.MethodPost, "/v1/note/app/call", call).Code)
	version := uint(ce.viewOf(app)["grants"].([]any)[0].(map[string]any)["version"].(float64))
	remove := func(extra map[string]any) map[string]any {
		a := map[string]any{"blockId": app.blockID, "grants": []any{}, "expectedVersions": map[string]any{"rsvps": version}}
		for k, v := range extra {
			a[k] = v
		}
		return map[string]any{"operationId": "putNoteAppGrants", "arguments": a}
	}
	entries := func() int64 {
		var n int64
		ce.env.tc.DB.Model(&models.AppEntry{}).Count(&n)
		return n
	}

	// Without the flag: an ordinary mutation, refused by the route.
	var seen []string
	declining := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	res := callTool(t, declining, "call_operation", remove(nil))
	require.True(t, res.IsError)
	assert.Contains(t, resultText(res), "grant_has_entries")
	assert.Empty(t, seen, "no confirmation for a call the route refuses")

	callTool(t, declining, "call_operation", remove(map[string]any{"dropEntries": true}))
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "1 entry")
	assert.Contains(t, seen[0], "rsvps")
	assert.Contains(t, seen[0], "lose their link to the app")
	assert.EqualValues(t, 1, entries(), "a declined confirmation drops nothing")

	seen = nil
	dry := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	res = callTool(t, dry, "call_operation", remove(map[string]any{"dropEntries": true, "dryRun": true}))
	require.False(t, res.IsError, resultText(res))
	assert.Empty(t, seen)
	assert.EqualValues(t, 1, entries())

	accepting := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept})
	res = callTool(t, accepting, "call_operation", remove(map[string]any{"dropEntries": true}))
	require.False(t, res.IsError, resultText(res))
	assert.EqualValues(t, 0, entries())
}

// A takeover (approving with share, or rotating, as someone other than the
// sharer) makes the grants the acting person approved earlier live in every app
// block of the note. The confirmation lists them and says which grants go back
// to pending.
func TestMCPNoteAppConfirm_TakeoverAndRotateListGrantsThatGoLive(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	admin, err := ce.env.tc.AppCtx.GetUserByUsername("admin")
	require.NoError(t, err)
	editor, err := ce.env.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "takeover-editor", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	raw, _, err := ce.env.tc.AppCtx.CreateApiToken(editor.ID, "t", nil)
	require.NoError(t, err)
	editorBearer := "Bearer " + raw

	// The editor approves block A's grant without sharing; the note is then
	// shared by the admin, so that grant is inert until the editor is the sharer.
	accepting := ce.env.connect(t, clientOpts{bearer: editorBearer, answer: accept})
	res := callTool(t, accepting, "call_operation", enableCall(app, nil))
	require.False(t, res.IsError, resultText(res))
	first := ce.viewOf(app)["grants"].([]any)[0].(map[string]any)["summary"].(map[string]any)["brief"].(string)
	require.NoError(t, ce.env.tc.DB.Model(&models.Note{}).Where("id = ?", app.noteID).
		Updates(map[string]any{"share_token": strings.Repeat("s", 32), "share_created_by_user_id": admin.ID}).Error)

	// A second app block, in which the editor approves nothing: taking the share
	// over from there still turns block A's grant on.
	second := ce.oe.createAppOn(app.noteID)
	w := ce.oe.req(ownerBearer, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", second), "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	secondHash := decodeOwnerJSON(t, w)["draftContentHash"].(string)

	var seen []string
	declining := ce.env.connect(t, clientOpts{bearer: editorBearer, answer: &mcp.ElicitResult{Action: "decline"}, seen: &seen})
	callTool(t, declining, "call_operation", map[string]any{"operationId": "enableNoteAppGrants", "arguments": map[string]any{
		"blockId": second, "contentHash": secondHash, "grants": []any{}, "share": true}})
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "Taking over the share also makes these app grants live:\n- "+first, seen[0])
	assert.Contains(t, seen[0], "goes back to pending", seen[0])
	assert.NotContains(t, seen[0], "that you did not approve here", seen[0])

	seen = nil
	callTool(t, declining, "call_operation", map[string]any{"operationId": "rotateNoteShare", "arguments": map[string]any{"noteId": app.noteID}})
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "Rotating also makes you the sharer", seen[0])
	assert.Contains(t, seen[0], "Rotating also makes these app grants live:\n- "+first, seen[0])
}

// A draft the route would refuse for lint errors is refused before anyone is
// asked, with the findings: nobody confirms an approval that cannot happen.
func TestMCPNoteAppConfirm_LintErrorsRefuseBeforeAskingAnyone(t *testing.T) {
	ce := newConfirmEnv(t)
	app := ce.app()
	// Saving refuses a lint error, so the draft is written underneath the route,
	// as content stored before a lint rule existed would be: a form that writes
	// with no status region.
	bad := `{"title":"T","html":"<form><label for=\"n\">Name</label><input id=\"n\"></form><script>mah.create('rsvps',{name:'x'})</script>"}`
	require.NoError(t, ce.env.tc.DB.Model(&models.NoteBlock{}).Where("id = ?", app.blockID).Update("content", []byte(bad)).Error)
	view := ce.viewOf(app)
	require.NotEmpty(t, view["lint"].(map[string]any)["errors"], "the fixture must have a lint error")
	app.hash = view["draftContentHash"].(string)

	var seen []string
	cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	res := callTool(t, cs, "call_operation", enableCall(app, nil))
	require.True(t, res.IsError)
	assert.Empty(t, seen, "nobody is asked")
	assert.Contains(t, resultText(res), "status region")
	assert.Contains(t, resultText(res), "update_app")
	assert.Equal(t, models.NoteAppGrantPending, ce.grantState(app.grantID))
}
