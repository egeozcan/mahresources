package application_context

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gorm.io/gorm"

	"mahresources/constants"
	"mahresources/mentions"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/schemaconcrete"
)

// What the assistant proposes to make or change. A proposal is checked when it is made,
// so that the assistant hears of its mistakes and the person does not. It can name only
// what the assistant can read: a link or a mention of anything else would bring that
// thing into an item the assistant reads afterwards. assistant_write.go carries it out.

// AssistantProposal is the payload of a card that makes an item (ID 0) or changes one.
// What is nil or empty is left alone.
type AssistantProposal struct {
	Type        string  `json:"type"`
	ID          uint    `json:"id,omitempty"`
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	URL         *string `json:"url,omitempty"`
	StartDate   *string `json:"start_date,omitempty"`
	EndDate     *string `json:"end_date,omitempty"`
	// TypeID is the category, note type or resource category; 0 is none.
	TypeID *uint `json:"type_id,omitempty"`
	// OwnerID is the group a new item goes in.
	OwnerID uint `json:"owner_id,omitempty"`
	// Metadata holds the keys to set, MetadataRemove those to drop.
	Metadata       map[string]json.RawMessage `json:"metadata,omitempty"`
	MetadataRemove []string                   `json:"metadata_remove,omitempty"`
	Tags           []string                   `json:"tags,omitempty"`
	TagsRemove     []string                   `json:"tags_remove,omitempty"`
	// Links are the items it gets linked to.
	Links       []AssistantItem `json:"links,omitempty"`
	LinksRemove []AssistantItem `json:"links_remove,omitempty"`
	// Files of the chat: the one a new resource is made of, or those saved along with a
	// new note and linked to it.
	Files        []uint                 `json:"files,omitempty"`
	Blocks       []AssistantDraftBlock  `json:"blocks,omitempty"`
	BlocksChange []AssistantBlockChange `json:"blocks_change,omitempty"`
	BlocksRemove []uint                 `json:"blocks_remove,omitempty"`
}

// AssistantDraftBlock is a block a note would get.
type AssistantDraftBlock struct {
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content,omitempty"`
}

// AssistantBlockChange is new content for a block a note has.
type AssistantBlockChange struct {
	ID      uint            `json:"id"`
	Content json.RawMessage `json:"content"`
}

// AssistantBase is what the fields a proposal changes held when it was made.
type AssistantBase struct {
	Name        *string                    `json:"name,omitempty"`
	Description *string                    `json:"description,omitempty"`
	URL         *string                    `json:"url,omitempty"`
	StartDate   *string                    `json:"start_date,omitempty"`
	EndDate     *string                    `json:"end_date,omitempty"`
	TypeID      *uint                      `json:"type_id,omitempty"`
	Metadata    map[string]json.RawMessage `json:"metadata,omitempty"`
	Blocks      map[uint]json.RawMessage   `json:"blocks,omitempty"`
}

const (
	assistantMaxTags   = 50
	assistantMaxLinks  = 200
	assistantMaxBlocks = 100
	assistantMaxLong   = 200_000 // bytes of a description or a text block
)

// assistantBlockTypes are the blocks the assistant writes. Apps, calendars and the
// blocks of plugins are not among them.
var assistantBlockTypes = []string{"text", "heading", "divider", "todos", "table", "gallery", "references"}

const assistantBlockGuide = `Blocks, in order. content by type: text {"text": Markdown}; heading {"text", "level": 1 to 6}; divider {}; todos {"items": ["Buy milk", …]}; ` +
	`table {"columns": ["What", "Price"], "rows": [["Milk", 1.2], …]}; gallery {"resourceIds": [ids]}; references {"groupIds": [ids]}.`

