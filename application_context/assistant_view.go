package application_context

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"mahresources/mentions"
	"mahresources/models"
	"mahresources/mrql"
)

// A chat as the page shows it. What an answer showed, and what a card would do, is read
// again from what was stored, and everything is named as the person sees it now.

// AssistantView is a whole chat.
type AssistantView struct {
	ID    uint   `json:"id"`
	Title string `json:"title"`
	// State is one of models.AssistantTurn…, Problem why a turn failed.
	State   string          `json:"state"`
	Problem string          `json:"problem,omitempty"`
	Target  AssistantTarget `json:"target"`
	// Revision is that of AssistantProgress.Stored when this was read.
	Revision uint64                `json:"revision"`
	Access   []AssistantAccessView `json:"access"`
	Domains  []AssistantDomainView `json:"domains"`
	Entries  []AssistantEntryView  `json:"entries"`
}

// AssistantNamed is an item with its name. Gone: it does not exist any more, or the
// person cannot see it.
type AssistantNamed struct {
	Type string `json:"type"`
	ID   uint   `json:"id"`
	Name string `json:"name"`
	Gone bool   `json:"gone,omitempty"`
}

// AssistantAccessView is something that was added to the chat.
type AssistantAccessView struct {
	AssistantNamed
	// AccessID names the row, for taking it out again.
	AccessID uint `json:"accessId"`
	Related  bool `json:"related"`
}

// AssistantDomainView is a decision about a whole domain.
type AssistantDomainView struct {
	Domain  string `json:"domain"`
	Allowed bool   `json:"allowed"`
}

// AssistantFileView is a file of the chat.
type AssistantFileView struct {
	ID         uint   `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"` // image, pdf or text
	Size       int64  `json:"size"`
	URL        string `json:"url,omitempty"` // where a loaded link came from
	ResourceID uint   `json:"resourceId,omitempty"`
}

// AssistantEntryView is a message of the person's, or a whole answer: everything up to
// their next message.
type AssistantEntryView struct {
	Key  uint      `json:"key"`
	Role string    `json:"role"` // user or assistant
	At   time.Time `json:"at"`

	Text   string              `json:"text,omitempty"`
	Files  []AssistantFileView `json:"files,omitempty"`
	Access []AssistantNamed    `json:"access,omitempty"`

	// MessageID names an answer, for saving it. Saves says that there is something to save.
	MessageID uint                `json:"messageId,omitempty"`
	Saves     bool                `json:"saves,omitempty"`
	Parts     []AssistantPartView `json:"parts,omitempty"`
}

// The values of AssistantPartView.Type beside those of AssistantOutput.Kind.
const (
	AssistantPartText  = "text"
	AssistantPartSteps = "steps"
	AssistantPartCard  = "card"
)

// AssistantPartView is a piece of an answer.
type AssistantPartView struct {
	Key    string `json:"key"`
	Type   string `json:"type"`
	CallID string `json:"callId,omitempty"`
	// HTML is a rendered and cleaned text. Source is what a page of HTML is made of, which
	// must not get into the page except inside a frame without rights.
	HTML    string            `json:"html,omitempty"`
	Source  string            `json:"source,omitempty"`
	CutOff  string            `json:"cutOff,omitempty"`
	Steps   []string          `json:"steps,omitempty"`
	Title   string            `json:"title,omitempty"`
	Columns []string          `json:"columns,omitempty"`
	Rows    [][]any           `json:"rows,omitempty"`
	Chart   []mrql.ColumnInfo `json:"chart,omitempty"`
	Items   []AssistantNamed  `json:"items,omitempty"`
	Card    *AssistantCard    `json:"card,omitempty"`
}

