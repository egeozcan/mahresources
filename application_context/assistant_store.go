package application_context

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"mahresources/models"
)

// Where chats with the assistant are kept. Every function here is called on a context
// bound to the person, and reaches only what is theirs: the chat is looked up by its id
// and their account, and everything else by the chat.

// AssistantContent is what one message holds.
type AssistantContent struct {
	Text string `json:"text,omitempty"`
	// Files are the ids of attached files, in the order they were attached.
	Files []uint `json:"files,omitempty"`
	// Access is what the person added with the message.
	Access []AssistantAccessNote `json:"access,omitempty"`
	// Told is what the application tells the assistant beside the person's words: what
	// became of earlier cards.
	Told []string `json:"told,omitempty"`
	// Calls and Results belong to the assistant's step and its answer by the tools.
	Calls   []ToolCall            `json:"calls,omitempty"`
	Results []AssistantToolResult `json:"results,omitempty"`
	// CutOff says why the text ends early, if it does.
	CutOff string `json:"cutOff,omitempty"`
}

// Values of AssistantContent.CutOff.
const (
	AssistantCutStopped = "stopped" // by the person
	AssistantCutBroken  = "broken"  // the provider failed in the middle of it
	AssistantCutLength  = "length"  // the model's limit for one answer
)

// AssistantAccessNote is an added item as it was called then.
type AssistantAccessNote struct {
	AssistantAccessItem
	Name string `json:"name"`
}

// AssistantToolResult answers one call.
type AssistantToolResult struct {
	CallID  string `json:"callId"`
	Text    string `json:"text,omitempty"`
	IsError bool   `json:"isError,omitempty"`
	// Label says to the person what was done.
	Label string `json:"label,omitempty"`
	// Files are pictures and documents the tool read, which go along after the results.
	Files []uint `json:"files,omitempty"`
	// Request is the card that stands for the result. Text is empty until the assistant
	// goes on, which is when it is told how the card stands.
	Request uint `json:"request,omitempty"`
}

var (
	// ErrAssistantChatGone is a chat that does not exist or is somebody else's.
	ErrAssistantChatGone = errors.New("this chat does not exist any more")
	errAssistantNoOwner  = errors.New("there is no account this chat could belong to")
)

const (
	maxAssistantChats      = 500 // listed; older ones stay and come up as others go
	assistantTitleRunes    = 80
	assistantDefaultTitle  = "New chat"
	maxAssistantAccessRows = 200
)

// assistantTitle makes a chat's title of its first message.
func assistantTitle(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = pluginAgentName(line)
	if strings.TrimSpace(text) == "" {
		return assistantDefaultTitle
	}
	if utf8.RuneCountInString(line) > assistantTitleRunes {
		line = string([]rune(line)[:assistantTitleRunes]) + "…"
	}
	return line
}

// AssistantChats lists the person's chats, the last used first.
func (ctx *MahresourcesContext) AssistantChats() ([]models.AssistantChat, error) {
	chats := []models.AssistantChat{}
	owner := ctx.actingUserID()
	if owner == 0 {
		return chats, nil
	}
	return chats, ctx.db.Where("user_id = ?", owner).Order("last_used_at DESC, id DESC").Limit(maxAssistantChats).Find(&chats).Error
}

// AssistantChat is one of the person's chats, or ErrAssistantChatGone.
func (ctx *MahresourcesContext) AssistantChat(id uint) (*models.AssistantChat, error) {
	return ctx.assistantChat(ctx.db, id)
}

func (ctx *MahresourcesContext) assistantChat(db *gorm.DB, id uint) (*models.AssistantChat, error) {
	var chats []models.AssistantChat
	if err := db.Where("id = ? AND user_id = ? AND user_id <> 0", id, ctx.actingUserID()).Limit(1).Find(&chats).Error; err != nil {
		return nil, err
	}
	if len(chats) == 0 {
		return nil, ErrAssistantChatGone
	}
	return &chats[0], nil
}

// deleteAssistantChats removes the chats whose ids the query answers, with all their
// rows. What their files hold on the disk is the caller's to remove after the commit.
func deleteAssistantChats(tx *gorm.DB, ids any) error {
	for _, model := range []any{&models.AssistantMessage{}, &models.AssistantAccess{}, &models.AssistantRequest{}, &models.AssistantFile{}} {
		if err := tx.Where("chat_id IN (?)", ids).Delete(model).Error; err != nil {
			return err
		}
	}
	return tx.Where("id IN (?)", ids).Delete(&models.AssistantChat{}).Error
}

// deleteAssistantChat removes one of the person's chats.
func (ctx *MahresourcesContext) deleteAssistantChat(id uint) error {
	var files []models.AssistantFile
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// The row's lock keeps a turn that is just ending from adding to a chat whose
		// rows are already gone.
		if _, err := ctx.lockAssistantChat(tx, id); err != nil {
			return err
		}
		if err := tx.Where("chat_id = ?", id).Find(&files).Error; err != nil {
			return err
		}
		return deleteAssistantChats(tx, []uint{id})
	})
	if err == nil {
		ctx.removeAssistantFiles(files)
	}
	return err
}

// lockAssistantChat takes the lock under which a chat is changed and answers the chat.
func (ctx *MahresourcesContext) lockAssistantChat(tx *gorm.DB, id uint) (*models.AssistantChat, error) {
	if result := tx.Model(&models.AssistantChat{}).Where("id = ? AND user_id = ? AND user_id <> 0", id, ctx.actingUserID()).
		Update("last_seq", gorm.Expr("last_seq")); result.Error != nil {
		return nil, result.Error
	} else if result.RowsAffected == 0 {
		return nil, ErrAssistantChatGone
	}
	return ctx.assistantChat(tx, id)
}

