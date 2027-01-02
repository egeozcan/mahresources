package application_context

import (
	"encoding/json"
	"strings"
	"testing"

	"mahresources/models"
)

// plainWorkshop stands for the template workshop of the server package, which checks and
// renders; server/api_tests tries the real one.
func plainWorkshop(reach *MahresourcesContext, entityType string, carrierID uint, metaSchema string) (TemplateGenerationInput, TemplateToolExecutor, error) {
	return TemplateGenerationInput{EntityType: entityType, MetaSchema: metaSchema}, nil, nil
}

func TestAssistantTypesNeedTheRole(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	for role, want := range map[models.Role]string{
		models.RoleUser: "", models.RoleEditor: `["note_type"]`, models.RoleAdmin: `["category","resource_category","note_type"]`,
	} {
		desk := e.desk(e.as(e.addUser("the "+string(role), role, nil)))
		desk.templates = plainWorkshop
		got := ""
		for _, tool := range desk.tools() {
			if tool.Name == "propose_type" {
				var schema struct {
					Properties struct {
						Kind struct{ Enum json.RawMessage } `json:"kind"`
					} `json:"properties"`
				}
				if err := json.Unmarshal(tool.Parameters, &schema); err != nil {
					t.Fatal(err)
				}
				got = string(schema.Properties.Kind.Enum)
			}
		}
		if got != want {
			t.Errorf("%s may change %s, want %s", role, got, want)
		}
		if role == models.RoleEditor {
			if answer := desk.ask("propose_type", map[string]any{"kind": "category", "name": "x"}); !strings.Contains(answer, "cannot change") {
				t.Errorf("an editor proposes a category: %s", answer)
			}
		}
	}
}

