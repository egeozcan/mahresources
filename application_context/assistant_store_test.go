package application_context

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spf13/afero"

	"mahresources/models"
)

func runAssistantChatsBelongToOnePerson(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	e := newAssistantTest(t, newCtx)
	file, err := e.person.AttachAssistantFile(t.Context(), "photo.png", testPicture(t))
	if err != nil {
		t.Fatal(err)
	}
	id := e.send(AssistantSend{Text: "What is this?\nSecond line.", Files: []uint{file.ID}, Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}})
	mine := e.transcript(id)
	if mine.Chat.Title != "What is this?" || len(mine.Files) != 1 || len(mine.Access) != 1 || mine.Access[0].Name != "root" {
		t.Fatalf("stored: %+v, files %+v, access %+v", mine.Chat, mine.Files, mine.Access)
	}

	// Nobody else gets to it, an administrator neither.
	other := e.as(e.addUser("boss", models.RoleAdmin, nil))
	chats, err := other.AssistantChats()
	if err != nil || len(chats) != 0 {
		t.Fatalf("another account lists %d chats, error %v", len(chats), err)
	}
	_, transcriptErr := other.AssistantTranscript(id)
	_, sendErr := e.a.Send(other, e.session(other), AssistantSend{ChatID: id, Text: "Hello", Target: e.target})
	for name, err := range map[string]error{
		"read": transcriptErr, "send": sendErr, "delete": e.a.Delete(other, id), "continue": e.a.Continue(other, e.session(other), id),
		"take out access": other.RemoveAssistantAccess(id, mine.Access[0].ID),
	} {
		if !errors.Is(err, ErrAssistantChatGone) {
			t.Errorf("%s by another account: %v", name, err)
		}
	}
	if _, err := other.AssistantFile(file.ID); !errors.Is(err, ErrAssistantFileGone) {
		t.Errorf("another account reads the file: %v", err)
	}
	if err := other.DetachAssistantFile(file.ID); !errors.Is(err, ErrAssistantFileGone) {
		t.Errorf("another account drops the file: %v", err)
	}
	// A file of somebody else's does not go along either.
	if _, err := e.a.Send(other, e.session(other), AssistantSend{Text: "Look", Files: []uint{file.ID}, Target: e.target}); !errors.Is(err, ErrAssistantFileGone) {
		t.Errorf("another account sends the file: %v", err)
	}

	if err := e.a.Delete(e.person, id); err != nil {
		t.Fatal(err)
	}
	e.nothingLeft()
}

// nothingLeft checks that no chat and no file of one is left.
func (e *assistantTest) nothingLeft() {
	e.Helper()
	for _, model := range []any{&models.AssistantChat{}, &models.AssistantMessage{}, &models.AssistantAccess{}, &models.AssistantFile{}, &models.AssistantRequest{}} {
		if n := e.count(model); n != 0 {
			e.Errorf("%d rows of %T are left", n, model)
		}
	}
	if left, err := afero.ReadDir(e.ctx.fs, assistantFileRoot); err == nil && len(left) != 0 {
		e.Errorf("%d files are left on the disk", len(left))
	}
}

func TestAssistantChatsBelongToOnePerson(t *testing.T) {
	runAssistantChatsBelongToOnePerson(t, newAuthTestContext)
}

func runAssistantChatsGoWithTheAccount(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) {
	e := newAssistantTest(t, newCtx)
	file, err := e.person.AttachAssistantFile(t.Context(), "notes.txt", []byte("Hello."))
	if err != nil {
		t.Fatal(err)
	}
	e.send(AssistantSend{Text: "Read it.", Files: []uint{file.ID}})
	if _, err := e.person.AttachAssistantFile(t.Context(), "never sent.txt", []byte("Draft.")); err != nil {
		t.Fatal(err)
	}
	if err := e.ctx.DeleteUser(e.account.ID); err != nil {
		t.Fatal(err)
	}
	e.nothingLeft()
}

func TestAssistantChatsGoWithTheAccount(t *testing.T) {
	runAssistantChatsGoWithTheAccount(t, newAuthTestContext)
}