// addAssistantMessage appends a message to a chat that tx has locked.
func addAssistantMessage(tx *gorm.DB, chat *models.AssistantChat, role string, content AssistantContent, set func(*models.AssistantMessage)) (*models.AssistantMessage, error) {
	encoded, err := json.Marshal(content)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	chat.LastSeq++
	if err := tx.Model(&models.AssistantChat{}).Where("id = ?", chat.ID).
		Updates(map[string]any{"last_seq": chat.LastSeq, "last_used_at": now}).Error; err != nil {
		return nil, err
	}
	m := &models.AssistantMessage{CreatedAt: now, ChatID: chat.ID, Seq: chat.LastSeq, Role: role, Content: string(encoded)}
	if set != nil {
		set(m)
	}
	return m, tx.Create(m).Error
}

// AssistantMessage is a stored message with its content read.
type AssistantMessage struct {
	models.AssistantMessage
	Content AssistantContent
}

func assistantMessages(db *gorm.DB, chatID uint) ([]AssistantMessage, error) {
	var rows []models.AssistantMessage
	if err := db.Where("chat_id = ?", chatID).Order("seq").Find(&rows).Error; err != nil {
		return nil, err
	}
	messages := make([]AssistantMessage, len(rows))
	for i, row := range rows {
		messages[i].AssistantMessage = row
		if err := json.Unmarshal([]byte(row.Content), &messages[i].Content); err != nil {
			return nil, fmt.Errorf("message %d of chat %d cannot be read: %w", row.ID, chatID, err)
		}
	}
	return messages, nil
}

// AssistantTranscript is a whole chat.
type AssistantTranscript struct {
	Chat     *models.AssistantChat
	Messages []AssistantMessage
	Access   []models.AssistantAccess
	Requests []models.AssistantRequest
	Files    []models.AssistantFile
}

// AssistantTranscript reads one of the person's chats.
func (ctx *MahresourcesContext) AssistantTranscript(id uint) (*AssistantTranscript, error) {
	t := &AssistantTranscript{}
	err := ctx.db.Transaction(func(tx *gorm.DB) (err error) {
		if t.Chat, err = ctx.assistantChat(tx, id); err != nil {
			return err
		}
		if t.Messages, err = assistantMessages(tx, id); err != nil {
			return err
		}
		return errors.Join(
			tx.Where("chat_id = ?", id).Order("id").Find(&t.Access).Error,
			tx.Where("chat_id = ?", id).Order("id").Find(&t.Requests).Error,
			tx.Where("chat_id = ?", id).Order("id").Find(&t.Files).Error,
		)
	}, models.ReadOnlyTxOptions(ctx.db)...)
	return t, err
}

func assistantItems(rows []models.AssistantAccess) []AssistantAccessItem {
	items := make([]AssistantAccessItem, len(rows))
	for i, row := range rows {
		items[i] = AssistantAccessItem{Kind: row.Kind, ID: row.EntityID, Related: row.Related}
	}
	return items
}

// assistantAccess is what the chat can read from, as it is stored now.
func assistantAccess(db *gorm.DB, chatID uint) ([]models.AssistantAccess, error) {
	var rows []models.AssistantAccess
	return rows, db.Where("chat_id = ?", chatID).Order("id").Find(&rows).Error
}

// addAssistantAccess adds items to a chat that tx has locked. An item that is there
// already takes the new choice about what it links to.
func addAssistantAccess(tx *gorm.DB, chatID uint, items []AssistantAccessNote) error {
	for _, item := range items {
		row := models.AssistantAccess{CreatedAt: time.Now(), ChatID: chatID, Kind: item.Kind, EntityID: item.ID, Related: item.Related, Name: item.Name}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "chat_id"}, {Name: "kind"}, {Name: "entity_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"related", "name"}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}
	var count int64
	if err := tx.Model(&models.AssistantAccess{}).Where("chat_id = ?", chatID).Count(&count).Error; err != nil {
		return err
	}
	if count > maxAssistantAccessRows {
		return ErrAssistantReachTooLarge
	}
	return nil
}

// RemoveAssistantAccess takes an item out of a chat. Nothing of it is read any more, in a
// turn that is under way either; what was read before stays in the chat.
func (ctx *MahresourcesContext) RemoveAssistantAccess(chatID, accessID uint) error {
	return ctx.db.Transaction(func(tx *gorm.DB) error {
		if _, err := ctx.lockAssistantChat(tx, chatID); err != nil {
			return err
		}
		return tx.Where("id = ? AND chat_id = ?", accessID, chatID).Delete(&models.AssistantAccess{}).Error
	})
}

// InterruptAssistantTurns marks the turns a server that ended left behind. It runs
// before requests are served.
func (ctx *MahresourcesContext) InterruptAssistantTurns() error {
	return ctx.db.Transaction(func(tx *gorm.DB) error {
		return errors.Join(
			tx.Model(&models.AssistantRequest{}).Where("status = ?", models.AssistantRequestWorking).
				Updates(map[string]any{"status": models.AssistantRequestOpen, "domain_wide": false, "updated_at": time.Now(), "problem": assistantWorkInterrupted}).Error,
			tx.Model(&models.AssistantChat{}).Where("turn_state = ?", models.AssistantTurnRunning).
				Update("turn_state", models.AssistantTurnInterrupted).Error,
		)
	})
}

// assistantWorkInterrupted is shown on a card whose work the end of the server cut off.
const assistantWorkInterrupted = "The server stopped while this was being carried out. Check whether it was done before you allow it again."
