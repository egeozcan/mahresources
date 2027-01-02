package application_context

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

func (e *assistantTest) view(id uint) *AssistantView {
	e.Helper()
	view, err := e.person.AssistantView(id, func(text string) string { return "<md>" + text + "</md>" })
	if err != nil {
		e.Fatal(err)
	}
	return view
}

// say writes the fields of a card in lines.
func (c *AssistantCard) say() string {
	var lines []string
	for _, f := range c.Fields {
		line := f.Label + ": "
		if f.Before != nil {
			line += *f.Before + " → "
		}
		line += f.Text + f.HTML
		for _, hunk := range f.Diff {
			line += fmt.Sprintf("%s%q", map[string]string{"equal": "=", "insert": "+", "delete": "-"}[hunk.Op], strings.Join(hunk.Lines, "\n"))
		}
		if f.Columns != nil {
			line += fmt.Sprint(f.Columns, f.Rows)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func TestAssistantView(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	here, _, _ := e.web()
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		switch n {
		case 1:
			return modelStep{text: "Let me look.", calls: []ToolCall{toolCall("a", "get_entity", AssistantItem{"note", e.childNote.ID}), toolCall("b", "get_entity", AssistantItem{"note", 9999})}}
		case 2:
			return modelStep{calls: []ToolCall{toolCall("c", "get_entity", AssistantItem{"group", e.child.ID}),
				toolCall("d", "show_table", map[string]any{"title": "Prices", "columns": []string{"What", "Price"}, "rows": [][]any{{"Milk", 1.2}}}),
				toolCall("e", "show_html", map[string]any{"title": "Clock", "html": "<p>Tick</p>"}),
				toolCall("f", "show_entities", map[string]any{"items": []AssistantItem{{"note", e.childNote.ID}}})}}
		case 3:
			return modelStep{text: "Here.", calls: []ToolCall{toolCall("g", "load_url", AssistantLink{URL: here + "/recipe", Reason: "To read it"})}}
		}
		return modelStep{text: "Read."}
	}
	id := e.send(AssistantSend{Text: "Look", Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}, Files: []uint{e.attach("p.png", testPicture(t))}})
	card := e.transcript(id).Requests[0]
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, Domain: true}); err != nil {
		t.Fatal(err)
	}
	e.send(AssistantSend{ChatID: id, Text: "And?"})
	view := e.view(id)
	var shape []string
	for _, entry := range view.Entries {
		shape = append(shape, entry.Role+":")
		for _, part := range entry.Parts {
			shape = append(shape, part.Type)
		}
	}
	if got := strings.Join(shape, " "); got != "user: assistant: text steps table html entities text card user: assistant: text" {
		t.Fatalf("the chat is %s", got)
	}
	said, answer := view.Entries[0], view.Entries[1]
	if said.Text != "Look" || said.Files[0].Name != "p.png" || said.Access[0].Name != e.root.Name || !answer.Saves || answer.MessageID == 0 {
		t.Errorf("message %+v, answer %+v", said, answer)
	}
	parts := answer.Parts
	if parts[0].HTML != "<md>Let me look.</md>" || len(parts[1].Steps) != 2 || parts[2].Title != "Prices" || parts[2].CallID != "d" || fmt.Sprint(parts[2].Rows) != "[[Milk 1.2]]" ||
		parts[3].Source != "<p>Tick</p>" || parts[3].HTML != "" || parts[4].Items[0].Name != e.childNote.Name {
		t.Errorf("parts: %+v", parts)
	}
	if c := parts[6].Card; c.URL != here+"/recipe" || c.Reason != "To read it" || !c.DomainWide || len(c.Loaded) != 1 || c.Loaded[0].Name != "Grandma's Lasagne" || c.Status != models.AssistantRequestAllowed {
		t.Errorf("the link: %+v", c)
	}
	if len(view.Domains) != 1 || !view.Domains[0].Allowed || view.Access[0].Name != e.root.Name || view.Access[0].AccessID == 0 || view.Access[0].Gone {
		t.Errorf("domains %+v, access %+v", view.Domains, view.Access)
	}

	// What is gone keeps its name.
	if err := e.ctx.DeleteGroup(e.root.ID); err != nil {
		t.Fatal(err)
	}
	if access := e.view(id).Access[0]; !access.Gone || access.Name != e.root.Name {
		t.Errorf("after the group was deleted: %+v", access)
	}
	other := e.as(e.addUser("eve", models.RoleAdmin, nil))
	if _, err := other.AssistantView(id, nil); err != ErrAssistantChatGone {
		t.Errorf("somebody else: %v", err)
	}
}

