package application_context

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"reflect"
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
	groups, notes, resources := linked(p.Links, models.AssistantAccessGroup), linked(p.Links, models.AssistantAccessNote), linked(p.Links, models.AssistantAccessResource)
	meta := p.metadata(&assistantState{Metadata: map[string]json.RawMessage{}})
	item := AssistantAccessNote{AssistantAccessItem: AssistantAccessItem{Kind: p.Type}}
	told := ""
	switch p.Type {
	case models.AssistantAccessGroup:
		tags, err := ctx.assistantTagIDs(p.Tags)
		if err != nil {
			return done, err
		}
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
		resource, made, err := ctx.saveAssistantFile(chatID, p.Files[0], func() (query_models.ResourceQueryBase, error) {
			tags, err := ctx.assistantTagIDs(p.Tags)
			return query_models.ResourceQueryBase{
				Name: orZero(p.Name), Description: orZero(p.Description), ResourceCategoryId: orZero(p.TypeID),
				OwnerId: p.OwnerID, Meta: meta, Tags: tags, Groups: groups, Notes: notes,
			}, err
		})
		if err != nil {
			return done, err
		}
		item.ID, item.Name = resource.ID, resource.GetName()
		if !made {
			if done.Notice, told, err = ctx.assistantFileIsThere(chatID, p.Files[0], resource); err != nil {
				return done, err
			}
			done.Item = &item
			done.Notice += " It was not saved again, and nothing was changed."
			done.Outcome = "The person allowed this. " + told + " It was not saved again, and nothing was changed."
			return done, nil
		}
	case models.AssistantAccessNote:
		editor := &query_models.NoteEditor{NoteCreator: query_models.NoteCreator{
			Name: orZero(p.Name), Description: orZero(p.Description), StartDate: orZero(p.StartDate), EndDate: orZero(p.EndDate), NoteTypeId: orZero(p.TypeID),
			OwnerId: p.OwnerID, Meta: meta, Groups: groups, Resources: resources,
		}}
		var saved []uint
		note, err := ctx.writeAssistantNote(editor, p, func() (err error) {
			if editor.Tags, err = ctx.assistantTagIDs(p.Tags); err != nil {
				return err
			}
			for _, id := range p.Files {
				resource, made, err := ctx.saveAssistantFile(chatID, id, func() (query_models.ResourceQueryBase, error) {
					return query_models.ResourceQueryBase{OwnerId: p.OwnerID}, nil
				})
				if err != nil {
					return err
				}
				editor.Resources = append(editor.Resources, resource.ID)
				switch {
				case made:
					saved = append(saved, resource.ID)
					done.Access = append(done.Access, AssistantAccessNote{AssistantAccessItem{Kind: models.AssistantAccessResource, ID: resource.ID}, resource.GetName()})
					fallthrough
				case slices.Contains(saved, resource.ID):
					told += fmt.Sprintf(" The file %d is now the resource %d.", id, resource.ID)
				default:
					said, tell, err := ctx.assistantFileIsThere(chatID, id, resource)
					if err != nil {
						return err
					}
					done.Notice = strings.TrimSpace(done.Notice + " " + said + " The note is linked to that.")
					told += " " + tell + " The note is linked to it."
				}
			}
			return nil
		}, nil)
		if err != nil {
			// Without the note nobody asked for its files.
			for _, id := range saved {
				if err := ctx.DeleteResource(id); err != nil {
					log.Printf("assistant: chat %d: resource %d of a note that was not made stays: %v", chatID, id, err)
				}
			}
			return assistantDone{}, err
		}
		item.ID, item.Name = note.ID, note.GetName()
	}
	done.Access = append(done.Access, item)
	done.Item = &item
	done.Outcome = fmt.Sprintf("The person allowed this. It is now the %s %d, %q.%s", item.Kind, item.ID, item.Name, told)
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

