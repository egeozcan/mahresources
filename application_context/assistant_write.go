package application_context

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// What the person allowed, carried out. ctx is bound to them, so their role and their
// groups decide as on every other page.

// assistantTagIDs answers the tags of these names and makes those that do not exist.
func (ctx *MahresourcesContext) assistantTagIDs(names []string) ([]uint, error) {
	ids := make([]uint, 0, len(names))
	for _, name := range names {
		known, err := ctx.assistantKnownTag(name)
		if err != nil {
			return nil, err
		}
		if known == nil {
			if known, err = ctx.CreateTag(&query_models.TagCreator{Name: name}); err != nil {
				return nil, fmt.Errorf("the tag %q could not be made: %w", name, err)
			}
		}
		ids = append(ids, known.ID)
	}
	return ids, nil
}

// assistantKnownTag is the tag with this name, whatever its case, or nil.
func (ctx *MahresourcesContext) assistantKnownTag(name string) (*models.Tag, error) {
	var tags []models.Tag
	err := ctx.db.Where("name = ? OR LOWER(name) = LOWER(?)", name, name).Order("id").Find(&tags).Error
	if err != nil || len(tags) == 0 {
		return nil, err
	}
	if i := slices.IndexFunc(tags, func(t models.Tag) bool { return t.Name == name }); i > 0 {
		return &tags[i], nil
	}
	return &tags[0], nil
}

// linked answers the ids of one kind among links.
func linked(links []AssistantItem, kind string) []uint {
	var ids []uint
	for _, link := range links {
		if link.Type == kind {
			ids = append(ids, link.ID)
		}
	}
	return ids
}

func orZero[T any](p *T) (value T) {
	if p != nil {
		value = *p
	}
	return value
}

func (ctx *MahresourcesContext) applyAssistantCreate(chatID uint, p AssistantProposal) (assistantDone, error) {
	var done assistantDone
	if p.OwnerID == 0 && ctx.isScopedPrincipal() {
		return done, errors.New("choose the group it goes in")
	}
	if p.OwnerID != 0 {
		if err := checkOwnerGroupExists(ctx.db, p.OwnerID); err != nil {
			return done, err
		}
	}
	tags, err := ctx.assistantTagIDs(p.Tags)
	if err != nil {
		return done, err
	}
	groups, notes, resources := linked(p.Links, models.AssistantAccessGroup), linked(p.Links, models.AssistantAccessNote), linked(p.Links, models.AssistantAccessResource)
	meta := p.metadata(&assistantState{Metadata: map[string]json.RawMessage{}})
	item := AssistantAccessNote{AssistantAccessItem: AssistantAccessItem{Kind: p.Type}}
	told := ""
	switch p.Type {
	case models.AssistantAccessGroup:
		group, err := ctx.CreateGroup(&query_models.GroupCreator{
			Name: orZero(p.Name), Description: orZero(p.Description), URL: orZero(p.URL), CategoryId: orZero(p.TypeID),
			OwnerId: p.OwnerID, Meta: meta, Tags: tags, Groups: groups,
		})
		if err != nil {
			return done, err
		}
		item.ID, item.Name = group.ID, group.GetName()
		// The group is there now. To fail here would have it made a second time.
		if err := eachAssistantGroupLink(group.ID, p.Links, (&pluginDBAdapter{ctx: ctx}).AddGroupsToEntity); err != nil {
			done.Notice = "It was made, but " + err.Error() + "."
			told = " But " + err.Error() + "."
		}
	case models.AssistantAccessResource:
		resource, _, err := ctx.saveAssistantFile(chatID, p.Files[0], query_models.ResourceQueryBase{
			Name: orZero(p.Name), Description: orZero(p.Description), ResourceCategoryId: orZero(p.TypeID),
			OwnerId: p.OwnerID, Meta: meta, Tags: tags, Groups: groups, Notes: notes,
		})
		if err != nil {
			return done, err
		}
		item.ID, item.Name = resource.ID, resource.GetName()
	case models.AssistantAccessNote:
		for _, id := range p.Files {
			resource, made, err := ctx.saveAssistantFile(chatID, id, query_models.ResourceQueryBase{OwnerId: p.OwnerID})
			if err != nil {
				return done, err
			}
			resources = append(resources, resource.ID)
			told += fmt.Sprintf(" The file %d is now the resource %d.", id, resource.ID)
			if made {
				done.Access = append(done.Access, AssistantAccessNote{AssistantAccessItem{Kind: models.AssistantAccessResource, ID: resource.ID}, resource.GetName()})
			}
		}
		note, err := ctx.writeAssistantNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{
			Name: orZero(p.Name), Description: orZero(p.Description), StartDate: orZero(p.StartDate), EndDate: orZero(p.EndDate), NoteTypeId: orZero(p.TypeID),
			OwnerId: p.OwnerID, Meta: meta, Tags: tags, Groups: groups, Resources: resources,
		}}, p, nil)
		if err != nil {
			return done, err
		}
		item.ID, item.Name = note.ID, note.GetName()
	}
	done.Access = append(done.Access, item)
	done.Item = &item
	done.Outcome = fmt.Sprintf("The person allowed this. It is now the %s %d, %q, and belongs to this chat.%s", item.Kind, item.ID, item.Name, told)
	return done, nil
}