func (d *assistantDesk) proposalTools() []assistantTool {
	what := assistantChoice("What it is.", "group", "note", "resource")
	list := func(description string, item map[string]any) map[string]any {
		return map[string]any{"type": "array", "description": description, "items": item}
	}
	object := func(required []string, properties map[string]any) map[string]any {
		return map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": properties}
	}
	text := map[string]any{"type": "string"}
	id := map[string]any{"type": "integer", "minimum": 1}
	links := object([]string{"type", "id"}, map[string]any{"type": what, "id": id})
	blocks := list(assistantBlockGuide, object([]string{"type"}, map[string]any{
		"type": assistantChoice("The type of block.", assistantBlockTypes...), "content": map[string]any{"type": "object"},
	}))
	common := func() map[string]any {
		return map[string]any{
			"type":        what,
			"name":        assistantText("Its name."),
			"description": assistantText("Markdown."),
			"type_id":     assistantNumber("The id of its category, note type or resource category. See list_types and get_type."),
			"url":         assistantText("Only for a group: an address on the web."),
			"start_date":  assistantText("Only for a note: YYYY-MM-DD or YYYY-MM-DDThh:mm."),
			"end_date":    assistantText("Only for a note, as start_date."),
			"metadata":    map[string]any{"type": "object", "description": "Metadata by key, as the type's schema describes it."},
			"tags":        list("Names of tags to give it. A tag that does not exist is made.", text),
			"links":       list("Groups, notes and resources of this chat to link it to.", links),
			"blocks":      blocks,
		}
	}
	create := common()
	create["owner_id"] = assistantNumber("The id of the group of this chat it goes in. The person can choose another one.")
	create["files"] = list("Ids of files the person attached or of links that were loaded. A new resource is made of exactly one; with a new note they are saved as resources and linked to it.", id)
	create["blocks"] = withDescription(blocks, "Only for a note, instead of a long description or after it. "+assistantBlockGuide)
	edit := common()
	edit["id"] = id
	edit["metadata"] = map[string]any{"type": "object", "description": "Keys to set. The others stay."}
	edit["metadata_remove"] = list("Keys to drop.", text)
	edit["tags"] = list("Names of tags to add.", text)
	edit["tags_remove"] = list("Names of tags to take off.", text)
	edit["links"] = list("Items of this chat to link it to.", links)
	edit["links_remove"] = list("Items to unlink.", links)
	edit["blocks"] = withDescription(blocks, "Only for a note: blocks to add at its end. "+assistantBlockGuide)
	edit["blocks_change"] = list("Only for a note: new content for its blocks of those types.", object([]string{"id", "content"}, map[string]any{"id": id, "content": map[string]any{"type": "object"}}))
	edit["blocks_remove"] = list("Only for a note: ids of blocks to delete.", id)
	return []assistantTool{
		{ToolSpec{"propose_create", "Ask the person to let a new group, note or resource be made. They see it as it would be stored.", assistantParameters([]string{"type", "name"}, create)},
			assistantRun(func(ctx context.Context, p AssistantProposal) (assistantAnswer, error) {
				if p.ID != 0 {
					return assistantAnswer{}, refuseAssistant("To change something that exists, use propose_edit.")
				}
				if err := d.checkProposal(ctx, &p, nil); err != nil {
					return assistantAnswer{}, err
				}
				return assistantCard(models.AssistantRequestCreate, p)
			})},
		{ToolSpec{"propose_edit", "Ask the person to let a group, note or resource of this chat be changed. Give only what changes. They see it before and after.", assistantParameters([]string{"type", "id"}, edit)},
			assistantRun(func(ctx context.Context, p AssistantProposal) (assistantAnswer, error) {
				if err := knownAssistantKind(p.Type); err != nil {
					return assistantAnswer{}, err
				}
				state, err := readAssistantState(d.reach.ctx.db, p.Type, p.ID)
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return assistantAnswer{}, errAssistantUnavailable
				}
				if err != nil {
					return assistantAnswer{}, err
				}
				if err := d.checkProposal(ctx, &p, state); err != nil {
					return assistantAnswer{}, err
				}
				base, err := p.base(state)
				if err != nil {
					return assistantAnswer{}, err
				}
				answer, err := assistantCard(models.AssistantRequestEdit, p)
				if err == nil {
					answer.Card.Base = base
				}
				return answer, err
			})},
	}
}

