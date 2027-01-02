package models

import "time"

// The chat with the assistant (docs/architecture/assistant.md). Everything here
// belongs to one person. None of it has a foreign key: a chat goes with its rows in
// DeleteAssistantChat and DeleteUser, and an added entity may be gone by the time the
// chat is read.

// What a person can add to a chat with the assistant.
const (
	AssistantAccessGroup    = "group"
	AssistantAccessNote     = "note"
	AssistantAccessResource = "resource"
	AssistantAccessTag      = "tag"
)

// Values of AssistantChat.TurnState. Empty: nothing is running and nothing went wrong.
const (
	AssistantTurnRunning     = "running"
	AssistantTurnStopped     = "stopped"     // by the person
	AssistantTurnFailed      = "failed"      // TurnError says why
	AssistantTurnInterrupted = "interrupted" // the server ended during it
)

// AssistantChat is one conversation.
type AssistantChat struct {
	ID         uint      `gorm:"primarykey"`
	CreatedAt  time.Time `gorm:"not null"`
	UserID     uint      `gorm:"not null;index:idx_assistant_chat_owner,priority:1"`
	LastUsedAt time.Time `gorm:"not null;index:idx_assistant_chat_owner,priority:2"`
	Title      string    `gorm:"not null"`
	// Who the last message went to. A change of Provider or Host sends the whole chat
	// to somebody new, which the person confirms.
	Provider  string `gorm:"not null;default:''"`
	Model     string `gorm:"not null;default:''"`
	Host      string `gorm:"not null;default:''"`
	TurnState string `gorm:"not null;default:'';index"`
	TurnError string `gorm:"not null;default:''"`
	// LastSeq is the Seq of the last message. Counting it up is also the lock under
	// which a chat is changed.
	LastSeq uint `gorm:"not null;default:0"`
}

// Values of AssistantMessage.Role.
const (
	AssistantRoleUser      = "user"
	AssistantRoleAssistant = "assistant"
	AssistantRoleTool      = "tool"
)

// AssistantMessage is one message of a chat, in the order of Seq. A message of the
// assistant that calls tools is always followed by one of role tool that answers
// every call.
type AssistantMessage struct {
	ID        uint      `gorm:"primarykey"`
	CreatedAt time.Time `gorm:"not null"`
	ChatID    uint      `gorm:"not null;uniqueIndex:idx_assistant_message_seq,priority:1"`
	Seq       uint      `gorm:"not null;uniqueIndex:idx_assistant_message_seq,priority:2"`
	Role      string    `gorm:"not null"`
	// Content is JSON (application_context.AssistantContent).
	Content string `gorm:"type:text;not null"`
	// Replay is the provider's own payload, which only the same Provider, Model and
	// Host get back.
	Replay   []byte
	Provider string `gorm:"not null;default:''"`
	Model    string `gorm:"not null;default:''"`
	Host     string `gorm:"not null;default:''"`
}

// AssistantAccess is one thing a person added to a chat. What it makes readable is
// worked out anew before every step.
type AssistantAccess struct {
	ID        uint      `gorm:"primarykey"`
	CreatedAt time.Time `gorm:"not null"`
	ChatID    uint      `gorm:"not null;uniqueIndex:idx_assistant_access_item,priority:1"`
	Kind      string    `gorm:"not null;uniqueIndex:idx_assistant_access_item,priority:2"`
	EntityID  uint      `gorm:"not null;uniqueIndex:idx_assistant_access_item,priority:3"`
	Related   bool      `gorm:"not null;default:false"`
	// Name is what it was called when it was added.
	Name string `gorm:"not null"`
}

// TableName keeps the plural out of GORM's hands.
func (AssistantAccess) TableName() string { return "assistant_access" }

// AssistantFile is a file a person attached, or a copy of a resource's file that the
// assistant looked at. Both locations are under the private root _assistant.
type AssistantFile struct {
	ID        uint      `gorm:"primarykey"`
	CreatedAt time.Time `gorm:"not null"`
	UserID    uint      `gorm:"not null;index"`
	// ChatID is 0 until the message that carries the file is sent.
	ChatID uint   `gorm:"not null;default:0;index"`
	Name   string `gorm:"not null"`
	// Kind is image, pdf or text: what the bytes are, whatever the name says.
	Kind string `gorm:"not null"`
	Size int64  `gorm:"not null"`
	// Original is the file as it came, empty for a resource, which has its own.
	Original string `gorm:"not null;default:''"`
	// Prepared is what a provider gets, SentSize how large that is.
	Prepared   string `gorm:"not null"`
	SentSize   int64  `gorm:"not null"`
	MediaType  string `gorm:"not null;default:''"`
	ResourceID uint   `gorm:"not null;default:0"`
	// URL is where a loaded link came from.
	URL string `gorm:"not null;default:''"`
}

// Values of AssistantRequest.Kind.
const (
	AssistantRequestQuestions  = "questions"
	AssistantRequestCreate     = "create"
	AssistantRequestEdit       = "edit"
	AssistantRequestDefinition = "definition"
	AssistantRequestURL        = "url"
)

// Values of AssistantRequest.Status.
const (
	AssistantRequestOpen     = "open"
	AssistantRequestWorking  = "working" // allowed, and being carried out
	AssistantRequestAllowed  = "allowed"
	AssistantRequestDenied   = "denied"
	AssistantRequestAnswered = "answered"
	AssistantRequestSkipped  = "skipped"
)

// AssistantRequest is a card: something the assistant asks of the person. It stays
// open until they decide, however long that takes.
type AssistantRequest struct {
	ID        uint      `gorm:"primarykey"`
	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`
	ChatID    uint      `gorm:"not null;index"`
	// Seq is that of the message of role tool which holds the card.
	Seq    uint   `gorm:"not null"`
	CallID string `gorm:"not null"`
	Kind   string `gorm:"not null"`
	// Payload and Base are JSON: what is asked for, and for an edit what the touched
	// fields held when the card was made.
	Payload string `gorm:"type:text;not null"`
	Base    string `gorm:"type:text;not null;default:''"`
	Status  string `gorm:"not null"`
	// Domain is the registrable domain of a URL request, DomainWide that the decision
	// holds for all of it in this chat.
	Domain     string `gorm:"not null;default:''"`
	DomainWide bool   `gorm:"not null;default:false"`
	// Problem is why carrying it out failed. The card is open again then.
	Problem string `gorm:"type:text;not null;default:''"`
	// Outcome is what the assistant is told, Result JSON for the card. Told says that it
	// has been told the decision, not merely that there was none yet.
	Outcome string `gorm:"type:text;not null;default:''"`
	Result  string `gorm:"type:text;not null;default:''"`
	Told    bool   `gorm:"not null;default:false"`
}