// eachAssistantGroupLink links notes and resources to a group, or unlinks them. A group's
// own form knows only its links to other groups; these are made from the other side.
func eachAssistantGroupLink(group uint, links []AssistantItem, change func(kind string, id uint, groups []uint) error) error {
	for _, link := range links {
		if link.Type == models.AssistantAccessGroup {
			continue
		}
		if err := change(link.Type, link.ID, []uint{group}); err != nil {
			return fmt.Errorf("the link with the %s %d could not be changed: %w", link.Type, link.ID, err)
		}
	}
	return nil
}

// saveAssistantFile makes a resource of a file of the chat. A file the library has
// already is not stored twice: made is false then.
func (ctx *MahresourcesContext) saveAssistantFile(chatID, fileID uint, fields query_models.ResourceQueryBase) (resource *models.Resource, made bool, err error) {
	file, err := ctx.AssistantFile(fileID)
	if err != nil {
		return nil, false, err
	}
	if file.ChatID != chatID || file.Original == "" {
		return nil, false, ErrAssistantFileGone
	}
	data, err := ctx.ReadAssistantFile(file.Original)
	if err != nil {
		return nil, false, err
	}
	if fields.Name == "" {
		fields.Name = file.Name
	}
	resource, err = ctx.AddResource(io.NopCloser(bytes.NewReader(data)), file.Name, &query_models.ResourceCreator{ResourceQueryBase: fields})
	var exists *ResourceExistsError
	if errors.As(err, &exists) {
		resource, err = ctx.GetResourceByID(exists.ResourceID)
		return resource, false, err
	}
	return resource, err == nil, err
}

func (ctx *MahresourcesContext) applyAssistantEdit(p AssistantProposal, base string) (assistantDone, error) {
	var done assistantDone
	state, err := readAssistantState(ctx.db, p.Type, p.ID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return done, errors.New("this does not exist any more, or you cannot see it")
	}
	if err != nil {
		return done, err
	}
	if err := p.stillFits(state, base); err != nil {
		return done, err
	}
	add, err := ctx.assistantTagIDs(p.Tags)
	if err != nil {
		return done, err
	}
	item := AssistantAccessNote{AssistantAccessItem: AssistantAccessItem{Kind: p.Type, ID: p.ID}}
	adapter := &pluginDBAdapter{ctx: ctx}
	options := map[string]any{}
	set := func(key string, value *string) {
		if value != nil {
			options[key] = *value
		}
	}
	set("name", p.Name)
	set("description", p.Description)
	if len(p.Metadata)+len(p.MetadataRemove) > 0 {
		options["meta"] = p.metadata(state)
	}
	ids := func(key string, now []uint, kind string) {
		plus, minus := linked(p.Links, kind), linked(p.LinksRemove, kind)
		if len(plus)+len(minus) > 0 {
			options[key] = assistantLuaIDs(assistantIDs(now, plus, minus))
		}
	}
	tags := func(now []*models.Tag) []uint {
		kept := slices.DeleteFunc(slices.Clone(now), func(t *models.Tag) bool { return assistantHasTag(p.TagsRemove, t.Name) })
		return assistantIDs(extractTagIDs(kept), add, nil)
	}
	switch p.Type {
	case models.AssistantAccessGroup:
		group, err := ctx.GetGroup(p.ID)
		if err != nil {
			return done, err
		}
		set("url", p.URL)
		if p.TypeID != nil {
			options["category_id"] = float64(*p.TypeID)
		}
		options["tags"] = assistantLuaIDs(tags(group.Tags))
		ids("groups", extractGroupIDs(group.RelatedGroups), models.AssistantAccessGroup)
		if _, err := adapter.PatchGroup(p.ID, options); err != nil {
			return done, err
		}
		if err := errors.Join(eachAssistantGroupLink(p.ID, p.Links, adapter.AddGroupsToEntity),
			eachAssistantGroupLink(p.ID, p.LinksRemove, adapter.RemoveGroupsFromEntity)); err != nil {
			return done, err
		}
	case models.AssistantAccessResource:
		resource, err := ctx.GetResource(p.ID)
		if err != nil {
			return done, err
		}
		if p.TypeID != nil {
			options["resource_category_id"] = float64(*p.TypeID)
		}
		options["tags"] = assistantLuaIDs(tags(resource.Tags))
		ids("groups", extractGroupIDs(resource.Groups), models.AssistantAccessGroup)
		ids("notes", extractNoteIDs(resource.Notes), models.AssistantAccessNote)
		if _, err := adapter.PatchResource(p.ID, options); err != nil {
			return done, err
		}
	case models.AssistantAccessNote:
		note, err := ctx.GetNote(p.ID)
		if err != nil {
			return done, err
		}
		typeID := uintPtrVal(note.NoteTypeId)
		if p.TypeID != nil {
			typeID = *p.TypeID
		}
		pick := func(changed *string, now string) string {
			if changed != nil {
				return *changed
			}
			return now
		}
		if _, err := ctx.writeAssistantNote(&query_models.NoteEditor{ID: p.ID, NoteCreator: query_models.NoteCreator{
			Name: pick(p.Name, state.Name), Description: pick(p.Description, state.Description), Meta: p.metadata(state),
			StartDate: pick(p.StartDate, state.StartDate), EndDate: pick(p.EndDate, state.EndDate), OwnerId: uintPtrVal(note.OwnerId), NoteTypeId: typeID,
			Tags:      tags(note.Tags),
			Groups:    assistantIDs(extractGroupIDs(note.Groups), linked(p.Links, models.AssistantAccessGroup), linked(p.LinksRemove, models.AssistantAccessGroup)),
			Resources: assistantIDs(extractResourceIDs(note.Resources), linked(p.Links, models.AssistantAccessResource), linked(p.LinksRemove, models.AssistantAccessResource)),
		}}, p, &base); err != nil {
			return done, err
		}
	}
	item.Name = state.Name
	if p.Name != nil {
		item.Name = *p.Name
	}
	done.Item = &item
	done.Outcome = fmt.Sprintf("The person allowed this. The %s %d was changed.", p.Type, p.ID)
	return done, nil
}