// assistantState is an item as it is, in the terms of a proposal.
type assistantState struct {
	Name, Description, URL, StartDate, EndDate string
	TypeID                                     uint
	Metadata                                   map[string]json.RawMessage
	Tags                                       []string
	Blocks                                     []models.NoteBlock
	UpdatedAt                                  time.Time
}

func readAssistantState(db *gorm.DB, kind string, id uint) (*assistantState, error) {
	s := &assistantState{Metadata: map[string]json.RawMessage{}}
	var meta []byte
	var tags []*models.Tag
	value := func(p *uint) uint {
		if p == nil {
			return 0
		}
		return *p
	}
	date := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Format(constants.TimeFormat)
	}
	read := func(into any) error {
		found := db.Preload("Tags").Where("id = ?", id).Limit(1).Find(into)
		if found.Error == nil && found.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return found.Error
	}
	switch kind {
	case models.AssistantAccessGroup:
		var g models.Group
		if err := read(&g); err != nil {
			return nil, err
		}
		s.Name, s.Description, s.TypeID, s.UpdatedAt, meta, tags = g.Name, g.Description, value(g.CategoryId), g.UpdatedAt, g.Meta, g.Tags
		if g.URL != nil {
			s.URL = (*url.URL)(g.URL).String()
		}
	case models.AssistantAccessNote:
		var n models.Note
		if err := read(&n); err != nil {
			return nil, err
		}
		s.Name, s.Description, s.TypeID, s.UpdatedAt, meta, tags = n.Name, n.Description, value(n.NoteTypeId), n.UpdatedAt, n.Meta, n.Tags
		s.StartDate, s.EndDate = date(n.StartDate), date(n.EndDate)
		if err := db.Where("note_id = ?", id).Order("position ASC, id ASC").Find(&s.Blocks).Error; err != nil {
			return nil, err
		}
	case models.AssistantAccessResource:
		var r models.Resource
		if err := read(&r); err != nil {
			return nil, err
		}
		s.Name, s.Description, s.TypeID, s.UpdatedAt, meta, tags = r.Name, r.Description, r.ResourceCategoryId, r.UpdatedAt, r.Meta, r.Tags
	default:
		return nil, fmt.Errorf("unknown kind of item %q", kind)
	}
	if len(meta) > 0 && string(meta) != "null" {
		if err := json.Unmarshal(meta, &s.Metadata); err != nil {
			return nil, err
		}
	}
	for _, tag := range tags {
		s.Tags = append(s.Tags, tag.Name)
	}
	return s, nil
}

// text is every text of the item in which a mention links.
func (s *assistantState) text() string {
	parts := []string{s.Description}
	for _, b := range s.Blocks {
		parts = append(parts, assistantBlockText(b.Type, json.RawMessage(b.Content)))
	}
	return strings.Join(parts, "\n")
}

func assistantBlockText(kind string, content json.RawMessage) string {
	if kind != "text" {
		return ""
	}
	var c struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(content, &c) // what cannot be read mentions nothing
	return c.Text
}

