package application_context

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

func (e *assistantTest) attach(name string, data []byte) uint {
	e.Helper()
	file, err := e.person.AttachAssistantFile(e.Context(), name, data)
	if err != nil {
		e.Fatal(err)
	}
	return file.ID
}

func (e *assistantTest) note(id uint) *models.Note {
	e.Helper()
	note, err := e.ctx.GetNote(id)
	if err != nil {
		e.Fatal(err)
	}
	return note
}

// propose sends a message after which the assistant proposes p, and answers the chat and
// its latest card.
func (e *assistantTest) propose(send AssistantSend, tool string, arguments any) (uint, models.AssistantRequest) {
	e.Helper()
	before := len(e.model.requests())
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		if n == before+1 {
			return modelStep{calls: []ToolCall{toolCall(fmt.Sprintf("p%d", n), tool, arguments)}}
		}
		return modelStep{text: "Good."}
	}
	if send.Text == "" {
		send.Text = "Please."
	}
	id := e.send(send)
	t := e.transcript(id)
	if len(t.Requests) == 0 || t.Requests[len(t.Requests)-1].Status != models.AssistantRequestOpen {
		e.Fatalf("no card: %s %+v", t.Chat.TurnError, t.Messages[len(t.Messages)-2].Content)
	}
	return id, t.Requests[len(t.Requests)-1]
}

// The example of the first request: a photo of a recipe becomes a note of its own type.
func runAssistantSavesARecipe(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	e := newAssistantTest(t, newCtx)
	recipe := &models.NoteType{Name: "Recipe", MetaSchema: `{"type":"object","properties":{"serves":{"type":"integer"}}}`}
	mustCreate(t, e.ctx, recipe)
	mustCreate(t, e.ctx, &models.Tag{Name: "Dinner"})
	photo := e.attach("recipe.png", testPicture(t))
	files, tagsBefore := e.count(&models.Resource{}), e.count(&models.Tag{})
	id, card := e.propose(AssistantSend{Files: []uint{photo}}, "propose_create", map[string]any{
		"type": "note", "name": "Lasagne", "description": "From grandma.", "type_id": recipe.ID, "files": []uint{photo},
		"metadata": map[string]any{"serves": 4}, "tags": []string{"dinner", "Italian", "italian"},
		"blocks": []any{
			map[string]any{"type": "todos", "content": map[string]any{"items": []string{"Tomatoes", "Pasta"}}},
			map[string]any{"type": "table", "content": map[string]any{"columns": []string{"Step", "Minutes"}, "rows": [][]any{{"Cook", 20}}}},
		},
	})
	if e.count(&models.Resource{}) != files || e.count(&models.Tag{}) != tagsBefore {
		t.Fatal("something was made before it was allowed")
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, OwnerID: &e.outside.ID, GoOn: true}); err != nil {
		t.Fatal(err)
	}
	got := e.transcript(id)
	r := got.Requests[0]
	var result AssistantResult
	if err := json.Unmarshal([]byte(r.Result), &result); err != nil || r.Status != models.AssistantRequestAllowed || result.Item == nil || result.Item.Name != "Lasagne" {
		t.Fatalf("result: %+v, %v", r, err)
	}
	note := e.note(result.Item.ID)
	if *note.NoteTypeId != recipe.ID || *note.OwnerId != e.outside.ID || note.Description != "From grandma." || !strings.Contains(string(note.Meta), `"serves"`) {
		t.Errorf("note: %+v", note)
	}
	tags := []string{}
	for _, tag := range note.Tags {
		tags = append(tags, tag.Name)
	}
	if strings.Join(tags, " ") != "Dinner Italian" && strings.Join(tags, " ") != "Italian Dinner" {
		t.Errorf("tags: %v", tags)
	}
	var kinds []string
	for _, b := range note.Blocks {
		kinds = append(kinds, b.Type)
	}
	if strings.Join(kinds, " ") != "text todos table" || !strings.Contains(string(note.Blocks[0].Content), "From grandma.") {
		t.Errorf("blocks: %v, the first %s", kinds, note.Blocks[0].Content)
	}
	if len(note.Resources) != 1 || note.Resources[0].Name != "recipe.png" || *note.Resources[0].OwnerId != e.outside.ID {
		t.Errorf("resources: %+v", note.Resources)
	}
	// What it made is in the chat now, and nothing else of the group it went to.
	if len(got.Access) != 2 {
		t.Errorf("access: %+v", got.Access)
	}
	told := got.Messages[2].Content.Results[0].Text
	if !strings.Contains(told, fmt.Sprintf(`the note %d, "Lasagne"`, note.ID)) || strings.Contains(told, "outside") {
		t.Errorf("the assistant is told %q", told)
	}
	if got.roles() != "uata" {
		t.Errorf("the chat is %q", got.roles())
	}
}

