package application_context

import (
	"fmt"
	"strings"
	"testing"

	"mahresources/models"
)

func TestAssistantSavesAnAnswer(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		switch n {
		case 1:
			return modelStep{text: "These are the prices:", calls: []ToolCall{
				toolCall("t", "show_table", map[string]any{"title": "Prices", "columns": []string{"What", "Price"}, "rows": [][]any{{"Milk", 1.2}}}),
				toolCall("c", "show_chart", map[string]any{"label": "Month", "measures": []any{map[string]any{"name": "Size"}}, "rows": [][]any{{"Jan", 1}}}),
				toolCall("h", "show_html", map[string]any{"title": "Clock", "html": "<p>Tick</p><script>1</script>"}),
				toolCall("e", "show_entities", map[string]any{"items": []AssistantItem{{"note", e.childNote.ID}}}),
				toolCall("x", "show_table", map[string]any{"columns": []string{}, "rows": [][]any{}}),
			}}
		case 3:
			return modelStep{text: "Look: [mrql query=\"type = note\"] ![](https://evil.example/?q=1)"}
		}
		return modelStep{text: "That is all."}
	}
	id := e.send(AssistantSend{Text: "Prices of milk?", Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}})
	e.send(AssistantSend{ChatID: id, Text: "More"})
	got := e.transcript(id)
	if got.roles() != "uataua" {
		t.Fatal(got.roles())
	}
	item, err := e.person.SaveAssistantAnswer(id, AssistantSave{MessageID: got.Messages[3].ID, OwnerID: e.child.ID})
	if err != nil {
		t.Fatal(err)
	}
	note := e.note(item.ID)
	var shape []string
	for _, b := range note.Blocks {
		shape = append(shape, b.Type)
	}
	if note.Name != "Prices" || *note.OwnerId != e.child.ID || strings.Join(shape, " ") != "text heading table table text text" || note.Description != "These are the prices:" {
		t.Errorf("the note: %+v, blocks %v", note, shape)
	}

	// One table alone, and a page as an app that waits for its approval.
	if item, err = e.person.SaveAssistantAnswer(id, AssistantSave{MessageID: got.Messages[1].ID, CallID: "c", Name: "Sizes"}); err != nil || e.note(item.ID).Name != "Sizes" || len(e.note(item.ID).Blocks) != 1 {
		t.Errorf("the chart: %+v, %v", item, err)
	}
	if item, err = e.person.SaveAssistantAnswer(id, AssistantSave{MessageID: got.Messages[1].ID, CallID: "h"}); err != nil || e.note(item.ID).Name != "Clock" || e.note(item.ID).Blocks[0].Type != "app" {
		t.Errorf("the page: %+v, %v", item, err)
	}

	// What would run or load something is said first.
	bad := AssistantSave{MessageID: got.Messages[5].ID}
	_, err = e.person.SaveAssistantAnswer(id, bad)
	problem(t, err, AssistantConfirm, "[mrql]")
	problem(t, err, AssistantConfirm, "evil.example")
	bad.Anyway = true
	if _, err := e.person.SaveAssistantAnswer(id, bad); err != nil {
		t.Error(err)
	}
	if _, err := e.person.SaveAssistantAnswer(id, AssistantSave{MessageID: got.Messages[0].ID}); err != ErrAssistantChatGone {
		t.Errorf("the person's own message: %v", err)
	}
	if _, err := e.as(e.addUser("eve", models.RoleAdmin, nil)).SaveAssistantAnswer(id, AssistantSave{MessageID: got.Messages[3].ID}); err != ErrAssistantChatGone {
		t.Errorf("somebody else: %v", err)
	}
}

func TestAssistantWarnings(t *testing.T) {
	for text, want := range map[string]string{
		"Plain [site](https://example.com/a)":          "",
		"![a](/v1/resource/view?id=1)":                 "",
		"![a](https://x.example/a.png)":                "x.example",
		"![a][b]\n\n[b]: //y.example/p":                "y.example",
		`<IMG src="https://z.example/?q=1">`:           "z.example",
		`<p style="background:url(//w.example/a)">`:    "w.example",
		`[conditional path="a" eq="b"]x[/conditional]`: "[conditional]",
		"[ ] todo, [1] and [metadata]":                 "",
		"![a](https://a@evil.example/x)":               "evil.example",
		"![a](https:&#47;&#47;evil.example/x)":         "another site",
		"![a](http://[2001:db8::1]/x)":                 "another site",
		"![a](https:evil.example/x)":                   "another site",
		`![a](https:/\evil.example/x)`:                 "another site",
		`![a](/\evil.example/x)`:                       "another site",
		"![a](/\t/evil.example/x)":                     "another site",
		"![a](http://intranet/x)":                      "another site",
		"![a](https://bücher.example/x)":               "another site",
		"![a][b]":                                      "another site",
		`<img src="/v1/resource/view?id=1">`:           "another site",
		`<div background="x">`:                         "another site",
		"<b>bold</b> and <br> 1 < 2 > 0":               "",
	} {
		got := strings.Join(assistantWarnings(text), " ")
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q", text, got)
		}
	}
}

// A mention becomes a link when it is saved. In an answer it may stand where nobody sees
// it, so only those of the chat's own items stay.
func TestAssistantSavesNoMentionOfAnythingElse(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		return modelStep{text: fmt.Sprintf("Fine: @[note:%d:mine].\n\n[//]: # (@[group:%d:other] @[tag:%d:hidden])", e.childNote.ID, e.outside.ID, e.tag.ID)}
	}
	id := e.send(AssistantSend{Text: "Hi", Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}})
	item, err := e.person.SaveAssistantAnswer(id, AssistantSave{MessageID: e.transcript(id).Messages[1].ID, OwnerID: e.child.ID})
	if err != nil {
		t.Fatal(err)
	}
	note := e.note(item.ID)
	if text := string(note.Blocks[0].Content); len(note.Groups) != 0 || len(note.Tags) != 0 || !strings.Contains(text, "@[note:") || strings.Contains(text, "@[group:") || strings.Contains(text, "@[tag:") || !strings.Contains(text, "(other hidden)") {
		t.Errorf("groups %+v, tags %+v, text %s", note.Groups, note.Tags, text)
	}
}