// checkProposal checks and tidies p. state is the item it changes, nil for a new one.
func (d *assistantDesk) checkProposal(ctx context.Context, p *AssistantProposal, state *assistantState) error {
	if err := knownAssistantKind(p.Type); err != nil {
		return err
	}
	note, creates := p.Type == models.AssistantAccessNote, state == nil
	switch {
	case p.URL != nil && p.Type != models.AssistantAccessGroup:
		return refuseAssistant("Only a group has a url.")
	case !note && (p.StartDate != nil || p.EndDate != nil):
		return refuseAssistant("Only a note has dates.")
	case !note && len(p.Blocks)+len(p.BlocksChange)+len(p.BlocksRemove) > 0:
		return refuseAssistant("Only a note has blocks.")
	case creates && len(p.MetadataRemove)+len(p.TagsRemove)+len(p.LinksRemove)+len(p.BlocksChange)+len(p.BlocksRemove) > 0:
		return refuseAssistant("There is nothing to take from a new item.")
	case !creates && (p.OwnerID != 0 || len(p.Files) > 0):
		return refuseAssistant("owner_id and files are only for a new item.")
	case creates && p.Type == models.AssistantAccessResource && len(p.Files) != 1:
		return refuseAssistant("A new resource is made of exactly one file of this chat.")
	case p.Type == models.AssistantAccessGroup && len(p.Files) > 0:
		return refuseAssistant("A group has no files. Propose the resources on their own.")
	case len(p.Tags)+len(p.TagsRemove) > assistantMaxTags || len(p.Links)+len(p.LinksRemove) > assistantMaxLinks ||
		len(p.Blocks)+len(p.BlocksChange)+len(p.BlocksRemove) > assistantMaxBlocks:
		return refuseAssistant("That is too much at once.")
	}
	if creates {
		state = &assistantState{Metadata: map[string]json.RawMessage{}}
	}
	if err := p.checkFields(state, creates); err != nil {
		return err
	}
	if err := d.checkProposalType(ctx, p, state); err != nil {
		return err
	}
	if p.OwnerID != 0 {
		if err := d.checkProposalLinks([]AssistantItem{{Type: models.AssistantAccessGroup, ID: p.OwnerID}}); err != nil {
			return err
		}
	}
	for _, link := range slices.Concat(p.Links, p.LinksRemove) {
		if link.Type == p.Type && p.Type != models.AssistantAccessGroup {
			return refuseAssistant("Two %s cannot be linked to each other. Mention one in the text of the other.", assistantPlurals[p.Type])
		}
	}
	if err := d.checkProposalLinks(slices.Concat(p.Links, p.LinksRemove)); err != nil {
		return err
	}
	for _, id := range p.Files {
		i := slices.IndexFunc(d.transcript.Files, func(f models.AssistantFile) bool { return f.ID == id })
		switch {
		case i < 0:
			return refuseAssistant("There is no file %d in this chat.", id)
		case d.transcript.Files[i].ResourceID != 0:
			return refuseAssistant("The file %d is the resource %d already. Link that.", id, d.transcript.Files[i].ResourceID)
		}
	}
	if err := d.checkProposalBlocks(p, state); err != nil {
		return err
	}
	if err := d.checkProposalMentions(p, state); err != nil {
		return err
	}
	if !creates && p.empty() {
		return refuseAssistant("This would change nothing.")
	}
	return nil
}

func (p *AssistantProposal) empty() bool {
	rest := *p
	rest.Type, rest.ID = "", 0
	return reflect.DeepEqual(rest, AssistantProposal{})
}