func TestAssistantCards(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	recipe := &models.NoteType{Name: "Recipe"}
	mustCreate(t, e.ctx, recipe)
	access := []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}
	id, _ := e.propose(AssistantSend{Access: access}, "propose_create", map[string]any{
		"type": "note", "name": "Lasagne", "description": "From [mrql query=\"x\"] grandma.", "type_id": recipe.ID, "owner_id": e.child.ID,
		"metadata": map[string]any{"serves": 4, "by": "Ann"}, "tags": []string{e.tag.Name, "Italian"}, "links": []AssistantItem{{"group", e.root.ID}},
		"blocks": []any{
			map[string]any{"type": "todos", "content": map[string]any{"items": []string{"Tomatoes", "Pasta"}}},
			map[string]any{"type": "table", "content": map[string]any{"columns": []string{"Step", "Minutes"}, "rows": [][]any{{"Cook", 20}}}},
			map[string]any{"type": "references", "content": map[string]any{"groupIds": []uint{e.child.ID}}},
			map[string]any{"type": "text", "content": map[string]any{"text": "End"}},
		},
	})
	card := e.view(id).Entries[1].Parts[0].Card
	want := `Note type: Recipe
Description: <md>From [mrql query="x"] grandma.</md>
Metadata: by: Ann
Metadata: serves: 4
To-dos: ☐ Tomatoes
☐ Pasta
Table: [Step Minutes] [[Cook 20]]
Groups: ` + e.child.Name + `
Text: <md>End</md>`
	if got := card.say(); got != want {
		t.Errorf("a new note:\n%s", got)
	}
	if card.Subject.Name != "Lasagne" || card.Subject.ID != 0 || card.Owner.Name != e.child.Name || card.Tags[0].New || !card.Tags[1].New || card.Links[0].Name != e.root.Name ||
		len(card.Warnings) != 1 || !strings.Contains(card.Warnings[0], "[mrql]") || card.OwnerNeeded {
		t.Errorf("a new note: %+v", card)
	}

	note, err := e.ctx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{
		Name: "Pancakes", Description: "Flat.\nRound.", Meta: `{"serves":2,"link":"x"}`, OwnerId: e.child.ID, Tags: []uint{e.tag.ID},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ctx.addAssistantBlocks(note.ID, []AssistantDraftBlock{{Type: "heading", Content: json.RawMessage(`{"text":"Steps","level":2}`)}, {Type: "todos", Content: json.RawMessage(`{"items":[{"id":"a","label":"Milk"}]}`)}}); err != nil {
		t.Fatal(err)
	}
	blocks := e.note(note.ID).Blocks
	id, _ = e.propose(AssistantSend{Access: access}, "propose_edit", map[string]any{
		"type": "note", "id": note.ID, "name": "Crêpes", "type_id": recipe.ID, "metadata": map[string]any{"serves": 4, "new": true}, "metadata_remove": []string{"link"},
		"tags_remove": []string{e.tag.Name}, "blocks_remove": []uint{blocks[1].ID},
		"blocks_change": []any{map[string]any{"id": blocks[0].ID, "content": map[string]any{"text": "Flat.\nThin."}}, map[string]any{"id": blocks[2].ID, "content": map[string]any{"items": []string{"Milk", "Eggs"}}}},
	})
	card = e.view(id).Entries[1].Parts[0].Card
	want = `Name: Pancakes → Crêpes
Note type: None → Recipe
Metadata: new:  → true
Metadata: serves: 2 → 4
Metadata: link (removed): x → ` + `
Changed block: ="Flat."-"Round."+"Thin."
Changed block: ="☐ Milk"+"☐ Eggs"
Removed block: -"## Steps"`
	if got := card.say(); got != want {
		t.Errorf("a change:\n%s", got)
	}
	if card.Subject.ID != note.ID || card.Subject.Name != "Pancakes" || !card.Tags[0].Removed {
		t.Errorf("a change: %+v", card)
	}
}

func TestAssistantTypeCards(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.account = e.addUser("boss", models.RoleAdmin, nil)
	e.person, e.templates = e.as(e.account), plainWorkshop
	category := &models.Category{Name: "Book", Description: "To read", CustomHeader: "One\nTwo"}
	mustCreate(t, e.ctx, category)
	id, _ := e.propose(AssistantSend{}, "propose_type", map[string]any{
		"kind": "category", "id": category.ID, "description": "To read or not", "fields": map[string]any{"CustomHeader": "One\nThree", "CustomSummary": "Short"},
	})
	card := e.view(id).Entries[1].Parts[0].Card
	want := `Description: To read → To read or not
CustomHeader: ="One"-"Two"+"Three"
CustomSummary: +"Short"`
	if got := card.say(); got != want || card.Subject.Name != "Book" || card.Subject.ID != category.ID || card.Subject.Type != "category" {
		t.Errorf("a change of %+v:\n%s", card.Subject, got)
	}
	id, _ = e.propose(AssistantSend{}, "propose_type", map[string]any{"kind": "note_type", "name": "Recipe", "fields": map[string]any{"ApplyTemplatesToShares": true}})
	if card = e.view(id).Entries[1].Parts[0].Card; card.say() != `ApplyTemplatesToShares: -"false"+"true"` || card.Subject.Name != "Recipe" {
		t.Errorf("a new type %+v:\n%s", card.Subject, card.say())
	}
}