func TestAssistantFilesBeforeTheyAreSent(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	attach := func(name string) *models.AssistantFile {
		t.Helper()
		file, err := e.person.AttachAssistantFile(t.Context(), name, []byte("Text of "+name))
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	onDisk := func() int {
		entries, err := afero.ReadDir(e.ctx.fs, assistantFileRoot)
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}

	dropped := attach("dropped.txt")
	if err := e.person.DetachAssistantFile(dropped.ID); err != nil {
		t.Fatal(err)
	}
	if n := onDisk(); n != 0 {
		t.Fatalf("%d files after the only one was dropped", n)
	}

	sent := attach("sent.txt")
	id := e.send(AssistantSend{Text: "Here.", Files: []uint{sent.ID}})
	if got := e.model.requests()[0].last("user"); !strings.Contains(got, "Text of sent.txt") || !strings.Contains(got, "BEGIN file") {
		t.Errorf("the model was sent %s", got)
	}
	// A sent file belongs to its message: it cannot be dropped or sent again.
	if err := e.person.DetachAssistantFile(sent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.Send(e.person, e.session(e.person), AssistantSend{Text: "Again.", Files: []uint{sent.ID}, Target: e.target}); !errors.Is(err, ErrAssistantFileGone) {
		t.Errorf("the file was sent twice: %v", err)
	}
	if t2 := e.transcript(id); len(t2.Files) != 1 {
		t.Fatalf("files of the chat: %+v", t2.Files)
	}

	// The sweep takes old drafts, files of a chat that is gone and what has no row.
	old, fresh, stray := attach("old.txt"), attach("fresh.txt"), attach("stray.txt")
	for file, change := range map[*models.AssistantFile]map[string]any{
		old: {"created_at": time.Now().Add(-25 * time.Hour)}, stray: {"chat_id": 99999},
	} {
		if err := e.ctx.db.Model(file).Updates(change).Error; err != nil {
			t.Fatal(err)
		}
	}
	orphan := assistantFileRoot + "/orphan"
	if err := afero.WriteFile(e.ctx.fs, orphan, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-2 * time.Hour)
	for _, location := range []string{orphan, old.Original, old.Prepared, stray.Original, stray.Prepared, sent.Original, sent.Prepared} {
		if err := e.ctx.fs.Chtimes(location, long, long); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.ctx.SweepAssistantFiles(); err != nil {
		t.Fatal(err)
	}
	if n, rows := onDisk(), e.count(&models.AssistantFile{}); n != 4 || rows != 2 {
		t.Errorf("after the sweep %d files and %d rows, want the sent and the fresh one", n, rows)
	}
	if _, err := e.person.ReadAssistantFile(fresh.Prepared); err != nil {
		t.Errorf("the fresh draft: %v", err)
	}
}

func TestAssistantFilesAreNotServed(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	file, err := e.person.AttachAssistantFile(t.Context(), "a.txt", []byte("Hello."))
	if err != nil {
		t.Fatal(err)
	}
	if !e.ctx.StoredLocationIsPrivate(nil, file.Original) || !e.ctx.StoredLocationIsPrivate(nil, file.Prepared) {
		t.Error("a file of a chat is not private")
	}
}

func TestAssistantAccessIsKeptOnce(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id := e.send(AssistantSend{Text: "One", Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID}}})
	e.send(AssistantSend{ChatID: id, Text: "Two", Access: []AssistantAccessItem{{Kind: "group", ID: e.root.ID, Related: true}, {Kind: "tag", ID: e.tag.ID}}})
	got := e.transcript(id)
	if len(got.Access) != 2 || !got.Access[0].Related || got.Access[1].Kind != "tag" || got.Access[1].Name != "nature" {
		t.Fatalf("access: %+v", got.Access)
	}
	if told := e.model.requests()[1].last("user"); !strings.Contains(told, `everything with the tag \"nature\"`) || !strings.Contains(told, "and what is linked to it") {
		t.Errorf("the model was told %s", told)
	}

	// What the person cannot see cannot be added, and leaves nothing behind.
	if _, err := e.a.Send(e.person, e.session(e.person), AssistantSend{Text: "x", Target: e.target, Access: []AssistantAccessItem{{Kind: "note", ID: 99999}}}); !errors.Is(err, ErrAssistantAccessUnavailable) {
		t.Errorf("a missing item: %v", err)
	}
	many := make([]AssistantAccessNote, maxAssistantAccessRows)
	for i := range many {
		many[i] = AssistantAccessNote{AssistantAccessItem: AssistantAccessItem{Kind: "note", ID: uint(1000 + i)}}
	}
	if err := addAssistantAccess(e.ctx.db, id, many); !errors.Is(err, ErrAssistantReachTooLarge) {
		t.Errorf("too many items: %v", err)
	}
	if e.count(&models.AssistantChat{}) != 1 {
		t.Error("a refused message began a chat")
	}
}

func TestAssistantTurnsAfterARestart(t *testing.T) {
	e := newAssistantTest(t, newAuthTestContext)
	id := e.send(AssistantSend{Text: "Hello"})
	quiet := e.send(AssistantSend{Text: "Other"})
	if err := e.ctx.db.Model(&models.AssistantChat{}).Where("id = ?", id).Update("turn_state", models.AssistantTurnRunning).Error; err != nil {
		t.Fatal(err)
	}
	mustCreate(t, e.ctx, &models.AssistantRequest{ChatID: id, CallID: "c", Kind: "create", Payload: "{}", Status: models.AssistantRequestWorking})
	if err := e.ctx.InterruptAssistantTurns(); err != nil {
		t.Fatal(err)
	}
	got := e.transcript(id)
	if got.Chat.TurnState != models.AssistantTurnInterrupted || got.Requests[0].Status != models.AssistantRequestOpen || got.Requests[0].Problem == "" {
		t.Errorf("after a restart: %+v, card %+v", got.Chat, got.Requests[0])
	}
	if state := e.transcript(quiet).Chat.TurnState; state != "" {
		t.Errorf("a chat without a turn is %q", state)
	}
	if err := e.a.Continue(e.person, e.session(e.person), id); err != nil {
		t.Fatal(err)
	}
	e.settle(id)
	if state := e.transcript(id).Chat.TurnState; state != "" {
		t.Errorf("after going on: %q", state)
	}
}
