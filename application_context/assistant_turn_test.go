package application_context

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"mahresources/models"
)

func TestAssistantTurnReadsAndAnswers(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		switch n {
		case 1:
			return modelStep{text: "Let me look.", calls: []ToolCall{
				toolCall("a", "list_entities", map[string]any{"type": "note"}),
				toolCall("b", "get_entity", map[string]any{"type": "note", "id": e.childNote.ID}),
			}}
		case 2:
			return modelStep{calls: []ToolCall{toolCall("c", "no_such_tool", nil), toolCall("d", "get_entity", map[string]any{"type": "note", "nr": 1})}}
		}
		return modelStep{text: "There are **two** notes."}
	}
	id := e.send(AssistantSend{Text: "What is in there?", Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}})
	got := e.transcript(id)
	if got.roles() != "uatata" || got.Chat.TurnState != "" || got.Chat.LastSeq != 6 {
		t.Fatalf("the chat is %q, state %q (%s)", got.roles(), got.Chat.TurnState, got.Chat.TurnError)
	}
	results := got.Messages[2].Content.Results
	if len(results) != 2 || results[0].CallID != "a" || !strings.Contains(results[0].Text, "child note") || !strings.Contains(results[0].Text, "<<<BEGIN list_entities") ||
		results[0].Label != "Listed notes" || results[1].Label != "Read the note “child note”" {
		t.Errorf("results: %+v", results)
	}
	for i, r := range got.Messages[4].Content.Results {
		if !r.IsError || !strings.HasPrefix(r.Text, "error: ") || r.Label != "" {
			t.Errorf("bad call %d: %+v", i, r)
		}
	}
	if last := got.Messages[5]; last.Content.Text != "There are **two** notes." || last.Provider != "custom" || last.Model != "home" {
		t.Errorf("answer: %+v", last)
	}

	sent := e.model.requests()
	if first := sent[0]; first.Model != "home" || !strings.Contains(first.last("user"), `The person added the group \"root\"`) ||
		!strings.Contains(first.last("user"), "What is in there?") || strings.Contains(first.tools(), "list_tags") || !strings.Contains(first.tools(), "query") {
		t.Errorf("the first step was sent %s", first.raw)
	}
	if shape := sent[2].Messages; len(shape) != 8 || shape[4].ToolCallID != "b" {
		t.Errorf("the third step has %d messages", len(shape))
	}

	// The log says that it was asked, and not what.
	var entries []models.LogEntry
	if err := e.ctx.db.Where("entity_type = ?", "assistant").Find(&entries).Error; err != nil || len(entries) != 3 {
		t.Fatalf("%d log entries, error %v", len(entries), err)
	}
	for _, entry := range entries {
		if text := entry.Message + string(entry.Details); strings.Contains(text, "in there") || strings.Contains(text, "child") || !strings.Contains(text, "promptTokens") {
			t.Errorf("log entry: %s", text)
		}
	}
}

func TestAssistantWithoutAccessReadsNothing(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		if n > 1 {
			return modelStep{text: "Nothing."}
		}
		return modelStep{calls: []ToolCall{
			toolCall("a", "list_entities", map[string]any{"type": "group"}), toolCall("b", "get_entity", map[string]any{"type": "group", "id": e.root.ID}),
			toolCall("c", "query", map[string]any{"group_id": e.root.ID, "query": "type = note"}),
		}}
	}
	results := e.transcript(e.send(AssistantSend{Text: "What do I have?"})).Messages[2].Content.Results
	if !strings.Contains(results[0].Text, `"entries":[]`) || results[1].Text != "error: Not in this chat." || !strings.Contains(results[2].Text, `no tool "query"`) {
		t.Errorf("results: %+v", results)
	}
}

