package api_tests

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/server/api_handlers"
	"mahresources/shortcodes"
)

func shareSlotNote(t *testing.T, tc *TestContext, nt models.NoteType) *models.Note {
	t.Helper()
	nt.Name = "Share slots"
	require.NoError(t, tc.DB.Create(&nt).Error)
	note := &models.Note{Name: "SharedNote", NoteTypeId: &nt.ID, Meta: types.JSON(`{"rating":5}`)}
	require.NoError(t, tc.DB.Create(note).Error)
	return note
}

func TestShareSlots_HeaderReplacesCustomHeaderAndFooterRenders(t *testing.T) {
	tc := SetupTestEnv(t)
	note := shareSlotNote(t, tc, models.NoteType{
		ApplyTemplatesToShares: true,
		CustomHeader:           "PRIVATE-HEADER", CustomHeaderCSS: ".private-header{}", CustomCSS: ".whole{}",
		CustomShareHeader: `PUBLIC [property path="Name"]`, CustomShareHeaderCSS: ".share-header{}",
		CustomShareFooter: `FOOT [meta path="rating" editable="true"]`, CustomShareFooterCSS: ".share-footer{}",
	})
	body := renderShare(t, tc, note.ID)
	assert.Contains(t, body, "PUBLIC SharedNote")
	assert.Contains(t, body, "FOOT ")
	assert.NotContains(t, body, `data-editable="true"`)
	for _, css := range []string{".whole{}", ".share-header{}", ".share-footer{}"} {
		assert.Contains(t, body, css)
	}
	assert.NotContains(t, body, "PRIVATE-HEADER")
	assert.NotContains(t, body, ".private-header{}")
	assert.Less(t, strings.Index(body, "</article>"), strings.Index(body, `data-share-item="footer"`), "the footer follows the note")

	token, err := tc.AppCtx.ShareNote(note.ID)
	require.NoError(t, err)
	n, err := tc.AppCtx.GetNoteByShareToken(token)
	require.NoError(t, err)
	assert.Equal(t, sortedMarks(application_context.SharedNoteExposure(n)), pageMarks(body))
}

func TestShareSlots_WithoutThemTheHeaderIsAsBefore(t *testing.T) {
	tc := SetupTestEnv(t)
	note := shareSlotNote(t, tc, models.NoteType{
		ApplyTemplatesToShares: true, CustomHeader: "PLAIN-HEADER", CustomHeaderCSS: ".plain-header{}",
		// A blank slot is not set, and its companion has nothing to style.
		CustomShareHeader: " \n", CustomShareHeaderCSS: ".unused-h{}", CustomShareFooterCSS: ".unused-f{}",
	})
	body := renderShare(t, tc, note.ID)
	assert.Contains(t, body, "PLAIN-HEADER")
	assert.Contains(t, body, ".plain-header{}")
	assert.NotContains(t, body, "unused-")
	assert.NotContains(t, body, "custom-note-footer")
}

// A comment is a header that is set, so it keeps CustomHeader off the page.
func TestShareSlots_ACommentHeaderHidesCustomHeader(t *testing.T) {
	for _, comment := range []string{"<!-- none -->", "[comment]none[/comment]"} {
		tc := SetupTestEnv(t)
		note := shareSlotNote(t, tc, models.NoteType{ApplyTemplatesToShares: true, CustomHeader: "PLAIN-HEADER", CustomShareHeader: comment})
		body := renderShare(t, tc, note.ID)
		assert.NotContains(t, body, "PLAIN-HEADER", comment)
		assert.NotContains(t, body, "[comment]", comment)
	}
}

func TestShareSlots_NeedTheOptIn(t *testing.T) {
	tc := SetupTestEnv(t)
	note := shareSlotNote(t, tc, models.NoteType{CustomShareHeader: "PUBLIC-HEAD", CustomShareFooter: "PUBLIC-FOOT",
		CustomShareHeaderCSS: ".share-header{}", CustomShareFooterCSS: ".share-footer{}"})
	body := renderShare(t, tc, note.ID)
	for _, s := range []string{"PUBLIC-HEAD", "PUBLIC-FOOT", ".share-header", ".share-footer"} {
		assert.NotContains(t, body, s)
	}
}

func TestShareSlots_AnAppNoteShowsNeither(t *testing.T) {
	tc := newShareAppEnv(t)
	note := shareSlotNote(t, tc, models.NoteType{ApplyTemplatesToShares: true, CustomShareHeader: "PUBLIC-HEAD", CustomShareFooter: "PUBLIC-FOOT"})
	a := addShareApp(t, tc, note, "Poll", `<p>x</p>`, true)
	body := a.get("/s/" + a.token).Body.String()
	assert.NotContains(t, body, "PUBLIC-HEAD")
	assert.NotContains(t, body, "PUBLIC-FOOT")
	n, err := tc.AppCtx.GetNoteByShareToken(a.token)
	require.NoError(t, err)
	e := application_context.SharedNoteExposure(n)
	assert.Equal(t, sortedMarks(e), pageMarks(body))
	var kinds []string
	for _, i := range e.NotShared {
		kinds = append(kinds, i.Kind)
	}
	assert.Contains(t, kinds, "header")
	assert.Contains(t, kinds, "footer")
}

