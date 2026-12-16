package application_context

import (
	"fmt"
	"testing"

	"mahresources/models"
)

// A mention of an id that does not exist is skipped. GORM's Association.Append
// upserts its target, so appending a bare {ID: n} would otherwise create a blank
// stub row (#124) — a bug on SQLite too, race or no race.
func TestMentionSyncSkipsMissingTargets(t *testing.T) {
	ctx := createTestContext(t)
	realTag := &models.Tag{Name: "mention-real-tag"}
	realNote := &models.Note{Name: "mention-real-note"}
	for _, row := range []any{realTag, realNote} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	const ghost = 987654
	text := fmt.Sprintf("@[tag:%d:real] @[tag:%d:ghost] @[note:%d:real] @[note:%d:ghost] @[group:%d:ghost] @[resource:%d:ghost]",
		realTag.ID, ghost, realNote.ID, ghost, ghost, ghost)

	g := &models.Group{Name: "mention-group", Description: text}
	if err := ctx.db.Create(g).Error; err != nil {
		t.Fatalf("create group: %v", err)
	}
	ctx.syncMentionsForGroup(g)

	r := &models.Resource{Name: "mention-res", Description: text}
	if err := ctx.db.Create(r).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	ctx.syncMentionsForResource(r)

	for _, table := range []string{"tags", "notes", "groups", "resources"} {
		var n int64
		if err := ctx.db.Table(table).Where("id = ?", ghost).Count(&n).Error; err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 0 {
			t.Errorf("%s: mention of a missing id created a stub row", table)
		}
	}

	// The existing targets were still linked: one bad mention does not drop the batch.
	var gt, rt, gn, rn int64
	ctx.db.Table("group_tags").Where("group_id = ? AND tag_id = ?", g.ID, realTag.ID).Count(&gt)
	ctx.db.Table("resource_tags").Where("resource_id = ? AND tag_id = ?", r.ID, realTag.ID).Count(&rt)
	ctx.db.Table("groups_related_notes").Where("group_id = ? AND note_id = ?", g.ID, realNote.ID).Count(&gn)
	ctx.db.Table("resource_notes").Where("resource_id = ? AND note_id = ?", r.ID, realNote.ID).Count(&rn)
	if gt != 1 || rt != 1 || gn != 1 || rn != 1 {
		t.Errorf("real mentions not linked: group tag=%d resource tag=%d group note=%d resource note=%d", gt, rt, gn, rn)
	}
}
