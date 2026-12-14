package api_handlers

import (
	"fmt"
	"net/http"
	"testing"

	"mahresources/application_context"
	"mahresources/models/block_types"
)

func TestBlockWriteErrorStatus_AppBlocks(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"lint refusal", &application_context.NoteAppLintError{}, http.StatusUnprocessableEntity},
		{"wrapped lint refusal", fmt.Errorf("save: %w", &application_context.NoteAppLintError{}), http.StatusUnprocessableEntity},
		{"too large", block_types.ErrAppContentTooLarge, http.StatusRequestEntityTooLarge},
		{"reference out of scope", application_context.ErrBlockReferenceOutOfScope, http.StatusForbidden},
		{"anything else", fmt.Errorf("bad"), http.StatusBadRequest},
	}
	for _, c := range cases {
		if got := blockWriteErrorStatus(c.err); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
