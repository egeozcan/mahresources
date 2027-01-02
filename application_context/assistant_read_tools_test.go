package application_context

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"mahresources/models"
	"mahresources/models/types"
)

// desk is what the tools of a step work with, for a person and what they added.
func (e *assistantTest) desk(person *MahresourcesContext, items ...AssistantAccessItem) *assistantDesk {
	e.Helper()
	return &assistantDesk{
		person: person, reach: mustReach(e.T, person, items...), transcript: &AssistantTranscript{Chat: &models.AssistantChat{ID: 1}},
		destination: aiDestination{Images: true, PDF: true}, settings: e.ctx.settings,
	}
}

func (d *assistantDesk) ask(name string, arguments any) string {
	result, _ := d.call(context.Background(), d.tools(), toolCall("c", name, arguments))
	return result.Label + "\n" + result.Text
}

// mark gives every entity of the library a secret in each of its fields, so that a
// leak shows wherever it comes from.
func (e *assistantTest) mark() {
	e.Helper()
	exec := func(sql string, args ...any) {
		e.Helper()
		if err := e.ctx.db.Exec(sql, args...).Error; err != nil {
			e.Fatal(err)
		}
	}
	for _, table := range []string{"groups", "notes", "resources"} {
		exec("UPDATE "+table+" SET description = ? || name, meta = ?", "about ", `{"k":1}`)
	}
	var notes []models.Note
	if err := e.ctx.db.Find(&notes).Error; err != nil {
		e.Fatal(err)
	}
	for _, n := range notes {
		mustCreate(e.T, e.ctx, &models.NoteBlock{NoteID: n.ID, Type: "text", Position: "a", Content: types.JSON(fmt.Sprintf(`{"text":"block of %s"}`, n.Name))})
	}
	var files []models.Resource
	if err := e.ctx.db.Find(&files).Error; err != nil {
		e.Fatal(err)
	}
	for _, f := range files {
		location := fmt.Sprintf("/files/%d.txt", f.ID)
		if err := afero.WriteFile(e.ctx.fs, location, []byte("bytes of "+f.Name), 0o600); err != nil {
			e.Fatal(err)
		}
		exec("UPDATE resources SET location = ? WHERE id = ?", location, f.ID)
	}
}

