package application_context

import (
	"encoding/json"
	"fmt"
	"strings"

	"mahresources/models/block_types"
	"mahresources/noteapplint"
)

// NoteAppLintError is an app block's content refused by the lint: every error
// finding, each with its line. The generic block routes answer it with the same
// 422 as PUT /v1/note/app/content.
type NoteAppLintError struct {
	Errors []noteapplint.Finding
}

func (e *NoteAppLintError) Error() string {
	parts := make([]string, len(e.Errors))
	for i, f := range e.Errors {
		parts[i] = f.String()
	}
	return "app content has problems: " + strings.Join(parts, "; ")
}

// LintNoteAppContent lints an app block's content. grantNames and write say
// what the block's grants are (nil grantNames skips the unknown-grant warning,
// which is what a block that has no grants yet gets). The content's shape must
// already be valid; a shape error is returned as an error. Lint errors are in
// the result, not the error: the caller decides whether they refuse the save.
func LintNoteAppContent(content json.RawMessage, grantNames []string, hasWriteGrant bool) (noteapplint.Result, error) {
	c, err := block_types.ParseAppContent(content)
	if err != nil {
		return noteapplint.Result{}, err
	}
	return noteapplint.Lint(c.HTML, noteapplint.Options{GrantNames: grantNames, HasWriteGrant: hasWriteGrant}), nil
}

// lintAppBlock runs the lint for a save of blockID's content (0 for a block not
// yet created) and returns a *NoteAppLintError when it finds errors.
func (ctx *MahresourcesContext) lintAppBlock(content json.RawMessage, blockID uint) error {
	var names []string
	write := false
	if blockID != 0 {
		grants, err := ListNoteAppGrants(ctx.unscopedDB(), blockID)
		if err != nil {
			return fmt.Errorf("could not read the app's grants: %w", err)
		}
		names = []string{}
		for _, g := range grants {
			names = append(names, g.Row.Name)
			if g.Grant.Collection != nil && (g.Grant.Collection.Permits(AppPermCreate) || g.Grant.Collection.Permits(AppPermUpdate)) {
				write = true
			}
		}
	}
	res, err := LintNoteAppContent(content, names, write)
	if err != nil {
		return err
	}
	if res.HasErrors() {
		return &NoteAppLintError{Errors: res.Errors}
	}
	return nil
}
