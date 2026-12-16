package api_tests

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/query_models"
)

// Issue #89. The share server renders /s/<token> on the principal-less singleton,
// and four block kinds carry IDs it dereferences: gallery resourceIds,
// references groupIds, a table's queryId and a calendar's source.resourceId. A
// group-limited user could write outside IDs into a note in its own subtree,
// share it, and read the referenced rows, file bytes, saved-SQL output and ICS
// events from the unauthenticated share port.
//
// Three layers close it, and each has a test here: block writes refuse the
// reference (1), sharing refuses a note that already holds one (2), and the share
// server resolves references as the account that shared the note, so a block
// that reaches the note some other way still resolves nothing outside that
// account's scope (3). The positive controls pin that an admin's share, and a
// share made with auth off, still render all four kinds.

const (
	scopedRefOutsideHash     = "0e5a1de0e5a1de0e5a1de0e5a1de0e5a1de0e5a1"
	scopedRefOutsideName     = "OUTSIDE-SECRET-FILE.bin"
	scopedRefOutsideBytes    = "TOP-SECRET-FILE-BYTES"
	scopedRefOutsideGroup    = "OUTSIDE-GROUP-NAME"
	scopedRefOutsideDesc     = "OUTSIDE-GROUP-DESCRIPTION"
	scopedRefSQLSecret       = "SAVED-SQL-SECRET-ROW"
	scopedRefMeetingTitle    = "SECRET-MEETING-TITLE"
	scopedRefInsideName      = "INSIDE-VISIBLE-FILE.bin"
	scopedRefInsideHash      = "1a51de1a51de1a51de1a51de1a51de1a51de1a51"
	scopedRefCalendarQuery   = "?start=2026-06-01&end=2026-06-30"
	scopedRefICSOutsideHash  = "0c5ca10c5ca10c5ca10c5ca10c5ca10c5ca10c5c"
	scopedRefICSOutsideBytes = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\nBEGIN:VEVENT\r\nUID:secret-1\r\nDTSTART:20260615T100000Z\r\nDTEND:20260615T110000Z\r\nSUMMARY:" + scopedRefMeetingTitle + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
)

type scopedRefFixture struct {
	tc                 *TestContext
	root, outside      *models.Group
	insideRes          *models.Resource
	outsideRes, icsRes *models.Resource
	query              *models.Query
	scopedUser         *models.User
	adminUser          *models.User
}

// newScopedRefEnv is a share-enabled, auth-on environment with a root group the
// scoped user is confined to and an outside group holding a file resource, an
// ICS resource and a group description the user must never reach.
func newScopedRefEnv(t *testing.T, authOn bool) *scopedRefFixture {
	t.Helper()
	tc := setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) {
		c.AuthEnabled = authOn
		c.SessionTTL = time.Hour
		c.SharePort = "18399"
		c.ShareBindAddress = "127.0.0.1"
	})
	tc.AppCtx.MarkShareServerListening()
	if sqlDB, err := tc.DB.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}

	f := &scopedRefFixture{tc: tc}
	f.root = &models.Group{Name: "share-scope-root"}
	require.NoError(t, tc.DB.Create(f.root).Error)
	f.outside = &models.Group{Name: scopedRefOutsideGroup, Description: scopedRefOutsideDesc}
	require.NoError(t, tc.DB.Create(f.outside).Error)

	require.NoError(t, afero.WriteFile(tc.Fs, "/outside/secret.bin", []byte(scopedRefOutsideBytes), 0o644))
	require.NoError(t, afero.WriteFile(tc.Fs, "/outside/secret.ics", []byte(scopedRefICSOutsideBytes), 0o644))
	require.NoError(t, afero.WriteFile(tc.Fs, "/inside/visible.bin", []byte("inside bytes"), 0o644))

	f.outsideRes = &models.Resource{Name: scopedRefOutsideName, Hash: scopedRefOutsideHash, Location: "/outside/secret.bin", ContentType: "application/octet-stream", OwnerId: &f.outside.ID}
	require.NoError(t, tc.DB.Create(f.outsideRes).Error)
	f.icsRes = &models.Resource{Name: "outside.ics", Hash: scopedRefICSOutsideHash, Location: "/outside/secret.ics", ContentType: "text/calendar", OwnerId: &f.outside.ID}
	require.NoError(t, tc.DB.Create(f.icsRes).Error)
	f.insideRes = &models.Resource{Name: scopedRefInsideName, Hash: scopedRefInsideHash, Location: "/inside/visible.bin", ContentType: "application/octet-stream", OwnerId: &f.root.ID}
	require.NoError(t, tc.DB.Create(f.insideRes).Error)

	f.query = &models.Query{Name: "share-scope-secret-query", Text: "SELECT '" + scopedRefSQLSecret + "' AS leaked"}
	require.NoError(t, tc.DB.Create(f.query).Error)

	var err error
	f.scopedUser, err = tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "share-scoped", Password: "password1", Role: models.RoleUser, ScopeGroupId: &f.root.ID,
	})
	require.NoError(t, err)
	f.adminUser, err = tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "share-admin", Password: "password1", Role: models.RoleAdmin,
	})
	require.NoError(t, err)
	return f
}

