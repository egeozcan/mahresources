package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/types"
	"mahresources/mrql"
)

const assistantNotListed = " It lists only what is in this chat; there may be more that was not added."

func (d *assistantDesk) readTools() []assistantTool {
	entity := func(what string) map[string]any { return assistantChoice(what, "group", "note", "resource") }
	types := assistantChoice("category is for groups, resource_category for resources, note_type for notes.", "category", "resource_category", "note_type")
	offset := assistantNumber("To go on after the first page: the nextOffset of the page before.")
	tools := []assistantTool{
		{ToolSpec{"list_entities", "List the groups, notes or resources in this chat, the last changed first.", assistantParameters([]string{"type"}, map[string]any{
			"type":     entity("What to list."),
			"text":     assistantText("Only those with this text in their name, description or note blocks."),
			"tag":      assistantText("Only those with the tag of this name."),
			"type_id":  assistantNumber("Only those of the category, resource category or note type with this id."),
			"owner_id": assistantNumber("Only those directly in the group with this id."),
			"offset":   offset,
		})}, assistantRun(d.listEntities)},
		{ToolSpec{"get_entity", "Read one group, note or resource: all its fields, tags, metadata, the blocks of a note and the relations of a group. For what is in a resource's file, use view_resource.", assistantParameters([]string{"type", "id"}, map[string]any{
			"type": entity("What it is."),
			"id":   assistantNumber("Its id."),
			"part": assistantNumber("Which part of a long one, from 1."),
		})}, assistantRun(d.getEntity)},
		{ToolSpec{"list_related", "List what is around one item: up is the group it is in, down is what is in a group, across is what it is linked to." + assistantNotListed, assistantParameters([]string{"type", "id", "direction"}, map[string]any{
			"type":      entity("What the item is."),
			"id":        assistantNumber("Its id."),
			"direction": assistantChoice("Where to look.", "up", "down", "across"),
			"kind":      entity("Only items of this kind."),
			"offset":    offset,
		})}, assistantRun(d.listRelated)},
		{ToolSpec{"view_resource", "Look at the file of a resource: a picture, a PDF or a text.", assistantParameters([]string{"id"}, map[string]any{
			"id":   assistantNumber("The id of the resource."),
			"part": assistantNumber("Which part of a long text, from 1."),
		})}, assistantRun(d.viewResource)},
		{ToolSpec{"list_types", "List the categories of groups, the categories of resources or the types of notes that the library has.", assistantParameters([]string{"kind"}, map[string]any{
			"kind": types, "offset": offset,
		})}, assistantRun(d.listTypes)},
		{ToolSpec{"get_type", "Read the definition of a category, resource category or note type: what it is for, the JSON Schema of its items' metadata, and which templates it has.", assistantParameters([]string{"kind", "id"}, map[string]any{
			"kind": types, "id": assistantNumber("Its id."),
			"templates": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Names of templates to read in full, e.g. CustomHeader, CustomHeaderCSS or SectionConfig."},
			"part":      assistantNumber("Which part of a long answer, from 1."),
		})}, assistantRun(d.getType)},
	}
	if len(d.reach.roots) > 0 {
		tools = append(tools, assistantTool{ToolSpec{"query", "Run a query in MRQL, the library's query language, over the whole tree of one group in this chat. It can search, count, sum and group, and it gives the metadata of the items it finds. " +
			"The language:\n" + strings.Join(d.queryReference(), "\n"), assistantParameters([]string{"group_id", "query"}, map[string]any{
			"group_id": assistantNumber("The id of a group in this chat. The query sees what is in its tree."),
			"query":    assistantText("The query."),
		})}, assistantRun(d.query)})
	}
	if all, allowed := assistantTagRule(d.settings); all || len(allowed) > 0 {
		tools = append(tools, assistantTool{ToolSpec{"list_tags", "List names of tags that you may suggest, by name.", assistantParameters(nil, map[string]any{
			"text": assistantText("Only names with this text in them."), "offset": offset,
		})}, assistantRun(d.listTags)})
	}
	return tools
}

func (d *assistantDesk) queryReference() []string {
	reference := append(mrqlLanguageReferenceLines(), mrqlExampleLines()...)
	if d.person.Config.DbType == constants.DbTypePosgres {
		reference = append(reference, mrqlRegexReferenceLine)
	}
	return reference
}

