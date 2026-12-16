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

// existingMentionIDs locks (FOR KEY SHARE on Postgres) the rows a mention names
// and returns the ones that exist. A mention of a missing id is skipped, never
// an error: GORM's Association.Append upserts its target, so appending a bare
// {ID: n} for a deleted row would recreate it as a blank stub (#124), on
// SQLite as well as Postgres.
func existingMentionIDs(tx *gorm.DB, model any, ids []uint) ([]uint, error) {
	return lockIDsAs(tx, model, ids, lockStrengthKeyShare)
}

// appendMentions appends the existing targets of one mention type to the
// carrier's association, in the caller's transaction. The carrier must be an
// ID-only value: appending to a populated one makes GORM write its whole
// association slice back, replaying stale links (a link to a row deleted since
// the carrier was loaded would be re-inserted).
func appendMentions[T any](tx *gorm.DB, carrier any, assoc string, model any, ids []uint, factory func(uint) T) error {
	found, err := existingMentionIDs(tx, model, ids)
	if err != nil || len(found) == 0 {
		return err
	}
	rows := BuildAssociationSlice(found, factory)
	return appendLinks(tx, carrier, assoc, &rows)
}

// syncMentionsForGroup parses @-mentions from the group's description
// and adds any referenced entities as relations (additive only -- never
// removes manually-added relations). Mentions of ids that no longer exist are
// skipped.
func (ctx *MahresourcesContext) syncMentionsForGroup(group *models.Group) {
	parsed := mentions.Parse(group.Description)
	grouped := mentions.GroupByType(parsed)

	carrier := &models.Group{ID: group.ID}
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if ids, ok := grouped["tag"]; ok {
			if err := appendMentions(tx, carrier, "Tags", &models.Tag{}, ids, TagFromID); err != nil {
				return fmt.Errorf("tags: %w", err)
			}
		}
		if ids, ok := grouped["note"]; ok {
			if err := appendMentions(tx, carrier, "RelatedNotes", &models.Note{}, ids, NoteFromID); err != nil {
				return fmt.Errorf("notes: %w", err)
			}
		}
		if ids, ok := grouped["resource"]; ok {
			if err := appendMentions(tx, carrier, "RelatedResources", &models.Resource{}, ids, ResourceFromID); err != nil {
				return fmt.Errorf("resources: %w", err)
			}
		}
		if ids, ok := grouped["group"]; ok {
			if err := appendMentions(tx, carrier, "RelatedGroups", &models.Group{}, ids, GroupFromID); err != nil {
				return fmt.Errorf("groups: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("mention sync: failed to add mentions to group %d: %v", group.ID, err)
	}
}

// syncMentionsForResource parses @-mentions from the resource's description
// and adds any referenced entities as relations. Mentions of ids that no longer
// exist are skipped.
func (ctx *MahresourcesContext) syncMentionsForResource(resource *models.Resource) {
	parsed := mentions.Parse(resource.Description)
	if len(parsed) == 0 {
		return
	}

	grouped := mentions.GroupByType(parsed)

	carrier := &models.Resource{ID: resource.ID}
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if ids, ok := grouped["tag"]; ok {
			if err := appendMentions(tx, carrier, "Tags", &models.Tag{}, ids, TagFromID); err != nil {
				return fmt.Errorf("tags: %w", err)
			}
		}
		if ids, ok := grouped["note"]; ok {
			if err := appendMentions(tx, carrier, "Notes", &models.Note{}, ids, NoteFromID); err != nil {
				return fmt.Errorf("notes: %w", err)
			}
		}
		if ids, ok := grouped["group"]; ok {
			if err := appendMentions(tx, carrier, "Groups", &models.Group{}, ids, GroupFromID); err != nil {
				return fmt.Errorf("groups: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("mention sync: failed to add mentions to resource %d: %v", resource.ID, err)
	}
}