func (f *scopedRefFixture) scoped() *application_context.MahresourcesContext {
	return f.tc.AppCtx.WithPrincipal(auth.FromUser(f.scopedUser))
}

func (f *scopedRefFixture) admin() *application_context.MahresourcesContext {
	return f.tc.AppCtx.WithPrincipal(auth.FromUser(f.adminUser))
}

// outsideBlockContents is one out-of-subtree reference per block kind.
func (f *scopedRefFixture) outsideBlockContents() map[string]string {
	return map[string]string{
		"gallery":    fmt.Sprintf(`{"resourceIds":[%d]}`, f.outsideRes.ID),
		"references": fmt.Sprintf(`{"groupIds":[%d]}`, f.outside.ID),
		"table":      fmt.Sprintf(`{"queryId":%d,"queryParams":{}}`, f.query.ID),
		"calendar":   fmt.Sprintf(`{"calendars":[{"id":"c1","name":"c","source":{"type":"resource","resourceId":%d}}]}`, f.icsRes.ID),
	}
}

// insertOutsideBlocks writes the four out-of-subtree blocks straight into the
// database, the way a block written before the write-time check existed, or by
// an unscoped account, reaches a note in the scoped user's subtree. It returns
// the calendar block's id.
func (f *scopedRefFixture) insertOutsideBlocks(t *testing.T, noteID uint) uint {
	t.Helper()
	var calendarID uint
	for i, kind := range []string{"gallery", "references", "table", "calendar"} {
		b := &models.NoteBlock{NoteID: noteID, Type: kind, Position: fmt.Sprintf("b%d", i), Content: []byte(f.outsideBlockContents()[kind]), State: []byte("{}")}
		require.NoError(t, f.tc.DB.Create(b).Error)
		if kind == "calendar" {
			calendarID = b.ID
		}
	}
	return calendarID
}

func shareGet(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// Layer 1: a scoped principal cannot write an out-of-subtree reference into a
// block, on create or on update. In-subtree references still work.
func TestScopedBlockWritesRefuseOutOfScopeReferences(t *testing.T) {
	f := newScopedRefEnv(t, true)
	scoped := f.scoped()
	note := &models.Note{Name: "scoped-write-note", OwnerId: &f.root.ID}
	require.NoError(t, f.tc.DB.Create(note).Error)

	for kind, content := range f.outsideBlockContents() {
		t.Run(kind, func(t *testing.T) {
			_, err := scoped.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: kind, Content: json.RawMessage(content)})
			require.Error(t, err, "CreateBlock accepted an out-of-subtree %s reference", kind)
			assert.True(t, errors.Is(err, application_context.ErrBlockReferenceOutOfScope), "unexpected error: %v", err)

			// A default (empty) block of the same kind is fine; updating it to
			// the outside reference is not.
			blk, err := scoped.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: kind})
			require.NoError(t, err)
			_, err = scoped.UpdateBlockContent(blk.ID, json.RawMessage(content))
			require.Error(t, err, "UpdateBlockContent accepted an out-of-subtree %s reference", kind)
			assert.True(t, errors.Is(err, application_context.ErrBlockReferenceOutOfScope), "unexpected error: %v", err)

			var stored models.NoteBlock
			require.NoError(t, f.tc.DB.First(&stored, blk.ID).Error)
			assert.NotEqual(t, content, string(stored.Content), "the refused update was persisted")
		})
	}

	// Positive controls: references inside the subtree are still accepted.
	_, err := scoped.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "gallery", Content: json.RawMessage(fmt.Sprintf(`{"resourceIds":[%d]}`, f.insideRes.ID))})
	assert.NoError(t, err, "in-subtree gallery reference refused")
	_, err = scoped.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "references", Content: json.RawMessage(fmt.Sprintf(`{"groupIds":[%d]}`, f.root.ID))})
	assert.NoError(t, err, "in-subtree references block refused")
	_, err = scoped.CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "table", Content: json.RawMessage(`{"columns":["a"],"rows":[["1"]]}`)})
	assert.NoError(t, err, "manual table refused")

	// And an unscoped account may still reference anything.
	for kind, content := range f.outsideBlockContents() {
		_, err := f.admin().CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: kind, Content: json.RawMessage(content)})
		assert.NoError(t, err, "admin refused an outside %s reference", kind)
	}
}