// The share page, the editor's preview and a generation run's preview all
// render a share slot in the same restricted mode.
func TestShareSlots_RestrictedInEveryRenderer(t *testing.T) {
	tc := SetupTestEnv(t)
	source := `S:[property path="Name"]` +
		`|[mrql query="type = note" value="count"]|[plugin:demo:widget]|[relations]|[adjacent]` +
		`|[gallery query="type = resource"]|[conditional mrql="type = note" gt="0"]QUERYRAN[/conditional]` +
		`|[property path="Blocks.0.Content"]|[lazy]INLINE[/lazy]|[meta path="rating" editable="true"]`
	note := shareSlotNote(t, tc, models.NoteType{ApplyTemplatesToShares: true, CustomShareFooter: source})
	linked := tc.CreateDummyGroup("LINKED-GROUP")
	require.NoError(t, tc.DB.Model(note).Association("Groups").Append(linked))
	require.NoError(t, tc.DB.Create(&models.NoteBlock{NoteID: note.ID, Type: "calendar", Position: "a", State: types.JSON(`{}`),
		Content: types.JSON(`{"calendars":[{"id":"c","name":"Work","source":{"type":"url","url":"https://feeds.example.invalid/SECRETPATH.ics"}}]}`)}).Error)

	check := func(t *testing.T, html string) {
		t.Helper()
		assert.Contains(t, html, "S:SharedNote")
		assert.Contains(t, html, "INLINE")
		assert.Contains(t, html, "mrql unavailable")
		assert.Contains(t, html, "plugin unavailable")
		assert.Contains(t, html, "relations unavailable")
		assert.Contains(t, html, "calendars", "the block content itself renders")
		for _, bad := range []string{"LINKED-GROUP", "QUERYRAN", "SECRETPATH", `data-editable="true"`, "data-deferred"} {
			assert.NotContains(t, html, bad)
		}
	}
	t.Run("share page", func(t *testing.T) { check(t, renderShare(t, tc, note.ID)) })
	t.Run("preview", func(t *testing.T) {
		for _, req := range []map[string]any{
			{"entityId": note.ID, "slot": "CustomShareFooter", "content": source},
			{"entityId": note.ID, "slot": "CustomShareFooter", "css": source},
		} {
			res := tc.MakeRequest(http.MethodPost, "/v1/noteType/previewTemplate", req)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			var out struct{ HTML, CSS string }
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &out))
			if req["css"] != nil {
				assert.Contains(t, out.CSS, "S:SharedNote")
				assert.NotContains(t, out.CSS, "SECRETPATH")
				assert.NotContains(t, out.CSS, "QUERYRAN")
				continue
			}
			check(t, out.HTML)
		}
	})
	t.Run("run tool", func(t *testing.T) {
		f := &toolFixture{tc: tc, exec: api_handlers.NewTemplateToolExecutor(api_handlers.TemplateRunToolsConfig{
			Start: tc.AppCtx, Principal: auth.SystemPrincipal(), EntityType: "note", CarrierID: *note.NoteTypeId, PreviewEntityID: note.ID,
			FieldValue: func(string) (string, bool) { return "", false },
			OptIns:     application_context.TemplateRunOptIns{PreviewMRQL: true, PreviewPlugins: true},
		})}
		out := f.call(t, "preview", map[string]any{"field": "CustomShareFooter", "content": source})
		require.False(t, out.IsError, out.Text)
		check(t, decode(t, payload(t, out))["html"].(string))
	})
}

// The share server loads a note without its owner, groups and tags. A preview
// that printed them would promise a header the visitor sees with holes in it.
func TestShareSlots_PreviewShowsNoAssociationTheSharePageLacks(t *testing.T) {
	const source = `A:[property path="Owner.Name"]|[property path="Groups.0.Name"]|[property path="Tags.0.Name"]:Z`
	tc := SetupTestEnv(t)
	note := shareSlotNote(t, tc, models.NoteType{ApplyTemplatesToShares: true, CustomShareHeader: source})
	owner, linked, tag := models.Group{Name: "OWNER"}, models.Group{Name: "LINKED"}, models.Tag{Name: "TAG"}
	for _, v := range []any{&owner, &linked, &tag} {
		require.NoError(t, tc.DB.Create(v).Error)
	}
	require.NoError(t, tc.DB.Model(note).Update("owner_id", owner.ID).Error)
	require.NoError(t, tc.DB.Model(note).Association("Groups").Append(&linked))
	require.NoError(t, tc.DB.Model(note).Association("Tags").Append(&tag))
	require.Contains(t, renderShare(t, tc, note.ID), "A:||:Z")
	res := tc.MakeRequest(http.MethodPost, "/v1/noteType/previewTemplate", map[string]any{"slot": "CustomShareHeader", "content": source, "entityId": note.ID})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	assert.Contains(t, decode(t, res.Body.String())["html"], "A:||:Z")
}