// assistantEntry is an item in a list.
type assistantEntry struct {
	Type   string         `json:"type"`
	ID     uint           `json:"id"`
	Name   string         `json:"name"`
	OfType *assistantType `json:"ofType,omitempty"`
	Meta   types.JSON     `json:"metadata,omitempty"`
}

type assistantType struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

func assistantEntries(rows []TemplateRelatedEntry) []assistantEntry {
	entries := make([]assistantEntry, len(rows))
	for i, row := range rows {
		entries[i] = assistantEntry{Type: row.Type, ID: row.ID, Name: row.Name}
		if row.CarrierID != 0 {
			entries[i].OfType = &assistantType{row.CarrierID, row.CarrierName}
		}
	}
	return entries
}

// assistantPageOf is a page of a list as the assistant reads it.
func assistantPageOf(entries any, count, offset int, more bool) string {
	page := map[string]any{"entries": entries}
	if more {
		page["nextOffset"] = offset + count
	}
	return MarshalToolJSON(page)
}

var assistantPlurals = map[string]string{"group": "groups", "note": "notes", "resource": "resources"}

func knownAssistantKind(kind string) error {
	if assistantPlurals[kind] == "" {
		return refuseAssistant("type must be group, note or resource.")
	}
	return nil
}

func (d *assistantDesk) listEntities(_ context.Context, in struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Tag     string `json:"tag"`
	TypeID  uint   `json:"type_id"`
	OwnerID uint   `json:"owner_id"`
	Offset  uint16 `json:"offset"`
}) (assistantAnswer, error) {
	if err := knownAssistantKind(in.Type); err != nil {
		return assistantAnswer{}, err
	}
	if in.OwnerID != 0 {
		// Which group a linked or tagged item lies in is not said either.
		if seen, err := d.reach.sees(models.AssistantAccessGroup, in.OwnerID); err != nil {
			return assistantAnswer{}, err
		} else if !seen {
			return assistantAnswer{}, errAssistantUnavailable
		}
	}
	joins := map[string]struct{ tags, column, typeColumn string }{
		"group":    {"group_tags", "group_id", "category_id"},
		"note":     {"note_tags", "note_id", "note_type_id"},
		"resource": {"resource_tags", "resource_id", "resource_category_id"},
	}[in.Type]
	mc := d.reach.ctx
	rows, more, err := mc.pageRelatedSources([]relatedSource{{kind: in.Type, order: "updated_at DESC, id DESC", where: func(db *gorm.DB) *gorm.DB {
		if text := strings.TrimSpace(in.Text); text != "" {
			name, like := containsFold("name", text)
			description, _ := containsFold("description", text)
			condition, args := name+" OR "+description, []any{like, like}
			if in.Type == "note" {
				content, _ := containsFold("content", text)
				condition += " OR id IN (SELECT note_id FROM note_blocks WHERE " + content + ")"
				args = append(args, like)
			}
			db = db.Where("("+condition+")", args...)
		}
		if tag := strings.TrimSpace(in.Tag); tag != "" {
			db = db.Where("id IN (SELECT "+joins.column+" FROM "+joins.tags+" WHERE tag_id IN (SELECT id FROM tags WHERE LOWER(name) = LOWER(?)))", tag)
		}
		if in.TypeID != 0 {
			db = db.Where(joins.typeColumn+" = ?", in.TypeID)
		}
		if in.OwnerID != 0 {
			db = db.Where("owner_id = ?", in.OwnerID)
		}
		return db
	}}}, int(in.Offset), assistantPage)
	if err != nil {
		return assistantAnswer{}, err
	}
	label := "Listed " + assistantPlurals[in.Type]
	if text := strings.TrimSpace(in.Text); text != "" {
		label = fmt.Sprintf("Looked for %s with “%s”", assistantPlurals[in.Type], clipToolText(text, 80))
	}
	return assistantAnswer{Label: label, Material: assistantPageOf(assistantEntries(rows), len(rows), int(in.Offset), more)}, nil
}

// assistantBlock is a note's block.
type assistantBlock struct {
	ID      uint            `json:"id"`
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content"`
	State   json.RawMessage `json:"state,omitempty"`
}

// assistantRelation is a typed relation of a group to another one in this chat.
type assistantRelation struct {
	Type string         `json:"type"`
	From assistantEntry `json:"from"`
	To   assistantEntry `json:"to"`
}

