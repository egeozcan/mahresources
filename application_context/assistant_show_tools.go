package application_context

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/mrql"
)

// What the assistant shows beside its text. Nothing of it is stored twice: a shown thing
// is the call that showed it, read again by ParseAssistantOutput.

const (
	assistantMaxColumns   = 30
	assistantMaxRows      = 1000
	assistantMaxChartRows = 500
	assistantMaxMeasures  = 6
	assistantMaxShown     = 50
	assistantMaxCell      = 2000 // characters
)

// Values of AssistantOutput.Kind, and after "show_" the names of the tools.
const (
	AssistantOutputTable    = "table"
	AssistantOutputChart    = "chart"
	AssistantOutputHTML     = "html"
	AssistantOutputEntities = "entities"
)

// AssistantOutput is a table, a chart, a page of HTML or a list of items.
type AssistantOutput struct {
	Kind  string
	Title string
	// Columns and Rows are the cells of a table, and of a chart with its labels first. A
	// cell is a string, a number, true, false or nil.
	Columns []string
	Rows    [][]any
	// Chart says what the columns of a chart are, as the charts of MRQL take it.
	Chart []mrql.ColumnInfo
	HTML  string
	Items []AssistantItem
}

// AssistantItem names a group, note or resource.
type AssistantItem struct {
	Type string `json:"type"`
	ID   uint   `json:"id"`
}

func (d *assistantDesk) showTools() []assistantTool {
	title := assistantText("A short title.")
	cell := map[string]any{"type": []string{"string", "number", "boolean", "null"}}
	rows := map[string]any{"type": "array", "items": map[string]any{"type": "array", "items": cell}}
	show := func(name, description string, required []string, properties map[string]any) assistantTool {
		return assistantTool{ToolSpec{"show_" + name, description, assistantParameters(required, properties)}, func(_ context.Context, raw string) (assistantAnswer, error) {
			out, err := ParseAssistantOutput("show_"+name, raw)
			if err != nil {
				return assistantAnswer{}, err
			}
			for _, item := range out.Items {
				if visible, err := d.reach.sees(item.Type, item.ID); err != nil {
					return assistantAnswer{}, err
				} else if !visible {
					return assistantAnswer{}, refuseAssistant("The %s %d is not in this chat.", item.Type, item.ID)
				}
			}
			return assistantAnswer{Text: "It is shown to the person."}, nil
		}}
	}
	return []assistantTool{
		show(AssistantOutputTable, "Show a table, which the person can sort, download and save.", []string{"columns", "rows"}, map[string]any{
			"title":   title,
			"columns": map[string]any{"type": "array", "items": assistantText("The heading of a column.")},
			"rows":    withDescription(rows, "The rows, each with one cell a column. Cells are plain text or numbers, not Markdown."),
		}),
		show(AssistantOutputChart, "Show a chart of one or more measures over the same labels: bars for names, a line in time for dates. The person also gets its numbers as a table.",
			[]string{"label", "measures", "rows"}, map[string]any{
				"title":  title,
				"label":  assistantText("What the labels are, for instance Month."),
				"period": assistantChoice("Only if the labels are dates: how long each one is. Labels are then YYYY-MM-DD for a day or for the Monday of a week, YYYY-MM for a month, YYYY for a year.", "day", "week", "month", "year"),
				"measures": map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"name"}, "properties": map[string]any{
					"name": assistantText("What is measured."),
					"unit": assistantChoice("Only if it is one of these.", "bytes", "percent"),
				}}},
				"rows": withDescription(rows, "The rows, each with its label first and then a number for every measure."),
			}),
		show(AssistantOutputHTML, "Show a small page of HTML with its own CSS, for what a table, chart or text cannot do. In the chat it is a still picture: scripts do not run. "+
			"The person can save it as a note app, where its scripts run. Write a fragment without html, head or body tags, and load nothing from other sites.",
			[]string{"title", "html"}, map[string]any{
				"title": title, "html": assistantText("The fragment, with style and script elements in it."),
			}),
		show(AssistantOutputEntities, "Show groups, notes and resources of this chat as a list with their pictures and links.", []string{"items"}, map[string]any{
			"title": title,
			"items": map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"type", "id"}, "properties": map[string]any{
				"type": assistantChoice("What it is.", "group", "note", "resource"), "id": assistantNumber("Its id."),
			}}},
		}),
	}
}

func withDescription(schema map[string]any, description string) map[string]any {
	described := map[string]any{"description": description}
	for key, value := range schema {
		described[key] = value
	}
	return described
}