func TestAssistantSavesARecipe(t *testing.T) { runAssistantSavesARecipe(t, newAuthTestContext) }

func TestAssistantMakesResourcesAndGroups(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	access := []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}
	photo := e.attach("cat.png", testPicture(t))
	id, card := e.propose(AssistantSend{Files: []uint{photo}, Access: access}, "propose_create", map[string]any{
		"type": "resource", "name": "A cat", "files": []uint{photo}, "owner_id": e.child.ID, "links": []AssistantItem{{"note", e.childNote.ID}},
	})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	if note := e.note(e.childNote.ID); len(note.Resources) != 2 || note.Resources[1].Name != "A cat" || *note.Resources[1].OwnerId != e.child.ID {
		t.Errorf("resources of the note: %+v", note.Resources)
	}
	// It is in the tree that was added, so the list of what was added stays short.
	if got := e.transcript(id); len(got.Access) != 1 {
		t.Errorf("access: %+v", got.Access)
	}
	_, card = e.propose(AssistantSend{ChatID: id}, "propose_create", map[string]any{
		"type": "group", "name": "Pets", "url": "https://example.com/pets", "links": []AssistantItem{{"note", e.childNote.ID}, {"group", e.child.ID}},
	})
	none := uint(0)
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, OwnerID: &none}); err != nil {
		t.Fatal(err)
	}
	var pets models.Group
	if err := e.ctx.db.Preload("RelatedGroups").Preload("RelatedNotes").Where("name = ?", "Pets").First(&pets).Error; err != nil || len(pets.RelatedGroups) != 1 || len(pets.RelatedNotes) != 1 || pets.OwnerId != nil {
		t.Errorf("the group: %+v, %v", pets, err)
	}
	if got := e.transcript(id); len(got.Access) != 2 || got.Access[1].Name != "Pets" {
		t.Errorf("access: %+v", got.Access)
	}
}

