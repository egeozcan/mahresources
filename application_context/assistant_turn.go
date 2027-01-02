package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"mahresources/models"
)

// Assistants runs the turns of chats with the assistant. A turn begins when a person
// sends a message or decides about the last open card, and goes on by itself: the model
// answers, its tools run, and it answers again, until it has nothing more to look up or
// wants something of the person. It belongs to the server and not to the request that
// began it, so it carries on when the page is left.
type Assistants struct {
	base *MahresourcesContext

	sends *MRQLGenerationRateLimiter

	lifetime context.Context
	end      context.CancelCauseFunc
	running  sync.WaitGroup

	// starting is held while a chat is changed from outside of its turn, so that two
	// tabs cannot begin two turns, and no turn begins in a chat that is being deleted.
	starting sync.Mutex

	mu      sync.Mutex
	turns   map[uint]*assistantTurn // by chat
	changes map[uint]*assistantChange
	counter uint64

	slotWait, limit time.Duration
}

const (
	assistantMaxSteps       = 16
	assistantMaxTokens      = 1_500_000 // of one turn; cached ones count a quarter
	assistantMaxCards       = 10        // of one step
	assistantTurnsPerPerson = 2
	assistantMaxMessage     = 100_000 // bytes the person can write at once
)

var (
	errAssistantStopped  = errors.New("stopped by the person")
	errAssistantTooLong  = errors.New("the turn took too long")
	errAssistantShutdown = errors.New("the server is shutting down")
)

// assistantTurn is a turn that is running. text and steps are what has come of its
// current step, which is stored only when it is whole.
type assistantTurn struct {
	chat, person uint
	session      AssistantSession
	target       AssistantTarget
	cancel       context.CancelCauseFunc
	done         chan struct{}

	text  strings.Builder
	steps []string
}

// assistantChange is what a page waits for. stored is the revision at which something
// was last written; what came after it is only the text of a running step.
type assistantChange struct {
	revision, stored uint64
	next             chan struct{}
}

// AssistantSession is what a turn keeps of the request that began it.
type AssistantSession struct {
	// Access answers a context bound to the person as their account is now, and fails
	// when it is not what it was. It is asked before every step.
	Access func(ctx context.Context) (*MahresourcesContext, error)
	Log    *Logger
	// Templates is the workshop for templates. Without it, types cannot be proposed.
	Templates AssistantTemplates
}

// AssistantTarget is who a chat is sent to.
type AssistantTarget struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Host     string `json:"host"`
}

// AssistantDestination is a target as the page shows it.
type AssistantDestination struct {
	AssistantTarget
	Label string `json:"label"`
	// Unencrypted says that what is sent can be read on the way.
	Unencrypted bool `json:"unencrypted"`
	Images      bool `json:"images"`
	PDF         bool `json:"pdf"`
}

func newAssistants(base *MahresourcesContext) *Assistants {
	lifetime, end := context.WithCancelCause(context.Background())
	return &Assistants{
		base: base, sends: NewMRQLGenerationRateLimiter(60, time.Minute), lifetime: lifetime, end: end,
		turns: map[uint]*assistantTurn{}, changes: map[uint]*assistantChange{},
		// Revisions go on from where the last run of the server can have been.
		counter: uint64(time.Now().UnixMicro()), slotWait: time.Minute, limit: 10 * time.Minute,
	}
}

// Assistants runs the chats with the assistant.
func (ctx *MahresourcesContext) Assistants() *Assistants { return ctx.assistants }