// Layer 2: a scoped principal cannot mint a share token for a note that already
// carries an out-of-subtree reference, through the application or the API.
func TestScopedShareRefusesNoteWithOutOfScopeBlocks(t *testing.T) {
	f := newScopedRefEnv(t, true)
	for kind, content := range f.outsideBlockContents() {
		t.Run(kind, func(t *testing.T) {
			note := &models.Note{Name: "scoped-share-" + kind, OwnerId: &f.root.ID}
			require.NoError(t, f.tc.DB.Create(note).Error)
			require.NoError(t, f.tc.DB.Create(&models.NoteBlock{NoteID: note.ID, Type: kind, Position: "a", Content: []byte(content), State: []byte("{}")}).Error)

			_, err := f.scoped().ShareNote(note.ID)
			require.Error(t, err, "a scoped user shared a note with an outside %s reference", kind)
			assert.True(t, errors.Is(err, application_context.ErrBlockReferenceOutOfScope), "unexpected error: %v", err)

			var reloaded models.Note
			require.NoError(t, f.tc.DB.First(&reloaded, note.ID).Error)
			assert.Nil(t, reloaded.ShareToken, "a refused share still minted a token")
		})
	}

	// Through the HTTP route the refusal is a 403, not a 500.
	note := &models.Note{Name: "scoped-share-http", OwnerId: &f.root.ID}
	require.NoError(t, f.tc.DB.Create(note).Error)
	f.insertOutsideBlocks(t, note.ID)
	raw, _, err := f.tc.AppCtx.CreateApiToken(f.scopedUser.ID, "t", nil)
	require.NoError(t, err)
	resp := doReq(f.tc, http.MethodPost, fmt.Sprintf("/v1/note/share?noteId=%d", note.ID),
		map[string]string{"Authorization": "Bearer " + raw, "Accept": "application/json"}, nil, nil)
	assert.Equal(t, http.StatusForbidden, resp.Code, "body=%s", resp.Body.String())

	// A clean note still shares.
	clean := &models.Note{Name: "scoped-share-clean", OwnerId: &f.root.ID}
	require.NoError(t, f.tc.DB.Create(clean).Error)
	_, err = f.scoped().ShareNote(clean.ID)
	assert.NoError(t, err)
}

// Layer 3: when a scoped account shared the note, the share server resolves
// block references as that account. Blocks that reached the note after the
// share (here: written straight to the database) resolve nothing outside it.
func TestShareServerResolvesBlockReferencesAsTheSharer(t *testing.T) {
	f := newScopedRefEnv(t, true)
	shareRouter := setupShareServer(t, f.tc)

	note := &models.Note{Name: "scoped-shared-note", OwnerId: &f.root.ID}
	require.NoError(t, f.tc.DB.Create(note).Error)
	_, err := f.scoped().CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: "gallery", Content: json.RawMessage(fmt.Sprintf(`{"resourceIds":[%d]}`, f.insideRes.ID))})
	require.NoError(t, err)
	token, err := f.scoped().ShareNote(note.ID)
	require.NoError(t, err)
	calendarID := f.insertOutsideBlocks(t, note.ID)

	page := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, page.Code, page.Body.String())
	body := page.Body.String()
	assert.Contains(t, body, scopedRefInsideName, "in-subtree gallery resource no longer renders")
	for _, secret := range []string{scopedRefOutsideHash, scopedRefOutsideName, scopedRefOutsideGroup, scopedRefOutsideDesc, scopedRefSQLSecret} {
		assert.NotContains(t, body, secret, "share page leaks %q", secret)
	}

	res := shareGet(t, shareRouter, "/s/"+token+"/resource/"+scopedRefOutsideHash)
	assert.Equal(t, http.StatusNotFound, res.Code, "outside file served: %s", res.Body.String())
	assert.NotContains(t, res.Body.String(), scopedRefOutsideBytes)
	assert.Equal(t, http.StatusOK, shareGet(t, shareRouter, "/s/"+token+"/resource/"+scopedRefInsideHash).Code, "inside file no longer served")

	cal := shareGet(t, shareRouter, fmt.Sprintf("/s/%s/block/%d/calendar/events%s", token, calendarID, scopedRefCalendarQuery))
	assert.NotContains(t, cal.Body.String(), scopedRefMeetingTitle, "calendar leaks the outside ICS file")

	// A sharer whose account is disabled resolves nothing at all.
	require.NoError(t, f.tc.DB.Model(&models.User{}).Where("id = ?", f.scopedUser.ID).Update("disabled", true).Error)
	page = shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, page.Code)
	assert.NotContains(t, page.Body.String(), scopedRefInsideName, "a disabled sharer's share still resolves references")
	assert.Equal(t, http.StatusNotFound, shareGet(t, shareRouter, "/s/"+token+"/resource/"+scopedRefInsideHash).Code)
}

