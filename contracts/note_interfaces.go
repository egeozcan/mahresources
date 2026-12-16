package contracts

import (
	"context"

	"mahresources/models"
	"mahresources/models/query_models"
)

type NoteReader interface {
	GetNotes(offset, maxResults int, query *query_models.NoteQuery) ([]models.Note, error)
	GetNote(id uint) (*models.Note, error)
	// ShareTokenFor is the note's share token if the bound principal's scope
	// lets it hold one, or nil (#156). Write capability is the caller's check.
	ShareTokenFor(note *models.Note) *string
}

type NoteWriter interface {
	CreateOrUpdateNote(noteQuery *query_models.NoteEditor) (*models.Note, error)
	BulkNoteTagEditor
	BulkNoteGroupEditor
	BulkNoteMetaEditor
}

// NoteWriteReader combines writing with reading for partial-update support
type NoteWriteReader interface {
	NoteWriter
	GetNote(id uint) (*models.Note, error)
}

type NoteDeleter interface {
	DeleteNote(noteId uint) error
	BulkDeleteNotes(query *query_models.BulkQuery) error
}

type NoteTypeWriter interface {
	CreateOrUpdateNoteType(query *query_models.NoteTypeEditor) (*models.NoteType, error)
	GetNoteType(id uint) (*models.NoteType, error)
}

type NoteTypeDeleter interface {
	DeleteNoteType(noteTypeId uint) error
}

// NoteMetaReader provides access to note metadata keys
type NoteMetaReader interface {
	NoteMetaKeys() ([]MetaKey, error)
}

// NoteTypeReader provides read access to note types
type NoteTypeReader interface {
	GetNoteTypes(query *query_models.NoteTypeQuery, offset, maxResults int) ([]models.NoteType, error)
}

// NoteSharer provides note sharing operations via share tokens
type NoteSharer interface {
	ShareNote(noteId uint) (string, error)
	// RequireHumanToShareNote refuses (with a note-app owner error carrying the
	// note page's address) a share that would turn on approved note app grants
	// when the request is not from a person. Nil when sharing may go ahead.
	RequireHumanToShareNote(req context.Context, noteId uint) error
	UnshareNote(noteId uint) error
	GetNoteByShareToken(token string) (*models.Note, error)
	BulkUnshareNotes(ids []uint) (int, error)
	// ShareEnabled reports whether a /s/<token> URL can actually be served.
	// Finding 7: the endpoint minted tokens with no such check, so with sharing
	// switched off it answered 200 with a link the primary server has no route
	// for. Revoking stays available whatever this says — a note already marked
	// shared must always be un-shareable.
	ShareEnabled() bool
}

// BulkNoteTagEditor handles bulk tag operations on notes
type BulkNoteTagEditor interface {
	BulkAddTagsToNotes(query *query_models.BulkEditQuery) error
	BulkRemoveTagsFromNotes(query *query_models.BulkEditQuery) error
}

// BulkNoteGroupEditor handles bulk group operations on notes
type BulkNoteGroupEditor interface {
	BulkAddGroupsToNotes(query *query_models.BulkEditQuery) error
}

// BulkNoteMetaEditor handles bulk meta operations on notes
type BulkNoteMetaEditor interface {
	BulkAddMetaToNotes(query *query_models.BulkEditMetaQuery) error
}
