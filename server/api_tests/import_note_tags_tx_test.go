package api_tests

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/afero"

	"mahresources/application_context"
	"mahresources/archive"
	"mahresources/groupio"
	"mahresources/models"
)

type tagsImportSink struct{}

func (tagsImportSink) SetPhase(string)               {}
func (tagsImportSink) SetPhaseProgress(int64, int64) {}
func (tagsImportSink) UpdateProgress(int64, int64)   {}
func (tagsImportSink) AppendWarning(string)          {}
func (tagsImportSink) SetResultPath(string)          {}

// Merge and replace import a note's tags while the note batch's transaction
// is open. Written through a second connection, each tag insert waited on the
// writer lock that transaction holds (SQLite takes it at BEGIN) for the whole
// busy timeout, then failed unseen: ten seconds per tagged note. A later phase
// adds the tags again, which hid the failure.
func TestImportMergeAndReplaceWriteNoteTagsInTheTransaction(t *testing.T) {
	for _, policy := range []string{"replace", "merge"} {
		t.Run(policy, func(t *testing.T) {
			start := time.Now()
			importTaggedNote(t, SetupTestEnv(t), policy)
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("a %s import of one tagged note took %v: a write waited on the batch's own lock", policy, took)
			}
		})
	}
}

// importTaggedNote exports a group with one tagged note and imports it again
// with policy, then checks the note kept its tag.
func importTaggedNote(t *testing.T, tc *TestContext, policy string) {
	t.Helper()
	ctx := tc.AppCtx

	root := &models.Group{Name: "pg-tags-root"}
	if err := tc.DB.Create(root).Error; err != nil {
		t.Fatal(err)
	}
	note := &models.Note{Name: "pg-tags-note", OwnerId: &root.ID}
	if err := tc.DB.Create(note).Error; err != nil {
		t.Fatal(err)
	}
	tag := &models.Tag{Name: "pg-tags-kept"}
	if err := tc.DB.Create(tag).Error; err != nil {
		t.Fatal(err)
	}
	if err := tc.DB.Model(note).Association("Tags").Append(tag); err != nil {
		t.Fatal(err)
	}

	var tarBuf bytes.Buffer
	if err := ctx.StreamExport(context.Background(), &application_context.ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true},
		SchemaDefs:   archive.ExportSchemaDefs{Tags: true},
	}, &tarBuf, func(groupio.ProgressEvent) {}); err != nil {
		t.Fatalf("export: %v", err)
	}
	fs := ctx.GetDefaultFs()
	_ = fs.MkdirAll("_imports", 0755)
	if err := afero.WriteFile(fs, filepath.Join("_imports", "pg-tags.tar"), tarBuf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	plan, err := ctx.ParseImport(context.Background(), "pg-tags", filepath.Join("_imports", "pg-tags.tar"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	decisions := &application_context.ImportDecisions{
		ResourceCollisionPolicy: "skip",
		GUIDCollisionPolicy:     policy,
		MappingActions:          map[string]groupio.MappingAction{},
		DanglingActions:         map[string]groupio.DanglingAction{},
		ShellGroupActions:       map[string]groupio.ShellGroupAction{},
	}
	for _, group := range [][]groupio.MappingEntry{plan.Mappings.Categories, plan.Mappings.NoteTypes, plan.Mappings.ResourceCategories, plan.Mappings.Tags, plan.Mappings.GroupRelationTypes} {
		for _, e := range group {
			action := e.Suggestion
			if action == "" {
				action = "create"
			}
			decisions.MappingActions[e.DecisionKey] = groupio.MappingAction{Include: true, Action: action, DestinationID: e.DestinationID}
		}
	}
	result, err := ctx.ApplyImport(context.Background(), "pg-tags", filepath.Join("_imports", "pg-tags.plan.json"), decisions, tagsImportSink{})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.MergedNotes != 1 {
		t.Fatalf("setup: the import did not %s the note (merged %d, created %d)", policy, result.MergedNotes, result.CreatedNotes)
	}
	var got models.Note
	if err := tc.DB.Preload("Tags").First(&got, note.ID).Error; err != nil {
		t.Fatal(err)
	}
	if len(got.Tags) != 1 || got.Tags[0].ID != tag.ID {
		t.Fatalf("the note's tags after a %s import: %+v, want [%s]", policy, got.Tags, tag.Name)
	}
}