func TestAssistantProposalsAreChecked(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	schema := &models.NoteType{Name: "Strict", MetaSchema: `{"type":"object","properties":{"serves":{"type":"integer"}}}`}
	mustCreate(t, e.ctx, schema)
	desk := e.desk(e.person, AssistantAccessItem{Kind: "group", ID: e.root.ID})
	outsideNote, outsideFile := e.looseNote.ID, e.looseFile.ID
	for name, c := range map[string]struct {
		tool      string
		arguments map[string]any
		want      string
	}{
		"no name":                     {"propose_create", map[string]any{"type": "note"}, "needs a name"},
		"a resource without a file":   {"propose_create", map[string]any{"type": "resource", "name": "x"}, "exactly one file"},
		"somebody's file":             {"propose_create", map[string]any{"type": "note", "name": "x", "files": []uint{99}}, "no file 99"},
		"a group outside":             {"propose_create", map[string]any{"type": "note", "name": "x", "owner_id": e.outside.ID}, "not in this chat"},
		"a link outside":              {"propose_create", map[string]any{"type": "note", "name": "x", "links": []AssistantItem{{"resource", outsideFile}}}, "not in this chat"},
		"a mention outside":           {"propose_create", map[string]any{"type": "note", "name": "x", "description": fmt.Sprintf("See @[group:%d:x]", e.outside.ID)}, "not in this chat"},
		"a mention in a block":        {"propose_create", map[string]any{"type": "note", "name": "x", "blocks": []any{map[string]any{"type": "text", "content": map[string]any{"text": fmt.Sprintf("@[note:%d:x]", outsideNote)}}}}, "not in this chat"},
		"a tag as a mention":          {"propose_create", map[string]any{"type": "note", "name": "x", "description": fmt.Sprintf("@[tag:%d:x]", e.tag.ID)}, "by name"},
		"a gallery from outside":      {"propose_create", map[string]any{"type": "note", "name": "x", "blocks": []any{map[string]any{"type": "gallery", "content": map[string]any{"resourceIds": []uint{outsideFile}}}}}, "not in this chat"},
		"a saved query":               {"propose_create", map[string]any{"type": "note", "name": "x", "blocks": []any{map[string]any{"type": "table", "content": map[string]any{"queryId": 1}}}}, `unknown field "queryId"`},
		"an app":                      {"propose_create", map[string]any{"type": "note", "name": "x", "blocks": []any{map[string]any{"type": "app", "content": map[string]any{"title": "x", "html": "x"}}}}, "cannot write"},
		"no such type":                {"propose_create", map[string]any{"type": "note", "name": "x", "type_id": 999}, "no type with the id 999"},
		"metadata against the schema": {"propose_create", map[string]any{"type": "note", "name": "x", "type_id": schema.ID, "metadata": map[string]any{"serves": "four"}}, "serves"},
		"blocks of a group":           {"propose_create", map[string]any{"type": "group", "name": "x", "blocks": []any{map[string]any{"type": "divider"}}}, "Only a note"},
		"a date that is none":         {"propose_create", map[string]any{"type": "note", "name": "x", "start_date": "tomorrow"}, "YYYY-MM-DD"},
		"a script as an address":      {"propose_create", map[string]any{"type": "group", "name": "x", "url": "javascript:alert(1)"}, "http"},
		"an item that exists":         {"propose_create", map[string]any{"type": "note", "name": "x", "id": e.childNote.ID}, "propose_edit"},
		"an edit outside":             {"propose_edit", map[string]any{"type": "note", "id": outsideNote, "name": "x"}, "Not in this chat"},
		"an edit of nothing":          {"propose_edit", map[string]any{"type": "note", "id": 4711, "name": "x"}, "Not in this chat"},
		"an edit that moves":          {"propose_edit", map[string]any{"type": "note", "id": e.childNote.ID, "owner_id": e.root.ID}, "only for a new item"},
		"an edit without a change":    {"propose_edit", map[string]any{"type": "note", "id": e.childNote.ID, "name": e.childNote.Name}, "change nothing"},
		"a tag it does not have":      {"propose_edit", map[string]any{"type": "note", "id": e.childNote.ID, "tags_remove": []string{"no such"}}, "does not have the tag"},
		"a block of another note":     {"propose_edit", map[string]any{"type": "note", "id": e.childNote.ID, "blocks_remove": []uint{77}}, "no block 77"},
	} {
		if answer := desk.ask(c.tool, c.arguments); !strings.Contains(answer, "error: ") || !strings.Contains(answer, c.want) {
			t.Errorf("%s: %s", name, answer)
		}
	}
	// A tag that exists and one that does not are answered alike.
	a, b := desk.ask("propose_create", map[string]any{"type": "note", "name": "x", "tags": []string{e.tag.Name}}), desk.ask("propose_create", map[string]any{"type": "note", "name": "x", "tags": []string{"unheard of"}})
	if a != b || strings.Contains(a, "error") {
		t.Errorf("a known tag: %q, a new one: %q", a, b)
	}
}