func TestAssistantAccessIsReadAgainBeforeEveryCall(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	read := func(id string) modelStep {
		return modelStep{calls: []ToolCall{toolCall(id, "get_entity", map[string]any{"type": "note", "id": e.childNote.ID})}}
	}
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		switch n {
		case 1:
			return read("a")
		case 2:
			rows, err := assistantAccess(e.ctx.db, 1)
			if err != nil || len(rows) != 1 {
				t.Errorf("access: %+v, %v", rows, err)
			} else if err := e.person.RemoveAssistantAccess(rows[0].ChatID, rows[0].ID); err != nil {
				t.Error(err)
			}
			return read("b")
		case 3:
			return read("c")
		}
		return modelStep{text: "Done."}
	}
	got := e.transcript(e.send(AssistantSend{Text: "Read it.", Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}}))
	if text := got.Messages[2].Content.Results[0].Text; !strings.Contains(text, "child note") {
		t.Errorf("before: %s", text)
	}
	// It was taken out while the model wrote the second step, which counts already.
	for _, i := range []int{4, 6} {
		if text := got.Messages[i].Content.Results[0].Text; text != "error: Not in this chat." {
			t.Errorf("after the item was taken out: %s", text)
		}
	}
}

func TestAssistantTurnEndsWithTheAccount(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	changed := false
	e.access = func(ctx context.Context) (*MahresourcesContext, error) {
		if changed {
			return nil, fmt.Errorf("%w: gone", ErrTemplateRunAccessChanged)
		}
		return e.person.WithParentContext(ctx), nil
	}
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		changed = true
		return modelStep{calls: []ToolCall{toolCall("a", "list_entities", map[string]any{"type": "note"})}}
	}
	got := e.transcript(e.send(AssistantSend{Text: "Go."}))
	if got.Chat.TurnState != models.AssistantTurnFailed || !strings.Contains(got.Chat.TurnError, "signed out") || len(e.model.requests()) != 1 {
		t.Errorf("after the account changed: %+v, %d requests", got.Chat, len(e.model.requests()))
	}
}

// running waits until the model has written text into the chat's open answer.
func (e *assistantTest) running(id uint, text string) AssistantProgress {
	e.Helper()
	var p AssistantProgress
	for range 100 {
		if p = e.a.Progress(e.Context(), id, p.Revision, 100*time.Millisecond); p.Text == text {
			return p
		}
	}
	e.Fatalf("the answer stays at %q", p.Text)
	return p
}

func TestAssistantStopKeepsWhatWasWritten(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		if n == 1 {
			return modelStep{text: "It was a dark", hold: true}
		}
		return modelStep{text: " and stormy night."}
	}
	id := e.begin(AssistantSend{Text: "Tell me a story."})
	before := e.running(id, "It was a dark")
	if !before.Running {
		t.Error("not running")
	}
	// Nobody begins a second turn in it meanwhile.
	_, err := e.a.Send(e.person, e.session(e.person), AssistantSend{ChatID: id, Text: "And?", Target: e.target})
	problem(t, err, AssistantBusy, "still answering")

	e.a.Stop(id)
	got := e.transcript(id)
	if got.roles() != "ua" || got.Messages[1].Content.Text != "It was a dark" || got.Messages[1].Content.CutOff != AssistantCutStopped || got.Chat.TurnState != models.AssistantTurnStopped {
		t.Fatalf("after Stop: %q %+v %+v", got.roles(), got.Messages[len(got.Messages)-1].Content, got.Chat)
	}
	after := e.a.Progress(t.Context(), id, before.Revision, 0)
	if after.Running || after.Text != "" || after.Revision <= before.Revision || after.Stored <= before.Stored {
		t.Errorf("progress before %+v, after %+v", before, after)
	}

	// Going on tells the model so; a provider does not answer itself.
	if err := e.a.Continue(e.person, e.session(e.person), id); err != nil {
		t.Fatal(err)
	}
	e.settle(id)
	if got := e.transcript(id); got.roles() != "uaua" || !strings.Contains(e.model.requests()[1].last("user"), "asks you to go on") {
		t.Errorf("after going on: %q, sent %s", got.roles(), e.model.requests()[1].last("user"))
	}
}