// Start takes up what the last run of the server left and begins to sweep files.
func (a *Assistants) Start() {
	if err := a.base.InterruptAssistantTurns(); err != nil {
		log.Printf("Warning: assistant: interrupted turns: %v", err)
	}
	a.running.Add(1)
	go func() {
		defer a.running.Done()
		ticker := time.NewTicker(assistantSweepInterval)
		defer ticker.Stop()
		for {
			if err := a.base.WithParentContext(a.lifetime).SweepAssistantFiles(); err != nil && a.lifetime.Err() == nil {
				log.Printf("Warning: assistant: sweep files: %v", err)
			}
			select {
			case <-a.lifetime.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Close ends every turn and waits until they are gone.
func (a *Assistants) Close() {
	a.starting.Lock()
	a.end(errAssistantShutdown)
	a.starting.Unlock()
	a.running.Wait()
}

func (a *Assistants) destinations() []aiDestination {
	if a.base.settings == nil {
		return nil
	}
	return a.base.aiGeneration().destinations(aiAssistantFeature)
}

// Destinations is who a chat can go to, the administrator's choice first. Empty: the
// assistant is off.
func (a *Assistants) Destinations() []AssistantDestination {
	destinations := []AssistantDestination{}
	for _, d := range a.destinations() {
		destinations = append(destinations, AssistantDestination{
			AssistantTarget: AssistantTarget{Provider: d.Provider, Model: d.Model, Host: d.Host},
			Label:           d.Label, Unencrypted: d.Unencrypted, Images: d.Images, PDF: d.PDF,
		})
	}
	return destinations
}

// The codes of a refusal (PluginAgentProblem) that the page acts on.
const (
	AssistantBusy    = "busy"
	AssistantGone    = "gone"
	AssistantMoved   = "destination" // not who the page said it would go to
	AssistantConfirm = "confirm"     // the chat would go to somebody new
)

func assistantProblem(code, format string, args ...any) error {
	return &PluginAgentProblem{Code: code, Message: fmt.Sprintf(format, args...)}
}

// destination is the one target names, if it is still as the page showed it.
func (a *Assistants) destination(target AssistantTarget) (aiDestination, error) {
	all := a.destinations()
	if len(all) == 0 {
		return aiDestination{}, assistantProblem(PluginAgentNotAvailable, "The assistant is switched off. An administrator can choose a provider for it in the settings.")
	}
	for _, d := range all {
		if target == (AssistantTarget{Provider: d.Provider, Model: d.Model, Host: d.Host}) {
			return d, nil
		}
	}
	return aiDestination{}, assistantProblem(AssistantMoved, "An administrator changed who the assistant sends to. Look at who it is now, and send again.")
}

// AssistantSend is a message of the person's.
type AssistantSend struct {
	ChatID uint // 0 begins a chat
	Text   string
	Files  []uint
	// Access is what the access window listed when the person confirmed it.
	Access []AssistantAccessItem
	// Target is who the page said this goes to. NewTarget says that the person agreed to
	// the whole chat going there.
	Target    AssistantTarget
	NewTarget bool
}

// Send adds a message to a chat, or begins one, and starts the turn that answers it.
// person is bound to the request.
func (a *Assistants) Send(person *MahresourcesContext, session AssistantSession, in AssistantSend) (uint, error) {
	d, err := a.destination(in.Target)
	if err != nil {
		return 0, err
	}
	in.Text = strings.ReplaceAll(strings.ToValidUTF8(strings.TrimSpace(in.Text), "\ufffd"), "\x00", "")
	switch {
	case in.Text == "" && len(in.Files) == 0 && len(in.Access) == 0:
		return 0, pluginAgentRefusal("There is nothing to send yet.")
	case len(in.Text) > assistantMaxMessage:
		return 0, &PluginAgentProblem{Code: PluginAgentTooLarge, Message: fmt.Sprintf("This message is too long: %d characters at most. Attach long texts as a file.", assistantMaxMessage)}
	}
	if err := checkAssistantFiles(person, in.Files, d); err != nil {
		return 0, err
	}
	content := AssistantContent{Text: in.Text, Files: in.Files}
	for _, item := range in.Access {
		name, err := person.assistantAccessName(item)
		if err != nil {
			return 0, err
		}
		content.Access = append(content.Access, AssistantAccessNote{AssistantAccessItem: item, Name: name})
	}
	return a.begin(person, session, in.ChatID, in.Target, func(tx *gorm.DB, chat *models.AssistantChat, news assistantNews) error {
		if chat.LastSeq > 0 && !in.NewTarget && (chat.Provider != d.Provider || chat.Host != d.Host) {
			return assistantProblem(AssistantConfirm, "This chat went to another provider so far. From now on all of it goes to %s.", d.Label)
		}
		if len(content.Access) > 0 {
			if err := addAssistantAccess(tx, chat.ID, content.Access); err != nil {
				return err
			}
		}
		if err := person.claimAssistantFiles(tx, chat.ID, in.Files); err != nil {
			return err
		}
		if chat.LastSeq == 0 {
			if err := tx.Model(chat).Update("title", assistantTitle(in.Text)).Error; err != nil {
				return err
			}
		}
		content.Told, content.Files = news.Lines, slices.Concat(news.Files, in.Files)
		_, err := addAssistantMessage(tx, chat, models.AssistantRoleUser, content, nil)
		return err
	})
}

func checkAssistantFiles(person *MahresourcesContext, ids []uint, d aiDestination) error {
	if len(ids) > pluginAgentMaxFiles {
		return pluginAgentRefusal("At most %d files go with one message, and there are %d.", pluginAgentMaxFiles, len(ids))
	}
	var size int64
	for _, id := range ids {
		file, err := person.AssistantFile(id)
		if err != nil {
			return err
		}
		if file.Kind == PluginAgentImage && !d.Images || file.Kind == PluginAgentPDF && !d.PDF {
			return pluginAgentRefusal("%s cannot read %q: this model does not take %s.", d.name(), file.Name, pluginAgentKindNames[file.Kind][1])
		}
		size += file.SentSize
	}
	if size > assistantMaxFileBytes {
		return &PluginAgentProblem{Code: PluginAgentTooLarge, Message: fmt.Sprintf("Together the files are larger than %d MB.", assistantMaxFileBytes>>20)}
	}
	return nil
}

// Continue goes on with a chat without a new message: after the last open card was
// decided, or after a turn that did not come to its end.
func (a *Assistants) Continue(person *MahresourcesContext, session AssistantSession, chatID uint) error {
	chat, err := person.AssistantChat(chatID)
	if err != nil {
		return err
	}
	target := AssistantTarget{Provider: chat.Provider, Model: chat.Model, Host: chat.Host}
	_, err = a.begin(person, session, chatID, target, func(tx *gorm.DB, chat *models.AssistantChat, news assistantNews) error {
		var last []models.AssistantMessage
		if err := tx.Where("chat_id = ?", chat.ID).Order("seq DESC").Limit(1).Find(&last).Error; err != nil {
			return err
		}
		if len(last) == 0 {
			return pluginAgentRefusal("There is nothing to answer yet.")
		}
		// A provider answers the person's side, never its own.
		if len(news.Lines) == 0 && last[0].Role == models.AssistantRoleAssistant {
			news.Lines = []string{"The person asks you to go on."}
		}
		if len(news.Lines) == 0 {
			return nil
		}
		_, err := addAssistantMessage(tx, chat, models.AssistantRoleUser, AssistantContent{Told: news.Lines, Files: news.Files}, nil)
		return err
	})
	return err
}

// begin changes a chat in one transaction and starts its turn. change is given what
// the assistant has to be told of decisions it has not heard of.
func (a *Assistants) begin(person *MahresourcesContext, session AssistantSession, chatID uint, target AssistantTarget,
	change func(tx *gorm.DB, chat *models.AssistantChat, news assistantNews) error) (uint, error) {
	if _, err := a.destination(target); err != nil {
		return 0, err
	}
	owner := person.actingUserID()
	if owner == 0 {
		return 0, errAssistantNoOwner
	}
	if !a.sends.Allow(strconv.FormatUint(uint64(owner), 10), time.Now()) {
		return 0, assistantProblem(PluginAgentLimited, "That was too many messages in a minute. Wait a moment and try again.")
	}
	a.starting.Lock()
	defer a.starting.Unlock()
	if a.lifetime.Err() != nil {
		return 0, errAssistantShutdown
	}
	a.mu.Lock()
	busy, mine := a.turns[chatID] != nil, 0
	for _, turn := range a.turns {
		if turn.person == owner {
			mine++
		}
	}
	a.mu.Unlock()
	switch {
	case busy:
		return 0, assistantProblem(AssistantBusy, "The assistant is still answering. Wait for it, or stop it first.")
	case mine >= assistantTurnsPerPerson:
		return 0, assistantProblem(PluginAgentLimited, "The assistant is already answering in %d of your chats. Wait for one of them, or stop it.", mine)
	}

	err := person.db.Transaction(func(tx *gorm.DB) error {
		var chat *models.AssistantChat
		if chatID == 0 {
			now := time.Now()
			chat = &models.AssistantChat{CreatedAt: now, LastUsedAt: now, UserID: owner, Title: assistantDefaultTitle}
			if err := tx.Create(chat).Error; err != nil {
				return err
			}
			chatID = chat.ID
		} else {
			var err error
			if chat, err = person.lockAssistantChat(tx, chatID); err != nil {
				return err
			}
		}
		news, err := tellAssistantOutcomes(tx, chat.ID)
		if err != nil {
			return err
		}
		if err := change(tx, chat, news); err != nil {
			return err
		}
		return tx.Model(&models.AssistantChat{}).Where("id = ?", chat.ID).Updates(map[string]any{
			"turn_state": models.AssistantTurnRunning, "turn_error": "",
			"provider": target.Provider, "model": target.Model, "host": target.Host,
		}).Error
	})
	if err != nil {
		return 0, err
	}

	ctx, cancel := context.WithCancelCause(a.lifetime)
	turn := &assistantTurn{chat: chatID, person: owner, session: session, target: target, cancel: cancel, done: make(chan struct{})}
	a.mu.Lock()
	a.turns[chatID] = turn
	a.changedLocked(chatID, true)
	a.mu.Unlock()
	a.running.Add(1)
	go a.run(ctx, turn)
	return chatID, nil
}

// assistantNews is what the assistant has to be told of cards from before its last step.
// about are all requests it hears of now.
type assistantNews struct {
	Lines []string
	Files []uint
	about []uint
}

// tellAssistantOutcomes writes into the last tools' results how their cards stand, and
// answers what there is to tell of cards from before that.
func tellAssistantOutcomes(tx *gorm.DB, chatID uint) (news assistantNews, err error) {
	var requests []models.AssistantRequest
	if err := tx.Where("chat_id = ? AND told = ?", chatID, false).Order("id").Find(&requests).Error; err != nil || len(requests) == 0 {
		return news, err
	}
	outcome := func(r models.AssistantRequest) (text string, files []uint, decided bool) {
		if r.Status == models.AssistantRequestOpen || r.Status == models.AssistantRequestWorking {
			return assistantUndecided, nil, false
		}
		var result AssistantResult
		if r.Result != "" {
			if err := json.Unmarshal([]byte(r.Result), &result); err != nil {
				log.Printf("assistant: chat %d: request %d: %v", chatID, r.ID, err)
			}
		}
		return r.Outcome, result.Files, true
	}

	var last []models.AssistantMessage
	if err := tx.Where("chat_id = ?", chatID).Order("seq DESC").Limit(1).Find(&last).Error; err != nil {
		return news, err
	}
	var content AssistantContent
	if len(last) == 1 && last[0].Role == models.AssistantRoleTool {
		if err := json.Unmarshal([]byte(last[0].Content), &content); err != nil {
			return news, err
		}
	}
	changed := false
	for _, r := range requests {
		text, files, decided := outcome(r)
		if decided {
			news.about = append(news.about, r.ID)
		}
		i := slices.IndexFunc(content.Results, func(result AssistantToolResult) bool { return result.Request == r.ID && result.Text == "" })
		switch {
		case i >= 0:
			content.Results[i].Text, content.Results[i].Files = text, files
			changed = true
		case decided:
			news.Lines = append(news.Lines, fmt.Sprintf("About your request in the call %s, which was still open: %s", r.CallID, text))
			news.Files = append(news.Files, files...)
		}
	}
	if changed {
		encoded, err := json.Marshal(content)
		if err != nil {
			return news, err
		}
		if err := tx.Model(&models.AssistantMessage{}).Where("id = ?", last[0].ID).Update("content", string(encoded)).Error; err != nil {
			return news, err
		}
	}
	if len(news.about) == 0 {
		return news, nil
	}
	return news, tx.Model(&models.AssistantRequest{}).Where("id IN ?", news.about).Update("told", true).Error
}

// Stop ends the turn of a chat and waits until what came of it is stored.
func (a *Assistants) Stop(chatID uint) {
	a.mu.Lock()
	turn := a.turns[chatID]
	a.mu.Unlock()
	if turn != nil {
		turn.cancel(errAssistantStopped)
		<-turn.done
	}
}

// Delete removes a chat and ends its turn.
func (a *Assistants) Delete(person *MahresourcesContext, chatID uint) error {
	if _, err := person.AssistantChat(chatID); err != nil {
		return err
	}
	a.starting.Lock()
	defer a.starting.Unlock()
	a.Stop(chatID)
	if err := person.deleteAssistantChat(chatID); err != nil {
		return err
	}
	a.mu.Lock()
	a.changedLocked(chatID, true)
	delete(a.changes, chatID)
	a.mu.Unlock()
	return nil
}

// run is the turn.
func (a *Assistants) run(ctx context.Context, turn *assistantTurn) {
	defer a.running.Done()
	state, problem := "", ""
	defer func() {
		if p := recover(); p != nil {
			log.Printf("assistant: chat %d: panic: %v\n%s", turn.chat, p, debug.Stack())
			state, problem = models.AssistantTurnFailed, "Something went wrong here. The server's log says what."
		}
		a.finish(turn, state, problem)
	}()
	limited, cancel := context.WithTimeoutCause(ctx, a.limit, errAssistantTooLong)
	defer cancel()
	err := a.steps(limited, turn)
	switch cause := context.Cause(limited); {
	case err == nil:
	case errors.Is(cause, errAssistantStopped):
		state = models.AssistantTurnStopped
	case errors.Is(cause, errAssistantShutdown):
		state = models.AssistantTurnInterrupted
	case errors.Is(cause, errAssistantTooLong):
		state, problem = models.AssistantTurnFailed, fmt.Sprintf("The assistant worked on this for %d minutes without coming to an end. It can go on from here.", int(a.limit/time.Minute))
	default:
		state, problem = models.AssistantTurnFailed, assistantFailure(turn, err)
	}
}

// assistantFailure is the sentence for a turn that failed. What it does not know goes
// to the log.
func assistantFailure(turn *assistantTurn, err error) string {
	var known pluginAgentFailure
	var problem *PluginAgentProblem
	switch {
	case errors.As(err, &known):
		return known.Error()
	case errors.As(err, &problem):
		return problem.Message
	case errors.Is(err, ErrTemplateRunAccessChanged):
		return "You were signed out, or your account changed, while the assistant was working."
	case errors.Is(err, ErrAssistantReachTooLarge):
		return "More was added to this chat than one chat can take in. Remove something from it."
	case errors.Is(err, ErrAssistantChatGone):
		return ErrAssistantChatGone.Error()
	}
	log.Printf("assistant: chat %d: %v", turn.chat, err)
	return "Something went wrong here. The server's log says what."
}

func (a *Assistants) finish(turn *assistantTurn, state, problem string) {
	// Through the server's own handle: the person may be signed out by now.
	if err := a.base.db.Model(&models.AssistantChat{}).Where("id = ?", turn.chat).
		Updates(map[string]any{"turn_state": state, "turn_error": problem}).Error; err != nil {
		log.Printf("assistant: chat %d: end of a turn: %v", turn.chat, err)
	}
	turn.cancel(nil)
	a.mu.Lock()
	delete(a.turns, turn.chat)
	a.changedLocked(turn.chat, true)
	a.mu.Unlock()
	close(turn.done)
}

// steps asks the model and runs its tools until the turn is over.
func (a *Assistants) steps(ctx context.Context, turn *assistantTurn) error {
	tokens := 0
	for range assistantMaxSteps {
		over, used, err := a.step(ctx, turn)
		if over || err != nil {
			return err
		}
		if tokens += used; tokens > assistantMaxTokens {
			return pluginAgentFailure("The assistant used a lot of tokens for this without coming to an end. It can go on from here.")
		}
	}
	return pluginAgentFailure(fmt.Sprintf("The assistant took %d steps without coming to an end. It can go on from here.", assistantMaxSteps))
}

// desk makes the tools as the account and the chat are at this moment. The model can take
// minutes for an answer, and what the person took back meanwhile is taken back.
func (a *Assistants) desk(ctx context.Context, turn *assistantTurn) (*assistantDesk, error) {
	person, err := turn.session.Access(ctx)
	if err != nil {
		return nil, err
	}
	d, err := a.destination(turn.target)
	if err != nil {
		return nil, err
	}
	t, err := person.AssistantTranscript(turn.chat)
	if err != nil {
		return nil, err
	}
	reach, err := person.bindAssistantReach(ctx, assistantItems(t.Access))
	if err != nil {
		return nil, err
	}
	return &assistantDesk{person: person, reach: reach, transcript: t, destination: d, settings: a.base.settings, templates: turn.session.Templates}, nil
}

func (a *Assistants) step(ctx context.Context, turn *assistantTurn) (over bool, used int, err error) {
	desk, err := a.desk(ctx, turn)
	if err != nil {
		return false, 0, err
	}
	person, d := desk.person, desk.destination
	req, err := person.assistantRequest(desk.transcript, d, assistantToolSpecs(desk.tools()))
	if err != nil {
		return false, 0, err
	}
	resp, err := a.callProvider(ctx, turn, d, req)
	// What is written after the person pressed Stop goes through a context that is not
	// over. It is bound to the person all the same.
	keep := person.WithParentContext(context.WithoutCancel(ctx))
	origin := func(m *models.AssistantMessage) {
		m.Provider, m.Model, m.Host, m.Replay = d.Provider, d.Model, d.Host, resp.Replay
	}
	// keepPart stores what was written of an answer that does not come to its end.
	keepPart := func(text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		cut := AssistantContent{Text: text, CutOff: AssistantCutBroken}
		if errors.Is(context.Cause(ctx), errAssistantStopped) {
			cut.CutOff = AssistantCutStopped
		}
		if err := a.store(keep, turn, cut, nil, nil, origin); err != nil {
			log.Printf("assistant: chat %d: keep a part of an answer: %v", turn.chat, err)
		}
	}
	if err != nil {
		a.mu.Lock()
		text := turn.text.String()
		a.mu.Unlock()
		// The provider's own payload was not read to its end.
		keepPart(text)
		return false, 0, err
	}
	used = assistantUsage(resp.Usage)
	content := AssistantContent{Text: resp.Text, Calls: resp.Calls}
	if resp.Finish == "length" {
		content.CutOff = AssistantCutLength
	}
	if len(resp.Calls) == 0 {
		if strings.TrimSpace(resp.Text) == "" {
			return false, used, pluginAgentFailure(d.name() + " sent an empty answer.")
		}
		return true, used, a.store(keep, turn, content, nil, nil, origin)
	}

	results := make([]AssistantToolResult, len(resp.Calls))
	cards := map[int]*models.AssistantRequest{}
	for i, call := range resp.Calls {
		desk, err := a.desk(ctx, turn)
		var result AssistantToolResult
		var card *models.AssistantRequest
		if err == nil {
			result, card = desk.call(ctx, desk.tools(), call)
		}
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		if err != nil {
			resp.Replay = nil // it holds the calls, which are not stored
			keepPart(resp.Text)
			return false, used, err
		}
		results[i] = result
		if card != nil && len(cards) == assistantMaxCards {
			results[i] = AssistantToolResult{CallID: call.ID, IsError: true, Text: ToolErrorResult(fmt.Sprintf("This was not shown: ask for at most %d things at once.", assistantMaxCards)).Text}
		} else if card != nil {
			cards[i] = card
		}
		if result.Label != "" {
			a.mu.Lock()
			turn.steps = append(turn.steps, result.Label)
			a.changedLocked(turn.chat, false)
			a.mu.Unlock()
		}
	}
	return len(cards) > 0, used, a.store(keep, turn, content, results, cards, origin)
}

// store writes a step as a whole: what the model said, the cards it asked for and the
// results of its tools.
func (a *Assistants) store(keep *MahresourcesContext, turn *assistantTurn, content AssistantContent, results []AssistantToolResult,
	cards map[int]*models.AssistantRequest, origin func(*models.AssistantMessage)) error {
	err := keep.db.Transaction(func(tx *gorm.DB) error {
		chat, err := keep.lockAssistantChat(tx, turn.chat)
		if err != nil {
			return err
		}
		if _, err := addAssistantMessage(tx, chat, models.AssistantRoleAssistant, content, origin); err != nil {
			return err
		}
		if len(results) == 0 {
			return nil
		}
		for i := range results {
			if card := cards[i]; card != nil {
				now := time.Now()
				card.CreatedAt, card.UpdatedAt, card.ChatID, card.CallID, card.Status = now, now, turn.chat, results[i].CallID, models.AssistantRequestOpen
				card.Seq = chat.LastSeq + 1
				if err := tx.Create(card).Error; err != nil {
					return err
				}
				results[i].Request = card.ID
			}
		}
		_, err = addAssistantMessage(tx, chat, models.AssistantRoleTool, AssistantContent{Results: results}, nil)
		return err
	})
	a.mu.Lock()
	turn.text.Reset()
	turn.steps = nil
	a.changedLocked(turn.chat, true)
	a.mu.Unlock()
	return err
}

// callProvider is the only place where a chat leaves for a provider.
func (a *Assistants) callProvider(ctx context.Context, turn *assistantTurn, d aiDestination, req ConversationRequest) (ConversationResponse, error) {
	g := a.base.aiGeneration()
	provider, err := g.conversationTo(d)
	if err != nil {
		return ConversationResponse{}, err
	}
	pictures, documents := false, false
	for _, m := range req.Messages {
		pictures = pictures || slices.ContainsFunc(m.Parts, func(p ConversationPart) bool { return p.Type == ConversationPartImage })
		documents = documents || slices.ContainsFunc(m.Parts, func(p ConversationPart) bool { return p.Type == ConversationPartDocument })
	}
	req.OnDelta = func(text string) {
		if text == "" {
			return
		}
		a.mu.Lock()
		turn.text.WriteString(text)
		a.changedLocked(turn.chat, false)
		a.mu.Unlock()
	}
	var resp ConversationResponse
	err = g.inProviderSlot(ctx, a.slotWait, d, func(callCtx context.Context) (err error) {
		start := time.Now()
		resp, err = provider.Converse(callCtx, req)
		var failure error
		if err != nil {
			failure = d.failure(callCtx, err, pictures, documents)
		}
		details := d.callDetails(req, resp, time.Since(start), failure, err)
		chat := turn.chat
		if failure == nil {
			turn.session.Log.Info(models.LogActionSystem, "assistant", &chat, "", "Asked an AI for a chat", details)
		} else {
			turn.session.Log.Warning(models.LogActionSystem, "assistant", &chat, "", "Asked an AI for a chat, without an answer", details)
		}
		return failure
	})
	return resp, err
}

// assistantUsage is what a step counts against the turn's tokens.
func assistantUsage(u ConversationUsage) int {
	value := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	return value(u.Prompt) - value(u.CacheHit)*3/4 + value(u.Completion)
}

// Changed tells waiting pages that something in a chat was written outside of a turn.
func (a *Assistants) Changed(chatID uint) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.changedLocked(chatID, true)
}

func (a *Assistants) changeLocked(chatID uint) *assistantChange {
	c := a.changes[chatID]
	if c == nil {
		a.counter++
		c = &assistantChange{revision: a.counter, stored: a.counter, next: make(chan struct{})}
		a.changes[chatID] = c
	}
	return c
}

func (a *Assistants) changedLocked(chatID uint, stored bool) {
	c := a.changeLocked(chatID)
	a.counter++
	c.revision = a.counter
	if stored {
		c.stored = a.counter
	}
	close(c.next)
	c.next = make(chan struct{})
}

// AssistantProgress is how far a chat is.
type AssistantProgress struct {
	// Revision changes with everything that happens, Stored with what has to be read
	// again from the chat.
	Revision, Stored uint64
	Running          bool
	// Text is the answer that is being written, Steps what was done for it since the
	// last stored message.
	Text  string
	Steps []string
}

// Progress waits until a chat is further than revision after, or for wait to pass.
func (a *Assistants) Progress(ctx context.Context, chatID uint, after uint64, wait time.Duration) AssistantProgress {
	a.mu.Lock()
	c := a.changeLocked(chatID)
	if c.revision == after && wait > 0 {
		next := c.next
		a.mu.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-next:
			// A little of the text comes together in this time.
			select {
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
			}
		case <-timer.C:
		case <-ctx.Done():
		case <-a.lifetime.Done():
		}
		timer.Stop()
		a.mu.Lock()
		c = a.changeLocked(chatID)
	}
	defer a.mu.Unlock()
	p := AssistantProgress{Revision: c.revision, Stored: c.stored}
	if turn := a.turns[chatID]; turn != nil {
		p.Running, p.Text, p.Steps = true, turn.text.String(), slices.Clone(turn.steps)
	}
	return p
}