// checkFields checks the plain fields, and drops those that would change nothing.
func (p *AssistantProposal) checkFields(state *assistantState, creates bool) error {
	date := func(name string, field *string) error {
		if field == nil || *field == "" {
			return nil
		}
		t, err := time.Parse(constants.TimeFormat, *field)
		if err != nil {
			t, err = time.Parse(time.DateOnly, *field)
		}
		if err != nil {
			return refuseAssistant("%s must be YYYY-MM-DD or YYYY-MM-DDThh:mm.", name)
		}
		*field = t.Format(constants.TimeFormat)
		return nil
	}
	if err := errors.Join(date("start_date", p.StartDate), date("end_date", p.EndDate)); err != nil {
		return refuseAssistant("%v", err)
	}
	for _, field := range []struct {
		value   **string
		current string
	}{{&p.Name, state.Name}, {&p.Description, state.Description}, {&p.URL, state.URL}, {&p.StartDate, state.StartDate}, {&p.EndDate, state.EndDate}} {
		if *field.value == nil {
			continue
		}
		text := strings.ReplaceAll(strings.ToValidUTF8(strings.TrimSpace(**field.value), "\ufffd"), "\x00", "")
		if len(text) > assistantMaxLong {
			return refuseAssistant("A text is longer than %d characters.", assistantMaxLong)
		}
		*field.value = &text
		if text == field.current {
			*field.value = nil
		}
	}
	if p.Name != nil && *p.Name == "" || creates && p.Name == nil {
		return refuseAssistant("It needs a name.")
	}
	if p.Name != nil {
		if err := ValidateEntityName(*p.Name, p.Type); err != nil {
			return refuseAssistant("%v", err)
		}
	}
	if p.URL != nil && *p.URL != "" {
		if u, err := url.Parse(*p.URL); err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
			return refuseAssistant("url must be an address that begins with http:// or https://.")
		}
	}
	tags := func(names []string) ([]string, error) {
		var tidy []string
		for _, name := range names {
			if name = strings.TrimSpace(name); name == "" {
				return nil, refuseAssistant("A tag needs a name.")
			}
			if err := ValidateEntityName(name, "tag"); err != nil {
				return nil, refuseAssistant("%v", err)
			}
			if !assistantHasTag(tidy, name) {
				tidy = append(tidy, name)
			}
		}
		return tidy, nil
	}
	var err error
	if p.Tags, err = tags(p.Tags); err != nil {
		return err
	}
	if p.TagsRemove, err = tags(p.TagsRemove); err != nil {
		return err
	}
	// Only the item's own tags decide here. Whether a tag exists elsewhere is not the
	// assistant's to learn; the card says it to the person.
	p.Tags = nilIfEmpty(slices.DeleteFunc(p.Tags, func(name string) bool { return assistantHasTag(state.Tags, name) }))
	for _, name := range p.TagsRemove {
		if !assistantHasTag(state.Tags, name) {
			return refuseAssistant("It does not have the tag %q.", name)
		}
		if assistantHasTag(p.Tags, name) {
			return refuseAssistant("The tag %q is both to be added and taken off.", name)
		}
	}
	for key, value := range p.Metadata {
		if now, has := state.Metadata[key]; has && sameJSON(now, value) {
			delete(p.Metadata, key)
		}
	}
	if len(p.Metadata) == 0 {
		p.Metadata = nil
	}
	for _, key := range p.MetadataRemove {
		if _, has := state.Metadata[key]; !has {
			return refuseAssistant("It has no metadata %q.", key)
		}
		if _, set := p.Metadata[key]; set {
			return refuseAssistant("The metadata %q is both to be set and dropped.", key)
		}
	}
	if err := ValidateMeta(p.metadata(state)); err != nil {
		return refuseAssistant("%v", err)
	}
	return nil
}

func nilIfEmpty[T any](list []T) []T {
	if len(list) == 0 {
		return nil
	}
	return list
}

func assistantHasTag(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// metadata is the item's metadata after the proposal.
func (p *AssistantProposal) metadata(state *assistantState) string {
	merged := maps.Clone(state.Metadata)
	maps.Copy(merged, p.Metadata)
	for _, key := range p.MetadataRemove {
		delete(merged, key)
	}
	encoded, err := json.Marshal(merged)
	if err != nil {
		return "" // a value that is no JSON, which the decoder does not let through
	}
	return string(encoded)
}

var assistantCarrierOf = map[string]string{
	models.AssistantAccessGroup: models.TemplateCarrierCategory, models.AssistantAccessNote: models.TemplateCarrierNoteType,
	models.AssistantAccessResource: models.TemplateCarrierResourceCategory,
}

// checkProposalType checks that the type exists and that the metadata fit it: by the
// rules that saving goes by, and by what the schema merely describes.
func (d *assistantDesk) checkProposalType(ctx context.Context, p *AssistantProposal, state *assistantState) error {
	if p.TypeID != nil && *p.TypeID == state.TypeID {
		p.TypeID = nil
	}
	id := state.TypeID
	if p.TypeID != nil {
		id = *p.TypeID
	}
	if id == 0 || p.TypeID == nil && len(p.Metadata)+len(p.MetadataRemove) == 0 {
		return nil
	}
	var rows []carrierMetaSchema
	carrier := assistantCarrierOf[p.Type]
	if err := d.reach.ctx.db.Model(newTemplateCarrier(carrier)).Where("id = ?", id).Limit(1).Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return refuseAssistant("There is no type with the id %d for a %s.", id, p.Type)
	}
	after := p.metadata(state)
	if err := d.reach.ctx.validateMetaAgainstLockedCarrier(rows[0], carrier, p.Type, p.ID, []byte(after)); err != nil {
		return refuseAssistant("%v", err)
	}
	before, _ := json.Marshal(state.Metadata)
	wrong := assistantMisfits(ctx, rows[0].MetaSchema, after)
	known := assistantMisfits(ctx, rows[0].MetaSchema, string(before))
	wrong = slices.DeleteFunc(wrong, func(s string) bool { return slices.Contains(known, s) })
	if len(wrong) > 0 {
		return refuseAssistant("The metadata do not fit the schema of %q: %s", rows[0].Name, strings.Join(wrong, "; "))
	}
	return nil
}

