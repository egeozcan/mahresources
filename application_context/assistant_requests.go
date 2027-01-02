package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"mahresources/models"
)

// What the person decides about a card. What they allow is carried out here, in their
// own request and with their own account's rights, and never in a turn.

// The decisions. A card that asks questions is answered or skipped, every other one is
// allowed or denied.
const (
	AssistantAllow  = "allow"
	AssistantDeny   = "deny"
	AssistantAnswer = "answer"
	AssistantSkip   = "skip"
)

// AssistantDecision is what the person does with a card.
type AssistantDecision struct {
	Action string `json:"action"`
	// Answers belong to the questions of a card, in their order.
	Answers []AssistantReply `json:"answers"`
	// OwnerID is the group a new item goes in, if the person chose it on the card; 0: none.
	OwnerID *uint `json:"ownerId"`
	// Domain makes a decision about a link hold for all of its domain in this chat.
	Domain bool `json:"domain"`
	// GoOn tells the assistant at once. Without it, it hears with the next message.
	GoOn bool `json:"goOn"`
}

// AssistantReply answers one question: the chosen options by their place, and the
// person's own words. Both empty: not answered.
type AssistantReply struct {
	Options []int  `json:"options,omitempty"`
	Text    string `json:"text,omitempty"`
}

// AssistantResult is what came of a card, for the card.
type AssistantResult struct {
	Answers []AssistantReply `json:"answers,omitempty"`
	// Item is what was made or changed.
	Item *AssistantAccessNote `json:"item,omitempty"`
	// Notice is what did not go as it should, although the rest was done.
	Notice string `json:"notice,omitempty"`
	// Files are what a loaded link brought.
	Files []uint `json:"files,omitempty"`
}

// assistantDone is a request that was carried out.
type assistantDone struct {
	AssistantResult
	// Outcome is what the assistant is told.
	Outcome string
	// Access is added to the chat with it.
	Access []AssistantAccessNote
}

// assistantStale says that what a card would change is not what it was when the card was
// made. base is what it is now.
type assistantStale struct{ base string }

func (assistantStale) Error() string {
	return "This was changed in the meantime. The card now shows it as it is. Look at it again before you allow it."
}

// AssistantDecided is the code of a refusal: somebody, or another tab, was faster.
const AssistantDecided = "decided"

var errAssistantDecided = assistantProblem(AssistantDecided, "This was decided already.")

// Decide takes the person's decision about a card, carries out what they allow, and lets
// the assistant go on if they want that and no other card of the same step is open.
func (a *Assistants) Decide(person *MahresourcesContext, session AssistantSession, chatID, requestID uint, in AssistantDecision) error {
	if _, err := person.AssistantChat(chatID); err != nil {
		return err
	}
	var found []models.AssistantRequest
	if err := person.db.Where("id = ? AND chat_id = ?", requestID, chatID).Limit(1).Find(&found).Error; err != nil {
		return err
	}
	if len(found) == 0 {
		return ErrAssistantChatGone
	}
	r := found[0]
	if r.Status != models.AssistantRequestOpen {
		return errAssistantDecided
	}
	if err := a.decide(person, r, in); err != nil {
		return err
	}
	if !in.GoOn {
		return nil
	}
	var open int64
	if err := person.db.Model(&models.AssistantRequest{}).Where("chat_id = ? AND seq = ? AND status IN ?", chatID, r.Seq,
		[]string{models.AssistantRequestOpen, models.AssistantRequestWorking}).Count(&open).Error; err != nil || open > 0 {
		return err
	}
	return a.goOn(person, session, chatID, r.ID)
}

func (a *Assistants) decide(person *MahresourcesContext, r models.AssistantRequest, in AssistantDecision) error {
	defer a.Changed(r.ChatID)
	questions := r.Kind == models.AssistantRequestQuestions
	set := map[string]any{}
	switch {
	case questions && in.Action == AssistantAnswer:
		answers, outcome, err := assistantReplies(r, in.Answers)
		if err != nil {
			return err
		}
		set["status"], set["outcome"], set["result"] = models.AssistantRequestAnswered, outcome, MarshalToolJSON(AssistantResult{Answers: answers})
	case questions && in.Action == AssistantSkip:
		set["status"], set["outcome"] = models.AssistantRequestSkipped, "The person skipped these questions. Go on with what seems best, or say what you cannot do without an answer."
	case !questions && in.Action == AssistantDeny:
		set["status"], set["outcome"] = models.AssistantRequestDenied, assistantDenied(r, in)
	case !questions && in.Action == AssistantAllow:
		return a.allow(person, r, in)
	default:
		return pluginAgentRefusal("This cannot be done with this card.")
	}
	set["problem"] = ""
	return takeAssistantDecision(person.db, r, in, set)
}