func (d *assistantDesk) getEntity(_ context.Context, in struct {
	Type string `json:"type"`
	ID   uint   `json:"id"`
	Part int    `json:"part"`
}) (assistantAnswer, error) {
	if err := knownAssistantKind(in.Type); err != nil {
		return assistantAnswer{}, err
	}
	out, name, err := d.entity(in.Type, in.ID)
	if err != nil {
		return assistantAnswer{}, err
	}
	return assistantAnswer{Label: fmt.Sprintf("Read the %s “%s”", in.Type, name), Material: MarshalToolJSON(out), Part: in.Part}, nil
}

// entity is everything there is to read of an item but its file.
func (d *assistantDesk) entity(kind string, id uint) (out map[string]any, name string, err error) {
	db := d.reach.ctx.db
	first := func(into any, preload ...string) error {
		q := db.Where("id = ?", id)
		for _, p := range preload {
			q = q.Preload(p)
		}
		found := q.Limit(1).Find(into)
		if found.Error == nil && found.RowsAffected == 0 {
			return errAssistantUnavailable
		}
		return found.Error
	}
	out = map[string]any{"type": kind, "id": id}
	put := func(key string, value any) {
		switch v := value.(type) {
		case string:
			if v == "" {
				return
			}
		case *time.Time:
			if v == nil {
				return
			}
		case []byte:
			if len(v) == 0 || string(v) == "null" || string(v) == "{}" {
				return
			}
			if !json.Valid(v) {
				value = string(v)
			} else {
				value = json.RawMessage(v)
			}
		}
		out[key] = value
	}
	var tags []*models.Tag
	var owner *uint
	var created, updated time.Time
	switch kind {
	case "group":
		var g models.Group
		if err := first(&g, "Tags", "Category"); err != nil {
			return nil, "", err
		}
		name, owner, tags, created, updated = g.Name, g.OwnerId, g.Tags, g.CreatedAt, g.UpdatedAt
		put("description", g.Description)
		put("metadata", []byte(g.Meta))
		if g.URL != nil {
			put("url", g.URL.String())
		}
		if g.Category != nil {
			put("category", assistantType{g.Category.ID, g.Category.Name})
		}
		relations, err := d.relations(id)
		if err != nil {
			return nil, "", err
		}
		if len(relations) > 0 {
			put("relations", relations)
		}
	case "note":
		var n models.Note
		if err := first(&n, "Tags", "NoteType"); err != nil {
			return nil, "", err
		}
		name, owner, tags, created, updated = n.Name, n.OwnerId, n.Tags, n.CreatedAt, n.UpdatedAt
		put("description", n.Description)
		put("metadata", []byte(n.Meta))
		put("startDate", n.StartDate)
		put("endDate", n.EndDate)
		if n.NoteType != nil {
			put("noteType", assistantType{n.NoteType.ID, n.NoteType.Name})
		}
		var blocks []models.NoteBlock
		if err := db.Where("note_id = ?", id).Order("position ASC").Find(&blocks).Error; err != nil {
			return nil, "", err
		}
		list := make([]assistantBlock, len(blocks))
		for i, b := range blocks {
			list[i] = assistantBlock{ID: b.ID, Type: b.Type, Content: json.RawMessage(b.Content)}
			if s := string(b.State); s != "" && s != "{}" && s != "null" {
				list[i].State = json.RawMessage(b.State)
			}
		}
		if len(list) > 0 {
			put("blocks", list)
		}
	case "resource":
		var r models.Resource
		if err := first(&r, "Tags", "ResourceCategory"); err != nil {
			return nil, "", err
		}
		name, owner, tags, created, updated = r.Name, r.OwnerId, r.Tags, r.CreatedAt, r.UpdatedAt
		put("description", r.Description)
		put("metadata", []byte(r.Meta))
		put("originalName", r.OriginalName)
		put("contentType", r.ContentType)
		put("bytes", r.FileSize)
		if r.Width > 0 && r.Height > 0 {
			put("size", fmt.Sprintf("%d × %d pixels", r.Width, r.Height))
		}
		if r.ResourceCategory != nil {
			put("resourceCategory", assistantType{r.ResourceCategory.ID, r.ResourceCategory.Name})
		}
	}
	put("name", name)
	put("created", created.Format(time.RFC3339))
	put("updated", updated.Format(time.RFC3339))
	names := make([]string, len(tags))
	for i, tag := range tags {
		names[i] = tag.Name
	}
	if len(names) > 0 {
		put("tags", names)
	}
	if owner != nil {
		// Named only when it is in this chat.
		groups, err := d.groups([]uint{*owner})
		if err != nil {
			return nil, "", err
		}
		if g, ok := groups[*owner]; ok {
			put("inGroup", g)
		}
	}
	return out, name, nil
}