func runAssistantEdits(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	e := newAssistantTest(t, newCtx)
	note, err := e.ctx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{
		Name: "Pancakes", Description: "Flat.", Meta: `{"serves":2,"kitchen":"French","link":"x"}`, StartDate: "2026-01-01T00:00", OwnerId: e.child.ID, Tags: []uint{e.tag.ID}, Groups: []uint{e.outside.ID},
	}})
	if err != nil {
		t.Fatal(err)
	}
	access := []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}
	id, card := e.propose(AssistantSend{Access: access}, "propose_edit", map[string]any{
		"type": "note", "id": note.ID, "name": "Crêpes", "metadata": map[string]any{"serves": 4}, "metadata_remove": []string{"link"}, "tags": []string{"Sweet"},
		"blocks": []any{map[string]any{"type": "heading", "content": map[string]any{"text": "Steps", "level": 2}}},
	})
	// Somebody else renames it while the card is open.
	if _, err := (&pluginDBAdapter{ctx: e.ctx}).PatchNote(note.ID, map[string]any{"name": "Blini"}); err != nil {
		t.Fatal(err)
	}
	err = e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, GoOn: true})
	if err == nil || !strings.Contains(err.Error(), "changed in the meantime") {
		t.Fatalf("allowed over another change: %v", err)
	}
	got := e.transcript(id)
	if r := got.Requests[0]; r.Status != models.AssistantRequestOpen || !strings.Contains(r.Base, "Blini") || !strings.Contains(r.Problem, "meantime") || got.roles() != "uat" {
		t.Fatalf("the card: %+v, chat %q", r, got.roles())
	}
	if e.note(note.ID).Name != "Blini" {
		t.Fatal("it was changed all the same")
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	after := e.note(note.ID)
	meta := map[string]any{}
	if err := json.Unmarshal(after.Meta, &meta); err != nil {
		t.Fatal(err)
	}
	if after.Name != "Crêpes" || after.Description != "Flat." || after.StartDate == nil || *after.OwnerId != e.child.ID || len(after.Tags) != 2 || len(after.Groups) != 1 ||
		fmt.Sprint(meta) != "map[kitchen:French serves:4]" {
		t.Errorf("after the change: %+v, metadata %v", after, meta)
	}
	if len(after.Blocks) != 2 || !strings.Contains(string(after.Blocks[0].Content), "Flat.") || after.Blocks[1].Type != "heading" {
		t.Errorf("blocks: %+v", after.Blocks)
	}

	// Its blocks, one changed and one deleted; then the description follows the text.
	_, card = e.propose(AssistantSend{ChatID: id}, "propose_edit", map[string]any{
		"type": "note", "id": note.ID, "blocks_change": []any{map[string]any{"id": after.Blocks[0].ID, "content": map[string]any{"text": "Thin."}}}, "blocks_remove": []uint{after.Blocks[1].ID},
	})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	if after = e.note(note.ID); len(after.Blocks) != 1 || after.Description != "Thin." {
		t.Errorf("after the change of the blocks: %q, %+v", after.Description, after.Blocks)
	}
}

func TestAssistantEdits(t *testing.T) { runAssistantEdits(t, newAuthTestContext) }

func TestAssistantEditsGroupsAndResources(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	access := []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}
	if err := e.ctx.db.Model(&models.Resource{}).Where("id = ?", e.childFile.ID).Updates(map[string]any{"original_name": "a.txt", "width": 7, "meta": []byte(`{"a":1}`)}).Error; err != nil {
		t.Fatal(err)
	}
	id, card := e.propose(AssistantSend{Access: access}, "propose_edit", map[string]any{
		"type": "resource", "id": e.childFile.ID, "description": "New words", "tags": []string{"Sweet"}, "links": []AssistantItem{{"note", e.childNote.ID}, {"group", e.root.ID}},
	})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	file, err := e.ctx.GetResource(e.childFile.ID)
	if err != nil || file.Description != "New words" || file.Name != e.childFile.Name || file.OriginalName != "a.txt" || file.Width != 7 || string(file.Meta) != `{"a":1}` || len(file.Notes) != 1 || len(file.Groups) != 1 || *file.OwnerId != *e.childFile.OwnerId {
		t.Errorf("the resource: %+v, %v", file, err)
	}
	_, card = e.propose(AssistantSend{ChatID: id}, "propose_edit", map[string]any{
		"type": "group", "id": e.child.ID, "name": "Renamed", "links": []AssistantItem{{"note", e.childNote.ID}}, "links_remove": []AssistantItem{{"group", e.root.ID}},
	})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	group, err := e.ctx.GetGroup(e.child.ID)
	if err != nil || group.Name != "Renamed" || *group.OwnerId != e.root.ID || len(group.RelatedNotes) != 2 {
		t.Errorf("the group: %+v, %v", group, err)
	}
}