func TestAssistantProviderFailure(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		switch n {
		case 1:
			return modelStep{status: http.StatusInternalServerError}
		case 2:
			return modelStep{text: "  "}
		case 3:
			return modelStep{text: "Cut", finish: "length"}
		}
		return modelStep{text: "Fine."}
	}
	id := e.send(AssistantSend{Text: "Hello"})
	if got := e.transcript(id); got.roles() != "u" || got.Chat.TurnState != models.AssistantTurnFailed || !strings.Contains(got.Chat.TurnError, "a problem of its own at the moment (500)") {
		t.Fatalf("after a failure: %q %+v", got.roles(), got.Chat)
	}
	again := func(roles, state string) *AssistantTranscript {
		t.Helper()
		if err := e.a.Continue(e.person, e.session(e.person), id); err != nil {
			t.Fatal(err)
		}
		e.settle(id)
		got := e.transcript(id)
		if got.roles() != roles || got.Chat.TurnState != state {
			t.Errorf("after another try: %q %+v", got.roles(), got.Chat)
		}
		return got
	}
	again("u", models.AssistantTurnFailed) // an empty answer
	if got := again("ua", ""); got.Messages[1].Content.CutOff != AssistantCutLength {
		t.Errorf("an answer at the limit: %+v", got.Messages[1].Content)
	}
}

func TestAssistantTurnHasLimits(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep {
		return modelStep{calls: []ToolCall{toolCall(fmt.Sprint("c", n), "list_types", map[string]any{"kind": "category"})}}
	}
	id := e.send(AssistantSend{Text: "Go on for ever."})
	if got := e.transcript(id); len(e.model.requests()) != assistantMaxSteps || !strings.Contains(got.Chat.TurnError, "16 steps") {
		t.Errorf("%d requests, %+v", len(e.model.requests()), got.Chat)
	}

	e.a.limit = 50 * time.Millisecond
	e.model.steps = func(n int, sent scriptedRequest) modelStep { return modelStep{text: "Slow", hold: true} }
	id = e.send(AssistantSend{Text: "Slow."})
	if got := e.transcript(id); got.Chat.TurnState != models.AssistantTurnFailed || !strings.Contains(got.Chat.TurnError, "without coming to an end") || got.Messages[1].Content.CutOff != AssistantCutBroken {
		t.Errorf("after the time was up: %+v %q", got.Chat, got.roles())
	}
	e.a.limit = time.Minute

	// Two at a time per account, and another account is not held up.
	first, second := e.begin(AssistantSend{Text: "1"}), e.begin(AssistantSend{Text: "2"})
	_, err := e.a.Send(e.person, e.session(e.person), AssistantSend{Text: "3", Target: e.target})
	problem(t, err, PluginAgentLimited, "already answering in 2 of your chats")
	other := e.as(e.addUser("ben", models.RoleEditor, nil))
	third, err := e.a.Send(other, e.session(other), AssistantSend{Text: "4", Target: e.target})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint{first, second, third} {
		e.a.Stop(id)
	}
}

func TestAssistantGoesWhereThePageSaid(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id := e.send(AssistantSend{Text: "Hello"})

	moved := e.target
	moved.Model = "another"
	_, err := e.a.Send(e.person, e.session(e.person), AssistantSend{ChatID: id, Text: "x", Target: moved})
	problem(t, err, AssistantMoved, "changed who the assistant sends to")

	openai := e.a.Destinations()[1].AssistantTarget
	in := AssistantSend{ChatID: id, Text: "Now you.", Target: openai}
	_, err = e.a.Send(e.person, e.session(e.person), in)
	problem(t, err, AssistantConfirm, "all of it goes to OpenAI")
	if got := e.transcript(id); got.roles() != "ua" || got.Chat.Provider != "custom" {
		t.Errorf("a refused message left %q, provider %s", got.roles(), got.Chat.Provider)
	}
	in.NewTarget = true
	if _, err = e.a.Send(e.person, e.session(e.person), in); err != nil {
		t.Fatal(err)
	}
	e.settle(id)
	if got := e.transcript(id); got.Chat.Provider != "openai" {
		t.Errorf("provider %s", got.Chat.Provider)
	}

	e.set(map[string]string{"ai_assistant_provider": "off"})
	if len(e.a.Destinations()) != 0 {
		t.Error("switched off, and still on offer")
	}
	_, err = e.a.Send(e.person, e.session(e.person), AssistantSend{Text: "x", Target: openai})
	problem(t, err, PluginAgentNotAvailable, "switched off")
}