// groups answers those of ids that are in this chat.
func (d *assistantDesk) groups(ids []uint) (map[uint]assistantEntry, error) {
	var rows []models.Group
	if err := d.reach.ctx.db.Select("id", "name").Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	found := make(map[uint]assistantEntry, len(rows))
	for _, g := range rows {
		found[g.ID] = assistantEntry{Type: "group", ID: g.ID, Name: g.Name}
	}
	return found, nil
}

// relations are a group's typed relations to groups in this chat.
func (d *assistantDesk) relations(id uint) ([]assistantRelation, error) {
	var rows []models.GroupRelation
	if err := d.reach.ctx.db.Preload("RelationType").Where("from_group_id = ? OR to_group_id = ?", id, id).
		Order("id").Limit(200).Find(&rows).Error; err != nil {
		return nil, err
	}
	var ids []uint
	for _, row := range rows {
		if row.FromGroupId != nil && row.ToGroupId != nil {
			ids = append(ids, *row.FromGroupId, *row.ToGroupId)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	groups, err := d.groups(ids)
	if err != nil {
		return nil, err
	}
	var out []assistantRelation
	for _, row := range rows {
		if row.FromGroupId == nil || row.ToGroupId == nil || row.RelationType == nil {
			continue
		}
		from, fromHere := groups[*row.FromGroupId]
		to, toHere := groups[*row.ToGroupId]
		if fromHere && toHere {
			out = append(out, assistantRelation{Type: row.RelationType.Name, From: from, To: to})
		}
	}
	return out, nil
}

func (d *assistantDesk) listRelated(_ context.Context, in struct {
	Type      string `json:"type"`
	ID        uint   `json:"id"`
	Direction string `json:"direction"`
	Kind      string `json:"kind"`
	Offset    uint16 `json:"offset"`
}) (assistantAnswer, error) {
	if err := knownAssistantKind(in.Type); err != nil {
		return assistantAnswer{}, err
	}
	if in.Kind != "" {
		if err := knownAssistantKind(in.Kind); err != nil {
			return assistantAnswer{}, err
		}
	}
	if !toolDirectionSet[in.Direction] {
		return assistantAnswer{}, refuseAssistant("direction must be up, down or across.")
	}
	rows, more, err := d.reach.ctx.ListTemplateRunRelated(in.Type, in.ID, in.Direction, in.Kind, int(in.Offset), assistantPage)
	if errors.Is(err, ErrTemplateRunEntityUnavailable) {
		return assistantAnswer{}, errAssistantUnavailable
	}
	if err != nil {
		return assistantAnswer{}, err
	}
	return assistantAnswer{
		Label:    fmt.Sprintf("Looked at what is around %s %d", in.Type, in.ID),
		Material: assistantPageOf(assistantEntries(rows), len(rows), int(in.Offset), more),
	}, nil
}

func (d *assistantDesk) viewResource(ctx context.Context, in struct {
	ID   uint `json:"id"`
	Part int  `json:"part"`
}) (assistantAnswer, error) {
	if visible, err := d.reach.sees("resource", in.ID); err != nil {
		return assistantAnswer{}, err
	} else if !visible {
		return assistantAnswer{}, errAssistantUnavailable
	}
	file, err := d.reach.ctx.prepareResourceFile(ctx, in.ID)
	if err != nil {
		return assistantAnswer{}, err
	}
	switch {
	case file.Kind == PluginAgentText:
		return assistantAnswer{Label: fmt.Sprintf("Read the file “%s”", file.Name), Material: file.Text, Part: in.Part}, nil
	case file.Kind == PluginAgentImage && !d.destination.Images, file.Kind == PluginAgentPDF && !d.destination.PDF:
		return assistantAnswer{}, refuseAssistant("This is one of the %s, which you cannot read with the settings of this library. Tell the person.", pluginAgentKindNames[file.Kind][1])
	}
	kept, err := d.person.keepAssistantFile(d.person.db, file, nil, models.AssistantFile{ChatID: d.transcript.Chat.ID})
	if err != nil {
		return assistantAnswer{}, err
	}
	return assistantAnswer{Label: fmt.Sprintf("Looked at “%s”", file.Name), Text: "The file follows.", Files: []uint{kept.ID}}, nil
}

// query runs MRQL over the tree of one group. MRQL reads around the ORM, so it does not
// go through the reach but runs as a guest confined to the group (see note apps'
// queryContext). That is only safe for a group whose whole tree was added: a group that
// came by its tag or through a link shows itself and not what is in it.
func (d *assistantDesk) query(ctx context.Context, in struct {
	GroupID uint   `json:"group_id"`
	Query   string `json:"query"`
}) (assistantAnswer, error) {
	if !d.reach.holdsTree(in.GroupID) {
		return assistantAnswer{}, refuseAssistant("The tree of group %d is not in this chat.", in.GroupID)
	}
	scope := in.GroupID
	mc := d.person.WithMRQLPrincipal(ctx, &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &scope, UserID: d.person.actingUserID()})
	parsed, err := mrql.Parse(strings.TrimSpace(in.Query))
	if err == nil {
		err = mrql.BindParams(parsed, nil)
	}
	if err == nil {
		err = mrql.Validate(parsed)
	}
	if err != nil {
		return assistantAnswer{}, refuseAssistant("The query is not valid: %v", err)
	}
	answer := assistantAnswer{Label: "Ran the query " + clipToolText(strings.TrimSpace(in.Query), 200)}
	failed := func(err error) (assistantAnswer, error) {
		if ctx.Err() != nil {
			return assistantAnswer{}, err
		}
		return assistantAnswer{}, refuseAssistant("The query failed: %v", err)
	}
	if parsed.GroupBy == nil {
		result, err := mc.ExecuteMRQLParsed(ctx, parsed, 0, 0)
		if err != nil {
			return failed(err)
		}
		answer.Material = assistantQueryResult(func(meta bool) map[string]any {
			return map[string]any{
				"entries": assistantQueryEntries(result.Resources, result.Notes, result.Groups, meta), "limit": result.AppliedLimit, "warnings": result.Warnings,
			}
		})
		return answer, nil
	}
	parsed.EntityType = mrql.ExtractEntityType(parsed)
	if parsed.EntityType == mrql.EntityUnspecified {
		return assistantAnswer{}, refuseAssistant("GROUP BY needs a type: begin with type = resource, type = note or type = group.")
	}
	result, err := mc.ExecuteMRQLGrouped(ctx, parsed)
	if err != nil {
		return failed(err)
	}
	answer.Material = assistantQueryResult(func(meta bool) map[string]any {
		out := map[string]any{"limit": result.AppliedLimit, "truncated": result.Truncated, "warnings": result.Warnings}
		if result.Mode != "bucketed" {
			out["columns"], out["rows"] = result.Columns, result.Rows
			return out
		}
		buckets := make([]map[string]any, len(result.Groups))
		for i, bucket := range result.Groups {
			items := []assistantEntry{}
			switch rows := bucket.Items.(type) {
			case []models.Resource:
				items = assistantQueryEntries(rows, nil, nil, meta)
			case []models.Note:
				items = assistantQueryEntries(nil, rows, nil, meta)
			case []models.Group:
				items = assistantQueryEntries(nil, nil, rows, meta)
			}
			buckets[i] = map[string]any{"key": bucket.Key, "entries": items}
		}
		out["buckets"] = buckets
		return out
	})
	return answer, nil
}

// assistantQueryResult leaves the metadata out where it would push items out.
func assistantQueryResult(out func(meta bool) map[string]any) string {
	whole := MarshalToolJSON(out(true))
	if len(whole) <= assistantResultBytes {
		return whole
	}
	names := out(false)
	names["note"] = "There was no room for the metadata of this many items. Use LIMIT to get fewer, with theirs."
	return MarshalToolJSON(names)
}

func assistantQueryEntries(resources []models.Resource, notes []models.Note, groups []models.Group, meta bool) []assistantEntry {
	entries := []assistantEntry{}
	add := func(kind string, id uint, name string, data types.JSON) {
		if !meta || string(data) == "{}" {
			data = nil
		}
		entries = append(entries, assistantEntry{Type: kind, ID: id, Name: name, Meta: data})
	}
	for _, r := range resources {
		add("resource", r.ID, r.Name, r.Meta)
	}
	for _, n := range notes {
		add("note", n.ID, n.Name, n.Meta)
	}
	for _, g := range groups {
		add("group", g.ID, g.Name, g.Meta)
	}
	return entries
}

func (d *assistantDesk) listTypes(_ context.Context, in struct {
	Kind   string `json:"kind"`
	Offset uint16 `json:"offset"`
}) (assistantAnswer, error) {
	kind, known := assistantCarriers[in.Kind]
	if !known {
		return assistantAnswer{}, refuseAssistant("kind must be category, resource_category or note_type.")
	}
	// Types are no secret of a group: everyone who may use the library sees them.
	var rows []struct {
		ID                      uint
		Name, Description, Meta string
	}
	err := d.reach.ctx.db.Model(newTemplateCarrier(kind.carrier)).Select("id, name, description, meta_schema AS meta").
		Order("name, id").Offset(int(in.Offset)).Limit(assistantPage + 1).Scan(&rows).Error
	if err != nil {
		return assistantAnswer{}, err
	}
	more := len(rows) > assistantPage
	rows = rows[:min(len(rows), assistantPage)]
	type entry struct {
		ID             uint   `json:"id"`
		Name           string `json:"name"`
		Description    string `json:"description,omitempty"`
		MetadataSchema bool   `json:"hasMetadataSchema"`
	}
	entries := make([]entry, len(rows))
	for i, row := range rows {
		entries[i] = entry{row.ID, row.Name, clipToolText(row.Description, 300), strings.TrimSpace(row.Meta) != ""}
	}
	return assistantAnswer{Label: "Listed the " + kind.many, Material: assistantPageOf(entries, len(entries), int(in.Offset), more)}, nil
}

func (d *assistantDesk) getType(_ context.Context, in struct {
	Kind      string   `json:"kind"`
	ID        uint     `json:"id"`
	Templates []string `json:"templates"`
	Part      int      `json:"part"`
}) (assistantAnswer, error) {
	kind := assistantCarriers[in.Kind]
	carrier, err := d.carrier(in.Kind, in.ID)
	if err != nil {
		return assistantAnswer{}, err
	}
	value := reflect.ValueOf(carrier).Elem()
	name := value.FieldByName("Name").String()
	out := map[string]any{"kind": in.Kind, "id": in.ID, "name": name}
	if description := value.FieldByName("Description").String(); description != "" {
		out["description"] = description
	}
	snapshot := models.NewTemplateSnapshot(kind.carrier, carrier)
	if schema, _ := snapshot["MetaSchema"].(string); json.Valid([]byte(schema)) {
		out["metadataSchema"] = json.RawMessage(schema)
	} else if schema != "" {
		out["metadataSchema"] = schema
	}
	filled := []string{}
	for _, field := range models.TemplateFields(kind.carrier) {
		if text, _ := snapshot[field.Name].(string); field.Kind == models.TemplateFieldText && strings.TrimSpace(text) != "" {
			filled = append(filled, field.Name)
		}
	}
	out["filledTemplates"] = filled
	templates := map[string]any{}
	for _, wanted := range in.Templates {
		content, known := snapshot[wanted]
		if !known {
			return assistantAnswer{}, refuseAssistant("A %s has no template %q.", kind.one, wanted)
		}
		templates[wanted] = content
	}
	if len(templates) > 0 {
		out["templates"] = templates
	}
	return assistantAnswer{Label: fmt.Sprintf("Read the %s “%s”", kind.one, name), Material: MarshalToolJSON(out), Part: in.Part}, nil
}

func (d *assistantDesk) listTags(_ context.Context, in struct {
	Text   string `json:"text"`
	Offset uint16 `json:"offset"`
}) (assistantAnswer, error) {
	all, allowed := assistantTagRule(d.settings)
	q := d.reach.ctx.db.Model(&models.Tag{})
	if !all {
		q = q.Where("id IN ?", allowed)
	}
	if text := strings.TrimSpace(in.Text); text != "" {
		condition, like := containsFold("name", text)
		q = q.Where(condition, like)
	}
	names := []string{}
	if err := q.Order("name, id").Offset(int(in.Offset)).Limit(assistantPage+1).Pluck("name", &names).Error; err != nil {
		return assistantAnswer{}, err
	}
	more := len(names) > assistantPage
	names = names[:min(len(names), assistantPage)]
	return assistantAnswer{Label: "Listed tags", Material: assistantPageOf(names, len(names), int(in.Offset), more)}, nil
}