// What a card shows is what is stored. Content that could be read in two ways, or that
// holds something the card does not show, is brought into one form first or refused.
func TestAssistantCardsHideNothing(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	access := []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}
	table, err := e.ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: e.childNote.ID, Type: "table", Content: json.RawMessage(`{"columns":[{"id":"a","label":"A"}],"rows":[{"id":"r","a":"old"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	outside := fmt.Sprintf("@[group:%d:x]", e.outside.ID)
	for _, tc := range []struct{ kind, content string }{
		{"todos", `{"text":"shown","items":[{"id":"a","label":"HIDDEN"}]}`},
		{"todos", `{"items":[{"id":"HIDDEN","label":"shown"}]}`},
		{"todos", `{"items":[{"id":"a","label":"HIDDEN","LABEL":"shown"}]}`},
		{"todos", `{"items":[{"id":"a","label":"shown","note":"HIDDEN"}]}`},
		{"heading", `{"text":"HIDDEN","Text":"shown","level":2}`},
		{"text", `{"text":"HIDDEN ![](https://evil.example/?q=1)","TEXT":"shown"}`},
		{"text", `{"text":"` + outside + `","TEXT":"shown"}`},
		{"text", `{"text":"shown","also":"HIDDEN"}`},
		{"divider", `{"text":"HIDDEN"}`},
		{"gallery", `{"text":"shown","resourceIds":[` + fmt.Sprint(e.childFile.ID) + `],"alt":"HIDDEN"}`},
		{"table", `{"columns":[{"id":"a","label":"A"}],"rows":[{"id":"r","a":"shown","b":"HIDDEN"}]}`},
		{"table", `{"columns":[{"id":"HIDDEN","label":"A"}],"rows":[{"id":"HIDDEN","HIDDEN":"shown"}]}`},
		{"table", `{"text":"shown","columns":["A"],"rows":[["HIDDEN"]]}`},
	} {
		calls := []ToolCall{toolCall("new", "propose_edit", map[string]any{"type": "note", "id": e.childNote.ID,
			"blocks": []any{map[string]any{"type": tc.kind, "content": json.RawMessage(tc.content)}}})}
		if tc.kind == "table" {
			calls = append(calls, toolCall("change", "propose_edit", map[string]any{"type": "note", "id": e.childNote.ID,
				"blocks_change": []any{map[string]any{"id": table.ID, "content": json.RawMessage(tc.content)}}}))
		}
		id, requests := e.cards(access, calls...)
		for _, part := range e.view(id).Entries[1].Parts {
			if part.Card == nil {
				continue // refused
			}
			i := slices.IndexFunc(requests, func(r models.AssistantRequest) bool { return r.ID == part.Card.ID })
			stored, shown := requests[i].Payload, part.Card.say()
			for _, secret := range []string{"HIDDEN", "evil.example", outside} {
				if strings.Contains(stored, secret) && !strings.Contains(shown, secret) {
					t.Errorf("%s %s: stores %s and shows %s", tc.kind, tc.content, stored, shown)
				}
			}
		}
	}
}

// Markdown can hold what it does not show. The card then has the text as it is, and it
// lists the items that a mention links.
func TestAssistantCardsShowWhatMarkdownHides(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	render := func(text string) string {
		return strings.ReplaceAll("<p>"+regexp.MustCompile(`\n\n\[.*`).ReplaceAllString(text, "")+"</p>", "*", "")
	}
	for text, links := range map[string]bool{
		"Harmless *and* fine.": false,
		fmt.Sprintf("Harmless.\n\n[//]: # (and @[note:%d:x])", e.childNote.ID): true,
	} {
		id, _ := e.propose(AssistantSend{Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}}, "propose_create", map[string]any{
			"type": "note", "name": "N", "description": text, "blocks": []any{map[string]any{"type": "text", "content": map[string]any{"text": text}}},
		})
		view, err := e.person.AssistantView(id, render)
		if err != nil {
			t.Fatal(err)
		}
		card := view.Entries[1].Parts[0].Card
		if card.Fields[0].Source != text || card.Fields[1].Source != text || (len(card.Links) == 1 && card.Links[0].Name == "child note") != links {
			t.Errorf("%q: %+v, links %+v", text, card.Fields, card.Links)
		}
	}
}