func TestAssistantDenied(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	notes, tags := e.count(&models.Note{}), e.count(&models.Tag{})
	id, card := e.propose(AssistantSend{}, "propose_create", map[string]any{"type": "note", "name": "Unwanted", "tags": []string{"Unheard"}})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantDeny, GoOn: true}); err != nil {
		t.Fatal(err)
	}
	got := e.transcript(id)
	if e.count(&models.Note{}) != notes || e.count(&models.Tag{}) != tags || got.Requests[0].Status != models.AssistantRequestDenied || !strings.Contains(got.Messages[2].Content.Results[0].Text, "did not allow") {
		t.Errorf("after Deny: %+v", got.Requests[0])
	}
}

// What the person allows happens with the rights of their own account.
func TestAssistantAllowsWithinTheAccount(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.account = e.addUser("limited", models.RoleUser, &e.child.ID)
	e.person = e.as(e.account)
	id, card := e.propose(AssistantSend{}, "propose_create", map[string]any{"type": "note", "name": "Mine"})
	for name, owner := range map[string]*uint{"no group": nil, "a group they do not see": &e.outside.ID} {
		if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, OwnerID: owner}); err == nil {
			t.Errorf("%s: saved", name)
		}
		if r := e.transcript(id).Requests[0]; r.Status != models.AssistantRequestOpen || r.Problem == "" {
			t.Errorf("%s: the card is %+v", name, r)
		}
	}
	guest := *e.account
	guest.Role = models.RoleGuest
	person := e.person
	e.person = e.as(&guest)
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, OwnerID: &e.child.ID}); err == nil {
		t.Error("a guest saved it")
	}
	e.person = person
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, OwnerID: &e.child.ID}); err != nil {
		t.Fatal(err)
	}
	if r := e.transcript(id).Requests[0]; r.Status != models.AssistantRequestAllowed || r.Problem != "" {
		t.Errorf("the card: %+v", r)
	}
}

func runAssistantAllowsOnce(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	e := newAssistantTest(t, newCtx)
	id, card := e.propose(AssistantSend{}, "propose_create", map[string]any{"type": "note", "name": "Once"})
	before := e.count(&models.Note{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.a.Decide(e.person, e.session(e.person), id, card.ID, AssistantDecision{Action: AssistantAllow, GoOn: true}); err == nil {
				mu.Lock()
				done++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	e.settle(id)
	if made := e.count(&models.Note{}) - before; made != 1 || done != 1 {
		t.Errorf("%d presses did it, %d notes were made", done, made)
	}
	if got := e.transcript(id); got.roles() != "uata" {
		t.Errorf("the chat is %q", got.roles())
	}
}

func TestAssistantAllowsOnce(t *testing.T) { runAssistantAllowsOnce(t, newAuthTestContext) }

// A file that the library has already is not stored again, and what it is called there is
// not the assistant's to know if that resource was not added to the chat.
func TestAssistantFilesTheLibraryHas(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	data := testPicture(t)
	for name, owner := range map[string]*uint{"no owner": nil, "another owner": &e.outside.ID} {
		there, err := e.ctx.AddResource(io.NopCloser(bytes.NewReader(append(data, name...))), "secret.png", &query_models.ResourceCreator{
			ResourceQueryBase: query_models.ResourceQueryBase{Name: "secret name", Description: "secret text", OwnerId: orZero(owner)}})
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"resource", "note"} {
			photo := e.attach("cat.png", append(data, name...))
			files := e.count(&models.Resource{})
			id, card := e.propose(AssistantSend{Files: []uint{photo}}, "propose_create", map[string]any{"type": kind, "name": "A cat", "files": []uint{photo}})
			if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow, OwnerID: &e.child.ID, GoOn: true}); err != nil {
				t.Fatal(err)
			}
			got := e.transcript(id)
			r := got.Requests[0]
			if strings.Contains(r.Outcome, "secret") || strings.Contains(r.Outcome, fmt.Sprintf("resource %d", there.ID)) || !strings.Contains(r.Result, "secret name") || e.count(&models.Resource{}) != files {
				t.Errorf("%s, %s: told %q, shown %q", name, kind, r.Outcome, r.Result)
			}
			for _, a := range got.Access {
				if a.Kind == "resource" {
					t.Errorf("%s, %s: the chat got %+v", name, kind, a)
				}
			}
			after, err := e.ctx.GetResource(there.ID)
			if err != nil || after.Name != "secret name" || len(after.Groups) != len(there.Groups) {
				t.Errorf("%s, %s: the resource became %+v, %v", name, kind, after, err)
			}
			if kind == "note" && len(after.Notes) != 1 {
				t.Errorf("%s: the note has no picture", name)
			}
		}
	}

	// One that is in the chat may be named.
	there, err := e.ctx.AddResource(io.NopCloser(bytes.NewReader(data)), "mine.png", &query_models.ResourceCreator{ResourceQueryBase: query_models.ResourceQueryBase{Name: "mine", OwnerId: e.child.ID}})
	if err != nil {
		t.Fatal(err)
	}
	photo := e.attach("cat.png", data)
	id, card := e.propose(AssistantSend{Files: []uint{photo}, Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}}, "propose_create", map[string]any{"type": "resource", "name": "A cat", "files": []uint{photo}})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	if r := e.transcript(id).Requests[0]; !strings.Contains(r.Outcome, fmt.Sprintf(`resource %d, "mine"`, there.ID)) {
		t.Errorf("one of this chat: %q", r.Outcome)
	}
}

