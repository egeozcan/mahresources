package application_context

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mahresources/mentions"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/shortcodes"
)

// Keeping what the assistant wrote or showed, which the person does by themselves.

// AssistantSave says what to keep of a chat, and where.
type AssistantSave struct {
	// MessageID is a message of the assistant's. Its whole answer is meant, or only what
	// CallID showed.
	MessageID uint   `json:"messageId"`
	CallID    string `json:"callId"`
	Name      string `json:"name"`
	OwnerID   uint   `json:"ownerId"`
	// Anyway says that the person has read the warnings.
	Anyway bool `json:"anyway"`
}

// SaveAssistantAnswer makes a note of an answer: its text, tables and the numbers of its
// charts as blocks. A page of HTML becomes a note app.
func (ctx *MahresourcesContext) SaveAssistantAnswer(chatID uint, in AssistantSave) (AssistantItem, error) {
	none := AssistantItem{}
	t, err := ctx.AssistantTranscript(chatID)
	if err != nil {
		return none, err
	}
	at := slices.IndexFunc(t.Messages, func(m AssistantMessage) bool { return m.ID == in.MessageID && m.Role == models.AssistantRoleAssistant })
	if at < 0 {
		return none, ErrAssistantChatGone
	}
	// An answer is everything between two messages of the person.
	from, to := at, at+1
	for from > 0 && t.Messages[from-1].Role != models.AssistantRoleUser {
		from--
	}
	for to < len(t.Messages) && t.Messages[to].Role != models.AssistantRoleUser {
		to++
	}
	var blocks []AssistantDraftBlock
	add := func(kind string, content any) error {
		encoded, err := json.Marshal(content)
		blocks = append(blocks, AssistantDraftBlock{Type: kind, Content: encoded})
		return err
	}
	title := ""
	for _, m := range t.Messages[from:to] {
		if text := strings.TrimSpace(m.Content.Text); in.CallID == "" && m.Role == models.AssistantRoleAssistant && text != "" {
			if err := add("text", map[string]string{"text": text}); err != nil {
				return none, err
			}
		}
		for _, call := range m.Content.Calls {
			if in.CallID != "" && in.CallID != call.ID {
				continue
			}
			out, err := ParseAssistantOutput(call.Name, call.Arguments)
			if out == nil || err != nil {
				continue // another tool, or a call that was refused
			}
			if out.Kind == AssistantOutputHTML {
				if in.CallID != "" {
					return ctx.saveAssistantPage(out, in)
				}
				continue
			}
			if title == "" {
				title = out.Title
			}
			if out.Title != "" {
				if err := add("heading", map[string]any{"text": out.Title, "level": 2}); err != nil {
					return none, err
				}
			}
			if out.Kind == AssistantOutputEntities {
				list, err := ctx.assistantMentions(out.Items)
				if err == nil {
					err = add("text", map[string]string{"text": list})
				}
				if err != nil {
					return none, err
				}
				continue
			}
			table, err := assistantTableBlock(out.Columns, out.Rows)
			if err != nil {
				return none, err
			}
			blocks = append(blocks, AssistantDraftBlock{Type: "table", Content: table})
		}
	}
	if len(blocks) == 0 {
		return none, pluginAgentRefusal("There is nothing to save in this answer.")
	}
	if err := ctx.dropForeignMentions(t, blocks); err != nil {
		return none, err
	}
	if warnings := assistantWarnings(draftTexts(blocks)...); len(warnings) > 0 && !in.Anyway {
		return none, assistantProblem(AssistantConfirm, "%s", strings.Join(warnings, " "))
	}
	if in.OwnerID == 0 && ctx.isScopedPrincipal() {
		return none, pluginAgentRefusal("Choose the group it goes in.")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if name = title; name == "" {
			name = t.Chat.Title
		}
	}
	note, err := ctx.writeAssistantNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: name, OwnerId: in.OwnerID}}, AssistantProposal{Blocks: blocks}, nil, nil)
	if err != nil {
		return none, pluginAgentRefusal("%v", err)
	}
	return AssistantItem{models.AssistantAccessNote, note.ID}, nil
}

func (ctx *MahresourcesContext) saveAssistantPage(out *AssistantOutput, in AssistantSave) (AssistantItem, error) {
	made, err := ctx.CreateNoteApp(CreateNoteAppInput{Name: in.Name, OwnerID: in.OwnerID, Title: out.Title, HTML: out.HTML})
	if err != nil {
		return AssistantItem{}, pluginAgentRefusal("%s", err.Error())
	}
	return AssistantItem{models.AssistantAccessNote, made.NoteID}, nil
}

