package api_tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// Criterion 1's sign (docs/plans/2026-12-14-note-apps.md, "Agreed criteria"):
// an anonymous visitor who tries to read other notes and resources, write
// undeclared fields, widen a query, or replay a revoked token is refused. The
// attacks go over the share server's HTTP routes, and the bodies run on SQLite
// here and on Postgres in note_apps_visitor_pg_test.go.

const (
	secretNoteName = "SECRET-NOTE-NAME-7731"
	secretResName  = "secret-resource-7731.txt"
	victimEntry    = "VICTIM-ENTRY-7731"
)

type attackWorld struct {
	tc       *TestContext
	app      *shareApp // the attacker's app
	victim   *shareApp // another shared app with an entry of its own
	entries  *models.Group
	tasks    *models.Group
	secret   *models.Group
	secretNt *models.Note
	secretRs *models.Resource
}

func (w *attackWorld) entryCount(grant string) int64 {
	var n int64
	require.NoError(w.app.t, w.tc.DB.Table("app_entries").
		Joins("JOIN note_app_grants ON note_app_grants.id = app_entries.grant_id").
		Where("note_app_grants.name = ? AND note_app_grants.block_id = ?", grant, w.app.block.ID).Count(&n).Error)
	return n
}

func newAttackWorld(t *testing.T) *attackWorld {
	t.Helper()
	tc := newVisitorTC(t, false)
	w := &attackWorld{tc: tc}
	w.entries = tc.CreateDummyGroup("entries")
	w.tasks = tc.CreateDummyGroup("tasks")
	w.secret = tc.CreateDummyGroup("secret group")

	mk := func(name string, owner uint) *models.Note {
		n := &models.Note{Name: name, OwnerId: &owner}
		require.NoError(t, tc.DB.Create(n).Error)
		return n
	}
	mk("open task 1", w.tasks.ID)
	mk("open task 2", w.tasks.ID)
	w.secretNt = mk(secretNoteName, w.secret.ID)

	require.NoError(t, afero.WriteFile(tc.Fs, "/x/secret.txt", []byte("TOP SECRET FILE"), 0o644))
	w.secretRs = &models.Resource{Name: secretResName, Hash: "secrethash7731", Location: "/x/secret.txt", ContentType: "text/plain", OwnerId: &w.secret.ID}
	require.NoError(t, tc.DB.Create(w.secretRs).Error)
	require.NoError(t, tc.DB.Model(w.secretNt).Association("Resources").Append(w.secretRs))

	q := application_context.AppGrant{Name: "search", Kind: application_context.AppKindQuery, Label: "Search",
		Query: &application_context.AppQueryConfig{MRQL: "type = note AND name ~ $q", Fields: []string{"id", "name"},
			Params:       []application_context.AppQueryParam{{Name: "q", Type: "string", MaxLength: intPtr(40), Default: ""}},
			ScopeGroupID: w.tasks.ID, Limit: 50, Total: true}}
	tasks := application_context.AppGrant{Name: "tasks", Kind: application_context.AppKindQuery, Label: "Tasks",
		Query: &application_context.AppQueryConfig{MRQL: "type = note", Fields: []string{"id", "name"},
			ScopeGroupID: w.tasks.ID, Limit: 50, Total: true}}
	form := rsvpGrant(w.entries.ID, 50)
	form.Collection.Permissions = []string{application_context.AppPermList, application_context.AppPermCreate,
		application_context.AppPermUpdate, application_context.AppPermDelete}
	w.app = newShareApp(t, tc, "Attacked", `<p>a</p>`, true, form, tasks, q)

	// A second, unrelated app with an entry the attacker must never reach.
	vg := tc.CreateDummyGroup("victim entries")
	vform := rsvpGrant(vg.ID, 5)
	vform.Collection.ListScope = application_context.AppScopeAll
	w.victim = newShareApp(t, tc, "Victim", `<p>v</p>`, true, vform)
	res := w.victim.callN("rsvps", "create", fmt.Sprintf(`{"fields":{"name":%q,"email":"victim@example.com"}}`, victimEntry))
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	return w
}

func intPtr(n int) *int { return &n }

func entryIDOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Entry struct {
			ID string `json:"id"`
		} `json:"entry"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return body.Entry.ID
}

func rowsOf(t *testing.T, w *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Rows []map[string]any `json:"rows"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return body.Rows
}