// saveAssistantFile makes a resource of a file of the chat. If the library has the file
// already, made is false and resource is the one it has, as it was.
func (ctx *MahresourcesContext) saveAssistantFile(chatID, fileID uint, fields func() (query_models.ResourceQueryBase, error)) (resource *models.Resource, made bool, err error) {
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
	// AddResource looks for it too, but links the one that is there to the new owner.
	sum := sha1.Sum(data)
	var there []models.Resource
	if err := ctx.db.Where("hash = ?", hex.EncodeToString(sum[:])).Order("id").Limit(1).Find(&there).Error; err != nil {
		return nil, false, err
	}
	if len(there) > 0 {
		return &there[0], false, nil
	}
	query, err := fields()
	if err != nil {
		return nil, false, err
	}
	if query.Name == "" {
		query.Name = file.Name
	}
	resource, err = ctx.AddResource(io.NopCloser(bytes.NewReader(data)), file.Name, &query_models.ResourceCreator{ResourceQueryBase: query})
	var exists *ResourceExistsError
	if errors.As(err, &exists) {
		resource, err = ctx.GetResourceByID(exists.ResourceID)
		return resource, false, err
	}
	// Somebody who was faster by a moment has another owner.
	return resource, err == nil && orZero(resource.OwnerId) == query.OwnerId, err
}

// assistantFileIsThere says that the library has a file of the chat already: said to the
// person, and told to the assistant, which hears what it is there only if it can read it.
func (ctx *MahresourcesContext) assistantFileIsThere(chatID, fileID uint, resource *models.Resource) (said, told string, err error) {
	outside, err := ctx.notInAssistantReach(ctx.callerContext(), chatID, []AssistantAccessNote{{AssistantAccessItem{Kind: models.AssistantAccessResource, ID: resource.ID}, resource.GetName()}})
	said = fmt.Sprintf("The library has this file already, as “%s”.", resource.GetName())
	if told = fmt.Sprintf("The library has the file %d already, as a resource that is not in this chat.", fileID); len(outside) == 0 {
		told = fmt.Sprintf("The file %d is in the library already, as the resource %d, %q.", fileID, resource.ID, resource.GetName())
	}
	return said, told, err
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
	item, told := AssistantAccessNote{AssistantAccessItem: AssistantAccessItem{Kind: p.Type, ID: p.ID}}, ""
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
	// Tags that the card leaves alone are not written either: somebody else may have put
	// one on since they were read.
	setTags := func(now []*models.Tag) {
		if len(p.Tags)+len(p.TagsRemove) > 0 {
			options["tags"] = assistantLuaIDs(tags(now))
		}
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
		setTags(group.Tags)
		related, err := ctx.relatedGroupIDs(p.ID)
		if err != nil {
			return done, err
		}
		ids("groups", related, models.AssistantAccessGroup)
		if _, err := adapter.PatchGroup(p.ID, options); err != nil {
			return done, err
		}
		if err := errors.Join(eachAssistantGroupLink(p.ID, p.Links, adapter.AddGroupsToEntity),
			eachAssistantGroupLink(p.ID, p.LinksRemove, adapter.RemoveGroupsFromEntity)); err != nil {
			// The rest is stored. To fail here would call it not done.
			problem := strings.ReplaceAll(err.Error(), "\n", ", and ")
			done.Notice = "It was changed, but " + problem + "."
			told = " But " + problem + "."
		}
	case models.AssistantAccessResource:
		resource, err := ctx.GetResource(p.ID)
		if err != nil {
			return done, err
		}
		if p.TypeID != nil {
			options["resource_category_id"] = float64(*p.TypeID)
		}
		setTags(resource.Tags)
		ids("groups", extractGroupIDs(resource.Groups), models.AssistantAccessGroup)
		ids("notes", extractNoteIDs(resource.Notes), models.AssistantAccessNote)
		if _, err := adapter.PatchResource(p.ID, options); err != nil {
			return done, err
		}
	case models.AssistantAccessNote:
		editor := func(ctx *MahresourcesContext) (*query_models.NoteEditor, error) {
			state, err := readAssistantState(ctx.db, p.Type, p.ID)
			if err != nil {
				return nil, err
			}
			if err := p.stillFits(state, base); err != nil {
				return nil, err
			}
			note, err := ctx.GetNote(p.ID)
			if err != nil {
				return nil, err
			}
			pick := func(changed *string, now string) string {
				if changed != nil {
					return *changed
				}
				return now
			}
			typeID := uintPtrVal(note.NoteTypeId)
			if p.TypeID != nil {
				typeID = *p.TypeID
			}
			return &query_models.NoteEditor{ID: p.ID, NoteCreator: query_models.NoteCreator{
				Name: pick(p.Name, state.Name), Description: pick(p.Description, state.Description), Meta: p.metadata(state),
				StartDate: pick(p.StartDate, state.StartDate), EndDate: pick(p.EndDate, state.EndDate), OwnerId: uintPtrVal(note.OwnerId), NoteTypeId: typeID,
				Tags:      tags(note.Tags),
				Groups:    assistantIDs(extractGroupIDs(note.Groups), linked(p.Links, models.AssistantAccessGroup), linked(p.LinksRemove, models.AssistantAccessGroup)),
				Resources: assistantIDs(extractResourceIDs(note.Resources), linked(p.Links, models.AssistantAccessResource), linked(p.LinksRemove, models.AssistantAccessResource)),
			}}, nil
		}
		// A note is written as a whole. If somebody else changed anything of it after it
		// was read, it is read again, so that only what the card shows is changed.
		err := errAssistantMoved
		for try := 0; try < 5 && errors.Is(err, errAssistantMoved); try++ {
			var in *query_models.NoteEditor
			if in, err = editor(ctx); err != nil {
				return done, err
			}
			read := *in
			_, err = ctx.writeAssistantNote(in, p, nil, func(tx *MahresourcesContext) error {
				now, err := editor(tx)
				if err == nil && !reflect.DeepEqual(*now, read) {
					return errAssistantMoved
				}
				return err
			})
		}
		if err != nil {
			return done, err
		}
	}
	item.Name = state.Name
	if p.Name != nil {
		item.Name = *p.Name
	}
	done.Item = &item
	done.Outcome = fmt.Sprintf("The person allowed this. The %s %d was changed.%s", p.Type, p.ID, told)
	return done, nil
}

