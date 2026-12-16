package auth

import (
	"context"

	"mahresources/models"
)

// EntityForRender returns the entity a shortcode render for this request may
// read. A note's block content holds editor-only data (a calendar block's feed
// URL, an app block's draft), and [property path="Blocks.0.Content"] prints it,
// so a request whose principal cannot write gets the note projected through
// models.NoteWithoutEditorContent before any shortcode context is built from it.
// Every other entity, and every writer, is returned unchanged. The decision is
// the request principal's CanWrite, so a guest is a non-writer and auth-off
// (a super-user principal) is a writer.
func EntityForRender(ctx context.Context, entity any) any {
	note, ok := entity.(*models.Note)
	if !ok || PrincipalFromContext(ctx).CanWrite() {
		return entity
	}
	return models.NoteWithoutEditorContent(note)
}