// assistantMisfits says where metadata are not as a schema describes them. What is missing
// is no mistake: the person may know it, and the assistant must not make it up.
func assistantMisfits(ctx context.Context, schema, metadata string) []string {
	if strings.TrimSpace(schema) == "" {
		return nil
	}
	compiled, err := compileMetaSchema(ctx, schema)
	if err != nil {
		return nil // an old one, which nothing else goes by either
	}
	value, err := jsonschema.UnmarshalJSON(strings.NewReader(metadata))
	if err != nil {
		return nil
	}
	var invalid *jsonschema.ValidationError
	if !errors.As(compiled.Validate(value), &invalid) {
		return nil
	}
	var misfits []string
	for _, v := range schemaconcrete.Violations(invalid) {
		if v.Keyword != "required" && len(misfits) < 10 {
			misfits = append(misfits, v.Path+": "+v.Message)
		}
	}
	return misfits
}

func (d *assistantDesk) checkProposalLinks(links []AssistantItem) error {
	for _, link := range links {
		if err := knownAssistantKind(link.Type); err != nil {
			return err
		}
		if visible, err := d.reach.sees(link.Type, link.ID); err != nil {
			return err
		} else if !visible {
			return refuseAssistant("The %s %d is not in this chat.", link.Type, link.ID)
		}
	}
	return nil
}

func (d *assistantDesk) checkProposalBlocks(p *AssistantProposal, state *assistantState) error {
	check := func(kind string, content, now json.RawMessage) (json.RawMessage, error) {
		if !slices.Contains(assistantBlockTypes, kind) {
			return nil, refuseAssistant("You cannot write a block of the type %q.", kind)
		}
		content, err := assistantBlockContent(kind, content, now)
		if err == nil {
			err = block_types.GetBlockType(kind).ValidateContent(content)
		}
		if err != nil {
			return nil, refuseAssistant("The content of a %s block is wrong: %v", kind, err)
		}
		refs, err := block_types.ExtractBlockReferences(kind, content)
		if err != nil {
			return nil, refuseAssistant("The content of a %s block is wrong: %v", kind, err)
		}
		var links []AssistantItem
		for _, id := range refs.GroupIDs {
			links = append(links, AssistantItem{models.AssistantAccessGroup, id})
		}
		for _, id := range refs.ResourceIDs {
			links = append(links, AssistantItem{models.AssistantAccessResource, id})
		}
		return content, d.checkProposalLinks(links)
	}
	var err error
	for i := range p.Blocks {
		if p.Blocks[i].Content, err = check(p.Blocks[i].Type, p.Blocks[i].Content, nil); err != nil {
			return err
		}
	}
	block := func(id uint) (*models.NoteBlock, error) {
		i := slices.IndexFunc(state.Blocks, func(b models.NoteBlock) bool { return b.ID == id })
		if i < 0 {
			return nil, refuseAssistant("The note has no block %d.", id)
		}
		return &state.Blocks[i], nil
	}
	var touched []uint
	for i := range p.BlocksChange {
		change := &p.BlocksChange[i]
		b, err := block(change.ID)
		if err != nil {
			return err
		}
		if change.Content, err = check(b.Type, change.Content, json.RawMessage(b.Content)); err != nil {
			return err
		}
		touched = append(touched, change.ID)
	}
	for _, id := range p.BlocksRemove {
		b, err := block(id)
		if err != nil {
			return err
		}
		if !slices.Contains(assistantBlockTypes, b.Type) {
			return refuseAssistant("You cannot delete a block of the type %q.", b.Type)
		}
		touched = append(touched, id)
	}
	slices.Sort(touched)
	if len(slices.Compact(slices.Clone(touched))) != len(touched) {
		return refuseAssistant("A block can be changed or deleted once.")
	}
	return nil
}

