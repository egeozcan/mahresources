package application_context

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/shortcodes"
)

// Categories, resource categories and note types: what the assistant may look up, try
// out and propose. It drafts, checks and previews by itself; only a card saves.

// AssistantTemplates prepares the workshop that template writing has elsewhere in the
// application: what the writing goes by, and the tools that check and render. It lives in
// the server package and is handed in with the session. reach is the only context that
// either reads through. carrierID is 0 for a type that does not exist yet, and a given
// metaSchema stands for the one that is stored.
type AssistantTemplates func(reach *MahresourcesContext, entityType string, carrierID uint, metaSchema string) (TemplateGenerationInput, TemplateToolExecutor, error)

// AssistantDefinition is a new or changed type.
type AssistantDefinition struct {
	Kind        string  `json:"kind"`
	ID          uint    `json:"id,omitempty"`
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	// Fields are those of models.TemplateFields that it sets.
	Fields models.TemplateSnapshot `json:"fields,omitempty"`
}

// assistantDefinitionKinds lists the kinds of types this account may change.
func (d *assistantDesk) assistantDefinitionKinds() []string {
	var kinds []string
	for _, kind := range []string{"category", "resource_category", "note_type"} {
		if d.person.requireTemplateCarrierEdit(assistantCarriers[kind].carrier, "proposing a type") == nil {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

func (d *assistantDesk) definitionTools() []assistantTool {
	kinds := d.assistantDefinitionKinds()
	if d.templates == nil || len(kinds) == 0 {
		return nil
	}
	kind := assistantChoice("The kind of type.", kinds...)
	id := assistantNumber("The id of the type. Leave it out for one that does not exist yet.")
	schema := map[string]any{"description": "The JSON Schema of the metadata, if it is not the one that is stored."}
	field := assistantText("The name of a template field, e.g. CustomHeader, CustomHeaderCSS or CustomCSS.")
	return []assistantTool{
		{ToolSpec{"template_guide", "Read how templates of a kind of type are written: the fields, the shortcodes, the page around them, and for a type that exists what it has. Read it before you write or change a template. It is long and comes in parts.", assistantParameters([]string{"kind"}, map[string]any{
			"kind": kind, "id": id, "part": assistantNumber("Which part, from 1."),
		})}, assistantRun(d.templateGuide)},
		{ToolSpec{"shortcode_docs", "Read all about one shortcode.", assistantParameters([]string{"name"}, map[string]any{
			"name": assistantText("Its name, without brackets."),
		})}, assistantRun(d.shortcodeDocs)},
		{ToolSpec{"get_partial", "Read a template partial by its name.", assistantParameters([]string{"name"}, map[string]any{
			"name": assistantText("Its name."),
		})}, assistantRun(d.getPartial)},
		{ToolSpec{"check_template", "Check a draft of a template field or a metadata schema (field MetaSchema) for mistakes. Nothing is saved.", assistantParameters([]string{"kind", "field", "content"}, map[string]any{
			"kind": kind, "id": id, "field": field, "content": assistantText("The draft."), "metadata_schema": schema,
		})}, assistantRun(d.checkTemplate)},
		{ToolSpec{"preview_template", "Render a draft of a template field with a real item of this chat, and read the HTML that comes out. Nothing is saved. Queries and plugins do not run in it.", assistantParameters([]string{"kind", "field", "content"}, map[string]any{
			"kind": kind, "id": id, "field": field, "content": assistantText("The draft."), "css": assistantText("The styles that belong to it."), "metadata_schema": schema,
			"item_id": assistantNumber("The id of a group, resource or note of this chat to render it with. A field about the whole type, such as a list header, needs none."),
		})}, assistantRun(d.previewTemplate)},
		{ToolSpec{"propose_type", "Propose a new category, resource category or note type, or a change to one. The person sees a card with all changes and allows or denies it. " +
			"Check and preview your templates first. Without an id it is a new one. Give only the fields that you set or change; an empty text empties a field.", assistantParameters([]string{"kind"}, map[string]any{
			"kind": kind, "id": id,
			"name":        assistantText("Its name."),
			"description": assistantText("What it is for."),
			"fields": map[string]any{"type": "object", "description": "Field names and their new content: template fields as text, MetaSchema, SectionConfig and AutoDetectRules (resource categories) as JSON, ApplyTemplatesToShares (note types) as true or false. " +
				"Changing a template field leaves its ...CSS field as it is."},
		})}, assistantRun(d.proposeType)},
	}
}

// workshop is the template workshop for a kind of type.
func (d *assistantDesk) workshop(ctx context.Context, kind string, id uint, schema string) (TemplateGenerationInput, TemplateToolExecutor, error) {
	known, ok := assistantCarriers[kind]
	if !ok || !slices.Contains(d.assistantDefinitionKinds(), kind) {
		return TemplateGenerationInput{}, nil, refuseAssistant("You cannot change types of the kind %q.", kind)
	}
	if id != 0 {
		if _, err := d.carrier(kind, id); err != nil {
			return TemplateGenerationInput{}, nil, err
		}
	}
	return d.templates(d.reach.ctx.WithParentContext(ctx), known.holds, id, schema)
}

// carrier reads one type.
func (d *assistantDesk) carrier(kind string, id uint) (any, error) {
	known, ok := assistantCarriers[kind]
	if !ok {
		return nil, refuseAssistant("kind must be category, resource_category or note_type.")
	}
	carrier := newTemplateCarrier(known.carrier)
	if found := d.reach.ctx.db.Where("id = ?", id).Limit(1).Find(carrier); found.Error != nil {
		return nil, found.Error
	} else if found.RowsAffected == 0 {
		return nil, refuseAssistant("There is no %s with the id %d.", known.one, id)
	}
	return carrier, nil
}

func (d *assistantDesk) templateGuide(ctx context.Context, in struct {
	Kind string `json:"kind"`
	ID   uint   `json:"id"`
	Part int    `json:"part"`
}) (assistantAnswer, error) {
	input, _, err := d.workshop(ctx, in.Kind, in.ID, "")
	if err != nil {
		return assistantAnswer{}, err
	}
	return assistantAnswer{Label: "Read how templates are written", Material: TemplateAuthoringGuide(input), Part: in.Part}, nil
}

// workshopCall runs one tool of the workshop, which fences its own results.
func workshopCall(ctx context.Context, executor TemplateToolExecutor, label, tool string, arguments map[string]any) (assistantAnswer, error) {
	out, err := executor.Execute(ctx, TemplateToolInvocation{Name: tool, Arguments: MarshalToolJSON(arguments)})
	if err != nil {
		return assistantAnswer{}, err
	}
	if out.IsError {
		return assistantAnswer{}, refuseAssistant("%s", strings.TrimPrefix(out.Text, "error: "))
	}
	return assistantAnswer{Label: label, Text: out.Text}, nil
}

func (d *assistantDesk) shortcodeDocs(ctx context.Context, in struct {
	Name string `json:"name"`
}) (assistantAnswer, error) {
	return d.namedWorkshopCall(ctx, "Read about the shortcode "+in.Name, ToolGetShortcodeDocs, in.Name)
}

func (d *assistantDesk) getPartial(ctx context.Context, in struct {
	Name string `json:"name"`
}) (assistantAnswer, error) {
	return d.namedWorkshopCall(ctx, "Read the partial "+in.Name, ToolGetPartial, in.Name)
}

func (d *assistantDesk) namedWorkshopCall(ctx context.Context, label, tool, name string) (assistantAnswer, error) {
	_, executor, err := d.workshop(ctx, d.assistantDefinitionKinds()[0], 0, "")
	if err != nil {
		return assistantAnswer{}, err
	}
	return workshopCall(ctx, executor, label, tool, map[string]any{"name": name})
}

func (d *assistantDesk) checkTemplate(ctx context.Context, in struct {
	Kind    string          `json:"kind"`
	ID      uint            `json:"id"`
	Field   string          `json:"field"`
	Content string          `json:"content"`
	Schema  json.RawMessage `json:"metadata_schema"`
}) (assistantAnswer, error) {
	_, executor, err := d.workshop(ctx, in.Kind, in.ID, assistantJSONText(in.Schema))
	if err != nil {
		return assistantAnswer{}, err
	}
	return workshopCall(ctx, executor, "Checked a draft of "+in.Field, ToolLint, map[string]any{"field": in.Field, "content": in.Content})
}

func (d *assistantDesk) previewTemplate(ctx context.Context, in struct {
	Kind    string          `json:"kind"`
	ID      uint            `json:"id"`
	Field   string          `json:"field"`
	Content string          `json:"content"`
	CSS     string          `json:"css"`
	Schema  json.RawMessage `json:"metadata_schema"`
	ItemID  uint            `json:"item_id"`
}) (assistantAnswer, error) {
	_, executor, err := d.workshop(ctx, in.Kind, in.ID, assistantJSONText(in.Schema))
	if err != nil {
		return assistantAnswer{}, err
	}
	arguments := map[string]any{"field": in.Field, "content": in.Content, "css": in.CSS}
	if in.ItemID != 0 {
		holds := assistantCarriers[in.Kind].holds
		if seen, err := d.reach.sees(holds, in.ItemID); err != nil {
			return assistantAnswer{}, err
		} else if !seen {
			return assistantAnswer{}, errAssistantUnavailable
		}
		arguments["entityType"], arguments["entityId"] = holds, in.ItemID
	}
	return workshopCall(ctx, executor, "Previewed a draft of "+in.Field, ToolPreview, arguments)
}

// assistantJSONText is a value that may be given as JSON or as a text with JSON in it.
func assistantJSONText(raw json.RawMessage) string {
	var text string
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var indented bytes.Buffer
	if json.Indent(&indented, raw, "", "  ") != nil {
		return string(raw)
	}
	return indented.String()
}

func (d *assistantDesk) proposeType(ctx context.Context, in struct {
	Kind        string                     `json:"kind"`
	ID          uint                       `json:"id"`
	Name        *string                    `json:"name"`
	Description *string                    `json:"description"`
	Fields      map[string]json.RawMessage `json:"fields"`
}) (assistantAnswer, error) {
	none := assistantAnswer{}
	known := assistantCarriers[in.Kind]
	p := AssistantDefinition{Kind: in.Kind, ID: in.ID, Name: in.Name, Description: in.Description, Fields: models.TemplateSnapshot{}}
	allowed := models.TemplateFields(known.carrier)
	for name, raw := range in.Fields {
		at := slices.IndexFunc(allowed, func(f models.TemplateField) bool { return f.Name == name })
		if at < 0 {
			names := make([]string, len(allowed))
			for i, f := range allowed {
				names[i] = f.Name
			}
			return none, refuseAssistant("%q is not a field. The fields are: %s.", name, strings.Join(names, ", "))
		}
		if allowed[at].Kind == models.TemplateFieldBool {
			var value bool
			if json.Unmarshal(raw, &value) != nil {
				return none, refuseAssistant("%s must be true or false.", name)
			}
			p.Fields[name] = value
			continue
		}
		p.Fields[name] = assistantJSONText(raw)
	}
	schema, _ := p.Fields["MetaSchema"].(string)
	input, _, err := d.workshop(ctx, in.Kind, in.ID, schema)
	if err != nil {
		return none, err
	}
	state := newTemplateCarrier(known.carrier)
	if in.ID != 0 {
		if state, err = d.carrier(in.Kind, in.ID); err != nil {
			return none, err
		}
	}
	name, description := carrierName(state), reflect.ValueOf(state).Elem().FieldByName("Description").String()
	if p.Name != nil {
		*p.Name = strings.TrimSpace(*p.Name)
		if err := ValidateEntityName(*p.Name, known.one); err != nil {
			return none, refuseAssistant("%v", err)
		}
	}
	if p.Name == nil && in.ID == 0 || p.Name != nil && *p.Name == "" {
		return none, refuseAssistant("It needs a name.")
	}
	if p.Name != nil && *p.Name == name {
		p.Name = nil
	}
	if p.Description != nil && *p.Description == description {
		p.Description = nil
	}
	if p.Name != nil {
		var same []uint
		if err := d.reach.ctx.db.Model(newTemplateCarrier(known.carrier)).Where("name = ?", *p.Name).Limit(1).Pluck("id", &same).Error; err != nil {
			return none, err
		}
		if len(same) > 0 {
			return none, refuseAssistant("There is a %s with this name already: id %d.", known.one, same[0])
		}
	}
	before := models.NewTemplateSnapshot(known.carrier, state)
	var wrong []string
	if err := validateCarrierFields(known.carrier, p.Fields); err != nil {
		wrong = append(wrong, err.Error())
	}
	for _, field := range allowed {
		value, set := p.Fields[field.Name]
		if !set {
			continue
		}
		if models.CanonicalTemplateField(known.carrier, field, p.Fields) == models.CanonicalTemplateField(known.carrier, field, before) {
			delete(p.Fields, field.Name)
			continue
		}
		text, _ := value.(string)
		if field.Kind != models.TemplateFieldText || strings.TrimSpace(text) == "" {
			continue
		}
		for _, issue := range ValidateTemplateRunField(ctx, input, field.Name, text) {
			if issue.Severity == shortcodes.SeverityError && len(wrong) < 20 {
				wrong = append(wrong, field.Name+": "+issue.Message)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if len(wrong) > 0 {
		return none, refuseAssistant("This cannot be saved as it is:\n%s", strings.Join(wrong, "\n"))
	}
	if in.ID != 0 && p.Name == nil && p.Description == nil && len(p.Fields) == 0 {
		return none, refuseAssistant("This would change nothing.")
	}
	answer, err := assistantCard(models.AssistantRequestDefinition, p)
	if err != nil {
		return none, err
	}
	if in.ID != 0 {
		answer.Card.Base = p.base(state)
	}
	return answer, nil
}

// base is what a type has now in the fields that p changes.
func (p *AssistantDefinition) base(carrier any) string {
	now := AssistantDefinition{Kind: p.Kind, ID: p.ID, Fields: models.TemplateSnapshot{}}
	if p.Name != nil {
		name := carrierName(carrier)
		now.Name = &name
	}
	if p.Description != nil {
		description := reflect.ValueOf(carrier).Elem().FieldByName("Description").String()
		now.Description = &description
	}
	snapshot := models.NewTemplateSnapshot(assistantCarriers[p.Kind].carrier, carrier)
	for name := range p.Fields {
		now.Fields[name] = snapshot[name]
	}
	return MarshalToolJSON(now)
}

// assistantGenerated marks a template revision as the work of a model.
const assistantGenerated = "generated"

func (ctx *MahresourcesContext) applyAssistantDefinition(p AssistantDefinition, base string) (assistantDone, error) {
	known, ok := assistantCarriers[p.Kind]
	if !ok {
		return assistantDone{}, fmt.Errorf("unknown kind of type %q", p.Kind)
	}
	if p.ID != 0 {
		name, err := ctx.patchTemplateCarrier(p, base)
		if err != nil {
			return assistantDone{}, err
		}
		return assistantDone{
			AssistantResult: AssistantResult{Item: &AssistantAccessNote{AssistantAccessItem{Kind: p.Kind, ID: p.ID}, name}},
			Outcome:         fmt.Sprintf("The person allowed this. The %s %d, %q, was changed.", known.one, p.ID, name),
		}, nil
	}
	// The editors have the fields of the types under the same names.
	fill := func(editor any) {
		v := reflect.ValueOf(editor).Elem()
		v.FieldByName("Name").SetString(orZero(p.Name))
		v.FieldByName("Description").SetString(orZero(p.Description))
		for name, value := range p.Fields {
			v.FieldByName(name).Set(reflect.ValueOf(value))
		}
		v.FieldByName("RevisionApplied").Set(reflect.ValueOf([]string{assistantGenerated}))
	}
	var id uint
	var err error
	switch known.carrier {
	case models.TemplateCarrierCategory:
		var editor query_models.CategoryCreator
		fill(&editor)
		var made *models.Category
		if made, err = ctx.CreateCategory(&editor); err == nil {
			id = made.ID
		}
	case models.TemplateCarrierResourceCategory:
		var editor query_models.ResourceCategoryCreator
		fill(&editor)
		var made *models.ResourceCategory
		if made, err = ctx.CreateResourceCategory(&editor); err == nil {
			id = made.ID
		}
	default:
		var editor query_models.NoteTypeEditor
		fill(&editor)
		var made *models.NoteType
		if made, err = ctx.CreateOrUpdateNoteType(&editor); err == nil {
			id = made.ID
		}
	}
	if err != nil {
		return assistantDone{}, err
	}
	return assistantDone{
		AssistantResult: AssistantResult{Item: &AssistantAccessNote{AssistantAccessItem{Kind: p.Kind, ID: id}, orZero(p.Name)}},
		Outcome:         fmt.Sprintf("The person allowed this. It is now the %s %d, %q.", known.one, id, orZero(p.Name)),
	}, nil
}

// patchTemplateCarrier changes some fields of a type and answers its name. Unlike the
// edit form's save, which sends every field, it reads the others under the lock that it
// writes under, so a save of somebody else in between is not undone. It is a revision
// like every save, and a changed schema is checked against the items as after every save.
func (ctx *MahresourcesContext) patchTemplateCarrier(p AssistantDefinition, base string) (string, error) {
	carrierType := assistantCarriers[p.Kind].carrier
	if err := ctx.requireTemplateCarrierEdit(carrierType, "editing a type"); err != nil {
		return "", err
	}
	if carrierType == models.TemplateCarrierCategory {
		var now models.Category
		if err := ctx.db.First(&now, p.ID).Error; err != nil {
			return "", err
		}
		data := map[string]any{"id": float64(p.ID), "name": now.Name, "description": now.Description}
		if p.Name != nil {
			data["name"] = *p.Name
		}
		if p.Description != nil {
			data["description"] = *p.Description
		}
		data, err := ctx.RunBeforePluginHooks("before_category_update", data)
		if err != nil {
			return "", err
		}
		// A plugin may put its own words in the place of those that are written.
		if name, ok := data["name"].(string); ok && p.Name != nil {
			p.Name = &name
		}
		if description, ok := data["description"].(string); ok && p.Description != nil {
			p.Description = &description
		}
	}
	carrier := newTemplateCarrier(carrierType)
	var check carrierCheckPlan
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := lockTemplateCarrier(tx, carrier, p.ID); errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("this does not exist any more")
		} else if err != nil {
			return err
		}
		if now := p.base(carrier); !sameJSON([]byte(now), []byte(base)) {
			return assistantStale{base: now}
		}
		before, after := models.NewTemplateSnapshot(carrierType, carrier), models.NewTemplateSnapshot(carrierType, carrier)
		for name, value := range p.Fields {
			after[name] = value
		}
		if err := validateCarrierFields(carrierType, p.Fields); err != nil {
			return err
		}
		models.ApplyTemplateSnapshot(carrierType, carrier, after)
		v := reflect.ValueOf(carrier).Elem()
		if p.Name != nil {
			v.FieldByName("Name").SetString(*p.Name)
		}
		if p.Description != nil {
			v.FieldByName("Description").SetString(*p.Description)
		}
		if err := saveExisting(tx, carrier); err != nil {
			return friendlyUniqueError(assistantCarriers[p.Kind].one, err)
		}
		old, _ := before["MetaSchema"].(string)
		schema, _ := after["MetaSchema"].(string)
		var err error
		if check, err = ctx.prepareCarrierSchemaCheckTx(tx, carrierType, p.ID, carrierName(carrier), old, schema, false); err != nil {
			return err
		}
		_, err = ctx.recordTemplateRevision(tx, models.RevisionKindUpdate, carrierType, p.ID, before, models.NewTemplateSnapshot(carrierType, carrier), []string{assistantGenerated})
		return err
	})
	if err != nil {
		return "", err
	}
	ctx.scheduleCarrierSchemaCheck(check)
	name := carrierName(carrier)
	ctx.Logger().Info(models.LogActionUpdate, carrierType, &p.ID, name, "Updated through the assistant", nil)
	if category, ok := carrier.(*models.Category); ok {
		ctx.RunAfterPluginHooks("after_category_update", map[string]any{"id": float64(category.ID), "name": category.Name, "description": category.Description})
	}
	ctx.ClearSearchCache()
	return name, nil
}