var errAssistantMoved = errors.New("somebody else is changing this right now; try again in a moment")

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

// assistantIDs is now with plus and without minus, each id once and in order.
func assistantIDs(now, plus, minus []uint) []uint {
	ids := slices.Concat([]uint{}, now, plus)
	slices.Sort(ids)
	return slices.DeleteFunc(slices.Compact(ids), func(id uint) bool { return slices.Contains(minus, id) })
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
// transaction and their after-hooks when it has committed. fill completes the editor once
// the note has passed its checks. still is given for a change: it says where nobody can
// come in between whether the note is as it was.
func (ctx *MahresourcesContext) writeAssistantNote(editor *query_models.NoteEditor, p AssistantProposal, fill func() error, still func(tx *MahresourcesContext) error) (*models.Note, error) {
	prepared, err := ctx.prepareNoteWrite(editor)
	if err != nil {
		return nil, err
	}
	if fill != nil {
		if err := fill(); err != nil {
			return nil, err
		}
	}
	var note *models.Note
	afterHooks := &deferredPluginHooks{}
	err = ctx.WithTransaction(func(tx *MahresourcesContext) error {
		tx.deferredHooks = afterHooks
		if still == nil {
			// writeNote takes it too; here it comes before any row's lock.
			if err := tx.lockGroupTreeSharedBounded(tx.db); err != nil {
				return err
			}
		} else if err := still(tx); err != nil {
			return err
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