func runAssistantChangesTypes(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	e := newAssistantTest(t, newCtx)
	e.account = e.addUser("boss", models.RoleAdmin, nil)
	e.person, e.templates = e.as(e.account), plainWorkshop
	if err := e.ctx.db.AutoMigrate(&models.TemplateRevision{}); err != nil {
		t.Fatal(err)
	}

	id, card := e.propose(AssistantSend{}, "propose_type", map[string]any{
		"kind": "note_type", "name": "Recipe", "description": "Something to cook",
		"fields": map[string]any{
			"MetaSchema":   map[string]any{"type": "object", "properties": map[string]any{"serves": map[string]any{"type": "integer"}}},
			"CustomHeader": `Serves [meta path="serves"]`, "ApplyTemplatesToShares": true, "SectionConfig": map[string]any{"tags": false},
		},
	})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	var recipe models.NoteType
	if err := e.ctx.db.Where("name = ?", "Recipe").First(&recipe).Error; err != nil {
		t.Fatal(err)
	}
	if recipe.CustomHeader != `Serves [meta path="serves"]` || !recipe.ApplyTemplatesToShares || !json.Valid([]byte(recipe.MetaSchema)) || !strings.Contains(string(recipe.SectionConfig), "tags") || recipe.Description != "Something to cook" {
		t.Errorf("the type: %+v", recipe)
	}
	if got := e.transcript(id); len(got.Access) != 0 || !strings.Contains(got.Requests[0].Result, "Recipe") {
		t.Errorf("result %s, access %+v", got.Requests[0].Result, got.Access)
	}

	// A change touches what it names and nothing else, also when somebody saves the rest
	// while the card is open.
	_, card = e.propose(AssistantSend{ChatID: id}, "propose_type", map[string]any{
		"kind": "note_type", "id": recipe.ID, "description": "Something to cook", "fields": map[string]any{"CustomSummary": "Short", "CustomHeader": "New"},
	})
	if strings.Contains(card.Payload, "description") {
		t.Errorf("an unchanged field is on the card: %s", card.Payload)
	}
	if err := e.ctx.db.Model(&recipe).Updates(map[string]any{"description": "Changed by somebody", "custom_avatar": "A"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	recipe = models.NoteType{ID: recipe.ID}
	if err := e.ctx.db.First(&recipe).Error; err != nil {
		t.Fatal(err)
	}
	if recipe.CustomHeader != "New" || recipe.CustomSummary != "Short" || recipe.CustomAvatar != "A" || recipe.Description != "Changed by somebody" || !recipe.ApplyTemplatesToShares || recipe.MetaSchema == "" {
		t.Errorf("after the change: %+v", recipe)
	}
	var revisions []models.TemplateRevision
	if err := e.ctx.db.Order("number").Find(&revisions).Error; err != nil || len(revisions) != 2 || !strings.Contains(revisions[1].Applied, "generated") || !strings.Contains(revisions[1].ChangedSlots, "CustomHeader") {
		t.Errorf("revisions: %+v, %v", revisions, err)
	}

	// The very field was changed: the card shows the new state and asks again.
	_, card = e.propose(AssistantSend{ChatID: id}, "propose_type", map[string]any{"kind": "note_type", "id": recipe.ID, "name": "Recipes", "fields": map[string]any{"CustomHeader": "Newer"}})
	if err := e.ctx.db.Model(&recipe).Update("custom_header", "Mine").Error; err != nil {
		t.Fatal(err)
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err == nil || !strings.Contains(err.Error(), "meantime") {
		t.Fatalf("allowed over another change: %v", err)
	}
	if r := e.transcript(id).Requests[2]; !strings.Contains(r.Base, "Mine") || r.Status != models.AssistantRequestOpen {
		t.Errorf("the card: %+v", r)
	}
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	if err := e.ctx.db.First(&recipe).Error; err != nil || recipe.Name != "Recipes" || recipe.CustomHeader != "Newer" {
		t.Errorf("after the second look: %+v, %v", recipe, err)
	}
}

func TestAssistantChangesTypes(t *testing.T) { runAssistantChangesTypes(t, newAuthTestContext) }

func TestAssistantChangesCategories(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.account = e.addUser("boss", models.RoleAdmin, nil)
	e.person, e.templates = e.as(e.account), plainWorkshop
	if err := e.ctx.db.AutoMigrate(&models.TemplateRevision{}); err != nil {
		t.Fatal(err)
	}
	id, card := e.propose(AssistantSend{}, "propose_type", map[string]any{"kind": "category", "name": "Person"})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	_, card = e.propose(AssistantSend{ChatID: id}, "propose_type", map[string]any{"kind": "resource_category", "name": "Photo", "fields": map[string]any{"AutoDetectRules": map[string]any{"contentTypes": []string{"image/png"}}, "CustomCell": "x"}})
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err != nil {
		t.Fatal(err)
	}
	var person models.Category
	var photo models.ResourceCategory
	if err := e.ctx.db.Where("name = ?", "Person").First(&person).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.ctx.db.Where("name = ?", "Photo").First(&photo).Error; err != nil || photo.CustomCell != "x" || !strings.Contains(photo.AutoDetectRules, "image/png") {
		t.Errorf("the resource category: %+v, %v", photo, err)
	}
	// The role is asked again when it is allowed.
	_, card = e.propose(AssistantSend{ChatID: id}, "propose_type", map[string]any{"kind": "category", "id": person.ID, "name": "Human"})
	demoted := *e.account
	demoted.Role = models.RoleEditor
	e.person = e.as(&demoted)
	if err := e.decide(id, card.ID, AssistantDecision{Action: AssistantAllow}); err == nil {
		t.Error("an editor changed a category")
	}
}

func TestAssistantTypesAreChecked(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	desk := e.desk(e.as(e.addUser("boss", models.RoleAdmin, nil)))
	desk.templates = plainWorkshop
	there := &models.NoteType{Name: "Recipe", CustomHeader: "Hi", MetaSchema: `{"type": "object"}`}
	mustCreate(t, e.ctx, there)
	fields := func(name string, value any) map[string]any {
		return map[string]any{"kind": "note_type", "name": "New", "fields": map[string]any{name: value}}
	}
	for name, c := range map[string]struct {
		arguments map[string]any
		want      string
	}{
		"no name":             {map[string]any{"kind": "note_type"}, "needs a name"},
		"a name that is used": {map[string]any{"kind": "note_type", "name": "Recipe"}, "this name already"},
		"a field of another":  {fields("AutoDetectRules", "{}"), "not a field"},
		"a schema that isn't": {fields("MetaSchema", `{"type": 7}`), "MetaSchema"},
		"a foreign schema":    {fields("MetaSchema", map[string]any{"$ref": "file:///etc/passwd"}), "MetaSchema"},
		"a bad section":       {fields("SectionConfig", `[1]`), "SectionConfig"},
		"no bool":             {fields("ApplyTemplatesToShares", "yes"), "true or false"},
		"a bad template":      {fields("CustomHeader", `x[/conditional]`), "CustomHeader: "},
		"no such type":        {map[string]any{"kind": "note_type", "id": 99, "name": "x"}, "no note type with the id 99"},
		"no change":           {map[string]any{"kind": "note_type", "id": there.ID, "fields": map[string]any{"CustomHeader": "Hi", "MetaSchema": map[string]any{"type": "object"}}}, "change nothing"},
		"no such kind":        {map[string]any{"kind": "tag", "name": "x"}, "cannot change"},
	} {
		if answer := desk.ask("propose_type", c.arguments); !strings.Contains(answer, "error: ") || !strings.Contains(answer, c.want) {
			t.Errorf("%s: %s", name, answer)
		}
	}
	// Anybody may read a template in full.
	reader := e.desk(e.person)
	if answer := reader.ask("get_type", map[string]any{"kind": "note_type", "id": there.ID, "templates": []string{"CustomHeader"}}); !strings.Contains(answer, `"CustomHeader":"Hi"`) {
		t.Errorf("the template: %s", answer)
	}
	if answer := reader.ask("get_type", map[string]any{"kind": "note_type", "id": there.ID, "templates": []string{"CreatedAt"}}); !strings.Contains(answer, "has no template") {
		t.Errorf("no template: %s", answer)
	}
}
