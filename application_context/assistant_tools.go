package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"unicode/utf8"

	"mahresources/models"
)

// The tools of the assistant. Everything that reads the library reads it through the
// reach (assistant_access.go), and nothing here changes it: what the assistant wants to
// have changed is a card (models.AssistantRequest).

// assistantDesk is what the tools work with for one call. person is the account the chat
// belongs to. It is for the person's chat and for resolving the reach, and never for
// answering the assistant.
type assistantDesk struct {
	person      *MahresourcesContext
	reach       *assistantReach
	transcript  *AssistantTranscript
	destination aiDestination
	settings    *RuntimeSettings
	templates   AssistantTemplates
}

// assistantTool is one tool. run answers what the assistant is told.
type assistantTool struct {
	ToolSpec
	run func(ctx context.Context, arguments string) (assistantAnswer, error)
}

// assistantAnswer is what comes of a call.
type assistantAnswer struct {
	// Label says to the person what was done.
	Label string
	// Text goes to the assistant as it is, Material inside a fence.
	Text, Material string
	// Part is which piece of a long Material is wanted, from 1.
	Part  int
	Files []uint
	// Card asks the person for something and ends the turn.
	Card *models.AssistantRequest
}

// assistantRefusal is a failure the assistant reads and can act on.
type assistantRefusal string

func (r assistantRefusal) Error() string { return string(r) }

func refuseAssistant(format string, args ...any) error {
	return assistantRefusal(fmt.Sprintf(format, args...))
}

// errAssistantUnavailable answers for what does not exist and for what was not added
// alike, so that the one cannot be told from the other.
const errAssistantUnavailable = assistantRefusal("Not in this chat.")

const (
	assistantResultBytes   = 48 << 10
	assistantArgumentBytes = 512 << 10
	assistantPage          = 50
)

// assistantParameters is the JSON Schema of a tool's arguments.
func assistantParameters(required []string, properties map[string]any) json.RawMessage {
	schema := map[string]any{"type": "object", "additionalProperties": false, "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	encoded, _ := json.Marshal(schema) // maps of strings always encode
	return encoded
}

func assistantText(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func assistantNumber(description string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 0, "description": description}
}

func assistantChoice(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": description}
}

// assistantArguments decodes a call's arguments strictly: an argument that does not
// exist is a mistake the assistant can put right.
func assistantArguments(raw string, into any) error {
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return refuseAssistant("The arguments cannot be read: %v", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return refuseAssistant("The arguments must be one JSON object.")
	}
	return nil
}

// assistantRun makes a tool of a function with typed arguments.
func assistantRun[T any](run func(ctx context.Context, in T) (assistantAnswer, error)) func(context.Context, string) (assistantAnswer, error) {
	return func(ctx context.Context, raw string) (assistantAnswer, error) {
		var in T
		if err := assistantArguments(raw, &in); err != nil {
			return assistantAnswer{}, err
		}
		return run(ctx, in)
	}
}

// tools lists what the assistant may call in this step.
func (d *assistantDesk) tools() []assistantTool {
	return slices.Concat(d.readTools(), d.showTools(), []assistantTool{d.askTool(), d.linkTool()}, d.proposalTools(), d.definitionTools())
}

func assistantToolSpecs(tools []assistantTool) []ToolSpec {
	specs := make([]ToolSpec, len(tools))
	for i, tool := range tools {
		specs[i] = tool.ToolSpec
	}
	return specs
}

// call runs one call. Every call gets a result, whatever goes wrong in it.
func (d *assistantDesk) call(ctx context.Context, tools []assistantTool, call ToolCall) (AssistantToolResult, *models.AssistantRequest) {
	result := AssistantToolResult{CallID: call.ID}
	refuse := func(message string) (AssistantToolResult, *models.AssistantRequest) {
		result.Text, result.IsError = ToolErrorResult(message).Text, true
		return result, nil
	}
	var tool *assistantTool
	for i := range tools {
		if tools[i].Name == call.Name {
			tool = &tools[i]
		}
	}
	switch {
	case tool == nil:
		return refuse(fmt.Sprintf("There is no tool %q.", call.Name))
	case call.Incomplete:
		return refuse("This call was cut off at the limit of one answer. Ask for less at once.")
	case len(call.Arguments) > assistantArgumentBytes:
		return refuse("The arguments are too long.")
	}
	answer, err := tool.run(ctx, call.Arguments)
	if err != nil {
		var refusal assistantRefusal
		var problem *PluginAgentProblem
		switch {
		case errors.As(err, &refusal):
			return refuse(refusal.Error())
		case errors.As(err, &problem):
			return refuse(problem.Message)
		case ctx.Err() == nil:
			log.Printf("assistant: chat %d: tool %s: %v", d.transcript.Chat.ID, call.Name, err)
		}
		return refuse("This did not work, because of a problem of the application.")
	}
	result.Label, result.Files = answer.Label, answer.Files
	if answer.Card != nil {
		return result, answer.Card
	}
	result.Text = answer.Text
	if answer.Material != "" {
		piece, notice := assistantPiece(answer.Material, answer.Part)
		if piece == "" {
			return refuse("There is no such part.")
		}
		result.Text = strings.TrimSpace(strings.Join(append(referenceBlock(call.Name, piece), notice, answer.Text), "\n"))
	}
	if result.Text == "" {
		result.Text = "Done."
	}
	return result, nil
}

// assistantPiece cuts a long text into parts and answers one of them.
func assistantPiece(text string, part int) (piece, notice string) {
	part = max(part, 1)
	total := 0
	for len(text) > 0 {
		end := min(len(text), assistantResultBytes)
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end--
		}
		if total++; total == part {
			piece = text[:end]
		}
		text = text[end:]
	}
	if total > 1 && piece != "" {
		notice = fmt.Sprintf("This is part %d of %d.", part, total)
	}
	return piece, notice
}

// assistantTagRule is which tag names the assistant may list, beside those on what it
// can read: all of them, or the allowed ones.
func assistantTagRule(settings *RuntimeSettings) (all bool, allowed []uint) {
	if settings == nil {
		return false, nil
	}
	if raw, ok := settings.getRaw(settingAIAssistantAllTags); ok {
		n, _ := raw.(int)
		all = n == 1
	}
	if raw, ok := settings.getRaw(settingAIAssistantTags); ok {
		list, _ := raw.(string)
		allowed, _ = parseAITagList(list)
	}
	return all, allowed
}

// assistantCarriers are the three kinds of types, under the names the assistant uses.
var assistantCarriers = map[string]struct {
	carrier, one, many, holds string
}{
	"category":          {models.TemplateCarrierCategory, "category", "categories", "group"},
	"resource_category": {models.TemplateCarrierResourceCategory, "resource category", "resource categories", "resource"},
	"note_type":         {models.TemplateCarrierNoteType, "note type", "note types", "note"},
}

// containsFold is a condition for text anywhere in column, whatever its case. Both sides
// go through the database's LOWER, which on SQLite knows only ASCII.
func containsFold(column, text string) (condition string, arg any) {
	return "LOWER(CAST(" + column + ` AS TEXT)) LIKE LOWER(?) ESCAPE '\'`, "%" + likeLiteral.Replace(text) + "%"
}