// assistantBlockContent writes a block's content in the form that is stored, from the
// short forms the assistant writes or from what such a block holds. It keeps what the
// card shows and no more: a key it does not know, or that is there twice, could be read
// in another way later. now is what the block holds if it is changed.
func assistantBlockContent(kind string, content, now json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(content)) == 0 || string(content) == "null" {
		content = block_types.GetBlockType(kind).DefaultContent()
	}
	if err := block_types.RejectAmbiguousKeys(content); err != nil {
		return nil, err
	}
	read := func(raw json.RawMessage, into any) error {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		return decoder.Decode(into)
	}
	// Todos and columns come as their label alone, or as the block holds them.
	type labelled struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	}
	label := func(raw json.RawMessage) (item labelled, err error) {
		if json.Unmarshal(raw, &item.Label) != nil {
			err = read(raw, &item)
		}
		return item, err
	}
	switch kind {
	case "text":
		var c struct {
			Text string `json:"text"`
		}
		if err := read(content, &c); err != nil {
			return nil, err
		}
		return json.Marshal(c)
	case "heading":
		var c struct {
			Text  string `json:"text"`
			Level int    `json:"level"`
		}
		if err := read(content, &c); err != nil {
			return nil, err
		}
		return json.Marshal(c)
	case "gallery":
		c := struct {
			ResourceIDs []uint `json:"resourceIds"`
		}{[]uint{}}
		if err := read(content, &c); err != nil {
			return nil, err
		}
		return json.Marshal(c)
	case "references":
		c := struct {
			GroupIDs []uint `json:"groupIds"`
		}{[]uint{}}
		if err := read(content, &c); err != nil {
			return nil, err
		}
		return json.Marshal(c)
	case "todos":
		var c struct {
			Items []json.RawMessage `json:"items"`
		}
		var before struct {
			Items []labelled `json:"items"`
		}
		if err := read(content, &c); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(now, &before) // a new block has none
		items := make([]labelled, len(c.Items))
		for i, raw := range c.Items {
			item, err := label(raw)
			if err != nil {
				return nil, err
			}
			// What was ticked is known by its id, so an item that stays keeps its own.
			at := slices.IndexFunc(before.Items, func(b labelled) bool { return b.ID == item.ID })
			if at < 0 {
				at = slices.IndexFunc(before.Items, func(b labelled) bool { return b.Label == item.Label })
			}
			if item.ID = newPluginAgentID(); at >= 0 {
				item.ID = before.Items[at].ID
				before.Items = slices.Delete(before.Items, at, at+1)
			}
			items[i] = item
		}
		return json.Marshal(map[string]any{"items": items})
	case "table":
		var c struct {
			Columns []json.RawMessage `json:"columns"`
			Rows    []json.RawMessage `json:"rows"`
		}
		if err := read(content, &c); err != nil {
			return nil, err
		}
		heads := make([]string, len(c.Columns))
		at := make(map[string]int, len(c.Columns))
		for i, raw := range c.Columns {
			column, err := label(raw)
			if err != nil {
				return nil, err
			}
			heads[i], at[column.ID] = column.Label, i
		}
		rows := make([][]any, len(c.Rows))
		for i, raw := range c.Rows {
			if json.Unmarshal(raw, &rows[i]) == nil {
				continue
			}
			var byColumn map[string]any
			if err := json.Unmarshal(raw, &byColumn); err != nil {
				return nil, err
			}
			rows[i] = make([]any, len(heads))
			for id, cell := range byColumn {
				if column, known := at[id]; known {
					rows[i][column] = cell
				} else if id != "id" {
					return nil, refuseAssistant("Row %d has a cell in a column %q, which the table does not have.", i+1, id)
				}
			}
		}
		return assistantTableBlock(heads, rows)
	}
	return json.RawMessage("{}"), read(content, &struct{}{})
}

