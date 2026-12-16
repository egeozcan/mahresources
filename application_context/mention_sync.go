package application_context

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"gorm.io/gorm"
	"mahresources/mentions"
	"mahresources/models"
)

// syncMentionsForNote parses @-mentions from the note's description and block content,
// then adds any referenced entities as relations (additive only — never removes
// manually-added relations).
func (ctx *MahresourcesContext) syncMentionsForNote(note *models.Note) {
	// Gather all text: description + text blocks
	var parts []string
	parts = append(parts, note.Description)

	var blocks []models.NoteBlock
	if err := ctx.db.Where("note_id = ? AND type = ?", note.ID, "text").Find(&blocks).Error; err == nil {
		for _, block := range blocks {
			var content struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(block.Content, &content) == nil {
				parts = append(parts, content.Text)
			}
		}
	}

	text := strings.Join(parts, "\n")

	parsed := mentions.Parse(text)
	if len(parsed) == 0 {
		return
	}

	grouped := mentions.GroupByType(parsed)

	if ids, ok := grouped["tag"]; ok {
		if err := ctx.AddTagsToNote(note.ID, ids); err != nil {
			log.Printf("mention sync: failed to add tags to note %d: %v", note.ID, err)
		}
	}
	if ids, ok := grouped["group"]; ok {
		if err := ctx.AddGroupsToNote(note.ID, ids); err != nil {
			log.Printf("mention sync: failed to add groups to note %d: %v", note.ID, err)
		}
	}
	if ids, ok := grouped["resource"]; ok {
		if err := ctx.AddResourcesToNote(note.ID, ids); err != nil {
			log.Printf("mention sync: failed to add resources to note %d: %v", note.ID, err)
		}
	}
}

// appendMentions appends the existing targets of one mention type to the
// carrier's association, in the caller's transaction, and returns a function
// that merges ID-only stubs of the linked rows into the caller's in-memory
// slice (deduplicated by id; an entry already there stays as it is). The merged
// stubs carry no loaded fields: the linked row may have left the caller's
// subtree since the request was bound, and the response must not read its
// current description or metadata (the base path appended the same stubs). A
// mention of a missing id is skipped, never an error; the links go in through
// appendLinks, which never creates the far row (#124). The carrier must be an
// ID-only value: appending to a populated one makes GORM write its whole
// association slice back, replaying stale links (a link to a row deleted since
// the carrier was loaded would be re-inserted).
func appendMentions[M any](tx *gorm.DB, carrier any, assoc string, ids []uint, idOf func(*M) uint, stub func(uint) *M, dst *[]*M) (func(), error) {
	var rows []*M
	if err := tx.Where("id IN ?", ids).Order("id").Find(&rows).Error; err != nil || len(rows) == 0 {
		return nil, err
	}
	if err := appendLinks(tx, carrier, assoc, &rows); err != nil {
		return nil, err
	}
	linked := make([]uint, 0, len(rows))
	for _, r := range rows {
		linked = append(linked, idOf(r))
	}
	return func() {
		have := make(map[uint]bool, len(*dst))
		for _, r := range *dst {
			if r != nil {
				have[idOf(r)] = true
			}
		}
		for _, id := range linked {
			if !have[id] {
				have[id] = true
				*dst = append(*dst, stub(id))
			}
		}
	}, nil
}

// runMentionAppends runs the appends in one transaction and, only once it
// commits, merges the linked rows into the caller's slices.
func (ctx *MahresourcesContext) runMentionAppends(steps []func(tx *gorm.DB) (func(), error)) error {
	var merges []func()
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		merges = merges[:0]
		for _, step := range steps {
			merge, err := step(tx)
			if err != nil {
				return err
			}
			if merge != nil {
				merges = append(merges, merge)
			}
		}
		return nil
	})
	if err == nil {
		for _, m := range merges {
			m()
		}
	}
	return err
}

func mentionTagID(t *models.Tag) uint           { return t.ID }
func mentionNoteID(n *models.Note) uint         { return n.ID }
func mentionGroupID(g *models.Group) uint       { return g.ID }
func mentionResourceID(r *models.Resource) uint { return r.ID }