// Positive control: an admin's share, and a share made with auth off, render all
// four block kinds exactly as before.
func TestShareServerUnscopedSharerStillRendersAllBlockKinds(t *testing.T) {
	cases := []struct {
		name   string
		authOn bool
		share  func(f *scopedRefFixture, noteID uint) string
	}{
		{"admin", true, func(f *scopedRefFixture, noteID uint) string {
			token, err := f.admin().ShareNote(noteID)
			require.NoError(t, err)
			return token
		}},
		{"auth-off", false, func(f *scopedRefFixture, noteID uint) string {
			return shareNote(t, f.tc, noteID)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newScopedRefEnv(t, c.authOn)
			shareRouter := setupShareServer(t, f.tc)
			note := &models.Note{Name: "unscoped-shared-note", OwnerId: &f.root.ID}
			require.NoError(t, f.tc.DB.Create(note).Error)
			calendarID := f.insertOutsideBlocks(t, note.ID)
			token := c.share(f, note.ID)

			page := shareGet(t, shareRouter, "/s/"+token)
			require.Equal(t, http.StatusOK, page.Code, page.Body.String())
			body := page.Body.String()
			for _, want := range []string{scopedRefOutsideHash, scopedRefOutsideName, scopedRefOutsideGroup, scopedRefOutsideDesc, scopedRefSQLSecret} {
				assert.Contains(t, body, want, "unscoped share no longer renders %q", want)
			}
			res := shareGet(t, shareRouter, "/s/"+token+"/resource/"+scopedRefOutsideHash)
			assert.Equal(t, http.StatusOK, res.Code)
			assert.True(t, strings.Contains(res.Body.String(), scopedRefOutsideBytes))
			cal := shareGet(t, shareRouter, fmt.Sprintf("/s/%s/block/%d/calendar/events%s", token, calendarID, scopedRefCalendarQuery))
			assert.Equal(t, http.StatusOK, cal.Code, cal.Body.String())
			assert.Contains(t, cal.Body.String(), scopedRefMeetingTitle)
		})
	}
}

// dupKeyBlockContents carries each out-of-subtree reference under its real key
// and an empty case-variant duplicate after it. encoding/json decodes a struct
// case-insensitively with the last key winning, so a struct-based check saw the
// empty value, while the share server, reading exact keys from a map, saw the
// outside reference.
func (f *scopedRefFixture) dupKeyBlockContents() map[string]string {
	return map[string]string{
		"gallery":    fmt.Sprintf(`{"resourceIds":[%d],"RESOURCEIDS":[]}`, f.outsideRes.ID),
		"references": fmt.Sprintf(`{"groupIds":[%d],"GroupIds":[]}`, f.outside.ID),
		"table":      fmt.Sprintf(`{"queryId":%d,"QUERYID":null,"queryParams":{}}`, f.query.ID),
	}
}