// takeAssistantDecision moves an open card as the person decided. What they say about a
// whole domain stands on this card alone: whatever was said before on another one, and
// even if that one is still being carried out, the last word holds.
func takeAssistantDecision(db *gorm.DB, r models.AssistantRequest, in AssistantDecision, set map[string]any) error {
	if !in.Domain || r.Kind != models.AssistantRequestURL {
		return moveAssistantRequest(db, r, models.AssistantRequestOpen, set)
	}
	set["domain_wide"] = true
	return db.Transaction(func(tx *gorm.DB) error {
		if err := forgetAssistantDomain(tx, r.ChatID, r.Domain); err != nil {
			return err
		}
		return moveAssistantRequest(tx, r, models.AssistantRequestOpen, set)
	})
}

// moveAssistantRequest changes a card that is still in the state from. Two tabs, or two
// clicks, cannot both move it.
func moveAssistantRequest(db *gorm.DB, r models.AssistantRequest, from string, set map[string]any) error {
	set["updated_at"] = time.Now()
	moved := db.Model(&models.AssistantRequest{}).Where("id = ? AND chat_id = ? AND status = ?", r.ID, r.ChatID, from).Updates(set)
	if moved.Error == nil && moved.RowsAffected == 0 {
		return errAssistantDecided
	}
	return moved.Error
}

func assistantDenied(r models.AssistantRequest, in AssistantDecision) string {
	if r.Kind == models.AssistantRequestURL && in.Domain {
		return fmt.Sprintf("The person did not allow this, and allows no link to %s in this chat.", r.Domain)
	}
	return "The person did not allow this. Do not ask for the same thing again unless they want it."
}

// allow carries a request out. While that lasts the card is working, and a failure opens
// it again with the reason on it.
func (a *Assistants) allow(person *MahresourcesContext, r models.AssistantRequest, in AssistantDecision) (err error) {
	if err := takeAssistantDecision(person.db, r, in, map[string]any{"status": models.AssistantRequestWorking, "problem": ""}); err != nil {
		return err
	}
	a.Changed(r.ChatID)
	// What is done is done, also when the page is closed meanwhile.
	keep := person.WithParentContext(a.lifetime)
	settled := false
	reopen := func(set map[string]any) {
		set["status"], set["domain_wide"] = models.AssistantRequestOpen, false
		if err := moveAssistantRequest(keep.db, r, models.AssistantRequestWorking, set); err != nil && !errors.Is(err, errAssistantDecided) {
			log.Printf("assistant: chat %d: request %d: %v", r.ChatID, r.ID, err)
		}
	}
	defer func() {
		if settled {
			return
		}
		if p := recover(); p != nil {
			log.Printf("assistant: chat %d: request %d: panic: %v\n%s", r.ChatID, r.ID, p, debug.Stack())
			err = pluginAgentRefusal("Something went wrong here. The server's log says what.")
		}
		reopen(map[string]any{"problem": "Something went wrong here. The server's log says what."})
	}()

	done, err := a.carryOut(keep, r, in)
	if err != nil {
		settled = true
		set := map[string]any{"problem": err.Error()}
		var stale assistantStale
		if errors.As(err, &stale) {
			set["base"] = stale.base
		}
		reopen(set)
		return pluginAgentRefusal("%s", err.Error())
	}
	added, err := keep.notInAssistantReach(a.lifetime, r.ChatID, done.Access)
	if err != nil {
		log.Printf("assistant: chat %d: request %d: %v", r.ChatID, r.ID, err)
		added = done.Access
	}
	settle := func(added []AssistantAccessNote) error {
		return keep.db.Transaction(func(tx *gorm.DB) error {
			if _, err := keep.lockAssistantChat(tx, r.ChatID); err != nil {
				return err
			}
			if len(added) > 0 {
				if err := addAssistantAccess(tx, r.ChatID, added); err != nil {
					return err
				}
			}
			return moveAssistantRequest(tx, r, models.AssistantRequestWorking, map[string]any{
				"status": models.AssistantRequestAllowed, "outcome": done.Outcome, "result": MarshalToolJSON(done.AssistantResult),
			})
		})
	}
	told := done.Outcome
	if len(done.Access) > 0 {
		done.Outcome = told + " What was made belongs to this chat."
	}
	if err = settle(added); errors.Is(err, ErrAssistantReachTooLarge) {
		// It is made all the same. To open the card again would have it made twice.
		done.Notice = strings.TrimSpace(done.Notice + " There is no room in this chat for it, so the assistant cannot read it.")
		done.Outcome = told + " There is no room in this chat for it, so you cannot read it."
		err = settle(nil)
	}
	// From here on a panic is not about this request. A failure leaves it open, although
	// what was asked for is done; the problem on the card says so.
	settled = true
	if errors.Is(err, ErrAssistantChatGone) {
		return err
	}
	if err != nil {
		log.Printf("assistant: chat %d: request %d was carried out and could not be marked so: %v", r.ChatID, r.ID, err)
		reopen(map[string]any{"problem": assistantWorkInterrupted})
	}
	return err
}