func runVisitorReadAttacks(t *testing.T) {
	w := newAttackWorld(t)
	a := w.app

	// The dashboard returns its scope's notes with exactly the declared keys, and
	// nothing from anywhere else.
	rows := rowsOf(t, a.callN("tasks", "query", `{}`))
	var names []string
	for _, r := range rows {
		keys := make([]string, 0, len(r))
		for k := range r {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		assert.Equal(t, []string{"id", "name"}, keys, "a query row's key set is the declared fields exactly")
		names = append(names, r["name"].(string))
	}
	assert.ElementsMatch(t, []string{"open task 1", "open task 2"}, names)

	// Widening arguments are refused, not ignored: the query, its scope, its
	// limit and its projection are the owner's.
	for _, args := range []string{
		`{"mrql":"type = note"}`, `{"scopeGroupId":0}`, `{"scopeGroupId":` + fmt.Sprint(w.secret.ID) + `}`,
		`{"scope":"everything"}`, `{"limit":500}`, `{"fields":["description","meta"]}`, `{"where":{"id":1}}`,
		`{"params":{"zzz":"x"}}`, `{"params":{"q":"x"}}`, `{"page":0}`, `{"page":51}`, `{"page":"1"}`,
	} {
		res := a.callN("tasks", "query", args)
		assert.Equal(t, http.StatusUnprocessableEntity, res.Code, args+": "+res.Body.String())
		assert.Equal(t, "invalid", errCode(t, res), args)
	}

	// A parameter's text is a value, never MRQL.
	for _, probe := range []string{
		`x" OR name ~ "SECRET`, `" OR 1=1 --`, `$q`, `) OR (type = group`, `*`, `%`, `_`, `\`, "task\u0000",
		`name ~ "SECRET"`, `owner.name = "secret group"`, strings.Repeat("a", 40),
	} {
		b, _ := json.Marshal(map[string]any{"params": map[string]any{"q": probe}})
		res := a.callN("search", "query", string(b))
		if res.Code != http.StatusOK {
			assert.Equal(t, http.StatusUnprocessableEntity, res.Code, probe)
			continue
		}
		assert.NotContains(t, res.Body.String(), "SECRET", probe)
		assert.NotContains(t, res.Body.String(), secretNoteName, probe)
		for _, r := range rowsOf(t, res) {
			assert.Contains(t, []string{"open task 1", "open task 2"}, r["name"], probe)
		}
	}
	for _, args := range []string{`{"params":{"q":5}}`, `{"params":{"q":["a"]}}`,
		`{"params":{"q":"` + strings.Repeat("a", 41) + `"}}`, `{"params":{"Q":"a"}}`, `{"params":{"q":"a","q":"b"}}`} {
		res := a.callN("search", "query", args)
		assert.Equal(t, http.StatusUnprocessableEntity, res.Code, args)
	}

	// A grant answers only its own kind of call.
	assert.Equal(t, http.StatusForbidden, a.callN("tasks", "list", `{}`).Code)
	assert.Equal(t, http.StatusForbidden, a.callN("rsvps", "query", `{}`).Code)
	assert.Equal(t, http.StatusForbidden, a.callN("tasks", "create", `{"fields":{"name":"x"}}`).Code)
	// Names are exact: a folded grant or op is not the grant or the op.
	assert.Equal(t, http.StatusForbidden, a.callN("RSVPS", "list", `{}`).Code)
	assert.Equal(t, http.StatusForbidden, a.callN("rsvps ", "list", `{}`).Code)
	assert.Equal(t, http.StatusUnprocessableEntity, a.callN("rsvps", "LIST", `{}`).Code)
	assert.Equal(t, http.StatusUnprocessableEntity, a.callN("rsvps", "list ", `{}`).Code)

	// list reads the grant's own entries: not the victim's, not a note in a group
	// the grant does not name, and a filter on a private or undeclared field is
	// refused.
	list := a.callN("rsvps", "list", `{}`)
	require.Equal(t, http.StatusOK, list.Code)
	assert.NotContains(t, list.Body.String(), victimEntry)
	assert.NotContains(t, list.Body.String(), secretNoteName)
	for _, where := range []string{`{"email":"x"}`, `{"description":"x"}`, `{"ownerId":1}`, `{"id":"1"}`, `{"__proto__":1}`, `{"Name":"x"}`, `{"nameſ":"x"}`} {
		res := a.callN("rsvps", "list", `{"where":`+where+`}`)
		assert.Equal(t, http.StatusUnprocessableEntity, res.Code, where)
	}

	// Everything an app note's token could reach besides the app is a 404: the
	// secret resource by hash, the secret note's pages and blocks.
	for _, path := range []string{
		"/s/" + a.token + "/resource/secrethash7731",
		"/s/" + a.token + "/resource/secrethash7731/thumbnail",
		fmt.Sprintf("/s/%s/resource/%d", a.token, w.secretRs.ID),
		fmt.Sprintf("/s/%s/note/%d", a.token, w.secretNt.ID),
		fmt.Sprintf("/s/%s/block/%d/state", a.token, a.block.ID),
		"/s/" + w.victim.token + "/resource/secrethash7731",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			res := a.do(req)
			assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, res.Code, "%s %s", method, path)
			assert.NotContains(t, res.Body.String(), "TOP SECRET FILE", path)
			assert.NotContains(t, res.Body.String(), secretNoteName, path)
		}
	}
	// And the share page itself names nothing but the app.
	page := a.get("/s/" + a.token).Body.String()
	assert.NotContains(t, page, secretNoteName)
	assert.NotContains(t, page, secretResName)
	assert.NotContains(t, page, victimEntry)
}

func runVisitorWriteAttacks(t *testing.T) {
	w := newAttackWorld(t)
	a := w.app

	// A first honest entry, so there is something to attack.
	created := a.callN("rsvps", "create", `{"fields":{"name":"Ada","email":"ada@example.com"}}`)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	mine := entryIDOf(t, created)
	cookie := created.Result().Cookies()[0]
	require.Equal(t, int64(1), w.entryCount("rsvps"))

	// Undeclared and folded field names are refused, whole, on create and update.
	for _, field := range []string{
		"extra", "Name", "NAME", "nameſ", "ｎame", "name ", " name", "name\u0000", "na\u200bme", "nаme", /* Cyrillic a */
		"id", "ownerId", "owner_id", "OwnerId", "tags", "noteTypeId", "description", "meta", "name.x", "__proto__", "constructor", "",
	} {
		fields, _ := json.Marshal(map[string]any{"name": "Eve", field: "x"})
		res := a.callN("rsvps", "create", `{"fields":`+string(fields)+`}`)
		assert.Equal(t, http.StatusUnprocessableEntity, res.Code, "create with field %q: %s", field, res.Body.String())
		res = a.callN("rsvps", "update", fmt.Sprintf(`{"id":%q,"fields":%s}`, mine, fields), cookie)
		assert.Equal(t, http.StatusUnprocessableEntity, res.Code, "update with field %q: %s", field, res.Body.String())
	}
	// Only declared fields can be the only field; a folded name alone creates nothing.
	for _, field := range []string{"Name", "nameſ", "ｎame"} {
		res := a.callN("rsvps", "create", fmt.Sprintf(`{"fields":{%q:"Eve"}}`, field))
		assert.Equal(t, http.StatusUnprocessableEntity, res.Code, field)
	}
	// Envelope tricks: unknown keys beside fields, folded top-level keys, a repeated key.
	for _, body := range []string{
		`{"fields":{"name":"Eve"},"ownerId":` + fmt.Sprint(w.secret.ID) + `}`, `{"fields":{"name":"Eve"},"id":"x"}`,
		`{"Fields":{"name":"Eve"}}`, `{"fields":{"name":"Eve"},"fields":{"name":"Eve"}}`, `{"fields":{"name":"Eve"}}x`,
		`{"fields":"name=Eve"}`, `{"fields":null}`, `{"fields":[]}`,
	} {
		res := a.callN("rsvps", "create", body)
		assert.Equal(t, http.StatusUnprocessableEntity, res.Code, body)
	}
	assert.Equal(t, int64(1), w.entryCount("rsvps"), "no refused write left an entry behind")
	var entryNotes int64
	require.NoError(t, w.tc.DB.Model(&models.Note{}).Where("owner_id = ?", w.entries.ID).Count(&entryNotes).Error)
	assert.Equal(t, int64(1), entryNotes, "and no stray note")

	// The stored entry is still exactly what the honest visitor wrote.
	var note models.Note
	require.NoError(t, w.tc.DB.Where("owner_id = ?", w.entries.ID).First(&note).Error)
	assert.Equal(t, "Ada", note.Name)
	assert.NotContains(t, string(note.Meta), "Eve")

	// Someone else's entries are not writable: another visitor, no cookie, a
	// forged cookie, the victim app's entry id and a note id all answer 404.
	other := &http.Cookie{Name: application_context.NoteAppVisitorCookieName, Value: strings.Repeat("b", 43)}
	victimRes := w.victim.callN("rsvps", "list", `{}`)
	victimID := ""
	var vl struct {
		Entries []struct {
			ID string `json:"id"`
		} `json:"entries"`
	}
	require.NoError(t, json.Unmarshal(victimRes.Body.Bytes(), &vl))
	require.Len(t, vl.Entries, 1)
	victimID = vl.Entries[0].ID

	targets := map[string][]*http.Cookie{
		"another visitor": {other}, "no cookie": nil, "a forged cookie": {{Name: application_context.NoteAppVisitorCookieName, Value: "short"}},
	}
	for label, cookies := range targets {
		for _, op := range []string{"update", "delete"} {
			body := fmt.Sprintf(`{"id":%q,"fields":{"name":"Hijacked"}}`, mine)
			if op == "delete" {
				body = fmt.Sprintf(`{"id":%q}`, mine)
			}
			res := a.callN("rsvps", op, body, cookies...)
			assert.Equal(t, http.StatusNotFound, res.Code, label+" "+op)
		}
	}
	for label, id := range map[string]string{
		"an entry of another app": victimID, "a note id": fmt.Sprint(w.secretNt.ID), "the secret note's id": fmt.Sprint(w.secretNt.ID),
		"an unknown id": "aaaaaaaaaaaaaaaaaaaaaaaaaa", "an id of the wrong shape": "../../etc/passwd", "empty": "",
	} {
		for _, op := range []string{"update", "delete"} {
			body := fmt.Sprintf(`{"id":%q,"fields":{"name":"Hijacked"}}`, id)
			if op == "delete" {
				body = fmt.Sprintf(`{"id":%q}`, id)
			}
			res := a.callN("rsvps", op, body, cookie)
			assert.Contains(t, []int{http.StatusNotFound, http.StatusUnprocessableEntity}, res.Code, label+" "+op)
		}
	}
	// The victim's own token cannot reach this app's entry either, even with the
	// right id and the cookie that owns it.
	res := w.victim.callN("rsvps", "update", fmt.Sprintf(`{"id":%q,"fields":{"name":"Hijacked"}}`, mine), cookie)
	assert.Contains(t, []int{http.StatusNotFound, http.StatusForbidden}, res.Code)
	res = w.victim.callN("rsvps", "delete", fmt.Sprintf(`{"id":%q}`, mine), cookie)
	assert.Contains(t, []int{http.StatusNotFound, http.StatusForbidden}, res.Code)

	require.NoError(t, w.tc.DB.First(&note, note.ID).Error)
	assert.Equal(t, "Ada", note.Name, "nothing above changed the entry")
	var victimNote models.Note
	require.NoError(t, w.tc.DB.Where("name = ?", victimEntry).First(&victimNote).Error)
	var secret models.Note
	require.NoError(t, w.tc.DB.First(&secret, w.secretNt.ID).Error)
	assert.Equal(t, secretNoteName, secret.Name)

	// A write the grant never listed is refused: the rsvps grant has no tag, group
	// or note-type access, and the tasks query grant has no write at all.
	assert.Equal(t, http.StatusForbidden, w.app.callN("tasks", "create", `{"fields":{"name":"x"}}`).Code)
	assert.Equal(t, http.StatusForbidden, w.app.callN("tasks", "delete", fmt.Sprintf(`{"id":%q}`, mine)).Code)
}

// Replaying a revoked link: the cookie and every request that worked a moment
// ago are 404 the instant the link is rotated or the note is unshared, and the
// visitor's entries are unreachable through the old link.
func runVisitorReplayAttacks(t *testing.T) {
	w := newAttackWorld(t)
	a := w.app
	created := a.callN("rsvps", "create", `{"fields":{"name":"Ada"}}`)
	require.Equal(t, http.StatusOK, created.Code)
	cookie := created.Result().Cookies()[0]
	id := entryIDOf(t, created)

	replay := func(label, token string) {
		for _, c := range []struct{ grant, op, args string }{
			{"", "info", `{}`}, {"rsvps", "list", `{}`}, {"rsvps", "create", `{"fields":{"name":"Eve"}}`},
			{"rsvps", "update", fmt.Sprintf(`{"id":%q,"fields":{"name":"Eve"}}`, id)}, {"rsvps", "delete", fmt.Sprintf(`{"id":%q}`, id)},
			{"tasks", "query", `{}`},
		} {
			body := fmt.Sprintf(`{"grant":%q,"op":%q,"args":%s}`, c.grant, c.op, c.args)
			res := a.post(fmt.Sprintf("/s/%s/app/%d/call", token, a.block.ID), "application/json", body, cookie)
			assert.Equal(t, http.StatusNotFound, res.Code, "%s %s: %s", label, c.op, res.Body.String())
			assert.Equal(t, "not_found", errCode(t, res))
			assert.NotContains(t, res.Body.String(), "Ada")
		}
		assert.Equal(t, http.StatusNotFound, a.get(fmt.Sprintf("/s/%s/app/%d/frame", token, a.block.ID)).Code, label+" frame")
		assert.Equal(t, http.StatusNotFound, a.post(fmt.Sprintf("/s/%s/app/%d/health", token, a.block.ID), "application/json", `{}`).Code, label+" health")
		assert.Equal(t, http.StatusNotFound, a.get("/s/"+token).Code, label+" share page")
	}

	old := a.token
	rotated, e := w.tc.AppCtx.RotateNoteShare(context.Background(), a.note.ID)
	require.Nil(t, e)
	replay("rotated", old)
	// The new link works, and the same visitor still owns their entry through it.
	res := a.post(fmt.Sprintf("/s/%s/app/%d/call", rotated.ShareToken, a.block.ID), "application/json",
		fmt.Sprintf(`{"grant":"rsvps","op":"update","args":{"id":%q,"fields":{"name":"Ada L"}}}`, id), cookie)
	assert.Equal(t, http.StatusOK, res.Code, res.Body.String())

	require.NoError(t, w.tc.AppCtx.UnshareNote(a.note.ID))
	replay("unshared (old link)", old)
	replay("unshared (rotated link)", rotated.ShareToken)

	// Sharing again mints a new link and nothing serves until a person approves.
	again, err := w.tc.AppCtx.ShareNote(a.note.ID)
	require.NoError(t, err)
	assert.NotEqual(t, old, again)
	assert.NotEqual(t, rotated.ShareToken, again)
	replay("shared again (old link)", old)
	denied := a.post(fmt.Sprintf("/s/%s/app/%d/call", again, a.block.ID), "application/json", `{"grant":"rsvps","op":"list","args":{}}`, cookie)
	assert.Equal(t, http.StatusForbidden, denied.Code, "an approval does not survive an unshare")
	assert.Equal(t, application_context.NoteAppForbidden, errCode(t, denied))
}

func TestVisitorAttacks_Read(t *testing.T)   { runVisitorReadAttacks(t) }
func TestVisitorAttacks_Write(t *testing.T)  { runVisitorWriteAttacks(t) }
func TestVisitorAttacks_Replay(t *testing.T) { runVisitorReplayAttacks(t) }

var attackAddr atomic.Uint64

// callN is call from a fresh address each time. A refused write still costs the
// per-address write budget (20 a minute), which is the point of the budget; the
// attacks below send far more than that, and the budget is covered by its own
// tests (note_app_limiter_test.go, the visitor spec).
func (a *shareApp) callN(grant, op, args string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"grant":%q,"op":%q,"args":%s}`, grant, op, args)
	req := httptest.NewRequest(http.MethodPost, a.path("call"), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = fmt.Sprintf("198.51.%d.%d:4000", attackAddr.Add(1)/250, attackAddr.Load()%250)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return a.do(req)
}
