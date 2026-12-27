package application_context

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"mahresources/models"
	"mahresources/models/block_types"
)

// What the share server needs to know about note apps: a light resolver for the
// three app routes, the apps a share page renders, and SharedNoteExposure, the
// one function that decides what a share page shows at all
// (docs/plans/2026-12-14-note-apps.md, "Visitor surface").
//
// These are reads only. The tables are written by note_app_store.go and
// note_app_context.go.

// AppShareRef names an app block that is reachable through a share token.
type AppShareRef struct {
	NoteID, BlockID uint
}

// ResolveAppShare finds the note that is currently shared under token and checks
// that blockID is an app block of it. It selects ids only: GetNoteByShareToken
// preloads every block (up to 512 KiB of HTML for an app), which the call, health
// and frame routes have no use for. A token that is not current, a block that is
// not an app and another note's block all give the same error, so a route can
// answer 404 without saying which.
func (ctx *MahresourcesContext) ResolveAppShare(token string, blockID uint) (*AppShareRef, error) {
	if token == "" || len(token) > maxShareTokenLen {
		return nil, fmt.Errorf("share token required")
	}
	db := ctx.unscopedDB()
	var note models.Note
	res := db.Model(&models.Note{}).Select("id, share_token").Where("share_token = ?", token).Limit(1).Find(&note)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 || note.ShareToken == nil || !noteAppTokenEqual(*note.ShareToken, token) {
		return nil, fmt.Errorf("no such share")
	}
	var block models.NoteBlock
	res = db.Model(&models.NoteBlock{}).Select("id, note_id, type").
		Where("id = ? AND note_id = ? AND type = ?", blockID, note.ID, "app").Limit(1).Find(&block)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, fmt.Errorf("no such app block")
	}
	return &AppShareRef{NoteID: note.ID, BlockID: block.ID}, nil
}

// SharedApp is one app block as its share page presents it.
type SharedApp struct {
	BlockID uint
	// Title is the app's published title, or the fixed label "App" while nothing
	// is published (the draft's title is not reviewed, so it is never shown).
	Title string
	// Label is Title made unique among the note's apps ("Title (2)"), and is what
	// the section, the iframe title, the messages region and the frame's main are
	// named, so axe's landmark-unique rule never meets two of the same name.
	Label string
	// State is "live", "paused" or "unpublished".
	State string
	// Published is the published code (nil while unpublished). The share page
	// never reads its HTML; only the frame route does.
	Published   *block_types.AppContent
	ContentHash string
}

// SharedApps lists the note's app blocks in block order with what a share page
// needs. It reads on the unscoped handle by note id, not from a loaded Note, so
// the frame route (which has only a token) and the page agree on every label.
func (ctx *MahresourcesContext) SharedApps(noteID uint) ([]SharedApp, error) {
	db := ctx.unscopedDB()
	var blocks []models.NoteBlock
	if err := db.Model(&models.NoteBlock{}).Select("id, note_id, type, position, content").
		Where("note_id = ? AND type = ?", noteID, "app").
		Order("position ASC, id ASC").Find(&blocks).Error; err != nil {
		return nil, err
	}
	apps := make([]SharedApp, 0, len(blocks))
	seen := map[string]int{}
	for _, b := range blocks {
		a := SharedApp{BlockID: b.ID, State: "unpublished"}
		pub, err := GetNoteAppPublished(db, b.ID)
		if err != nil {
			return nil, err
		}
		if pub != nil {
			if c, perr := block_types.ParseAppContent(json.RawMessage(pub.Content)); perr == nil {
				a.Published, a.ContentHash, a.Title, a.State = &c, pub.ContentHash, c.Title, "live"
				paused, err := NoteAppPaused(db, b.ID)
				if err != nil {
					return nil, err
				}
				if paused {
					a.State = "paused"
				}
			}
		}
		if a.Title == "" {
			// The draft's title is unreviewed owner text: visitors never see it
			// before a person has approved a published copy.
			a.Title = "App"
		}
		seen[a.Title]++
		a.Label = a.Title
		if n := seen[a.Title]; n > 1 {
			a.Label = a.Title + " (" + strconv.Itoa(n) + ")"
		}
		apps = append(apps, a)
	}
	return apps, nil
}

// ---- SharedNoteExposure ----------------------------------------------------

// SharedItem is one thing a share page shows, or would show were it not for an
// app on the note.
type SharedItem struct {
	// Kind is "description", "header", "footer", "block" or "resource".
	Kind string
	ID   uint
	// Label is a short human description for the owner's panel: a block's type
	// and first line, a resource's name.
	Label string
}

// Mark is the value of the share template's data-share-item attribute.
func (i SharedItem) Mark() string {
	if i.ID == 0 {
		return i.Kind
	}
	return i.Kind + ":" + strconv.FormatUint(uint64(i.ID), 10)
}