func mentionTagStub(id uint) *models.Tag           { return &models.Tag{ID: id} }
func mentionNoteStub(id uint) *models.Note         { return &models.Note{ID: id} }
func mentionGroupStub(id uint) *models.Group       { return &models.Group{ID: id} }
func mentionResourceStub(id uint) *models.Resource { return &models.Resource{ID: id} }

// syncMentionsForGroup parses @-mentions from the group's description
// and adds any referenced entities as relations (additive only -- never
// removes manually-added relations). Mentions of ids that no longer exist are
// skipped. ID-only stubs of the linked rows are merged into group's own slices.
func (ctx *MahresourcesContext) syncMentionsForGroup(group *models.Group) {
	parsed := mentions.Parse(group.Description)
	if len(parsed) == 0 {
		return
	}
	grouped := mentions.GroupByType(parsed)

	carrier := &models.Group{ID: group.ID}
	var steps []func(tx *gorm.DB) (func(), error)
	if ids, ok := grouped["tag"]; ok {
		steps = append(steps, func(tx *gorm.DB) (func(), error) {
			m, err := appendMentions(tx, carrier, "Tags", ids, mentionTagID, mentionTagStub, &group.Tags)
			return m, wrapMentionErr("tags", err)
		})
	}
	if ids, ok := grouped["note"]; ok {
		steps = append(steps, func(tx *gorm.DB) (func(), error) {
			m, err := appendMentions(tx, carrier, "RelatedNotes", ids, mentionNoteID, mentionNoteStub, &group.RelatedNotes)
			return m, wrapMentionErr("notes", err)
		})
	}
	if ids, ok := grouped["resource"]; ok {
		steps = append(steps, func(tx *gorm.DB) (func(), error) {
			m, err := appendMentions(tx, carrier, "RelatedResources", ids, mentionResourceID, mentionResourceStub, &group.RelatedResources)
			return m, wrapMentionErr("resources", err)
		})
	}
	if ids, ok := grouped["group"]; ok {
		steps = append(steps, func(tx *gorm.DB) (func(), error) {
			m, err := appendMentions(tx, carrier, "RelatedGroups", ids, mentionGroupID, mentionGroupStub, &group.RelatedGroups)
			return m, wrapMentionErr("groups", err)
		})
	}
	if len(steps) == 0 {
		return
	}
	if err := ctx.runMentionAppends(steps); err != nil {
		log.Printf("mention sync: failed to add mentions to group %d: %v", group.ID, err)
	}
}

func wrapMentionErr(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// syncMentionsForResource parses @-mentions from the resource's description
// and adds any referenced entities as relations. Mentions of ids that no longer
// exist are skipped. ID-only stubs of the linked rows are merged into resource's own slices.
func (ctx *MahresourcesContext) syncMentionsForResource(resource *models.Resource) {
	parsed := mentions.Parse(resource.Description)
	if len(parsed) == 0 {
		return
	}

	grouped := mentions.GroupByType(parsed)

	carrier := &models.Resource{ID: resource.ID}
	var steps []func(tx *gorm.DB) (func(), error)
	if ids, ok := grouped["tag"]; ok {
		steps = append(steps, func(tx *gorm.DB) (func(), error) {
			m, err := appendMentions(tx, carrier, "Tags", ids, mentionTagID, mentionTagStub, &resource.Tags)
			return m, wrapMentionErr("tags", err)
		})
	}
	if ids, ok := grouped["note"]; ok {
		steps = append(steps, func(tx *gorm.DB) (func(), error) {
			m, err := appendMentions(tx, carrier, "Notes", ids, mentionNoteID, mentionNoteStub, &resource.Notes)
			return m, wrapMentionErr("notes", err)
		})
	}
	if ids, ok := grouped["group"]; ok {
		steps = append(steps, func(tx *gorm.DB) (func(), error) {
			m, err := appendMentions(tx, carrier, "Groups", ids, mentionGroupID, mentionGroupStub, &resource.Groups)
			return m, wrapMentionErr("groups", err)
		})
	}
	if len(steps) == 0 {
		return
	}
	if err := ctx.runMentionAppends(steps); err != nil {
		log.Printf("mention sync: failed to add mentions to resource %d: %v", resource.ID, err)
	}
}