// The write-time and share-time checks read block references exactly as the
// share server does, so a case-variant duplicate key cannot make them disagree.
// The sharer here is one the share server resolves broadly (an admin, or a
// legacy share with no recorded sharer), so the write-time check is the only
// thing between the scoped user and the public page.
func TestScopedBlockWritesRefuseCaseVariantDuplicateKeys(t *testing.T) {
	sharers := []struct {
		name  string
		share func(t *testing.T, f *scopedRefFixture, noteID uint) string
	}{
		{"admin-sharer", func(t *testing.T, f *scopedRefFixture, noteID uint) string {
			token, err := f.admin().ShareNote(noteID)
			require.NoError(t, err)
			return token
		}},
		{"legacy-share", func(t *testing.T, f *scopedRefFixture, noteID uint) string {
			token, err := f.admin().ShareNote(noteID)
			require.NoError(t, err)
			require.NoError(t, f.tc.DB.Model(&models.Note{}).Where("id = ?", noteID).Update("share_created_by_user_id", nil).Error)
			return token
		}},
	}
	for _, sh := range sharers {
		t.Run(sh.name, func(t *testing.T) {
			f := newScopedRefEnv(t, true)
			shareRouter := setupShareServer(t, f.tc)
			note := &models.Note{Name: "team-note", OwnerId: &f.root.ID}
			require.NoError(t, f.tc.DB.Create(note).Error)
			token := sh.share(t, f, note.ID)

			for kind, content := range f.dupKeyBlockContents() {
				t.Run(kind, func(t *testing.T) {
					_, err := f.scoped().CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: kind, Content: json.RawMessage(content)})
					require.Error(t, err, "CreateBlock accepted a case-variant duplicate %s payload", kind)

					blk, err := f.scoped().CreateBlock(&query_models.NoteBlockEditor{NoteID: note.ID, Type: kind})
					require.NoError(t, err)
					_, err = f.scoped().UpdateBlockContent(blk.ID, json.RawMessage(content))
					require.Error(t, err, "UpdateBlockContent accepted a case-variant duplicate %s payload", kind)
				})
			}

			page := shareGet(t, shareRouter, "/s/"+token)
			require.Equal(t, http.StatusOK, page.Code, page.Body.String())
			body := page.Body.String()
			for _, secret := range []string{scopedRefOutsideHash, scopedRefOutsideName, scopedRefOutsideGroup, scopedRefOutsideDesc, scopedRefSQLSecret} {
				assert.NotContains(t, body, secret, "share page leaks %q", secret)
			}
			res := shareGet(t, shareRouter, "/s/"+token+"/resource/"+scopedRefOutsideHash)
			assert.Equal(t, http.StatusNotFound, res.Code)
			assert.NotContains(t, res.Body.String(), scopedRefOutsideBytes)
		})
	}
}

// The share-time check reads stored blocks the way the share server will: a
// scoped user cannot share a note whose stored block hides an outside reference
// behind a case-variant duplicate key.
func TestScopedShareRefusesCaseVariantDuplicateKeyBlocks(t *testing.T) {
	f := newScopedRefEnv(t, true)
	for kind, content := range f.dupKeyBlockContents() {
		t.Run(kind, func(t *testing.T) {
			note := &models.Note{Name: "scoped-dup-share-" + kind, OwnerId: &f.root.ID}
			require.NoError(t, f.tc.DB.Create(note).Error)
			require.NoError(t, f.tc.DB.Create(&models.NoteBlock{NoteID: note.ID, Type: kind, Position: "a", Content: []byte(content), State: []byte("{}")}).Error)

			_, err := f.scoped().ShareNote(note.ID)
			require.Error(t, err, "a scoped user shared a note hiding an outside %s reference", kind)
			assert.True(t, errors.Is(err, application_context.ErrBlockReferenceOutOfScope), "unexpected error: %v", err)
		})
	}
}