// runAssistantToolsStayInReach asks every reading tool for everything there is, and
// takes each name that comes back to be one that was added.
func runAssistantToolsStayInReach(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	e := newAssistantTest(t, newCtx)
	e.mark()
	limited := e.addUser("limited", models.RoleUser, &e.child.ID)
	ids := map[string][]uint{}
	names := map[string]bool{}
	for _, kind := range []string{"group", "note", "resource"} {
		var rows []struct {
			ID   uint
			Name string
		}
		if err := e.ctx.db.Model(relatedModel(kind)).Order("id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			ids[kind] = append(ids[kind], row.ID)
			names[row.Name] = true
		}
		ids[kind] = append(ids[kind], 99999)
	}
	group := func(g *models.Group, related bool) AssistantAccessItem {
		return AssistantAccessItem{Kind: "group", ID: g.ID, Related: related}
	}
	for _, tc := range []struct {
		name   string
		person *MahresourcesContext
		items  []AssistantAccessItem
	}{
		{"nothing", e.person, nil},
		{"a tree", e.person, []AssistantAccessItem{group(e.root, false)}},
		{"a tree and its links", e.person, []AssistantAccessItem{group(e.root, true)}},
		{"a subtree", e.person, []AssistantAccessItem{group(e.child, false)}},
		{"a note and its links", e.person, []AssistantAccessItem{{Kind: "note", ID: e.childNote.ID, Related: true}}},
		{"a resource", e.person, []AssistantAccessItem{{Kind: "resource", ID: e.looseFile.ID}}},
		{"a tag", e.person, []AssistantAccessItem{{Kind: "tag", ID: e.tag.ID}}},
		{"a limited account with the whole tree", e.as(limited), []AssistantAccessItem{group(e.root, true), group(e.child, true), {Kind: "tag", ID: e.tag.ID}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			desk := e.desk(tc.person, tc.items...)
			allowed := map[string]bool{}
			for _, name := range desk.reach.names(t) {
				allowed[name] = true
			}
			if (len(allowed) == 0) != (tc.name == "nothing") {
				t.Fatalf("the reach holds %v", allowed)
			}
			found := map[string]bool{}
			check := func(answer, tool string, arguments map[string]any) {
				t.Helper()
				for name := range names {
					// A name can be a part of another one: take out the allowed ones first.
					rest := answer
					for other := range allowed {
						if len(other) > len(name) {
							rest = strings.ReplaceAll(rest, other, "")
						}
					}
					if !strings.Contains(rest, name) {
						continue
					}
					found[name] = true
					if !allowed[name] {
						t.Errorf("%s %v gives %q away: %s", tool, arguments, name, answer)
					}
				}
			}
			for kind, all := range ids {
				for _, arguments := range []map[string]any{{"type": kind}, {"type": kind, "text": "o"}, {"type": kind, "tag": "Nature"}, {"type": kind, "text": "block of"}} {
					check(desk.ask("list_entities", arguments), "list_entities", arguments)
				}
				for _, owner := range ids["group"] {
					arguments := map[string]any{"type": kind, "owner_id": owner}
					check(desk.ask("list_entities", arguments), "list_entities", arguments)
				}
				for _, id := range all {
					arguments := map[string]any{"type": kind, "id": id}
					check(desk.ask("get_entity", arguments), "get_entity", arguments)
					for _, direction := range []string{"up", "down", "across"} {
						arguments := map[string]any{"type": kind, "id": id, "direction": direction}
						check(desk.ask("list_related", arguments), "list_related", arguments)
					}
				}
			}
			for _, id := range ids["resource"] {
				check(desk.ask("view_resource", map[string]any{"id": id}), "view_resource", map[string]any{"id": id})
			}
			for _, id := range ids["group"] {
				for _, query := range []string{
					"type = group LIMIT 200", "type = note LIMIT 200", "type = resource LIMIT 200", `name ~ "*" LIMIT 200`,
					"type = resource SCOPE " + fmt.Sprint(e.outside.ID), "type = note GROUP BY owner COUNT()", "type = note GROUP BY owner LIMIT 20",
					"type = note GROUP BY groups COUNT()", "type = resource GROUP BY notes COUNT()",
				} {
					arguments := map[string]any{"group_id": id, "query": query}
					check(desk.ask("query", arguments), "query", arguments)
				}
			}
			// What may be read was read, so the checks above looked at something.
			for name := range allowed {
				if !found[name] {
					t.Errorf("%q was added and never came up", name)
				}
			}
		})
	}
}

func TestAssistantToolsStayInReach(t *testing.T) {
	runAssistantToolsStayInReach(t, newAuthTestContext)
}