// ParseAssistantOutput reads what a call of a show_ tool shows, or answers nil for
// another tool. Its errors are for the assistant.
func ParseAssistantOutput(tool, arguments string) (*AssistantOutput, error) {
	kind, shows := strings.CutPrefix(tool, "show_")
	if !shows {
		return nil, nil
	}
	out := &AssistantOutput{Kind: kind}
	switch kind {
	case AssistantOutputTable:
		var in struct {
			Title   string   `json:"title"`
			Columns []string `json:"columns"`
			Rows    [][]any  `json:"rows"`
		}
		if err := assistantArguments(arguments, &in); err != nil {
			return nil, err
		}
		out.Title, out.Columns, out.Rows = in.Title, in.Columns, in.Rows
		if err := checkAssistantRows(out.Columns, out.Rows, assistantMaxColumns, assistantMaxRows); err != nil {
			return nil, err
		}
	case AssistantOutputChart:
		if err := parseAssistantChart(arguments, out); err != nil {
			return nil, err
		}
	case AssistantOutputHTML:
		var in struct {
			Title string `json:"title"`
			HTML  string `json:"html"`
		}
		if err := assistantArguments(arguments, &in); err != nil {
			return nil, err
		}
		out.Title, out.HTML = in.Title, in.HTML
		// The rules of a note app, so that what is shown can be saved.
		content, err := json.Marshal(map[string]string{"title": in.Title, "html": in.HTML})
		if err != nil {
			return nil, err
		}
		lint, err := LintNoteAppContent(content, nil, false)
		if err != nil {
			return nil, refuseAssistant("This cannot be shown: %v", err)
		}
		if lint.HasErrors() {
			return nil, refuseAssistant("This cannot be shown: %v", &NoteAppLintError{Errors: lint.Errors})
		}
	case AssistantOutputEntities:
		var in struct {
			Title string          `json:"title"`
			Items []AssistantItem `json:"items"`
		}
		if err := assistantArguments(arguments, &in); err != nil {
			return nil, err
		}
		out.Title, out.Items = in.Title, in.Items
		if n := len(out.Items); n == 0 || n > assistantMaxShown {
			return nil, refuseAssistant("Show 1 to %d items at once.", assistantMaxShown)
		}
		for _, item := range out.Items {
			if err := knownAssistantKind(item.Type); err != nil {
				return nil, err
			}
		}
	default:
		return nil, refuseAssistant("There is no tool %q.", tool)
	}
	if utf8.RuneCountInString(out.Title) > block_types.AppMaxTitleChars {
		return nil, refuseAssistant("The title is longer than %d characters.", block_types.AppMaxTitleChars)
	}
	return out, nil
}

func parseAssistantChart(arguments string, out *AssistantOutput) error {
	var in struct {
		Title    string `json:"title"`
		Label    string `json:"label"`
		Period   string `json:"period"`
		Measures []struct {
			Name string `json:"name"`
			Unit string `json:"unit"`
		} `json:"measures"`
		Rows [][]any `json:"rows"`
	}
	if err := assistantArguments(arguments, &in); err != nil {
		return err
	}
	if n := len(in.Measures); n == 0 || n > assistantMaxMeasures {
		return refuseAssistant("A chart has 1 to %d measures.", assistantMaxMeasures)
	}
	key := mrql.ColumnInfo{Name: in.Label, Role: "key", Kind: "category"}
	if in.Period != "" {
		if !slices.Contains([]string{"day", "week", "month", "year"}, in.Period) {
			return refuseAssistant("period must be day, week, month or year.")
		}
		key.Kind, key.Period = "date", in.Period
	}
	out.Title, out.Columns, out.Rows, out.Chart = in.Title, []string{in.Label}, in.Rows, []mrql.ColumnInfo{key}
	for _, m := range in.Measures {
		if m.Unit != "" && m.Unit != "bytes" && m.Unit != "percent" {
			return refuseAssistant("unit must be bytes or percent, or left out.")
		}
		out.Columns = append(out.Columns, m.Name)
		out.Chart = append(out.Chart, mrql.ColumnInfo{Name: m.Name, Role: "aggregate", Kind: "number", Measure: "value", Unit: m.Unit})
	}
	if err := checkAssistantRows(out.Columns, out.Rows, assistantMaxMeasures+1, assistantMaxChartRows); err != nil {
		return err
	}
	for i, row := range out.Rows {
		switch label := row[0].(type) {
		case string:
		case float64:
			row[0] = MarshalToolJSON(label)
		default:
			return refuseAssistant("Row %d has no label.", i+1)
		}
		for _, value := range row[1:] {
			if _, number := value.(float64); !number && value != nil {
				return refuseAssistant("Row %d has something other than a number for a measure.", i+1)
			}
		}
	}
	return nil
}