// dropForeignMentions leaves the plain name of every mention of what the chat cannot read.
// A mention becomes a link when it is saved, by which the chat could come to read more, and
// Markdown has places for it where the person does not see it.
func (ctx *MahresourcesContext) dropForeignMentions(t *AssistantTranscript, blocks []AssistantDraftBlock) error {
	reach, err := ctx.bindAssistantReach(ctx.callerContext(), assistantItems(t.Access))
	if err != nil {
		return err
	}
	for i, b := range blocks {
		if b.Type != "text" {
			continue
		}
		text := mentions.ReplaceAll(assistantBlockText(b.Type, b.Content), func(m mentions.Mention) string {
			seen, readErr := false, error(nil)
			if assistantPlurals[m.Type] != "" {
				seen, readErr = reach.sees(m.Type, m.ID)
			}
			if err = errors.Join(err, readErr); seen {
				return m.OriginalMatch
			}
			return m.Name
		})
		encoded, encodeErr := json.Marshal(map[string]string{"text": text})
		if err = errors.Join(err, encodeErr); err != nil {
			return err
		}
		blocks[i].Content = encoded
	}
	return nil
}

// assistantMentions is a list of items in the form that a note shows and links.
func (ctx *MahresourcesContext) assistantMentions(items []AssistantItem) (string, error) {
	var lines []string
	for _, item := range items {
		name, err := ctx.assistantAccessName(AssistantAccessItem{Kind: item.Type, ID: item.ID})
		if errors.Is(err, ErrAssistantAccessUnavailable) {
			continue
		}
		if err != nil {
			return "", err
		}
		name = strings.NewReplacer("[", "(", "]", ")", "\n", " ").Replace(name)
		lines = append(lines, fmt.Sprintf("- @[%s:%d:%s]", item.Type, item.ID, name))
	}
	return strings.Join(lines, "\n"), nil
}

func draftTexts(blocks []AssistantDraftBlock) []string {
	var texts []string
	for _, b := range blocks {
		texts = append(texts, assistantBlockText(b.Type, b.Content))
	}
	return texts
}

// What loads nothing when a text is shown, whoever wrote it: a picture of this application,
// an address in angle brackets, and elements without attributes. Whatever else looks like a
// picture or like HTML may load something.
var assistantHarmless = regexp.MustCompile(`(?i)!\[[^\[\]]*\]\(/[a-z0-9_][^\s()<>\\]*(?:\s+"[^"]*")?\)|<https?://[^\s<>]*>|` +
	`</?(?:b|i|u|s|em|strong|del|ins|mark|small|sub|sup|kbd|code|pre|br|hr|p|blockquote|ul|ol|li|h[1-6]|table|thead|tbody|tr|td|th|details|summary)\s*/?>`)

var (
	assistantPicture = regexp.MustCompile(`!\[|<[a-zA-Z/!?]`)
	assistantAddress = regexp.MustCompile(`(?i)(?:https?:)?//(?:[^\s/@()<>]*@)?([a-z0-9][a-z0-9.-]*\.[a-z0-9-]+)`)
)

// assistantWarnings says what a text would do beside being read, once it is stored: in
// the chat shortcodes do not run and nothing is loaded from other sites, and in an item
// both happen.
func assistantWarnings(texts ...string) []string {
	var names, hosts []string
	loads := false
	once := func(list []string, s string) []string {
		if slices.Contains(list, s) {
			return list
		}
		return append(list, s)
	}
	for _, text := range texts {
		for _, code := range shortcodes.Parse(text) {
			names = once(names, "["+code.Name+"]")
		}
		if assistantPicture.MatchString(assistantHarmless.ReplaceAllString(text, " ")) {
			loads = true
			for _, match := range assistantAddress.FindAllStringSubmatch(text, -1) {
				hosts = once(hosts, strings.ToLower(match[1]))
			}
		}
	}
	var warnings []string
	if len(names) > 0 {
		warnings = append(warnings, fmt.Sprintf("The text has shortcodes, which run when it is shown: %s.", strings.Join(names, ", ")))
	}
	if loads {
		where := ""
		if len(hosts) > 0 {
			where = " The sites named in it: " + strings.Join(hosts[:min(len(hosts), 10)], ", ") + "."
		}
		warnings = append(warnings, "The text has a picture or HTML that may load something from another site when it is shown."+where)
	}
	return warnings
}