// A note that cannot be made leaves nothing of it behind, and it can be made later.
func TestAssistantFailedNoteLeavesNothing(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	// A delete looks into these.
	if err := e.ctx.db.AutoMigrate(&models.ReductionDeletedID{}, &models.JobResourceReceipt{}, &models.ResourceSimilarity{}, &models.ResourceReduction{},
		&models.ReductionClusterRow{}, &models.ReductionMemberRow{}, &models.ResourceCleanupManifest{}, &models.ReductionMigration{}); err != nil {
		t.Fatal(err)
	}
	for name, fail := range map[string]func(kind *models.NoteType) error{
		"before it is written": func(kind *models.NoteType) error { return e.ctx.db.Delete(kind).Error },
		"while it is written": func(kind *models.NoteType) error {
			return e.ctx.db.Model(kind).Update("meta_schema", `{"type":"object","properties":{"kind":{"type":"integer","x-concrete":true}}}`).Error
		},
	} {
		kind := &models.NoteType{Name: "Recipe " + name}
		mustCreate(t, e.ctx, kind)
		photo := e.attach("recipe.png", append(testPicture(t), name...))
		files, notes := e.count(&models.Resource{}), e.count(&models.Note{})
		id, card := e.propose(AssistantSend{Files: []uint{photo}}, "propose_create", map[string]any{
			"type": "note", "name": "Lasagne", "type_id": kind.ID, "files": []uint{photo}, "metadata": map[string]any{"kind": "other"},
		})
		if err := fail(kind); err != nil {
			t.Fatal(err)
		}
		if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err == nil {
			t.Errorf("%s: it was made", name)
		}
		if r := e.transcript(id).Requests[0]; r.Status != models.AssistantRequestOpen || r.Problem == "" || e.count(&models.Resource{}) != files || e.count(&models.Note{}) != notes {
			t.Errorf("%s: %q (%s), %d files and %d notes more", name, r.Status, r.Problem, e.count(&models.Resource{})-files, e.count(&models.Note{})-notes)
		}
	}
}

// What is allowed is done once, also when the chat has no room left for what was made.
func TestAssistantMakesItOnceInAFullChat(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id, card := e.propose(AssistantSend{}, "propose_create", map[string]any{"type": "note", "name": "Once"})
	for i := range maxAssistantAccessRows {
		mustCreate(t, e.ctx, &models.AssistantAccess{ChatID: id, Kind: "note", EntityID: uint(10_000 + i), Name: "x"})
	}
	notes := e.count(&models.Note{})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	got := e.transcript(id)
	if r := got.Requests[0]; r.Status != models.AssistantRequestAllowed || e.count(&models.Note{}) != notes+1 || !strings.Contains(r.Outcome, "you cannot read it") || !strings.Contains(r.Result, "no room") || len(got.Access) != maxAssistantAccessRows {
		t.Errorf("%d notes, %d rows of access, %+v", e.count(&models.Note{})-notes, len(got.Access), r)
	}
}

