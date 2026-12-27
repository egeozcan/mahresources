package template_filters

import (
	"context"
	"encoding/json"
	"log"
	"regexp"

	"mahresources/models"
	"mahresources/shortcodes"
)

var shareHexColorRe = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// SanitizeShareHexColor returns color if it is a valid #rgb or #rrggbb hex
// color, or "" otherwise, so legacy or imported values cannot inject CSS into
// inline style bindings on share pages.
func SanitizeShareHexColor(color string) string {
	if shareHexColorRe.MatchString(color) {
		return color
	}
	return ""
}

// RenderShareSlot renders a note type template for a note's public share page,
// or a preview of one, in a mode fit for an anonymous surface:
//
//   - No query executor: [mrql] must not run queries on the unauthenticated
//     surface (it would leak beyond the shared note and add DB load). With the
//     failure markers this renders an HTML comment, not raw shortcode text.
//   - No plugin renderer: plugin Lua runs against the unscoped DB handle, so an
//     anonymous surface must never trigger it. [plugin:*] renders a comment.
//   - No listers and no adjacent or action resolver: what they show depends on
//     the viewer's rights, and a visitor has none.
//   - No deferred or refresh signer: this server has no route to ask again, so
//     [lazy] and [details] render inline.
//   - ForceReadOnly makes every [meta] non-editable, so the page ships no edit
//     affordance that would POST to the primary server.
//
// [property]/[conditional]/[each]/[link]/[partial]/[excerpt] are pure functions
// over the already-authorized note and run normally. WithPublicSharePage tells
// [excerpt] to leave out its more= link, which would point at a detail page the
// share server does not serve.
//
// It only takes capabilities away. ctx keeps its deadline, render budget and
// partial resolver, and whether credential fields are readable stays the
// caller's decision: a visitor holds the share token already, an editor
// previewing the slot may not. A stylesheet needs WithinCSS on ctx. Build metaCtx from SharedTemplateNote. The error
// is a budget or cancellation stop.
func RenderShareSlot(ctx context.Context, source string, metaCtx shortcodes.MetaShortcodeContext) (string, error) {
	metaCtx.ForceReadOnly = true
	metaCtx.Relations = nil
	ctx = shortcodes.WithPublicSharePage(ctx)
	ctx = WithoutEntityListers(ctx)
	ctx = shortcodes.WithAdjacentResolver(ctx, nil)
	ctx = shortcodes.WithActionResolver(ctx, nil)
	ctx = StaticReplacementContext(ctx)
	return shortcodes.ProcessChecked(ctx, source, metaCtx, nil, nil)
}

// SharedCalendarContent projects a calendar block's Content to the fields an
// anonymous visitor needs: each calendar's id, name and color. The source
// (private ICS URL or resource ID) is dropped. The typed decode means any
// field added later is dropped by default. On a decode error it returns an
// empty list, never the raw content.
func SharedCalendarContent(raw []byte) map[string]interface{} {
	out := []interface{}{}
	if len(raw) > 0 {
		var typed struct {
			Calendars []struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Color string `json:"color"`
			} `json:"calendars"`
		}
		if err := json.Unmarshal(raw, &typed); err != nil {
			log.Printf("Error decoding calendar block content for share page: %v", err)
		} else {
			for _, cal := range typed.Calendars {
				out = append(out, map[string]interface{}{
					"id":    cal.ID,
					"name":  cal.Name,
					"color": SanitizeShareHexColor(cal.Color),
				})
			}
		}
	}
	return map[string]interface{}{"calendars": out}
}

// SharedTemplateNote is the note a share page's templates render against: a
// shallow copy without the associations the share server does not load (owner,
// groups, tags), so that a preview, whose note has them, shows the same, and
// whose calendar blocks carry SharedCalendarContent, the same
// projection the page's own calendar block publishes. [property] walks any
// field of the note, so against the stored note Blocks.N.Content printed the
// private feed URLs that projection drops (#160).
func SharedTemplateNote(note *models.Note) *models.Note {
	copied := *note
	copied.Owner, copied.Groups, copied.Tags = nil, nil, nil
	copied.Blocks = make([]*models.NoteBlock, len(note.Blocks))
	for i, block := range note.Blocks {
		if block == nil || block.Type != "calendar" {
			copied.Blocks[i] = block
			continue
		}
		projected := *block
		raw, err := json.Marshal(SharedCalendarContent(block.Content))
		if err != nil {
			raw = []byte(`{"calendars":[]}`)
		}
		projected.Content = raw
		copied.Blocks[i] = &projected
	}
	if len(note.Resources) > 0 {
		sanitized := make([]*models.Resource, 0, len(note.Resources))
		for _, r := range note.Resources {
			if r == nil {
				continue
			}
			rc := *r
			rc.Location = ""
			rc.OriginalLocation = ""
			rc.StorageLocation = nil
			sanitized = append(sanitized, &rc)
		}
		copied.Resources = sanitized
	}
	return &copied
}