// notInAssistantReach leaves out the items that the chat can read already.
func (ctx *MahresourcesContext) notInAssistantReach(parent context.Context, chatID uint, items []AssistantAccessNote) ([]AssistantAccessNote, error) {
	if len(items) == 0 {
		return nil, nil
	}
	rows, err := assistantAccess(ctx.db, chatID)
	if err != nil {
		return nil, err
	}
	reach, err := ctx.bindAssistantReach(parent, assistantItems(rows))
	if err != nil {
		return nil, err
	}
	var outside []AssistantAccessNote
	for _, item := range items {
		if seen, err := reach.sees(item.Kind, item.ID); err != nil {
			return nil, err
		} else if !seen {
			outside = append(outside, item)
		}
	}
	return outside, nil
}

// carryOut does what a request asks for.
func (a *Assistants) carryOut(person *MahresourcesContext, r models.AssistantRequest, in AssistantDecision) (assistantDone, error) {
	if r.Kind == models.AssistantRequestURL {
		var link AssistantLink
		if err := json.Unmarshal([]byte(r.Payload), &link); err != nil {
			return assistantDone{}, err
		}
		return person.applyAssistantLink(r.ChatID, link)
	}
	if err := person.requireWriteRole("change the library through the assistant"); err != nil {
		return assistantDone{}, err
	}
	switch r.Kind {
	case models.AssistantRequestCreate, models.AssistantRequestEdit:
		var p AssistantProposal
		if err := json.Unmarshal([]byte(r.Payload), &p); err != nil {
			return assistantDone{}, err
		}
		if r.Kind == models.AssistantRequestEdit {
			return person.applyAssistantEdit(p, r.Base)
		}
		if in.OwnerID != nil {
			p.OwnerID = *in.OwnerID
		}
		return person.applyAssistantCreate(r.ChatID, p)
	case models.AssistantRequestDefinition:
		var p AssistantDefinition
		if err := json.Unmarshal([]byte(r.Payload), &p); err != nil {
			return assistantDone{}, err
		}
		return person.applyAssistantDefinition(p, r.Base)
	}
	return assistantDone{}, fmt.Errorf("unknown kind of request %q", r.Kind)
}

// errAssistantTold says that another decision, made at the same moment, has told the
// assistant of this one already.
var errAssistantTold = errors.New("the assistant knows already")

// goOn starts a turn that tells the assistant of a decision. If one is running, it hears
// of it with the next message.
func (a *Assistants) goOn(person *MahresourcesContext, session AssistantSession, chatID, requestID uint) error {
	chat, err := person.AssistantChat(chatID)
	if err != nil {
		return err
	}
	target := AssistantTarget{Provider: chat.Provider, Model: chat.Model, Host: chat.Host}
	_, err = a.begin(person, session, chatID, target, func(tx *gorm.DB, chat *models.AssistantChat, news assistantNews) error {
		if !slices.Contains(news.about, requestID) {
			return errAssistantTold
		}
		if len(news.Lines) == 0 {
			return nil
		}
		_, err := addAssistantMessage(tx, chat, models.AssistantRoleUser, AssistantContent{Told: news.Lines, Files: news.Files}, nil)
		return err
	})
	var problem *PluginAgentProblem
	if errors.Is(err, errAssistantTold) || errors.As(err, &problem) && problem.Code == AssistantBusy {
		return nil
	}
	return err
}

// assistantReplies checks the person's answers and says them to the assistant.
func assistantReplies(r models.AssistantRequest, answers []AssistantReply) ([]AssistantReply, string, error) {
	var card AssistantQuestions
	if err := json.Unmarshal([]byte(r.Payload), &card); err != nil {
		return nil, "", err
	}
	if len(answers) != len(card.Questions) {
		return nil, "", pluginAgentRefusal("These answers do not belong to these questions. Load the page again.")
	}
	said, any := []string{"The person answered:"}, false
	for i, q := range card.Questions {
		answer := &answers[i]
		answer.Text = strings.ReplaceAll(strings.ToValidUTF8(strings.TrimSpace(answer.Text), "\ufffd"), "\x00", "")
		if utf8.RuneCountInString(answer.Text) > assistantMaxReply {
			return nil, "", pluginAgentRefusal("An answer is too long: %d characters at most.", assistantMaxReply)
		}
		if answer.Text != "" && !q.FreeText || len(answer.Options) > 1 && !q.Multiple {
			return nil, "", pluginAgentRefusal("These answers do not belong to these questions. Load the page again.")
		}
		var parts []string
		for j, option := range answer.Options {
			if option < 0 || option >= len(q.Options) || slices.Contains(answer.Options[:j], option) {
				return nil, "", pluginAgentRefusal("These answers do not belong to these questions. Load the page again.")
			}
			parts = append(parts, q.Options[option])
		}
		switch {
		case answer.Text != "" && len(q.Options) > 0:
			parts = append(parts, "in their own words: "+answer.Text)
		case answer.Text != "":
			parts = append(parts, answer.Text)
		}
		if len(parts) == 0 {
			parts = []string{"(not answered)"}
		} else {
			any = true
		}
		said = append(said, fmt.Sprintf("%d. %s\n   %s", i+1, q.Question, strings.Join(parts, "; ")))
	}
	if !any {
		return nil, "", pluginAgentRefusal("Answer at least one of the questions, or skip them.")
	}
	return answers, strings.Join(said, "\n"), nil
}