// NoteExposure is what a note's share page shows. The share renderer decides
// what to render from it, and the owner's panel lists it, so the two cannot
// disagree: the exposure test compares Shown with the page's data-share-item
// marks.
type NoteExposure struct {
	// AppOnly is true when the note holds an app block. The page then shows the
	// note's name and its app blocks, and nothing else.
	AppOnly bool
	// Shown is every item the page renders, in page order.
	Shown []SharedItem
	// NotShared is, for an app note, what the page would have shown without the
	// app: the description, the other blocks, the attached files and the type
	// template. Empty for a note with no app.
	NotShared []SharedItem
}

// Marks returns Shown as data-share-item values.
func (e NoteExposure) Marks() []string {
	out := make([]string, 0, len(e.Shown))
	for _, i := range e.Shown {
		out = append(out, i.Mark())
	}
	return out
}

// Has reports whether the page shows the item with this mark.
func (e NoteExposure) Has(mark string) bool {
	for _, i := range e.Shown {
		if i.Mark() == mark {
			return true
		}
	}
	return false
}

// NoteHasAppBlock reports whether a note's loaded blocks include an app.
func NoteHasAppBlock(note *models.Note) bool {
	if note == nil {
		return false
	}
	for _, b := range note.Blocks {
		if b != nil && b.Type == "app" {
			return true
		}
	}
	return false
}

// SharedNoteExposure decides what a note's share page renders. note must have
// its Blocks, Resources and NoteType loaded, as GetNoteByShareToken loads them.
//
// A note without an app block shows what it always has: the description (unless
// a text block mirrors it), the type template's header and footer (when the type
// opted in), every block, and the resources of its gallery blocks. A note with an app block
// shows its app blocks and nothing else, whatever ApplyTemplatesToShares says:
// adding a block, attaching a file or editing the description cannot change what
// visitors see without a person publishing, and an attached .html file or a
// description with markup never meets the origin the app's call route lives on.
func SharedNoteExposure(note *models.Note) NoteExposure {
	var e NoteExposure
	if note == nil {
		return e
	}
	e.AppOnly = NoteHasAppBlock(note)

	var header, headerCSS, footer string
	if note.NoteType != nil && note.NoteType.ApplyTemplatesToShares {
		header, headerCSS = note.NoteType.ShareHeader()
		footer, _ = note.NoteType.ShareFooter()
		headerCSS += note.NoteType.CustomCSS
	}
	descOn := note.Description != "" && !note.HasTextBlock()

	if e.AppOnly {
		for _, b := range note.Blocks {
			if b == nil {
				continue
			}
			if b.Type == "app" {
				e.Shown = append(e.Shown, SharedItem{Kind: "block", ID: b.ID, Label: "app"})
			} else {
				e.NotShared = append(e.NotShared, SharedItem{Kind: "block", ID: b.ID, Label: blockSummary(b)})
			}
		}
		if note.Description != "" {
			e.NotShared = append([]SharedItem{{Kind: "description", Label: "description"}}, e.NotShared...)
		}
		if header != "" || headerCSS != "" {
			e.NotShared = append(e.NotShared, SharedItem{Kind: "header", Label: "type template"})
		}
		if footer != "" {
			e.NotShared = append(e.NotShared, SharedItem{Kind: "footer", Label: "type template footer"})
		}
		for _, r := range note.Resources {
			e.NotShared = append(e.NotShared, SharedItem{Kind: "resource", ID: r.ID, Label: r.Name})
		}
		return e
	}

	if header != "" {
		e.Shown = append(e.Shown, SharedItem{Kind: "header", Label: "type template"})
	}
	if descOn {
		e.Shown = append(e.Shown, SharedItem{Kind: "description", Label: "description"})
	}
	galleryIDs := map[uint]bool{}
	for _, b := range note.Blocks {
		if b == nil {
			continue
		}
		e.Shown = append(e.Shown, SharedItem{Kind: "block", ID: b.ID, Label: blockSummary(b)})
		if b.Type == "gallery" {
			if refs, err := block_types.ExtractBlockReferences(b.Type, json.RawMessage(b.Content)); err == nil {
				for _, id := range refs.ResourceIDs {
					if !galleryIDs[id] {
						galleryIDs[id] = true
						e.Shown = append(e.Shown, SharedItem{Kind: "resource", ID: id, Label: "gallery image"})
					}
				}
			}
		}
	}
	if footer != "" {
		e.Shown = append(e.Shown, SharedItem{Kind: "footer", Label: "type template footer"})
	}
	return e
}

// blockSummary is "<type>" plus the block's heading or first line, for the
// owner's list of what is not shared.
func blockSummary(b *models.NoteBlock) string {
	var c struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(b.Content, &c)
	line := strings.TrimSpace(strings.SplitN(c.Text, "\n", 2)[0])
	if line == "" {
		return b.Type
	}
	if len(line) > 60 {
		line = line[:60] + "…"
	}
	return b.Type + ": " + line
}