// stillFits reports whether the fields p changes are as they were when it was made.
func (p *AssistantProposal) stillFits(state *assistantState, base string) error {
	now, err := p.base(state)
	if err != nil {
		return err
	}
	if !sameJSON([]byte(now), []byte(base)) {
		return assistantStale{base: now}
	}
	return nil
}

// assistantIDs is now with plus and without minus, each id once.
func assistantIDs(now, plus, minus []uint) []uint {
	ids := []uint{}
	for _, id := range slices.Concat(now, plus) {
		if !slices.Contains(minus, id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// assistantLuaIDs is a list of ids as the plugin adapter's patches take it.
func assistantLuaIDs(ids []uint) []any {
	list := make([]any, len(ids))
	for i, id := range ids {
		list[i] = float64(id)
	}
	return list
}

// writeAssistantNote makes or changes a note and its blocks as one step: either all of it
// is stored or nothing. As in CreateNoteApp, the plugins' before-hook runs ahead of the
// transaction and their after-hooks when it has committed. base is given for a change: it
// is checked again where nobody can come in between.
func (ctx *MahresourcesContext) writeAssistantNote(editor *query_models.NoteEditor, p AssistantProposal, base *string) (*models.Note, error) {
	prepared, err := ctx.prepareNoteWrite(editor)
	if err != nil {
		return nil, err
	}
	var note *models.Note
	afterHooks := &deferredPluginHooks{}
	err = ctx.WithTransaction(func(tx *MahresourcesContext) error {
		if base == nil {
			// writeNote takes it too; here it comes before any row's lock.
			if err := tx.lockGroupTreeSharedBounded(tx.db); err != nil {
				return err
			}
		}
		tx.deferredHooks = afterHooks
		if base != nil {
			state, err := readAssistantState(tx.db, p.Type, p.ID)
			if err != nil {
				return err
			}
			if err := p.stillFits(state, *base); err != nil {
				return err
			}
		}
		var err error
		if note, err = tx.writeNote(editor, prepared); err != nil {
			return err
		}
		for _, change := range p.BlocksChange {
			if _, err := tx.UpdateBlockContent(change.ID, change.Content); err != nil {
				return err
			}
		}
		for _, id := range p.BlocksRemove {
			if err := tx.DeleteBlock(id); err != nil {
				return err
			}
		}
		return tx.addAssistantBlocks(note.ID, p.Blocks)
	})
	if err != nil {
		return nil, err
	}
	ctx.ClearSearchCache()
	afterHooks.drain(ctx)
	return note, nil
}

// addAssistantBlocks adds blocks at the end of a note. A note without a text block keeps
// its description in front of them, as the first one: the note's page shows the blocks
// instead of the description, and the first text block becomes the description.
func (ctx *MahresourcesContext) addAssistantBlocks(noteID uint, blocks []AssistantDraftBlock) error {
	if len(blocks) == 0 {
		return nil
	}
	var texts int64
	if err := ctx.db.Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", noteID, "text").Count(&texts).Error; err != nil {
		return err
	}
	var descriptions []string
	if err := ctx.db.Model(&models.Note{}).Where("id = ?", noteID).Pluck("description", &descriptions).Error; err != nil {
		return err
	}
	if texts == 0 && len(descriptions) == 1 && strings.TrimSpace(descriptions[0]) != "" {
		// CreateBlock fills an empty first text block with the description.
		blocks = slices.Insert(slices.Clone(blocks), 0, AssistantDraftBlock{Type: "text"})
	}
	for _, block := range blocks {
		if _, err := ctx.CreateBlock(&query_models.NoteBlockEditor{NoteID: noteID, Type: block.Type, Content: block.Content}); err != nil {
			return err
		}
	}
	return nil
}