// #156: a note an unscoped account shared can carry blocks that reach outside a
// scoped user's subtree. Handing that user the token would let it read, from
// the share server (which resolves as the sharer), what its scope hides. The
// token is withheld from it on every disclosure path, and ShareNote's early
// return for an already shared note runs the layer-2 check first.
func TestScopedUserIsNotHandedTokenOfOutOfScopeShare(t *testing.T) {
	f := newScopedRefEnv(t, true)
	note := &models.Note{Name: "admin-shared-note", OwnerId: &f.root.ID}
	require.NoError(t, f.tc.DB.Create(note).Error)
	f.insertOutsideBlocks(t, note.ID)
	adminToken, err := f.admin().ShareNote(note.ID)
	require.NoError(t, err)

	raw, _, err := f.tc.AppCtx.CreateApiToken(f.scopedUser.ID, "t", nil)
	require.NoError(t, err)
	scopedHeaders := map[string]string{"Authorization": "Bearer " + raw, "Accept": "application/json"}

	get := doReq(f.tc, http.MethodGet, fmt.Sprintf("/v1/note?id=%d", note.ID), scopedHeaders, nil, nil)
	require.Equal(t, http.StatusOK, get.Code, get.Body.String())
	assert.NotContains(t, get.Body.String(), adminToken, "GET /v1/note handed the scoped user the token")

	page := doReq(f.tc, http.MethodGet, fmt.Sprintf("/note?id=%d", note.ID), map[string]string{"Authorization": "Bearer " + raw}, nil, nil)
	require.Equal(t, http.StatusOK, page.Code, page.Body.String())
	assert.NotContains(t, page.Body.String(), adminToken, "the note page handed the scoped user the token")

	post := doReq(f.tc, http.MethodPost, fmt.Sprintf("/v1/note/share?noteId=%d", note.ID), scopedHeaders, nil, nil)
	assert.Equal(t, http.StatusForbidden, post.Code, post.Body.String())
	assert.NotContains(t, post.Body.String(), adminToken, "POST /v1/note/share handed the scoped user the token")

	_, err = f.scoped().ShareNote(note.ID)
	assert.True(t, errors.Is(err, application_context.ErrBlockReferenceOutOfScope), "ShareNote on the scoped context: %v", err)

	// Controls: the admin still reads its token, and a scoped user still gets
	// the token of a shared note whose blocks are all inside its subtree.
	var stored models.Note
	require.NoError(t, f.tc.DB.First(&stored, note.ID).Error)
	if got := f.admin().ShareTokenFor(&stored); assert.NotNil(t, got, "the admin lost its token") {
		assert.Equal(t, adminToken, *got)
	}

	clean := &models.Note{Name: "admin-shared-clean", OwnerId: &f.root.ID}
	require.NoError(t, f.tc.DB.Create(clean).Error)
	_, err = f.scoped().CreateBlock(&query_models.NoteBlockEditor{NoteID: clean.ID, Type: "gallery", Content: json.RawMessage(fmt.Sprintf(`{"resourceIds":[%d]}`, f.insideRes.ID))})
	require.NoError(t, err)
	cleanToken, err := f.admin().ShareNote(clean.ID)
	require.NoError(t, err)
	get = doReq(f.tc, http.MethodGet, fmt.Sprintf("/v1/note?id=%d", clean.ID), scopedHeaders, nil, nil)
	assert.Contains(t, get.Body.String(), cleanToken, "a scoped writer lost the token of an in-scope share")
	page = doReq(f.tc, http.MethodGet, fmt.Sprintf("/note?id=%d", clean.ID), map[string]string{"Authorization": "Bearer " + raw}, nil, nil)
	assert.Contains(t, page.Body.String(), cleanToken, "the note page lost the token of an in-scope share")
	post = doReq(f.tc, http.MethodPost, fmt.Sprintf("/v1/note/share?noteId=%d", clean.ID), scopedHeaders, nil, nil)
	assert.Equal(t, http.StatusOK, post.Code, post.Body.String())
	assert.Contains(t, post.Body.String(), cleanToken)
}

// #156 review: the token reaches a scoped writer through two more doors than
// GET /v1/note and the note page. A description preview renders shortcodes on
// the note as loaded, and [property path="ShareToken"] reads the field by
// reflection; the resolver's gate answered "may this principal share" (CanWrite)
// and not the note-specific disclosure rule. A group-limited principal therefore
// never sees a credential field through a shortcode render at all (the in-scope
// token still reaches it through ShareTokenFor on the two read surfaces). An
// unscoped writer is the control.
func TestScopedWriterCannotRenderShareTokenThroughShortcodes(t *testing.T) {
	f := newScopedRefEnv(t, true)
	note := &models.Note{Name: "admin-shared-render", OwnerId: &f.root.ID}
	require.NoError(t, f.tc.DB.Create(note).Error)
	f.insertOutsideBlocks(t, note.ID)
	adminToken, err := f.admin().ShareNote(note.ID)
	require.NoError(t, err)

	raw, _, err := f.tc.AppCtx.CreateApiToken(f.scopedUser.ID, "t", nil)
	require.NoError(t, err)
	editor, err := f.tc.AppCtx.CreateUser(&application_context.UserInput{Username: "share-editor", Password: "password1", Role: models.RoleEditor})
	require.NoError(t, err)
	editorRaw, _, err := f.tc.AppCtx.CreateApiToken(editor.ID, "t", nil)
	require.NoError(t, err)

	const tpl = `PV156:[property path="ShareToken"]:END156`
	scoped := previewHTML(t, previewDescription(f.tc, "Bearer "+raw, "note", note.ID, tpl))
	require.Contains(t, scoped, "PV156:", "the preview did not render, so the check proves nothing")
	assert.NotContains(t, scoped, adminToken, "description preview handed the scoped writer the token")

	unscoped := previewHTML(t, previewDescription(f.tc, "Bearer "+editorRaw, "note", note.ID, tpl))
	assert.Contains(t, unscoped, "PV156:"+adminToken+":END156", "an unscoped writer lost the token in a render")
}

