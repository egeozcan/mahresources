package models

import (
	"encoding/json"
	"mahresources/models/types"
	"time"
)

// NoteBlock represents a content block within a note
type NoteBlock struct {
	ID              uint       `gorm:"primarykey" json:"id"`
	CreatedAt       time.Time  `gorm:"index" json:"createdAt"`
	UpdatedAt       time.Time  `gorm:"index" json:"updatedAt"`
	CreatedByUserId *uint      `gorm:"index" json:"createdByUserId,omitempty"`
	NoteID          uint       `gorm:"index;index:idx_note_type_position,priority:1;index:idx_note_position,priority:1;not null" json:"noteId"`
	Note            *Note      `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Type            string     `gorm:"index:idx_note_type_position,priority:2;not null" json:"type"`
	Position        string     `gorm:"index:idx_note_type_position,priority:3;index:idx_note_position,priority:2;size:64;not null" json:"position"`
	Content         types.JSON `gorm:"not null;default:'{}'" json:"content"`
	State           types.JSON `gorm:"not null;default:'{}'" json:"state"`
}

// TextContent is a text block's markdown: Content's "text" field, or "" when
// the block has none (any other block type, or content that is not an object).
func (b NoteBlock) TextContent() string {
	var content struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b.Content, &content); err != nil {
		return ""
	}
	return content.Text
}

func (NoteBlock) TableName() string {
	return "note_blocks"
}

// WithoutEditorContent returns the block as a viewer who cannot edit the note
// may see it. Two block types hold content only an editor needs:
//
//   - an app block's content is its draft code, which visitors never run and
//     only editors may read, so the copy keeps the title and the language and
//     drops the html;
//   - a calendar block's sources are private feed URLs (bearer credentials for
//     the calendar, sometimes with a password in them) and resource IDs (#164),
//     so the copy keeps each calendar's id, name and color. Events are fetched
//     by the server, which reads the stored content.
//
// Any other block is returned as it is.
func (b NoteBlock) WithoutEditorContent() NoteBlock {
	switch b.Type {
	case "app":
		kept := map[string]json.RawMessage{}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(b.Content, &fields); err == nil {
			for _, k := range []string{"title", "lang"} {
				if v, ok := fields[k]; ok {
					kept[k] = v
				}
			}
		}
		raw, _ := json.Marshal(kept)
		b.Content = raw
	case "calendar":
		type display struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Color string `json:"color"`
		}
		var typed struct {
			Calendars []display `json:"calendars"`
		}
		_ = json.Unmarshal(b.Content, &typed)
		if typed.Calendars == nil {
			typed.Calendars = []display{}
		}
		raw, _ := json.Marshal(typed)
		b.Content = raw
	}
	return b
}

// BlocksWithoutEditorContent applies WithoutEditorContent to every block of a list.
func BlocksWithoutEditorContent(blocks []NoteBlock) []NoteBlock {
	out := make([]NoteBlock, len(blocks))
	for i, b := range blocks {
		out[i] = b.WithoutEditorContent()
	}
	return out
}

// NoteWithoutEditorContent returns a copy of the note whose blocks carry only
// what a viewer who cannot edit it may see (WithoutEditorContent). The note
// passed in is not changed.
func NoteWithoutEditorContent(note *Note) *Note {
	if note == nil || len(note.Blocks) == 0 {
		return note
	}
	stripped := *note
	stripped.Blocks = make([]*NoteBlock, len(note.Blocks))
	for i, b := range note.Blocks {
		if b == nil {
			continue
		}
		c := b.WithoutEditorContent()
		stripped.Blocks[i] = &c
	}
	return &stripped
}