func TestAssistantDeleteDuringATurn(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep { return modelStep{text: "On and on", hold: true} }
	id := e.begin(AssistantSend{Text: "Hello"})
	e.running(id, "On and on")
	if err := e.a.Delete(e.person, id); err != nil {
		t.Fatal(err)
	}
	e.nothingLeft()
	if err := e.a.Continue(e.person, e.session(e.person), id); !errors.Is(err, ErrAssistantChatGone) {
		t.Errorf("a deleted chat goes on: %v", err)
	}
}

func TestAssistantEndsWithTheServer(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	e.model.steps = func(n int, sent scriptedRequest) modelStep { return modelStep{text: "Half", hold: true} }
	id := e.begin(AssistantSend{Text: "Hello"})
	e.running(id, "Half")
	e.a.Close()
	if got := e.transcript(id); got.Chat.TurnState != models.AssistantTurnInterrupted || got.roles() != "ua" {
		t.Errorf("after the server ended: %+v %q", got.Chat, got.roles())
	}
	if _, err := e.a.Send(e.person, e.session(e.person), AssistantSend{Text: "x", Target: e.target}); err == nil {
		t.Error("a turn began after the end")
	}
}

func TestAssistantWireTrimsOldResultsFirst(t *testing.T) {
	d := aiDestination{Provider: "p", Model: "m", Host: "h", Images: true}
	long := strings.Repeat("x", 100_000)
	var messages []AssistantMessage
	add := func(role string, c AssistantContent) {
		m := AssistantMessage{Content: c}
		m.Role, m.Provider, m.Model, m.Host = role, "p", "m", "h"
		if role == models.AssistantRoleAssistant {
			m.Replay = []byte(`{"raw":true}`)
		}
		messages = append(messages, m)
	}
	wire := func() []ConversationMessage {
		t.Helper()
		out, err := assistantWire(messages, nil, d, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	add("user", AssistantContent{Text: "My own words: " + long})
	for i := range 2 {
		id := fmt.Sprint("c", i)
		add("assistant", AssistantContent{Calls: []ToolCall{{ID: id, Name: "t", Arguments: "{}"}}})
		add("tool", AssistantContent{Results: []AssistantToolResult{{CallID: id, Text: long}}})
	}
	if out := wire(); len(out) != 5 || out[2].Results[0].Text != long {
		t.Error("something was left out before it was too much")
	}
	if out := wire(); string(out[1].Replay) == "" {
		t.Error("the provider's own payload was left out without need")
	}
	for i := 2; i < 6; i++ {
		id := fmt.Sprint("c", i)
		add("assistant", AssistantContent{Calls: []ToolCall{{ID: id, Name: "t", Arguments: "{}"}}})
		add("tool", AssistantContent{Results: []AssistantToolResult{{CallID: id, Text: long}}})
	}
	out := wire()
	total := 0
	for i, m := range out {
		for _, p := range m.Parts {
			total += len(p.Text)
		}
		for _, r := range m.Results {
			total += len(r.Text)
		}
		if len(m.Replay) != 0 {
			t.Errorf("message %d still goes with the payload of a history that has changed", i)
		}
	}
	if total > assistantMaxTextBytes || out[2].Results[0].Text != assistantResultDropped || out[len(out)-1].Results[0].Text != long || !strings.Contains(out[0].Parts[0].Text, long) {
		t.Errorf("%d bytes go out", total)
	}
	d.Model = "other"
	messages = messages[:3]
	if out := wire(); len(out[1].Replay) != 0 {
		t.Error("another model got the payload of the first")
	}
}

// Text files are words too: they share the room of a request with everything else.
func TestAssistantWireCountsTextFiles(t *testing.T) {
	files := map[uint]models.AssistantFile{}
	var messages []AssistantMessage
	words := strings.Repeat("word ", 30_000)
	for i := range 4 {
		m := AssistantMessage{AssistantMessage: models.AssistantMessage{Role: "user"}}
		for range 3 {
			id := uint(len(files) + 1)
			files[id] = models.AssistantFile{ID: id, Name: fmt.Sprint("t", id), Kind: PluginAgentText, SentSize: int64(len(words))}
			m.Content.Files = append(m.Content.Files, id)
		}
		call := fmt.Sprint("c", i)
		messages = append(messages, m,
			AssistantMessage{AssistantMessage: models.AssistantMessage{Role: "assistant"}, Content: AssistantContent{Calls: []ToolCall{{ID: call, Name: "t", Arguments: "{}"}}}},
			AssistantMessage{AssistantMessage: models.AssistantMessage{Role: "tool"}, Content: AssistantContent{Results: []AssistantToolResult{{CallID: call, Text: words[:40_000]}}}})
	}
	out, err := assistantWire(messages, files, aiDestination{}, func(string) ([]byte, error) { return []byte(words), nil })
	if err != nil {
		t.Fatal(err)
	}
	total, last := 0, ""
	for _, m := range out {
		for _, p := range m.Parts {
			total += len(p.Text)
			last = p.Text
		}
		for _, r := range m.Results {
			total += len(r.Text)
		}
	}
	if total > assistantMaxTextBytes+10_000 || !strings.Contains(last, words[:100_000]) {
		t.Errorf("%d bytes go out, at the end %q", total, last[:min(len(last), 80)])
	}
}

func TestAssistantWireSendsTheLatestFiles(t *testing.T) {
	files := map[uint]models.AssistantFile{}
	var ids []uint
	for i := uint(1); i <= assistantMaxFiles+2; i++ {
		files[i] = models.AssistantFile{ID: i, Name: fmt.Sprint("p", i), Kind: PluginAgentImage, MediaType: "image/webp", SentSize: 10, Prepared: fmt.Sprint(i)}
		ids = append(ids, i)
	}
	files[100] = models.AssistantFile{ID: 100, Name: "d", Kind: PluginAgentPDF, SentSize: 10}
	messages := []AssistantMessage{
		{AssistantMessage: models.AssistantMessage{Role: "user"}, Content: AssistantContent{Files: ids}},
		{AssistantMessage: models.AssistantMessage{Role: "assistant"}, Content: AssistantContent{Text: "Nice."}},
		{AssistantMessage: models.AssistantMessage{Role: "user"}, Content: AssistantContent{Text: "And this?", Files: []uint{100}}},
	}
	out, err := assistantWire(messages, files, aiDestination{Images: true}, func(location string) ([]byte, error) { return []byte(location), nil })
	if err != nil {
		t.Fatal(err)
	}
	var pictures []string
	text := ""
	for _, m := range out {
		for _, p := range m.Parts {
			if p.Type == ConversationPartImage {
				pictures = append(pictures, string(p.Data))
			}
			text += p.Text + "\n"
		}
	}
	if len(pictures) != assistantMaxFiles-1 || pictures[0] != "4" || !strings.Contains(text, `"p1" the person attached, file 1 is not sent along`) || !strings.Contains(text, `"d" the person attached, file 100 is of a kind you cannot read`) {
		t.Errorf("sent the pictures %v and %s", pictures, text)
	}
}