// #156 review: a file attached straight to the note (not through a block) is
// served by the share server too, so it belongs to the scope check.
func TestScopedUserIsNotHandedTokenOfShareWithOutOfScopeAttachment(t *testing.T) {
	f := newScopedRefEnv(t, true)
	note := &models.Note{Name: "admin-shared-attached", OwnerId: &f.root.ID, Resources: []*models.Resource{f.outsideRes}}
	require.NoError(t, f.tc.DB.Create(note).Error)
	adminToken, err := f.admin().ShareNote(note.ID)
	require.NoError(t, err)

	raw, _, err := f.tc.AppCtx.CreateApiToken(f.scopedUser.ID, "t", nil)
	require.NoError(t, err)
	headers := map[string]string{"Authorization": "Bearer " + raw, "Accept": "application/json"}

	get := doReq(f.tc, http.MethodGet, fmt.Sprintf("/v1/note?id=%d", note.ID), headers, nil, nil)
	require.Equal(t, http.StatusOK, get.Code, get.Body.String())
	assert.NotContains(t, get.Body.String(), adminToken, "GET /v1/note handed the scoped user the token")
	post := doReq(f.tc, http.MethodPost, fmt.Sprintf("/v1/note/share?noteId=%d", note.ID), headers, nil, nil)
	assert.Equal(t, http.StatusForbidden, post.Code, post.Body.String())
	assert.NotContains(t, post.Body.String(), adminToken)
	_, err = f.scoped().ShareNote(note.ID)
	assert.True(t, errors.Is(err, application_context.ErrBlockReferenceOutOfScope), "ShareNote: %v", err)

	// Control: an in-scope attachment passes, and so does the admin.
	clean := &models.Note{Name: "admin-shared-attached-ok", OwnerId: &f.root.ID, Resources: []*models.Resource{f.insideRes}}
	require.NoError(t, f.tc.DB.Create(clean).Error)
	cleanToken, err := f.admin().ShareNote(clean.ID)
	require.NoError(t, err)
	get = doReq(f.tc, http.MethodGet, fmt.Sprintf("/v1/note?id=%d", clean.ID), headers, nil, nil)
	assert.Contains(t, get.Body.String(), cleanToken)
	var stored models.Note
	require.NoError(t, f.tc.DB.First(&stored, note.ID).Error)
	if got := f.admin().ShareTokenFor(&stored); assert.NotNil(t, got) {
		assert.Equal(t, adminToken, *got)
	}
}