// assistantTableBlock is the content of a table block with these cells.
func assistantTableBlock(columns []string, rows [][]any) (json.RawMessage, error) {
	if err := checkAssistantRows(columns, rows, assistantMaxColumns, assistantMaxRows); err != nil {
		return nil, err
	}
	heads := make([]map[string]string, len(columns))
	for i, label := range columns {
		heads[i] = map[string]string{"id": "c" + strconv.Itoa(i+1), "label": label}
	}
	lines := make([]map[string]any, len(rows))
	for i, row := range rows {
		lines[i] = map[string]any{"id": "r" + strconv.Itoa(i+1)}
		for j, cell := range row {
			if cell != nil {
				lines[i][heads[j]["id"]] = cell
			}
		}
	}
	return json.Marshal(map[string]any{"columns": heads, "rows": lines})
}

// checkProposalMentions refuses a mention of what the assistant cannot read, except one
// that stands in the item already. Saving turns mentions into links.
func (d *assistantDesk) checkProposalMentions(p *AssistantProposal, state *assistantState) error {
	var texts []string
	if p.Description != nil {
		texts = append(texts, *p.Description)
	}
	for _, b := range p.Blocks {
		texts = append(texts, assistantBlockText(b.Type, b.Content))
	}
	for _, change := range p.BlocksChange {
		i := slices.IndexFunc(state.Blocks, func(b models.NoteBlock) bool { return b.ID == change.ID })
		texts = append(texts, assistantBlockText(state.Blocks[i].Type, change.Content))
	}
	for _, text := range texts {
		if utf8.RuneCountInString(text) > assistantMaxLong {
			return refuseAssistant("A text is longer than %d characters.", assistantMaxLong)
		}
	}
	there := mentions.Parse(state.text())
	for _, m := range mentions.Parse(strings.Join(texts, "\n")) {
		if slices.ContainsFunc(there, func(t mentions.Mention) bool { return t.Type == m.Type && t.ID == m.ID }) {
			continue
		}
		if m.Type == models.AssistantAccessTag {
			return refuseAssistant("Give tags by name in tags, not as a mention.")
		}
		if assistantPlurals[m.Type] == "" {
			continue // links nothing
		}
		if err := d.checkProposalLinks([]AssistantItem{{m.Type, m.ID}}); err != nil {
			return err
		}
	}
	return nil
}

// base is what the fields p touches hold in state, as JSON. Two states with the same
// base are the same to the proposal.
func (p *AssistantProposal) base(state *assistantState) (string, error) {
	var b AssistantBase
	keep := func(touched *string, current string) *string {
		if touched == nil {
			return nil
		}
		return &current
	}
	b.Name, b.Description, b.URL = keep(p.Name, state.Name), keep(p.Description, state.Description), keep(p.URL, state.URL)
	b.StartDate, b.EndDate = keep(p.StartDate, state.StartDate), keep(p.EndDate, state.EndDate)
	if p.TypeID != nil {
		b.TypeID = &state.TypeID
	}
	for _, key := range slices.Concat(slices.Collect(maps.Keys(p.Metadata)), p.MetadataRemove) {
		if value, has := state.Metadata[key]; has {
			if b.Metadata == nil {
				b.Metadata = map[string]json.RawMessage{}
			}
			b.Metadata[key] = value
		}
	}
	touched := slices.Clone(p.BlocksRemove)
	for _, change := range p.BlocksChange {
		touched = append(touched, change.ID)
	}
	for _, id := range touched {
		i := slices.IndexFunc(state.Blocks, func(block models.NoteBlock) bool { return block.ID == id })
		if i < 0 {
			return "", errors.New("a block this would change is gone")
		}
		if b.Blocks == nil {
			b.Blocks = map[uint]json.RawMessage{}
		}
		b.Blocks[id] = json.RawMessage(state.Blocks[i].Content)
	}
	encoded, err := json.Marshal(b)
	return string(encoded), err
}
