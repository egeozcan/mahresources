package application_context

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/archive"
	"mahresources/models"
	"mahresources/models/query_models"
)

// Not copied (docs/plans/2026-12-14-note-apps.md, "Edge cases"): group export,
// duplicate and import never carry grants. An imported app arrives as code in a
// block with nothing approved, nothing published and no share, and replacing a
// note's blocks on import cleans up the rows that hung off the blocks it
// deleted, as deleting the block does.

type noteAppRowCounts struct {
	grants, published, controls, health, checks, entries int64
	orphans                                              int64
}

// countNoteAppRows counts every note-app table, and the rows that point at a
// block that no longer exists.
func countNoteAppRows(t *testing.T, db *gorm.DB) noteAppRowCounts {
	t.Helper()
	var c noteAppRowCounts
	for model, dst := range map[any]*int64{
		&models.NoteAppGrant{}: &c.grants, &models.NoteAppPublished{}: &c.published, &models.NoteAppControl{}: &c.controls,
		&models.NoteAppHealth{}: &c.health, &models.NoteAppCheck{}: &c.checks, &models.AppEntry{}: &c.entries,
	} {
		require.NoError(t, db.Model(model).Count(dst).Error)
	}
	for _, table := range []string{"note_app_grants", "note_app_published", "note_app_controls", "note_app_health", "note_app_checks"} {
		var n int64
		require.NoError(t, db.Table(table).Where("block_id NOT IN (?)", db.Table("note_blocks").Select("id")).Count(&n).Error)
		c.orphans += n
	}
	return c
}

func stageAndImport(t *testing.T, dst *MahresourcesContext, jobID string, tar []byte, policy string) {
	t.Helper()
	tarPath := filepath.Join("_imports", jobID+".tar")
	require.NoError(t, dst.fs.MkdirAll("_imports", 0o755))
	require.NoError(t, afero.WriteFile(dst.fs, tarPath, tar, 0o644))
	plan, err := dst.ParseImport(context.Background(), jobID, tarPath)
	require.NoError(t, err)
	decisions := facadeDecisions(plan)
	if policy != "" {
		decisions.GUIDCollisionPolicy = policy
	}
	_, err = dst.ApplyImport(context.Background(), jobID, importPlanPathFor(jobID), decisions, facadeSink{})
	require.NoError(t, err)
}

func TestNoteApp_ExportDuplicateAndImportNeverCarryGrants(t *testing.T) {
	src := createFacadeContext(t, "na_export_src")
	migrateNoteAppTables(t, src.db)
	root := naGroup(t, src, "Root", nil)
	note, err := src.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: "App note", OwnerId: root.ID}})
	require.NoError(t, err)

	content := `{"title":"Party","html":"<p>hello</p>"}`
	block := models.NoteBlock{NoteID: note.ID, Type: "app", Position: "a", Content: []byte(content), State: []byte(`{}`)}
	require.NoError(t, src.db.Create(&block).Error)
	_, err = src.ShareNote(note.ID)
	require.NoError(t, err)
	hash := noteAppHashOf(t, []byte(content))
	require.NoError(t, UpsertNoteAppPublished(src.db, block.ID, hash, []byte(content), nil))
	require.NoError(t, ReplaceNoteAppGrants(src.db, block.ID, []AppGrant{naForm(root.ID)}))
	require.NoError(t, src.db.Model(&models.NoteAppGrant{}).Where("block_id = ?", block.ID).
		Updates(map[string]any{"state": models.NoteAppGrantEnabled, "approved_content_hash": hash}).Error)
	require.NoError(t, SetNoteAppPaused(src.db, block.ID, true, nil))
	require.NoError(t, UpsertNoteAppCheck(src.db, block.ID, hash, []byte(`[]`)))
	before := countNoteAppRows(t, src.db)
	require.Equal(t, int64(1), before.grants)
	require.Equal(t, int64(1), before.published)

	var tar bytes.Buffer
	require.NoError(t, src.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true},
	}, &tar, func(ProgressEvent) {}))

	t.Run("a fresh instance gets the code and nothing approved", func(t *testing.T) {
		dst := createFacadeContext(t, "na_export_dst")
		migrateNoteAppTables(t, dst.db)
		stageAndImport(t, dst, "na-import-fresh", tar.Bytes(), "")
		var blocks []models.NoteBlock
		require.NoError(t, dst.db.Where("type = ?", "app").Find(&blocks).Error)
		require.Len(t, blocks, 1, "the app's code travels with its note")
		require.JSONEq(t, content, string(blocks[0].Content))
		require.Equal(t, noteAppRowCounts{}, countNoteAppRows(t, dst.db), "no grant, published row, pause, health, check or entry")
		var imported models.Note
		require.NoError(t, dst.db.Where("name = ?", "App note").First(&imported).Error)
		require.Nil(t, imported.ShareToken, "no share link either")
	})

	t.Run("duplicating the group copies no block and no grant", func(t *testing.T) {
		dup, err := src.DuplicateGroup(root.ID)
		require.NoError(t, err)
		require.NotEqual(t, root.ID, dup.ID)
		var blocks int64
		require.NoError(t, src.db.Model(&models.NoteBlock{}).Where("type = ?", "app").Count(&blocks).Error)
		require.Equal(t, int64(1), blocks)
		require.Equal(t, before, countNoteAppRows(t, src.db))
	})

	t.Run("replacing a note's blocks on import removes the rows of the blocks it deletes", func(t *testing.T) {
		stageAndImport(t, src, "na-import-replace", tar.Bytes(), "replace")
		var blocks []models.NoteBlock
		require.NoError(t, src.db.Where("type = ?", "app").Find(&blocks).Error)
		require.Len(t, blocks, 1)
		require.NotEqual(t, block.ID, blocks[0].ID, "the replace made a new block")
		after := countNoteAppRows(t, src.db)
		require.Zero(t, after.orphans, "grants, code, pauses, health and checks of the deleted block are gone: %+v", after)
		require.Zero(t, after.grants, "and the new block starts with no grant")
	})
}