// A visitor holds the share token already; a reader that may not share a note
// must not learn it by previewing a share slot.
func TestShareSlots_PreviewWithholdsTheTokenFromAReaderThatMayNotShare(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildShareTokenFixture(t, tc)
	body := func() *strings.Reader {
		raw, _ := json.Marshal(map[string]any{"entityId": f.note.ID, "slot": "CustomShareHeader",
			"content": `X107:[property path="ShareToken"]:END107`})
		return strings.NewReader(string(raw))
	}
	for who, r := range shareTokenReaders(t, tc, f, "share_slots") {
		res := doReq(tc, http.MethodPost, "/v1/noteType/previewTemplate",
			map[string]string{"Accept": "application/json", "Content-Type": "application/json", "Authorization": r.bearer}, nil, body())
		if res.Code != http.StatusOK {
			// A role that may not preview at all learns nothing either.
			require.False(t, r.wantToken, "%s: %d %s", who, res.Code, res.Body.String())
			assert.NotContains(t, res.Body.String(), f.token, who)
			continue
		}
		assertTemplateTokenDisclosure(t, "preview as "+who, res.Body.String(), "X107:", f.token, r.wantToken)
	}

	limited := auth.FromUser(&models.User{ID: 77, Username: "limited", Role: models.RoleUser, ScopeGroupId: &f.group.ID})
	exec := &toolFixture{tc: tc, exec: api_handlers.NewTemplateToolExecutor(api_handlers.TemplateRunToolsConfig{
		Start: tc.AppCtx, Principal: limited, EntityType: "note", CarrierID: f.noteType.ID, PreviewEntityID: f.note.ID,
		FieldValue: func(string) (string, bool) { return "", false },
	})}
	out := exec.call(t, "preview", map[string]any{"field": "CustomShareHeader", "content": `X107:[property path="ShareToken"]:END107`})
	assert.Contains(t, out.Text, "X107:", "the slot rendered, so the check below proves something")
	assert.NotContains(t, out.Text, f.token)
}

// Privacy mode masks the entity before the share projection copies it.
func TestShareSlots_PrivacyModeMasksAShareSlotPreview(t *testing.T) {
	f := newPrivacyFixture(t)
	f.script = func(n int, req map[string]any) map[string]any {
		if n == 1 {
			return chatToolCalls(call("sh", "preview", map[string]any{"field": "CustomShareFooter", "entityType": "note", "entityId": f.note.ID,
				"content": `RENDERED|[property path="Name"]|[property path="ShareToken"]|[property path="Blocks.0.Content"]|[property path="Blocks.0.State"]`}))
		}
		return chatToolCalls(call("s1", "submit", map[string]any{"fields": map[string]string{"CustomCSS": ".a{}"}, "done": true}))
	}
	f.install(t, "harness")
	nt := models.NoteType{Name: "Shared kind"}
	require.NoError(t, f.tc.DB.Create(&nt).Error)
	require.NoError(t, f.tc.DB.Model(f.note).Update("note_type_id", nt.ID).Error)
	res := f.generate(t, "/v1/noteType/generateTemplate", map[string]any{"categoryId": nt.ID, "entityId": f.note.ID})
	require.Equal(t, http.StatusOK, res.code, string(res.body))
	assert.Contains(t, f.toolResults()["sh"], "RENDERED|")
	for _, p := range f.protected {
		assert.NotContains(t, f.allBodies(), p)
	}
}

func TestShareSlots_LintSaysWhatRendersNothing(t *testing.T) {
	tc := SetupTestEnv(t)
	lint := func(slot, content string) string {
		res := tc.MakeRequest(http.MethodPost, "/v1/shortcodes/lint", map[string]any{"content": content, "slot": slot, "entityType": "note"})
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		return res.Body.String()
	}
	for _, c := range []string{`[mrql query="type = note"]`, `[relations]`, `[plugin:demo:widget]`, `[conditional mrql="type = note" gt="0"]x[/conditional]`, `[conditional tag="a"]x[/conditional]`, `[conditional path="x" eq="1" tag2="a"]x[/conditional]`, `[thumbnail]`} {
		assert.Contains(t, lint("CustomShareHeader", c), "renders nothing on a share page", c)
		assert.NotContains(t, lint("CustomHeader", c), "renders nothing on a share page", c)
	}
	assert.NotContains(t, lint("CustomShareFooter", `[property path="Name"][conditional path="x" eq="1"]y[/conditional]`), "renders nothing on a share page")
	assert.True(t, shortcodes.IsShareSlot("CustomShareFooterCSS"))
	for _, s := range []string{"CustomListEmpty", "CustomFormGuide", "CustomCellHeaderCSS", "CustomListHeader"} {
		assert.True(t, shortcodes.IsCarrierSlot(s), s)
	}
	for _, s := range []string{"CustomCell", "CustomHeader", "CustomShareHeader"} {
		assert.False(t, shortcodes.IsCarrierSlot(s), s)
	}
}