// An edit changes what the card shows. What somebody else changes at the same moment, in
// other fields, stays.
func TestAssistantEditsKeepWhatOthersChange(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	kind := &models.NoteType{Name: "Recipe"}
	mustCreate(t, e.ctx, kind)
	note, err := e.ctx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: "Pancakes", Description: "Flat.", OwnerId: e.child.ID, NoteTypeId: kind.ID}})
	if err != nil {
		t.Fatal(err)
	}
	access := []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}
	id, card := e.propose(AssistantSend{Access: access}, "propose_edit", map[string]any{"type": "note", "id": note.ID, "name": "Crêpes"})
	others, hooked := &pluginDBAdapter{ctx: e.ctx}, false
	if err := e.ctx.db.Callback().Query().After("gorm:after_query").Register("test:race", func(db *gorm.DB) {
		if hooked || db.Statement.Table != "note_types" {
			return
		}
		hooked = true
		if _, err := others.PatchNote(note.ID, map[string]any{"description": "Somebody else wrote this.", "tags": []any{float64(e.tag.ID)}}); err != nil {
			t.Error(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	if after := e.note(note.ID); !hooked || after.Name != "Crêpes" || after.Description != "Somebody else wrote this." || len(after.Tags) != 1 {
		t.Errorf("the note: %q, %q, %d tags", after.Name, after.Description, len(after.Tags))
	}

	id, card = e.propose(AssistantSend{Access: access}, "propose_edit", map[string]any{"type": "resource", "id": e.childFile.ID, "description": "New words"})
	before, err := e.ctx.GetResource(e.childFile.ID)
	if err != nil {
		t.Fatal(err)
	}
	extra := &models.Tag{Name: "put on meanwhile"}
	mustCreate(t, e.ctx, extra)
	pluginPatchResourceAfterRead = func() {
		pluginPatchResourceAfterRead = nil
		if err := others.AddTagsToEntity("resource", e.childFile.ID, []uint{extra.ID}); err != nil {
			t.Error(err)
		}
	}
	defer func() { pluginPatchResourceAfterRead = nil }()
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	if after, err := e.ctx.GetResource(e.childFile.ID); err != nil || after.Description != "New words" || len(after.Tags) != len(before.Tags)+1 {
		t.Errorf("the resource: %+v, %v", after, err)
	}
}

// A group is changed before its links to notes and resources are. That one of them fails
// does not make it undone.
func TestAssistantGroupEditSaysWhatFailed(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id, card := e.propose(AssistantSend{Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}}, "propose_edit", map[string]any{
		"type": "group", "id": e.child.ID, "name": "Renamed", "links": []AssistantItem{{"note", e.childNote.ID}},
	})
	if err := e.ctx.DeleteNote(e.childNote.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	group, err := e.ctx.GetGroup(e.child.ID)
	if r := e.transcript(id).Requests[0]; err != nil || group.Name != "Renamed" || r.Status != models.AssistantRequestAllowed || !strings.Contains(r.Outcome, "could not be changed") || !strings.Contains(r.Result, "It was changed, but") {
		t.Errorf("%q, %v, %+v", group.Name, err, r)
	}
}

// A tick is kept by the id of its item.
func TestAssistantKeepsTicks(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	block, err := e.ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: e.childNote.ID, Type: "todos", Content: json.RawMessage(`{"items":[{"id":"x1","label":"Milk"},{"id":"x2","label":"Eggs"},{"id":"x3","label":"Eggs"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, card := e.propose(AssistantSend{Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}}, "propose_edit", map[string]any{
		"type": "note", "id": e.childNote.ID, "blocks_change": []any{map[string]any{"id": block.ID, "content": map[string]any{"items": []any{
			"Flour", "Eggs", "Eggs", "Eggs", map[string]any{"id": "x1", "label": "Oat milk"}, map[string]any{"id": "mine", "label": "Salt"},
		}}}},
	})
	var p AssistantProposal
	var c struct{ Items []struct{ ID, Label string } }
	if err := errors.Join(json.Unmarshal([]byte(card.Payload), &p), json.Unmarshal(p.BlocksChange[0].Content, &c)); err != nil {
		t.Fatal(err)
	}
	if ids := c.Items; len(ids) != 6 || ids[1].ID != "x2" || ids[2].ID != "x3" || ids[4].ID != "x1" || ids[4].Label != "Oat milk" || ids[5].ID == "mine" || ids[3].ID == "" || ids[3].ID == ids[0].ID {
		t.Errorf("items: %+v", c.Items)
	}
}
