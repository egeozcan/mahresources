package application_context

import (
	"encoding/json"
	"strings"
	"testing"

	"mahresources/models"
)

// decide decides and waits for the turn it may begin.
func (e *assistantTest) decide(chat, request uint, in AssistantDecision) error {
	e.Helper()
	err := e.a.Decide(e.person, e.session(e.person), chat, request, in)
	e.settle(chat)
	return err
}

// cards begins a chat whose first step asks for the given things and whose later steps
// answer in words.
func (e *assistantTest) cards(access []AssistantAccessItem, calls ...ToolCall) (uint, []models.AssistantRequest) {
	e.Helper()
	before := len(e.model.requests())
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		if n == before+1 {
			return modelStep{calls: calls}
		}
		return modelStep{text: "Good."}
	}
	id := e.send(AssistantSend{Text: "Please.", Access: access})
	t := e.transcript(id)
	if t.Chat.TurnState != "" {
		e.Fatalf("the turn is %q: %s", t.Chat.TurnState, t.Chat.TurnError)
	}
	return id, t.Requests
}

func questions(n string, list ...AssistantQuestion) ToolCall {
	return toolCall(n, "ask_questions", AssistantQuestions{Questions: list})
}

func TestAssistantAsksQuestions(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id, cards := e.cards(nil, questions("a",
		AssistantQuestion{Question: "Which kitchen?", Options: []string{"Italian", "Thai", "French"}, Multiple: true, FreeText: true},
		AssistantQuestion{Question: "How many people?"}, AssistantQuestion{Question: "Spicy?", Options: []string{"Yes", "No"}}))
	if len(cards) != 1 || cards[0].Kind != models.AssistantRequestQuestions || cards[0].Status != models.AssistantRequestOpen || cards[0].Seq != 3 {
		t.Fatalf("cards: %+v", cards)
	}
	if got := e.transcript(id); got.roles() != "uat" || len(e.model.requests()) != 1 {
		t.Fatalf("a card does not end the turn: %q", got.roles())
	}

	for name, in := range map[string]AssistantDecision{
		"allowed":         {Action: AssistantAllow},
		"too few answers": {Action: AssistantAnswer, Answers: []AssistantReply{{}}},
		"no answer":       {Action: AssistantAnswer, Answers: []AssistantReply{{}, {Text: " "}, {}}},
		"no such option":  {Action: AssistantAnswer, Answers: []AssistantReply{{Options: []int{3}}, {}, {}}},
		"two of one":      {Action: AssistantAnswer, Answers: []AssistantReply{{}, {}, {Options: []int{0, 1}}}},
		"own words":       {Action: AssistantAnswer, Answers: []AssistantReply{{}, {}, {Text: "a little"}}},
	} {
		if err := e.decide(id, cards[0].ID, in); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if err := e.decide(id, cards[0].ID, AssistantDecision{Action: AssistantAnswer, GoOn: true, Answers: []AssistantReply{{Options: []int{0, 2}, Text: "or Greek"}, {Text: "Four"}, {}}}); err != nil {
		t.Fatal(err)
	}
	got := e.transcript(id)
	want := "The person answered:\n1. Which kitchen?\n   Italian; French; in their own words: or Greek\n2. How many people?\n   Four\n3. Spicy?\n   (not answered)"
	if text := got.Messages[2].Content.Results[0].Text; text != want {
		t.Errorf("the assistant is told %q", text)
	}
	if r := got.Requests[0]; got.roles() != "uata" || r.Status != models.AssistantRequestAnswered || !r.Told || !strings.Contains(r.Result, "or Greek") {
		t.Errorf("after the answer: %q, %+v", got.roles(), r)
	}
	// Once is enough, in whichever tab.
	problem(t, e.decide(id, cards[0].ID, AssistantDecision{Action: AssistantSkip}), AssistantDecided, "already")
}

func TestAssistantGoesOnAfterTheLastCard(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id, cards := e.cards(nil, questions("a", AssistantQuestion{Question: "One?"}), questions("b", AssistantQuestion{Question: "Two?"}))
	if err := e.decide(id, cards[0].ID, AssistantDecision{Action: AssistantSkip, GoOn: true}); err != nil {
		t.Fatal(err)
	}
	if got := e.transcript(id); got.roles() != "uat" {
		t.Fatalf("it goes on with a card open: %q", got.roles())
	}
	if err := e.decide(id, cards[1].ID, AssistantDecision{Action: AssistantAnswer, GoOn: true, Answers: []AssistantReply{{Text: "Yes"}}}); err != nil {
		t.Fatal(err)
	}
	got := e.transcript(id)
	if results := got.Messages[2].Content.Results; got.roles() != "uata" || !strings.Contains(results[0].Text, "skipped") || !strings.Contains(results[1].Text, "Yes") {
		t.Errorf("after both: %q %+v", got.roles(), results)
	}
}

// What the person decides without letting the assistant go on goes along with their next
// message, and so does what they decide long after the chat went on.
func TestAssistantHearsLater(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id, cards := e.cards(nil, questions("a", AssistantQuestion{Question: "One?"}), questions("b", AssistantQuestion{Question: "Two?"}))
	if err := e.decide(id, cards[0].ID, AssistantDecision{Action: AssistantSkip}); err != nil {
		t.Fatal(err)
	}
	if len(e.model.requests()) != 1 {
		t.Fatal("a quiet decision reached the model at once")
	}
	e.send(AssistantSend{ChatID: id, Text: "Never mind."})
	if sent := e.model.requests()[1]; !strings.Contains(sent.raw, "skipped these questions") || !strings.Contains(sent.raw, "has not decided about this yet") {
		t.Errorf("the next message came with %s", sent.raw)
	}
	if err := e.decide(id, cards[1].ID, AssistantDecision{Action: AssistantAnswer, GoOn: true, Answers: []AssistantReply{{Text: "Finally"}}}); err != nil {
		t.Fatal(err)
	}
	got := e.transcript(id)
	if last := e.model.requests()[2].last("user"); got.roles() != "uatuaua" || !strings.Contains(last, "[Mahresources] About your request in the call b") || !strings.Contains(last, "Finally") {
		t.Errorf("a late answer: %q, sent %s", got.roles(), last)
	}
	if text := got.Messages[2].Content.Results[1].Text; text != assistantUndecided {
		t.Errorf("what was said before was rewritten: %q", text)
	}
}

func TestAssistantCardsBelongToTheirChat(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id, cards := e.cards(nil, questions("a", AssistantQuestion{Question: "One?"}))
	other, _ := e.cards(nil, questions("a", AssistantQuestion{Question: "One?"}))
	if err := e.decide(other, cards[0].ID, AssistantDecision{Action: AssistantSkip}); err == nil {
		t.Error("decided in another chat")
	}
	e.person = e.as(e.addUser("eve", models.RoleUser, nil))
	if err := e.decide(id, cards[0].ID, AssistantDecision{Action: AssistantSkip}); err != ErrAssistantChatGone {
		t.Errorf("somebody else decides: %v", err)
	}
}

func TestAssistantShows(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	desk := e.desk(e.person, AssistantAccessItem{Kind: "group", ID: e.root.ID})
	good := map[string]any{
		"table":    map[string]any{"title": "Prices", "columns": []string{"What", "Price"}, "rows": [][]any{{"Milk", 1.2}, {"Bread", nil}, {"<b>x</b>", true}}},
		"chart":    map[string]any{"label": "Month", "period": "month", "measures": []any{map[string]any{"name": "Size", "unit": "bytes"}}, "rows": [][]any{{"2026-01", 10}, {"2026-02", nil}}},
		"html":     map[string]any{"title": "Card", "html": "<style>p{color:red}</style><p>Hello</p><script>document.title</script>"},
		"entities": map[string]any{"items": []AssistantItem{{"note", e.childNote.ID}, {"group", e.child.ID}}},
	}
	for kind, arguments := range good {
		if answer := strings.TrimSpace(desk.ask("show_"+kind, arguments)); answer != "It is shown to the person." {
			t.Errorf("%s: %s", kind, answer)
		}
		encoded, _ := json.Marshal(arguments)
		if out, err := ParseAssistantOutput("show_"+kind, string(encoded)); err != nil || out.Kind != kind {
			t.Errorf("%s: %+v, %v", kind, out, err)
		}
	}
	for name, bad := range map[string]struct {
		kind      string
		arguments any
	}{
		"ragged rows":      {"table", map[string]any{"columns": []string{"a", "b"}, "rows": [][]any{{1}}}},
		"an object":        {"table", map[string]any{"columns": []string{"a"}, "rows": [][]any{{map[string]any{"x": 1}}}}},
		"the same column":  {"table", map[string]any{"columns": []string{"a", "a"}, "rows": [][]any{{1, 2}}}},
		"words as measure": {"chart", map[string]any{"label": "a", "measures": []any{map[string]any{"name": "b"}}, "rows": [][]any{{"x", "much"}}}},
		"no label":         {"chart", map[string]any{"label": "a", "measures": []any{map[string]any{"name": "b"}}, "rows": [][]any{{nil, 1}}}},
		"a whole page":     {"html", map[string]any{"title": "a", "html": "<html><body>x</body></html>"}},
		"not in this chat": {"entities", map[string]any{"items": []AssistantItem{{"note", e.looseNote.ID}}}},
		"nothing like it":  {"entities", map[string]any{"items": []AssistantItem{{"tag", 1}}}},
		"no such tool":     {"video", map[string]any{}},
	} {
		if answer := strings.TrimSpace(desk.ask("show_"+bad.kind, bad.arguments)); !strings.HasPrefix(answer, "error: ") {
			t.Errorf("%s: %s", name, answer)
		}
	}
}