func checkAssistantRows(columns []string, rows [][]any, maxColumns, maxRows int) error {
	switch {
	case len(columns) == 0 || len(columns) > maxColumns:
		return refuseAssistant("There must be 1 to %d columns.", maxColumns)
	case len(rows) == 0 || len(rows) > maxRows:
		return refuseAssistant("There must be 1 to %d rows, and there are %d.", maxRows, len(rows))
	}
	for i, column := range columns {
		if strings.TrimSpace(column) == "" || slices.Contains(columns[:i], column) {
			return refuseAssistant("Every column needs a name of its own.")
		}
	}
	for i, row := range rows {
		if len(row) != len(columns) {
			return refuseAssistant("Row %d has %d cells, and there are %d columns.", i+1, len(row), len(columns))
		}
		for _, cell := range row {
			switch value := cell.(type) {
			case nil, bool:
			case float64:
				if math.IsInf(value, 0) || math.IsNaN(value) {
					return refuseAssistant("Row %d has a number that is none.", i+1)
				}
			case string:
				if utf8.RuneCountInString(value) > assistantMaxCell {
					return refuseAssistant("Row %d has a cell of more than %d characters.", i+1, assistantMaxCell)
				}
			default:
				return refuseAssistant("Row %d has a cell that is neither text nor a number.", i+1)
			}
		}
	}
	return nil
}

// AssistantQuestion is one question of a card.
type AssistantQuestion struct {
	Question string   `json:"question"`
	Options  []string `json:"options,omitempty"`
	Multiple bool     `json:"multiple,omitempty"`
	// FreeText lets the person answer in their own words, instead of an option or
	// beside one. A question without options always does.
	FreeText bool `json:"free_text,omitempty"`
}

// AssistantQuestions is the payload of a card that asks questions.
type AssistantQuestions struct {
	Questions []AssistantQuestion `json:"questions"`
}

const (
	assistantMaxQuestions = 5
	assistantMaxOptions   = 12
	assistantMaxOption    = 300 // characters
	assistantMaxQuestion  = 1000
	assistantMaxReply     = 10_000
)

func (d *assistantDesk) askTool() assistantTool {
	return assistantTool{ToolSpec{"ask_questions", "Ask the person one or more questions at once, which they answer by choosing or in their own words. This ends your turn until they have answered. Put all you need to know now into one call.",
		assistantParameters([]string{"questions"}, map[string]any{
			"questions": map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"question"}, "properties": map[string]any{
				"question":  assistantText("The question, in the person's language."),
				"options":   map[string]any{"type": "array", "items": assistantText("An answer to choose."), "description": "Leave it out for an open question."},
				"multiple":  map[string]any{"type": "boolean", "description": "Whether more than one option can be chosen."},
				"free_text": map[string]any{"type": "boolean", "description": "Whether the person can also answer in their own words."},
			}}},
		})}, assistantRun(func(_ context.Context, in AssistantQuestions) (assistantAnswer, error) {
		if n := len(in.Questions); n == 0 || n > assistantMaxQuestions {
			return assistantAnswer{}, refuseAssistant("Ask 1 to %d questions at once.", assistantMaxQuestions)
		}
		for i := range in.Questions {
			q := &in.Questions[i]
			q.Question = strings.TrimSpace(q.Question)
			if n := utf8.RuneCountInString(q.Question); n == 0 || n > assistantMaxQuestion {
				return assistantAnswer{}, refuseAssistant("Question %d must have 1 to %d characters.", i+1, assistantMaxQuestion)
			}
			if len(q.Options) == 1 || len(q.Options) > assistantMaxOptions {
				return assistantAnswer{}, refuseAssistant("Question %d must have 2 to %d options, or none.", i+1, assistantMaxOptions)
			}
			for j, option := range q.Options {
				option = strings.TrimSpace(option)
				q.Options[j] = option
				if n := utf8.RuneCountInString(option); n == 0 || n > assistantMaxOption || slices.Contains(q.Options[:j], option) {
					return assistantAnswer{}, refuseAssistant("The options of question %d must differ and have 1 to %d characters.", i+1, assistantMaxOption)
				}
			}
			q.FreeText = q.FreeText || len(q.Options) == 0
			q.Multiple = q.Multiple && len(q.Options) > 0
		}
		return assistantCard(models.AssistantRequestQuestions, in)
	})}
}

// assistantCard is the answer of a tool that asks the person for something.
func assistantCard(kind string, payload any) (assistantAnswer, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return assistantAnswer{}, fmt.Errorf("card: %w", err)
	}
	return assistantAnswer{Card: &models.AssistantRequest{Kind: kind, Payload: string(encoded)}}, nil
}