func runAssistantReadTools(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	e := newAssistantTest(t, newCtx)
	e.mark()
	recipe := &models.NoteType{Name: "Recipe", Description: "For cooking", MetaSchema: `{"type":"object","properties":{"time":{"type":"integer"}}}`, CustomHeader: "<b>hi</b>"}
	mustCreate(t, e.ctx, recipe)
	if err := e.ctx.db.Model(e.childNote).Update("note_type_id", recipe.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.ctx.db.Exec("INSERT INTO note_tags (note_id, tag_id) VALUES (?, ?)", e.childNote.ID, e.tag.ID).Error; err != nil {
		t.Fatal(err)
	}
	desk := e.desk(e.person, AssistantAccessItem{Kind: "group", ID: e.root.ID, Related: true}, AssistantAccessItem{Kind: "tag", ID: e.tag.ID})
	for _, tc := range []struct {
		tool      string
		arguments map[string]any
		want      []string
		not       []string
	}{
		{"get_entity", map[string]any{"type": "note", "id": e.childNote.ID}, []string{`"tags":["nature"]`, `"noteType":{"id":`, `"text":`, "block of child note", `"inGroup":{"type":"group"`, `"metadata":{"k":1}`}, nil},
		{"get_entity", map[string]any{"type": "group", "id": e.root.ID}, []string{`"relations":[{"type":"knows"`, `"from":{"type":"group"`, "typed group"}, nil},
		{"list_entities", map[string]any{"type": "note", "text": "BLOCK of child"}, []string{"child note"}, []string{"root note"}},
		{"list_entities", map[string]any{"type": "note", "text": "%"}, []string{`"entries":[]`}, nil},
		{"list_entities", map[string]any{"type": "note", "type_id": recipe.ID}, []string{"child note", `"ofType":{"id":`, "Recipe"}, []string{"root note"}},
		{"list_related", map[string]any{"type": "note", "id": e.childNote.ID, "direction": "across", "kind": "resource"}, []string{"far file"}, []string{"group of a note"}},
		{"view_resource", map[string]any{"id": e.childFile.ID}, []string{"Read the file “child file”", "bytes of child file"}, nil},
		{"query", map[string]any{"group_id": e.root.ID, "query": "type = note ORDER BY name"}, []string{"child note", "root note", `"metadata":{"k":1}`}, []string{"far note"}},
		{"query", map[string]any{"group_id": e.root.ID, "query": "type = note GROUP BY name LIMIT 5"}, []string{"child note", `"metadata":{"k":1}`}, nil},
		{"query", map[string]any{"group_id": e.root.ID, "query": "type = note COUNT()"}, []string{`"rows":[{"count":2}]`}, nil},
		{"query", map[string]any{"group_id": e.root.ID, "query": "type = nonsense"}, []string{"error: The query is not valid"}, nil},
		// A group that came by its tag, or through a link, shows itself and not its tree.
		{"query", map[string]any{"group_id": e.tagged.ID, "query": "type = note"}, []string{"error: The tree of group"}, nil},
		{"query", map[string]any{"group_id": e.far.ID, "query": "type = note"}, []string{"error: The tree of group"}, nil},
		{"list_types", map[string]any{"kind": "note_type"}, []string{"Recipe", "For cooking", `"hasMetadataSchema":true`}, nil},
		{"get_type", map[string]any{"kind": "note_type", "id": recipe.ID}, []string{`"time":{"type":"integer"}`, `"filledTemplates":["CustomHeader"]`}, []string{"<b>"}},
		{"get_type", map[string]any{"kind": "note_type", "id": 99999}, []string{"error: There is no note type"}, nil},
		{"get_entity", map[string]any{"type": "user", "id": 1}, []string{"error: type must be"}, nil},
		{"list_entities", map[string]any{"type": "note", "owner_id": e.root.ID}, []string{"root note"}, []string{"child note"}},
		{"list_entities", map[string]any{"type": "note", "owner_id": e.outside.ID}, []string{"error: Not in this chat."}, nil},
		{"list_tags", nil, []string{"error: There is no tool"}, []string{"nature"}},
	} {
		got := desk.ask(tc.tool, tc.arguments)
		for _, want := range tc.want {
			if !strings.Contains(strings.ReplaceAll(got, `": `, `":`), want) {
				t.Errorf("%s %v: no %s in %s", tc.tool, tc.arguments, want, got)
			}
		}
		for _, not := range tc.not {
			if strings.Contains(got, not) {
				t.Errorf("%s %v: %s in %s", tc.tool, tc.arguments, not, got)
			}
		}
	}
}

// Names count for more than metadata: where both do not fit, all the names are there.
func TestAssistantQueryKeepsEveryItem(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	for i := range 60 {
		mustCreate(t, e.ctx, &models.Note{Name: fmt.Sprintf("bulky %d.", i), OwnerId: &e.root.ID, Meta: types.JSON(`{"long":"` + strings.Repeat("x", 2000) + `"}`)})
	}
	desk := e.desk(e.person, AssistantAccessItem{Kind: "group", ID: e.root.ID})
	got := desk.ask("query", map[string]any{"group_id": e.root.ID, "query": "type = note"})
	if !strings.Contains(got, "bulky 0.") || !strings.Contains(got, "bulky 59.") || strings.Contains(got, "xxx") || !strings.Contains(got, "LIMIT") {
		t.Errorf("a long answer: %.3000s", got)
	}
}

func TestAssistantReadTools(t *testing.T) {
	runAssistantReadTools(t, newAuthTestContext)
}

func TestAssistantTagNames(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	secret := &models.Tag{Name: "secret project"}
	mustCreate(t, e.ctx, secret)
	e.set(map[string]string{"ai_assistant_tags": fmt.Sprint(e.tag.ID)})
	if got := e.desk(e.person).ask("list_tags", nil); !strings.Contains(got, "nature") || strings.Contains(got, "secret") {
		t.Errorf("with an allow list: %s", got)
	}
	if got := e.desk(e.person).ask("list_tags", map[string]any{"text": "secret"}); strings.Contains(got, "project") {
		t.Errorf("asking for one that is not on the list: %s", got)
	}
	e.set(map[string]string{"ai_assistant_all_tags": "1"})
	if got := e.desk(e.person).ask("list_tags", map[string]any{"text": "SECRET"}); !strings.Contains(got, "secret project") || strings.Contains(got, "nature") {
		t.Errorf("with all tags: %s", got)
	}
}

func TestAssistantLooksAtPictures(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.mark()
	if err := afero.WriteFile(e.ctx.fs, fmt.Sprintf("/files/%d.txt", e.childFile.ID), testPicture(t), 0o600); err != nil {
		t.Fatal(err)
	}
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		if n == 1 {
			return modelStep{calls: []ToolCall{toolCall("a", "view_resource", map[string]any{"id": e.childFile.ID}), toolCall("b", "list_types", map[string]any{"kind": "category"})}}
		}
		return modelStep{text: "A picture."}
	}
	id := e.send(AssistantSend{Text: "Look.", Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}})
	got := e.transcript(id)
	if len(got.Files) != 1 || got.Files[0].ResourceID != e.childFile.ID || got.Files[0].Original != "" || got.Messages[2].Content.Results[0].Files[0] != got.Files[0].ID {
		t.Fatalf("files: %+v, results %+v", got.Files, got.Messages[2].Content.Results)
	}
	// Both results come before the picture: a provider wants every call answered first.
	messages := e.model.requests()[1].Messages
	if last := messages[len(messages)-1]; last.Role != "user" || !strings.Contains(string(last.Content), "data:image/") || messages[len(messages)-2].Role != "tool" || messages[len(messages)-3].Role != "tool" {
		t.Errorf("the second step ends with %s %s", last.Role, last.Content)
	}
	if err := e.a.Delete(e.person, id); err != nil {
		t.Fatal(err)
	}
	e.nothingLeft()

	e.set(map[string]string{"ai_assistant_custom_input": "text"})
	desk := e.desk(e.person, AssistantAccessItem{Kind: "group", ID: e.root.ID})
	desk.destination = aiDestination{}
	if got := desk.ask("view_resource", map[string]any{"id": e.childFile.ID}); !strings.Contains(got, "error: This is one of the pictures") {
		t.Errorf("a model without pictures: %s", got)
	}
}

func TestAssistantPieces(t *testing.T) {
	text := strings.Repeat("ä", assistantResultBytes) // two parts of one byte less, and a rest
	joined := ""
	for part := 1; part <= 3; part++ {
		piece, notice := assistantPiece(text, part)
		if len(piece) > assistantResultBytes || !json.Valid([]byte(`"`+piece+`"`)) || part < 3 && !strings.Contains(notice, fmt.Sprintf("part %d of", part)) {
			t.Errorf("part %d: %d bytes, %q", part, len(piece), notice)
		}
		joined += piece
	}
	if joined != text {
		t.Error("the parts are not the whole")
	}
}