// #156 round 2: a published note-app grant is reach too. The share server runs a
// query grant as the sharer (scope "everything", or confined to scopeGroupId) and
// a collection grant reads and writes entries of its group, so an enabled grant
// aimed outside a scoped writer's subtree lets the writer hold a link that serves
// what its scope hides. Every disclosure path withholds the token then, the app
// owner GET included (it returned shareUrl without the check). A grant aimed
// inside the subtree, and one that is not enabled, are the controls.
func TestScopedUserIsNotHandedTokenOfShareWithOutOfScopeAppGrant(t *testing.T) {
	f := newScopedRefEnv(t, true)
	raw, _, err := f.tc.AppCtx.CreateApiToken(f.scopedUser.ID, "t", nil)
	require.NoError(t, err)
	headers := map[string]string{"Authorization": "Bearer " + raw, "Accept": "application/json"}

	query := func(scope string) string {
		return `{"mrql":"type = note","params":[],"fields":["id"],` + scope + `,"limit":10}`
	}
	collection := func(group uint) string {
		return fmt.Sprintf(`{"groupId":%d,"titleField":"t","permissions":["create"],"listScope":"own","editScope":"own","fields":[{"name":"t","type":"text"}],"maxEntries":5}`, group)
	}
	cases := []struct {
		name, kind, config, state string
		withheld                  bool
	}{
		{"query outside group", "query", query(fmt.Sprintf(`"scopeGroupId":%d`, f.outside.ID)), models.NoteAppGrantEnabled, true},
		{"query everything", "query", query(`"scope":"everything"`), models.NoteAppGrantEnabled, true},
		{"collection outside group", "collection", collection(f.outside.ID), models.NoteAppGrantEnabled, true},
		{"unreadable grant config", "query", `{"mrql":`, models.NoteAppGrantEnabled, true},
		{"query inside group", "query", query(fmt.Sprintf(`"scopeGroupId":%d`, f.root.ID)), models.NoteAppGrantEnabled, false},
		{"collection inside group", "collection", collection(f.root.ID), models.NoteAppGrantEnabled, false},
		{"outside grant still pending", "query", query(fmt.Sprintf(`"scopeGroupId":%d`, f.outside.ID)), models.NoteAppGrantPending, false},
		{"outside grant disabled", "query", query(fmt.Sprintf(`"scopeGroupId":%d`, f.outside.ID)), models.NoteAppGrantDisabled, false},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			note := &models.Note{Name: fmt.Sprintf("admin-shared-app-%d", i), OwnerId: &f.root.ID}
			require.NoError(t, f.tc.DB.Create(note).Error)
			block := &models.NoteBlock{NoteID: note.ID, Type: "app", Position: "a", Content: []byte(`{"title":"A","html":"<p>x</p>"}`), State: []byte("{}")}
			require.NoError(t, f.tc.DB.Create(block).Error)
			require.NoError(t, f.tc.DB.Create(&models.NoteAppGrant{BlockID: block.ID, Name: "g", Kind: tc.kind, Label: "g", Config: []byte(tc.config), State: tc.state, Version: 1}).Error)
			token, err := f.admin().ShareNote(note.ID)
			require.NoError(t, err)

			get := doReq(f.tc, http.MethodGet, fmt.Sprintf("/v1/note?id=%d", note.ID), headers, nil, nil)
			require.Equal(t, http.StatusOK, get.Code, get.Body.String())
			// The owner GET cannot read a grant whose config is garbage (503, no
			// link in the answer); every other case answers.
			unreadable := tc.name == "unreadable grant config"
			app := doReq(f.tc, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", block.ID), headers, nil, nil)
			if unreadable {
				require.Equal(t, http.StatusServiceUnavailable, app.Code, app.Body.String())
			} else {
				require.Equal(t, http.StatusOK, app.Code, app.Body.String())
			}
			post := doReq(f.tc, http.MethodPost, fmt.Sprintf("/v1/note/share?noteId=%d", note.ID), headers, nil, nil)
			page := doReq(f.tc, http.MethodGet, fmt.Sprintf("/note?id=%d", note.ID), map[string]string{"Authorization": "Bearer " + raw}, nil, nil)
			require.Equal(t, http.StatusOK, page.Code)
			_, shareErr := f.scoped().ShareNote(note.ID)

			if tc.withheld {
				assert.NotContains(t, get.Body.String(), token, "GET /v1/note")
				assert.NotContains(t, app.Body.String(), token, "GET /v1/note/app")
				assert.NotContains(t, post.Body.String(), token, "POST /v1/note/share")
				assert.Equal(t, http.StatusForbidden, post.Code, post.Body.String())
				assert.NotContains(t, page.Body.String(), token, "the note page")
				assert.True(t, errors.Is(shareErr, application_context.ErrBlockReferenceOutOfScope), "ShareNote: %v", shareErr)
			} else {
				assert.Contains(t, get.Body.String(), token, "GET /v1/note")
				assert.Contains(t, app.Body.String(), token, "GET /v1/note/app")
				assert.Equal(t, http.StatusOK, post.Code, post.Body.String())
				assert.NoError(t, shareErr)
			}
			// The admin always keeps its link.
			if unreadable {
				return
			}
			adminApp := f.admin()
			view, e := adminApp.GetNoteApp(block.ID, false)
			require.Nil(t, e)
			assert.Equal(t, "/s/"+token, view.ShareURL, "the unscoped sharer lost its link")
		})
	}
}

// #156 round 2: the /admin/shares dashboard lists every token unscoped, so it is
// closed to group-limited accounts (only users can be group-limited, the page
// needs an editor).
func TestScopedUserCannotOpenSharesDashboard(t *testing.T) {
	f := newScopedRefEnv(t, true)
	raw, _, err := f.tc.AppCtx.CreateApiToken(f.scopedUser.ID, "t", nil)
	require.NoError(t, err)
	page := doReq(f.tc, http.MethodGet, "/admin/shares", map[string]string{"Authorization": "Bearer " + raw}, nil, nil)
	assert.Equal(t, http.StatusForbidden, page.Code, page.Body.String())
	assert.False(t, models.RoleEditor.AllowsScopeGroup(), "an editor can be group-limited, so the dashboard needs the disclosure check")
}