// AssistantCard is a card in terms of the person.
type AssistantCard struct {
	ID      uint   `json:"id"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Problem string `json:"problem,omitempty"`

	// Questions and Answers belong to a card that asks.
	Questions []AssistantQuestion `json:"questions,omitempty"`
	Answers   []AssistantReply    `json:"answers,omitempty"`

	// URL, Domain, DomainWide and Reason belong to a link.
	URL        string `json:"url,omitempty"`
	Domain     string `json:"domain,omitempty"`
	DomainWide bool   `json:"domainWide,omitempty"`
	Reason     string `json:"reason,omitempty"`

	// Subject is what is made or changed. A new one has no id.
	Subject *AssistantNamed      `json:"subject,omitempty"`
	Fields  []AssistantCardField `json:"fields,omitempty"`
	Tags    []AssistantCardTag   `json:"tags,omitempty"`
	Links   []AssistantCardLink  `json:"links,omitempty"`
	Files   []AssistantFileView  `json:"files,omitempty"`
	// Owner is the group a new item goes in, if one is proposed. OwnerNeeded says that this
	// account cannot put it outside of every group.
	Owner       *AssistantNamed `json:"owner,omitempty"`
	OwnerNeeded bool            `json:"ownerNeeded,omitempty"`
	Warnings    []string        `json:"warnings,omitempty"`

	// Item, Notice and Loaded are what came of it.
	Item   *AssistantNamed     `json:"item,omitempty"`
	Notice string              `json:"notice,omitempty"`
	Loaded []AssistantFileView `json:"loaded,omitempty"`
}

// AssistantCardField is one field. A new one has only Text, or the HTML or the table it
// will look like; a change has Diff, or for one short line Before and Text. Source is the
// Markdown behind HTML, which can hold what is not to be seen in it.
type AssistantCardField struct {
	Label   string            `json:"label"`
	Before  *string           `json:"before,omitempty"`
	Text    string            `json:"text,omitempty"`
	HTML    string            `json:"html,omitempty"`
	Source  string            `json:"source,omitempty"`
	Code    bool              `json:"code,omitempty"`
	Diff    []models.DiffHunk `json:"diff,omitempty"`
	Columns []string          `json:"columns,omitempty"`
	Rows    [][]any           `json:"rows,omitempty"`
}

// AssistantCardTag is a tag that is put on or taken off. New: there is none of this name.
type AssistantCardTag struct {
	Name    string `json:"name"`
	New     bool   `json:"new,omitempty"`
	Removed bool   `json:"removed,omitempty"`
}

// AssistantCardLink is a link that is made or taken away.
type AssistantCardLink struct {
	AssistantNamed
	Removed bool `json:"removed,omitempty"`
}

var assistantTypeLabels = map[string]string{
	models.AssistantAccessGroup: "Category", models.AssistantAccessNote: "Note type", models.AssistantAccessResource: "Resource category",
}

// assistantViewer makes one view. render turns Markdown into HTML that is safe to show.
type assistantViewer struct {
	person   *MahresourcesContext
	render   func(markdown string) string
	files    map[uint]AssistantFileView
	requests map[uint]models.AssistantRequest
}

// AssistantView reads a chat for the page.
func (ctx *MahresourcesContext) AssistantView(chatID uint, render func(markdown string) string) (*AssistantView, error) {
	t, err := ctx.AssistantTranscript(chatID)
	if err != nil {
		return nil, err
	}
	v := &assistantViewer{person: ctx, render: render, files: map[uint]AssistantFileView{}, requests: map[uint]models.AssistantRequest{}}
	for _, f := range t.Files {
		v.files[f.ID] = NewAssistantFileView(f)
	}
	for _, r := range t.Requests {
		v.requests[r.ID] = r
	}
	out := &AssistantView{
		ID: t.Chat.ID, Title: t.Chat.Title, State: t.Chat.TurnState, Problem: t.Chat.TurnError,
		Target: AssistantTarget{Provider: t.Chat.Provider, Model: t.Chat.Model, Host: t.Chat.Host},
		Access: []AssistantAccessView{}, Domains: []AssistantDomainView{}, Entries: []AssistantEntryView{},
	}
	named := make([]AssistantNamed, len(t.Access))
	for i, row := range t.Access {
		named[i] = AssistantNamed{Type: row.Kind, ID: row.EntityID, Name: row.Name}
	}
	if err := ctx.nameAssistantItems(named); err != nil {
		return nil, err
	}
	for i, row := range t.Access {
		out.Access = append(out.Access, AssistantAccessView{AssistantNamed: named[i], AccessID: row.ID, Related: row.Related})
	}
	rules := assistantDomainRules(t.Requests)
	for _, domain := range slices.Sorted(maps.Keys(rules)) {
		out.Domains = append(out.Domains, AssistantDomainView{domain, rules[domain]})
	}

	var answer *AssistantEntryView
	end := func() {
		if answer != nil && len(answer.Parts) > 0 {
			out.Entries = append(out.Entries, *answer)
		}
		answer = nil
	}
	var calls []ToolCall
	for _, m := range t.Messages {
		if m.Role == models.AssistantRoleUser {
			end()
			// What the application tells the assistant is not what the person wrote.
			if m.Content.Text == "" && len(m.Content.Access) == 0 && len(m.Content.Files) == 0 {
				continue
			}
			said := AssistantEntryView{Key: m.Seq, Role: m.Role, At: m.CreatedAt, Text: m.Content.Text}
			for _, id := range m.Content.Files {
				// A link that was loaded since stands on its card.
				if f, known := v.files[id]; known && f.URL == "" {
					said.Files = append(said.Files, f)
				}
			}
			for _, item := range m.Content.Access {
				said.Access = append(said.Access, AssistantNamed{Type: item.Kind, ID: item.ID, Name: item.Name})
			}
			if said.Text != "" || len(said.Files)+len(said.Access) > 0 {
				out.Entries = append(out.Entries, said)
			}
			continue
		}
		if answer == nil {
			answer = &AssistantEntryView{Key: m.Seq, Role: models.AssistantRoleAssistant, At: m.CreatedAt}
		}
		if m.Role == models.AssistantRoleAssistant {
			answer.MessageID, calls = m.ID, m.Content.Calls
			if strings.TrimSpace(m.Content.Text) != "" {
				answer.Saves = true
				answer.Parts = append(answer.Parts, AssistantPartView{
					Key: fmt.Sprintf("t%d", m.Seq), Type: AssistantPartText, HTML: render(m.Content.Text), CutOff: m.Content.CutOff,
				})
			}
			continue
		}
		if err := v.results(answer, m, calls); err != nil {
			return nil, err
		}
	}
	end()
	return out, nil
}

// results adds what the tools of a step did.
func (v *assistantViewer) results(answer *AssistantEntryView, m AssistantMessage, calls []ToolCall) error {
	for i, result := range m.Content.Results {
		part := AssistantPartView{Key: fmt.Sprintf("r%d-%d", m.Seq, i), CallID: result.CallID}
		if r, found := v.requests[result.Request]; found {
			card, err := v.card(r)
			if err != nil {
				return err
			}
			part.Type, part.Card = AssistantPartCard, card
			answer.Parts = append(answer.Parts, part)
			continue
		}
		if result.Label != "" {
			if n := len(answer.Parts); n > 0 && answer.Parts[n-1].Type == AssistantPartSteps {
				answer.Parts[n-1].Steps = append(answer.Parts[n-1].Steps, result.Label)
				continue
			}
			part.Type, part.Steps = AssistantPartSteps, []string{result.Label}
			answer.Parts = append(answer.Parts, part)
			continue
		}
		at := slices.IndexFunc(calls, func(c ToolCall) bool { return c.ID == result.CallID })
		if result.IsError || at < 0 {
			continue
		}
		shown, err := ParseAssistantOutput(calls[at].Name, calls[at].Arguments)
		if shown == nil || err != nil {
			continue
		}
		part.Type, part.Title, part.Columns, part.Rows, part.Chart, part.Source = shown.Kind, shown.Title, shown.Columns, shown.Rows, shown.Chart, shown.HTML
		for _, item := range shown.Items {
			part.Items = append(part.Items, AssistantNamed{Type: item.Type, ID: item.ID})
		}
		if err := v.person.nameAssistantItems(part.Items); err != nil {
			return err
		}
		answer.Saves = answer.Saves || shown.Kind != AssistantOutputHTML
		answer.Parts = append(answer.Parts, part)
	}
	return nil
}

// NewAssistantFileView says what the page needs of a file.
func NewAssistantFileView(f models.AssistantFile) AssistantFileView {
	return AssistantFileView{ID: f.ID, Name: f.Name, Kind: f.Kind, Size: f.Size, URL: f.URL, ResourceID: f.ResourceID}
}

// nameAssistantItems fills in the names that the person sees, and marks what is gone. A
// gone item keeps the name it came with.
func (ctx *MahresourcesContext) nameAssistantItems(items []AssistantNamed) error {
	for kind, model := range map[string]any{
		models.AssistantAccessGroup: &models.Group{}, models.AssistantAccessNote: &models.Note{},
		models.AssistantAccessResource: &models.Resource{}, models.AssistantAccessTag: &models.Tag{},
	} {
		var ids []uint
		for _, item := range items {
			if item.Type == kind {
				ids = append(ids, item.ID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		var rows []struct {
			ID   uint
			Name string
		}
		if err := ctx.db.Model(model).Select("id", "name").Where("id IN ?", ids).Find(&rows).Error; err != nil {
			return err
		}
		names := make(map[uint]string, len(rows))
		for _, row := range rows {
			names[row.ID] = row.Name
		}
		for i := range items {
			if items[i].Type == kind {
				name, found := names[items[i].ID]
				if items[i].Gone = !found; found {
					items[i].Name = name
				}
			}
		}
	}
	return nil
}

func (ctx *MahresourcesContext) assistantNamed(kind string, id uint) (*AssistantNamed, error) {
	one := []AssistantNamed{{Type: kind, ID: id}}
	return &one[0], ctx.nameAssistantItems(one)
}

func (v *assistantViewer) card(r models.AssistantRequest) (*AssistantCard, error) {
	card := &AssistantCard{ID: r.ID, Kind: r.Kind, Status: r.Status, Problem: r.Problem, Domain: r.Domain, DomainWide: r.DomainWide}
	var result AssistantResult
	if r.Result != "" {
		if err := json.Unmarshal([]byte(r.Result), &result); err != nil {
			return nil, err
		}
	}
	card.Answers, card.Notice = result.Answers, result.Notice
	for _, id := range result.Files {
		if f, known := v.files[id]; known {
			card.Loaded = append(card.Loaded, f)
		}
	}
	if result.Item != nil {
		named := []AssistantNamed{{Type: result.Item.Kind, ID: result.Item.ID, Name: result.Item.Name}}
		if err := v.person.nameAssistantItems(named); err != nil {
			return nil, err
		}
		card.Item = &named[0]
	}
	switch r.Kind {
	case models.AssistantRequestQuestions:
		var p AssistantQuestions
		if err := json.Unmarshal([]byte(r.Payload), &p); err != nil {
			return nil, err
		}
		card.Questions = p.Questions
	case models.AssistantRequestURL:
		var p AssistantLink
		if err := json.Unmarshal([]byte(r.Payload), &p); err != nil {
			return nil, err
		}
		card.URL, card.Reason = p.URL, p.Reason
	case models.AssistantRequestDefinition:
		return card, v.definition(card, r)
	default:
		return card, v.proposal(card, r)
	}
	return card, nil
}

// field is a field of a new item (before nil) or a change of one.
func (v *assistantViewer) field(label string, before *string, after string, markdown bool) AssistantCardField {
	f := AssistantCardField{Label: label, Before: before, Text: after}
	switch {
	case before == nil && markdown:
		f.HTML, f.Source, f.Text = v.render(after), after, ""
	case before != nil && (markdown || strings.Contains(*before+after, "\n") || len(*before)+len(after) > 200):
		f.Diff, f.Before, f.Text = models.DiffLines(*before, after), nil, ""
	}
	return f
}

func (v *assistantViewer) proposal(card *AssistantCard, r models.AssistantRequest) error {
	var p AssistantProposal
	if err := json.Unmarshal([]byte(r.Payload), &p); err != nil {
		return err
	}
	var base AssistantBase
	edit := r.Kind == models.AssistantRequestEdit
	if edit {
		if err := json.Unmarshal([]byte(r.Base), &base); err != nil {
			return err
		}
		subject, err := v.person.assistantNamed(p.Type, p.ID)
		if err != nil {
			return err
		}
		card.Subject = subject
	} else {
		card.Subject = &AssistantNamed{Type: p.Type, Name: orZero(p.Name)}
	}

	// was is what a field held, nil for a new item, which held nothing.
	was := func(before *string) *string {
		if !edit {
			return nil
		}
		text := orZero(before)
		return &text
	}
	if edit && p.Name != nil {
		card.Fields = append(card.Fields, v.field("Name", was(base.Name), *p.Name, false))
	}
	if p.TypeID != nil {
		carrier := assistantCarrierOf[p.Type]
		name := func(id uint) (string, error) {
			if id == 0 {
				return "None", nil
			}
			var names []string
			err := v.person.db.Model(newTemplateCarrier(carrier)).Where("id = ?", id).Limit(1).Pluck("name", &names).Error
			if err != nil || len(names) == 0 {
				return fmt.Sprintf("%d, which does not exist any more", id), err
			}
			return names[0], nil
		}
		now, err := name(*p.TypeID)
		if err != nil {
			return err
		}
		before, err := name(orZero(base.TypeID))
		if err != nil {
			return err
		}
		card.Fields = append(card.Fields, v.field(assistantTypeLabels[p.Type], was(&before), now, false))
	}
	for _, f := range []struct {
		label       string
		before, now *string
		markdown    bool
	}{
		{"Address", base.URL, p.URL, false}, {"Start", base.StartDate, p.StartDate, false}, {"End", base.EndDate, p.EndDate, false},
		{"Description", base.Description, p.Description, true},
	} {
		if f.now != nil {
			card.Fields = append(card.Fields, v.field(f.label, was(f.before), *f.now, f.markdown))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(p.Metadata)) {
		before := assistantJSONText(base.Metadata[key])
		card.Fields = append(card.Fields, v.field("Metadata: "+key, was(&before), assistantJSONText(p.Metadata[key]), false))
	}
	for _, key := range p.MetadataRemove {
		before := assistantJSONText(base.Metadata[key])
		card.Fields = append(card.Fields, v.field("Metadata: "+key+" (removed)", &before, "", false))
	}
	if err := v.blocks(card, p, base); err != nil {
		return err
	}

	open := r.Status == models.AssistantRequestOpen
	for _, name := range p.Tags {
		tag := AssistantCardTag{Name: name}
		if open {
			known, err := v.person.assistantKnownTag(name)
			if err != nil {
				return err
			}
			tag.New = known == nil
		}
		card.Tags = append(card.Tags, tag)
	}
	for _, name := range p.TagsRemove {
		card.Tags = append(card.Tags, AssistantCardTag{Name: name, Removed: true})
	}
	// To save a text links the items that it mentions.
	texts := append(draftTexts(p.Blocks), orZero(p.Description))
	for _, change := range p.BlocksChange {
		texts = append(texts, assistantBlockText("text", change.Content))
	}
	before := []string{orZero(base.Description)}
	for _, content := range base.Blocks {
		before = append(before, assistantBlockText("text", content))
	}
	there := mentions.Parse(strings.Join(before, "\n"))
	added := slices.Clone(p.Links)
	for _, m := range mentions.Parse(strings.Join(texts, "\n")) {
		item := AssistantItem{Type: m.Type, ID: m.ID}
		if assistantPlurals[m.Type] != "" && !slices.Contains(added, item) &&
			!slices.ContainsFunc(there, func(t mentions.Mention) bool { return t.Type == m.Type && t.ID == m.ID }) {
			added = append(added, item)
		}
	}
	links := make([]AssistantNamed, 0, len(added)+len(p.LinksRemove))
	for _, link := range slices.Concat(added, p.LinksRemove) {
		links = append(links, AssistantNamed{Type: link.Type, ID: link.ID})
	}
	if err := v.person.nameAssistantItems(links); err != nil {
		return err
	}
	for i, link := range links {
		card.Links = append(card.Links, AssistantCardLink{AssistantNamed: link, Removed: i >= len(added)})
	}
	for _, id := range p.Files {
		if f, known := v.files[id]; known {
			card.Files = append(card.Files, f)
		}
	}
	if p.OwnerID != 0 {
		owner, err := v.person.assistantNamed(models.AssistantAccessGroup, p.OwnerID)
		if err != nil {
			return err
		}
		card.Owner = owner
	}
	card.OwnerNeeded = !edit && v.person.isScopedPrincipal()
	if open {
		card.Warnings = assistantWarnings(texts...)
	}
	return nil
}

// blocks adds the blocks of a note: new ones as they will look, changed and removed ones
// as the lines that change.
func (v *assistantViewer) blocks(card *AssistantCard, p AssistantProposal, base AssistantBase) error {
	for _, b := range p.Blocks {
		field := AssistantCardField{Label: assistantBlockLabel(b.Type)}
		switch b.Type {
		case "text":
			field.Source = assistantBlockText(b.Type, b.Content)
			field.HTML = v.render(field.Source)
		case "table":
			columns, rows, err := assistantTableOf(b.Content)
			if err != nil {
				return err
			}
			field.Columns, field.Rows = columns, rows
		default:
			lines, err := v.blockLines(b.Content)
			if err != nil {
				return err
			}
			field.Text = lines
		}
		card.Fields = append(card.Fields, field)
	}
	change := func(id uint, label string, after json.RawMessage) error {
		before, err := v.blockLines(base.Blocks[id])
		if err != nil {
			return err
		}
		now, err := v.blockLines(after)
		if err != nil {
			return err
		}
		card.Fields = append(card.Fields, AssistantCardField{Label: label, Diff: models.DiffLines(before, now)})
		return nil
	}
	for _, c := range p.BlocksChange {
		if err := change(c.ID, "Changed block", c.Content); err != nil {
			return err
		}
	}
	for _, id := range p.BlocksRemove {
		if err := change(id, "Removed block", nil); err != nil {
			return err
		}
	}
	return nil
}

func assistantBlockLabel(kind string) string {
	switch kind {
	case "todos":
		return "To-dos"
	case "references":
		return "Groups"
	case "gallery":
		return "Pictures"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

// blockLines is the content of any block in lines to read.
func (v *assistantViewer) blockLines(content json.RawMessage) (string, error) {
	if len(content) == 0 {
		return "", nil
	}
	var c struct {
		Text  *string `json:"text"`
		Level int     `json:"level"`
		Items []struct {
			Label string `json:"label"`
		} `json:"items"`
		ResourceIDs []uint          `json:"resourceIds"`
		GroupIDs    []uint          `json:"groupIds"`
		Columns     json.RawMessage `json:"columns"`
	}
	if err := json.Unmarshal(content, &c); err != nil {
		return assistantJSONText(content), nil // a block of another shape
	}
	var lines []string
	named := func(kind string, ids []uint) error {
		items := make([]AssistantNamed, len(ids))
		for i, id := range ids {
			items[i] = AssistantNamed{Type: kind, ID: id}
		}
		if err := v.person.nameAssistantItems(items); err != nil {
			return err
		}
		for _, item := range items {
			if item.Gone {
				item.Name = fmt.Sprintf("%s %d, which is not there", kind, item.ID)
			}
			lines = append(lines, item.Name)
		}
		return nil
	}
	switch {
	case c.Text != nil && c.Level > 0:
		return strings.Repeat("#", min(c.Level, 6)) + " " + *c.Text, nil
	case c.Text != nil:
		return *c.Text, nil
	case c.Items != nil:
		for _, item := range c.Items {
			lines = append(lines, "☐ "+item.Label)
		}
	case c.ResourceIDs != nil:
		if err := named(models.AssistantAccessResource, c.ResourceIDs); err != nil {
			return "", err
		}
	case c.GroupIDs != nil:
		if err := named(models.AssistantAccessGroup, c.GroupIDs); err != nil {
			return "", err
		}
	case c.Columns != nil:
		columns, rows, err := assistantTableOf(content)
		if err != nil {
			return assistantJSONText(content), nil
		}
		lines = append(lines, strings.Join(columns, " | "))
		for _, row := range rows {
			cells := make([]string, len(row))
			for i, cell := range row {
				if cell != nil {
					cells[i] = fmt.Sprint(cell)
				}
			}
			lines = append(lines, strings.Join(cells, " | "))
		}
	default:
		if string(content) != "{}" {
			return assistantJSONText(content), nil
		}
	}
	return strings.Join(lines, "\n"), nil
}

// assistantTableOf reads a table block back into cells.
func assistantTableOf(content json.RawMessage) (columns []string, rows [][]any, err error) {
	var c struct {
		Columns []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"columns"`
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(content, &c); err != nil {
		return nil, nil, err
	}
	for _, column := range c.Columns {
		columns = append(columns, column.Label)
	}
	for _, row := range c.Rows {
		cells := make([]any, len(c.Columns))
		for i, column := range c.Columns {
			cells[i] = row[column.ID]
		}
		rows = append(rows, cells)
	}
	return columns, rows, nil
}

func (v *assistantViewer) definition(card *AssistantCard, r models.AssistantRequest) error {
	var p, base AssistantDefinition
	if err := json.Unmarshal([]byte(r.Payload), &p); err != nil {
		return err
	}
	if r.Base != "" {
		if err := json.Unmarshal([]byte(r.Base), &base); err != nil {
			return err
		}
	}
	known := assistantCarriers[p.Kind]
	card.Subject = &AssistantNamed{Type: p.Kind, ID: p.ID, Name: orZero(p.Name)}
	if p.ID != 0 {
		var names []string
		if err := v.person.db.Model(newTemplateCarrier(known.carrier)).Where("id = ?", p.ID).Limit(1).Pluck("name", &names).Error; err != nil {
			return err
		}
		if card.Subject.Gone = len(names) == 0; !card.Subject.Gone {
			card.Subject.Name = names[0]
		}
		if p.Name != nil {
			before := orZero(base.Name)
			card.Fields = append(card.Fields, v.field("Name", &before, *p.Name, false))
		}
	}
	if p.Description != nil {
		var before *string
		if p.ID != 0 {
			text := orZero(base.Description)
			before = &text
		}
		card.Fields = append(card.Fields, v.field("Description", before, *p.Description, false))
	}
	// Fields that are not proposed are in neither, and so show no change.
	if base.Fields == nil {
		base.Fields = models.TemplateSnapshot{}
	}
	for _, slot := range models.DiffTemplateSnapshots(known.carrier, base.Fields, p.Fields) {
		for _, f := range slot.Fields {
			card.Fields = append(card.Fields, AssistantCardField{Label: f.Field, Code: true, Diff: f.Hunks})
		}
	}
	return nil
}
