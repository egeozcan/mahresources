package application_context

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"mahresources/auth"
	"mahresources/jobs"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/schemaconcrete"
)

const concreteCategorySchema = `{
  "type": "object",
  "properties": {
    "status": { "type": "string", "enum": ["draft", "published"], "x-concrete": true },
    "priority": { "type": "integer", "minimum": 1, "maximum": 5, "x-concrete": true },
    "notes": { "type": "string" }
  },
  "required": ["status"]
}`

const advisoryOnlySchema = `{
  "type": "object",
  "properties": {
    "status": { "type": "string", "enum": ["draft", "published"] },
    "notes": { "type": "string" }
  },
  "required": ["status"]
}`

func TestConcreteSchema_GroupWriteEnforcementAndConflicts(t *testing.T) {
	ctx := createTestContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.SchemaConflict{}, &models.SchemaCheckState{}))

	// 1. Start with advisory schema — arbitrary meta succeeds.
	cat, err := ctx.CreateCategory(&query_models.CategoryCreator{
		Name:       "Projects",
		MetaSchema: advisoryOnlySchema,
	})
	require.NoError(t, err)

	gBad, err := ctx.CreateGroup(&query_models.GroupCreator{
		Name:       "Legacy Bad",
		CategoryId: cat.ID,
		Meta:       `{"status":"invalid","notes":123}`,
	})
	require.NoError(t, err)

	gGood, err := ctx.CreateGroup(&query_models.GroupCreator{
		Name:       "Legacy Good",
		CategoryId: cat.ID,
		Meta:       `{"status":"published","priority":3,"notes":999}`,
	})
	require.NoError(t, err)

	// 2. Tighten schema to concrete: existing non-conforming record is flagged inline.
	_, err = ctx.UpdateCategory(&query_models.CategoryEditor{
		ID:              cat.ID,
		CategoryCreator: query_models.CategoryCreator{Name: cat.Name, MetaSchema: concreteCategorySchema},
	})
	require.NoError(t, err)

	list, err := ctx.GetCarrierSchemaConflicts(models.TemplateCarrierCategory, cat.ID, 0, 50)
	require.NoError(t, err)
	require.True(t, list.CheckState.HasConcrete)
	require.Equal(t, int64(1), list.TotalConflicts)
	require.Len(t, list.Conflicts, 1)
	require.Equal(t, gBad.ID, list.Conflicts[0].EntityID)
	require.NotEmpty(t, list.Conflicts[0].Violations)

	// Single entity conflict lookup + batch lookup + HasSchemaConflict list filter.
	rec, err := ctx.GetEntitySchemaConflict(models.SchemaEntityGroup, gBad.ID)
	require.NoError(t, err)
	require.NotNil(t, rec)
	require.Equal(t, gBad.ID, rec.EntityID)

	goodRec, err := ctx.GetEntitySchemaConflict(models.SchemaEntityGroup, gGood.ID)
	require.NoError(t, err)
	require.Nil(t, goodRec)

	conflictMap, err := ctx.ListEntityConflictIDs(models.SchemaEntityGroup, []uint{gBad.ID, gGood.ID})
	require.NoError(t, err)
	require.True(t, conflictMap[gBad.ID])
	require.False(t, conflictMap[gGood.ID])

	filtered, err := ctx.GetGroups(0, 50, &query_models.GroupQuery{HasSchemaConflict: true})
	require.NoError(t, err)
	require.Len(t, filtered, 1)
	require.Equal(t, gBad.ID, filtered[0].ID)

	// 3. New non-conforming write is rejected with structured ViolationError.
	_, err = ctx.CreateGroup(&query_models.GroupCreator{
		Name:       "Blocked Group",
		CategoryId: cat.ID,
		Meta:       `{"status":"bogus"}`,
	})
	var ve *schemaconcrete.ViolationError
	require.ErrorAs(t, err, &ve)
	require.Equal(t, models.TemplateCarrierCategory, ve.CarrierType)
	require.Equal(t, cat.ID, ve.CarrierID)
	require.NotEmpty(t, ve.Violations)

	// Advisory field ("notes") accepts arbitrary non-string type while concrete fields conform.
	gCreated, err := ctx.CreateGroup(&query_models.GroupCreator{
		Name:       "Allowed With Advisory Type",
		CategoryId: cat.ID,
		Meta:       `{"status":"draft","priority":2,"notes":{"any":true}}`,
	})
	require.NoError(t, err)

	// 4. EntityWriter.UpdateMetaAtPath enforces concrete rules and clears conflicts on fix.
	writer := NewEntityWriter[models.Group](ctx)
	_, err = writer.UpdateMetaAtPath(gGood.ID, "priority", json.RawMessage(`99`))
	require.ErrorAs(t, err, &ve)

	// Fixing gBad via UpdateMetaAtPath clears its conflict.
	_, err = writer.UpdateMetaAtPath(gBad.ID, "status", json.RawMessage(`"draft"`))
	require.NoError(t, err)
	recAfterFix, err := ctx.GetEntitySchemaConflict(models.SchemaEntityGroup, gBad.ID)
	require.NoError(t, err)
	require.Nil(t, recAfterFix)

	// 5. BulkAddMetaToGroups rejects violating patch atomically.
	err = ctx.BulkAddMetaToGroups(&query_models.BulkEditMetaQuery{
		ID:   []uint{gGood.ID, gCreated.ID},
		Meta: `{"priority":10}`,
	})
	require.ErrorAs(t, err, &ve)

	// 6. MassEditGroups rejects removeKeys removing required concrete field.
	_, err = ctx.MassEditGroups(&query_models.MassEditQuery{
		Target:   "ids",
		ID:       []uint{gGood.ID},
		MetaOp:   "removeKeys",
		MetaKeys: []string{"status"},
	})
	require.ErrorAs(t, err, &ve)

	// 7. MergeGroups succeeds with concrete schema (backups key exempted!) and rejects invalid winner.
	require.NoError(t, ctx.MergeGroups(gGood.ID, []uint{gCreated.ID}))

	// 8. DuplicateGroup rejects duplicating a pre-existing conflicting group.
	// Re-introduce a conflict by tightening priority to required.
	tighter := `{
	  "type": "object",
	  "properties": {
	    "status": { "type": "string", "enum": ["draft", "published"], "x-concrete": true },
	    "priority": { "type": "integer", "minimum": 1, "maximum": 5, "x-concrete": true }
	  },
	  "required": ["status", "priority"]
	}`
	_, err = ctx.UpdateCategory(&query_models.CategoryEditor{
		ID:              cat.ID,
		CategoryCreator: query_models.CategoryCreator{Name: cat.Name, MetaSchema: tighter},
	})
	require.NoError(t, err)
	recBad2, err := ctx.GetEntitySchemaConflict(models.SchemaEntityGroup, gBad.ID)
	require.NoError(t, err)
	require.NotNil(t, recBad2)

	_, err = ctx.DuplicateGroup(gBad.ID)
	require.ErrorAs(t, err, &ve)

	// 9. Relaxing schema back to advisory clears all conflicts for that category.
	_, err = ctx.UpdateCategory(&query_models.CategoryEditor{
		ID:              cat.ID,
		CategoryCreator: query_models.CategoryCreator{Name: cat.Name, MetaSchema: advisoryOnlySchema},
	})
	require.NoError(t, err)
	listRelaxed, err := ctx.GetCarrierSchemaConflicts(models.TemplateCarrierCategory, cat.ID, 0, 50)
	require.NoError(t, err)
	require.False(t, listRelaxed.CheckState.HasConcrete)
	require.Equal(t, int64(0), listRelaxed.TotalConflicts)
}

func TestConcreteSchema_NoteAndResourceWriteEnforcement(t *testing.T) {
	ctx := createTestContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.SchemaConflict{}, &models.SchemaCheckState{}))

	// NoteType concrete enforcement + conflict detection + clear on fix & delete.
	nt, err := ctx.CreateOrUpdateNoteType(&query_models.NoteTypeEditor{
		Name:       "Meeting",
		MetaSchema: advisoryOnlySchema,
	})
	require.NoError(t, err)

	nBad, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{
		NoteCreator: query_models.NoteCreator{
			Name:       "Old Meeting",
			NoteTypeId: nt.ID,
			Meta:       `{"status":"unknown"}`,
		},
	})
	require.NoError(t, err)

	_, err = ctx.CreateOrUpdateNoteType(&query_models.NoteTypeEditor{
		ID:         nt.ID,
		Name:       nt.Name,
		MetaSchema: concreteCategorySchema,
	})
	require.NoError(t, err)

	ntConflicts, err := ctx.GetCarrierSchemaConflicts(models.TemplateCarrierNoteType, nt.ID, 0, 50)
	require.NoError(t, err)
	require.Equal(t, int64(1), ntConflicts.TotalConflicts)

	// Reject non-conforming note create.
	_, err = ctx.CreateOrUpdateNote(&query_models.NoteEditor{
		NoteCreator: query_models.NoteCreator{
			Name:       "Bad Meeting",
			NoteTypeId: nt.ID,
			Meta:       `{"status":"nope"}`,
		},
	})
	var ve *schemaconcrete.ViolationError
	require.ErrorAs(t, err, &ve)

	// Reject BulkAddMetaToNotes violating concrete schema.
	nGood, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{
		NoteCreator: query_models.NoteCreator{
			Name:       "Good Meeting",
			NoteTypeId: nt.ID,
			Meta:       `{"status":"draft","priority":1}`,
		},
	})
	require.NoError(t, err)
	err = ctx.BulkAddMetaToNotes(&query_models.BulkEditMetaQuery{
		ID:   []uint{nGood.ID},
		Meta: `{"priority":99}`,
	})
	require.ErrorAs(t, err, &ve)

	// Deleting conflicting note clears its conflict row.
	require.NoError(t, ctx.DeleteNote(nBad.ID))
	ntAfterDel, err := ctx.GetCarrierSchemaConflicts(models.TemplateCarrierNoteType, nt.ID, 0, 50)
	require.NoError(t, err)
	require.Equal(t, int64(0), ntAfterDel.TotalConflicts)

	// ResourceCategory concrete enforcement: upload, edit, non-meta PATCH, series update, bulk addMeta.
	rc, err := ctx.CreateResourceCategory(&query_models.ResourceCategoryCreator{
		Name:       "Receipts",
		MetaSchema: advisoryOnlySchema,
	})
	require.NoError(t, err)

	// Upload a file while advisory.
	resBad, err := ctx.AddResource(
		nopCloseReader{bytes.NewReader([]byte("receipt-1-bytes"))},
		"receipt1.txt",
		&query_models.ResourceCreator{
			ResourceQueryBase: query_models.ResourceQueryBase{
				Name:               "Receipt 1",
				ResourceCategoryId: rc.ID,
				Meta:               `{"status":"legacy"}`,
			},
		},
	)
	require.NoError(t, err)

	// Tighten ResourceCategory -> resBad flagged.
	_, err = ctx.UpdateResourceCategory(&query_models.ResourceCategoryEditor{
		ID:                      rc.ID,
		ResourceCategoryCreator: query_models.ResourceCategoryCreator{Name: rc.Name, MetaSchema: concreteCategorySchema},
	})
	require.NoError(t, err)

	rcConflicts, err := ctx.GetCarrierSchemaConflicts(models.TemplateCarrierResourceCategory, rc.ID, 0, 50)
	require.NoError(t, err)
	require.Equal(t, int64(1), rcConflicts.TotalConflicts)
	require.Equal(t, resBad.ID, rcConflicts.Conflicts[0].EntityID)

	// Non-meta PATCH (rename only) on conflicting resource succeeds AND preserves its conflict.
	_, err = ctx.EditResource(&query_models.ResourceEditor{
		ID: resBad.ID,
		ResourceQueryBase: query_models.ResourceQueryBase{
			Name: "Receipt 1 Renamed",
		},
		PatchFields: map[string]bool{"name": true},
	})
	require.NoError(t, err)
	stillBad, err := ctx.GetEntitySchemaConflict(models.SchemaEntityResource, resBad.ID)
	require.NoError(t, err)
	require.NotNil(t, stillBad)

	// New upload violating concrete schema is rejected atomically.
	_, err = ctx.AddResource(
		nopCloseReader{bytes.NewReader([]byte("receipt-2-bytes"))},
		"receipt2.txt",
		&query_models.ResourceCreator{
			ResourceQueryBase: query_models.ResourceQueryBase{
				Name:               "Receipt 2",
				ResourceCategoryId: rc.ID,
				Meta:               `{"status":"bad"}`,
			},
		},
	)
	require.ErrorAs(t, err, &ve)

	// Series update that violates a concrete member's schema is rejected atomically.
	resGood, err := ctx.AddResource(
		nopCloseReader{bytes.NewReader([]byte("receipt-3-bytes"))},
		"receipt3.txt",
		&query_models.ResourceCreator{
			ResourceQueryBase: query_models.ResourceQueryBase{
				Name:               "Receipt 3",
				ResourceCategoryId: rc.ID,
				Meta:               `{"status":"draft","priority":2}`,
				SeriesSlug:         "receipt-series",
			},
		},
	)
	require.NoError(t, err)
	require.NotNil(t, resGood.SeriesID)

	_, err = ctx.UpdateSeries(&query_models.SeriesEditor{
		ID:   *resGood.SeriesID,
		Meta: `{"status":"invalid-from-series"}`,
	})
	require.ErrorAs(t, err, &ve)

	// Fixing resBad via EditResource clears its conflict.
	_, err = ctx.EditResource(&query_models.ResourceEditor{
		ID: resBad.ID,
		ResourceQueryBase: query_models.ResourceQueryBase{
			Name:               "Receipt 1 Fixed",
			ResourceCategoryId: rc.ID,
			Meta:               `{"status":"published","priority":4}`,
		},
	})
	require.NoError(t, err)
	cleared, err := ctx.GetEntitySchemaConflict(models.SchemaEntityResource, resBad.ID)
	require.NoError(t, err)
	require.Nil(t, cleared)
}

func TestConcreteSchema_ScopedPrincipalRedactionAndRoleGuards(t *testing.T) {
	ctx := createTestContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.SchemaConflict{}, &models.SchemaCheckState{}))

	cat, err := ctx.CreateCategory(&query_models.CategoryCreator{
		Name:       "ScopedCat",
		MetaSchema: advisoryOnlySchema,
	})
	require.NoError(t, err)

	// Two separate subtrees, each with one conflicting group.
	rootA, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "RootA", Meta: `{}`})
	require.NoError(t, err)
	rootB, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "RootB", Meta: `{}`})
	require.NoError(t, err)

	badA, err := ctx.CreateGroup(&query_models.GroupCreator{
		Name:       "BadInA",
		CategoryId: cat.ID,
		OwnerId:    rootA.ID,
		Meta:       `{"status":"bad"}`,
	})
	require.NoError(t, err)
	badB, err := ctx.CreateGroup(&query_models.GroupCreator{
		Name:       "BadInB",
		CategoryId: cat.ID,
		OwnerId:    rootB.ID,
		Meta:       `{"status":"bad"}`,
	})
	require.NoError(t, err)

	_, err = ctx.UpdateCategory(&query_models.CategoryEditor{
		ID:              cat.ID,
		CategoryCreator: query_models.CategoryCreator{Name: cat.Name, MetaSchema: concreteCategorySchema},
	})
	require.NoError(t, err)

	// Admin sees both conflicts and global progress counts.
	adminList, err := ctx.GetCarrierSchemaConflicts(models.TemplateCarrierCategory, cat.ID, 0, 50)
	require.NoError(t, err)
	require.Equal(t, int64(2), adminList.TotalConflicts)
	require.NotNil(t, adminList.CheckState.TotalCount)

	// Scoped user confined to rootA sees ONLY badA and global counts/JobID are redacted.
	scopedCtx := ctx.WithPrincipal(&auth.Principal{
		UserID:       42,
		Role:         models.RoleUser,
		ScopeGroupID: &rootA.ID,
	})
	scopedList, err := scopedCtx.GetCarrierSchemaConflicts(models.TemplateCarrierCategory, cat.ID, 0, 50)
	require.NoError(t, err)
	require.Equal(t, int64(1), scopedList.TotalConflicts)
	require.Len(t, scopedList.Conflicts, 1)
	require.Equal(t, badA.ID, scopedList.Conflicts[0].EntityID)
	require.Nil(t, scopedList.CheckState.TotalCount)
	require.Nil(t, scopedList.CheckState.CheckedCount)
	require.Nil(t, scopedList.CheckState.JobID)
	require.Empty(t, scopedList.CheckState.LastError)

	// Out-of-subtree single conflict lookup returns nil / not found (never leaks badB).
	_, outErr := scopedCtx.GetEntitySchemaConflict(models.SchemaEntityGroup, badB.ID)
	require.Error(t, outErr)

	// Role capability guards on recheck endpoints.
	editorCtx := ctx.WithPrincipal(&auth.Principal{UserID: 7, Role: models.RoleEditor})
	_, err = editorCtx.CheckCategorySchemaConflicts(cat.ID)
	require.ErrorIs(t, err, ErrRoleCapability)

	userCtx := ctx.WithPrincipal(&auth.Principal{UserID: 8, Role: models.RoleUser})
	nt, err := ctx.CreateOrUpdateNoteType(&query_models.NoteTypeEditor{Name: "NT", MetaSchema: concreteCategorySchema})
	require.NoError(t, err)
	_, err = userCtx.CheckNoteTypeSchemaConflicts(nt.ID)
	require.ErrorIs(t, err, ErrRoleCapability)
	res, err := editorCtx.CheckNoteTypeSchemaConflicts(nt.ID)
	require.NoError(t, err)
	require.True(t, res.Inline)
}

func TestConcreteSchema_SavepointRollbackDiscardsDeferredScan(t *testing.T) {
	ctx := createTestContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.SchemaConflict{}, &models.SchemaCheckState{}))

	cat, err := ctx.CreateCategory(&query_models.CategoryCreator{Name: "TxCat", MetaSchema: advisoryOnlySchema})
	require.NoError(t, err)
	_, err = ctx.CreateGroup(&query_models.GroupCreator{Name: "G1", CategoryId: cat.ID, Meta: `{"status":"bad"}`})
	require.NoError(t, err)

	sentinel := errors.New("rollback outer tx")
	err = ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
		_, uErr := txCtx.UpdateCategory(&query_models.CategoryEditor{
			ID:              cat.ID,
			CategoryCreator: query_models.CategoryCreator{Name: cat.Name, MetaSchema: concreteCategorySchema},
		})
		if uErr != nil {
			return uErr
		}
		return sentinel
	})
	require.ErrorIs(t, err, sentinel)

	// Neither schema change nor conflict rows should persist after rollback.
	reloaded, err := ctx.GetCategory(cat.ID)
	require.NoError(t, err)
	require.Equal(t, advisoryOnlySchema, reloaded.MetaSchema)
	var conflictCount int64
	require.NoError(t, ctx.db.Model(&models.SchemaConflict{}).Count(&conflictCount).Error)
	require.Zero(t, conflictCount)
}

func TestConcreteSchema_InvalidAnnotationRejectedOnCarrierSave(t *testing.T) {
	ctx := createTestContext(t)
	_, err := ctx.CreateCategory(&query_models.CategoryCreator{
		Name:       "BadConcrete",
		MetaSchema: `{"type":"object","properties":{"a":{"type":"string","x-concrete":"yes"}}}`,
	})
	require.Error(t, err)
	require.True(t, strings.Contains(strings.ToLower(err.Error()), "x-concrete"))
}

func TestConcreteSchema_BackgroundJobDispatchAndReconcile(t *testing.T) {
	ctx := newJobHarnessContext(t, true)
	require.NoError(t, ctx.db.AutoMigrate(&models.SchemaConflict{}, &models.SchemaCheckState{}))

	origLimit := schemaConflictInlineLimit
	schemaConflictInlineLimit = 1
	t.Cleanup(func() { schemaConflictInlineLimit = origLimit })

	cat, err := ctx.CreateCategory(&query_models.CategoryCreator{Name: "BigCat", MetaSchema: advisoryOnlySchema})
	require.NoError(t, err)
	g1, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "Bad1", CategoryId: cat.ID, Meta: `{"status":"legacy-1"}`})
	require.NoError(t, err)
	g2, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "Bad2", CategoryId: cat.ID, Meta: `{"status":"legacy-2"}`})
	require.NoError(t, err)

	// Tightening above inline limit queues a canonical background Job with pending state.
	_, err = ctx.UpdateCategory(&query_models.CategoryEditor{
		ID:              cat.ID,
		CategoryCreator: query_models.CategoryCreator{Name: cat.Name, MetaSchema: concreteCategorySchema},
	})
	require.NoError(t, err)

	var state models.SchemaCheckState
	require.NoError(t, ctx.db.Where("carrier_type = ? AND carrier_id = ?", models.TemplateCarrierCategory, cat.ID).First(&state).Error)
	require.NotEmpty(t, state.JobID)
	require.Contains(t, []string{models.SchemaCheckStatusPending, models.SchemaCheckStatusRunning, models.SchemaCheckStatusCompleted}, state.Status)

	// Wait for the background job to settle (or dispatch completes quickly).
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		require.NoError(t, ctx.db.Where("carrier_type = ? AND carrier_id = ?", models.TemplateCarrierCategory, cat.ID).First(&state).Error)
		if state.Status == models.SchemaCheckStatusCompleted {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	require.Equal(t, models.SchemaCheckStatusCompleted, state.Status)
	require.Equal(t, int64(2), state.CheckedCount)
	require.Equal(t, int64(2), state.TotalCount)

	list, err := ctx.GetCarrierSchemaConflicts(models.TemplateCarrierCategory, cat.ID, 0, 50)
	require.NoError(t, err)
	require.Equal(t, int64(2), list.TotalConflicts)
	ids := map[uint]bool{}
	for _, c := range list.Conflicts {
		ids[c.EntityID] = true
	}
	require.True(t, ids[g1.ID] && ids[g2.ID])

	// Reconcile: completed state -> ReconcileSucceed; superseded generation -> ReconcileSucceed; deleted state -> ReconcileSucceed.
	adapter := &schemaConflictCheckAdapter{ctx: ctx}
	rawIn, err := json.Marshal(schemaConflictCheckInput{
		CarrierType: models.TemplateCarrierCategory,
		CarrierID:   cat.ID,
		SchemaHash:  state.SchemaHash,
		Generation:  state.Generation,
	})
	require.NoError(t, err)
	dec, err := adapter.Reconcile(context.Background(), jobs.ReconcileRequest{Input: rawIn})
	require.NoError(t, err)
	require.Equal(t, jobs.ReconcileSucceed, dec)

	supersededIn, _ := json.Marshal(schemaConflictCheckInput{
		CarrierType: models.TemplateCarrierCategory,
		CarrierID:   cat.ID,
		SchemaHash:  state.SchemaHash,
		Generation:  state.Generation + 99,
	})
	dec, err = adapter.Reconcile(context.Background(), jobs.ReconcileRequest{Input: supersededIn})
	require.NoError(t, err)
	require.Equal(t, jobs.ReconcileSucceed, dec)

	require.NoError(t, ctx.DeleteCategory(cat.ID))
	dec, err = adapter.Reconcile(context.Background(), jobs.ReconcileRequest{Input: rawIn})
	require.NoError(t, err)
	require.Equal(t, jobs.ReconcileSucceed, dec)
}

func TestConcreteSchema_PassingScanDoesNotWipeAnotherCarriersConflict(t *testing.T) {
	ctx := createTestContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.SchemaConflict{}, &models.SchemaCheckState{}))

	catA, err := ctx.CreateCategory(&query_models.CategoryCreator{Name: "CatA", MetaSchema: advisoryOnlySchema})
	require.NoError(t, err)
	catB, err := ctx.CreateCategory(&query_models.CategoryCreator{Name: "CatB", MetaSchema: advisoryOnlySchema})
	require.NoError(t, err)

	// Group conforms to CatA's upcoming concrete schema (`status: "draft"`),
	// but will violate CatB's concrete schema (`required: ["ownerTag"]`).
	g, err := ctx.CreateGroup(&query_models.GroupCreator{
		Name:       "MovingGroup",
		CategoryId: catA.ID,
		Meta:       `{"status":"draft"}`,
	})
	require.NoError(t, err)

	catBConcrete := `{"type":"object","properties":{"ownerTag":{"type":"string","x-concrete":true}},"required":["ownerTag"]}`
	fired := false
	schemaConflictScanChunkHook = func(carrierType string, carrierID uint, chunkIdx int) {
		if fired || carrierType != models.TemplateCarrierCategory || carrierID != catA.ID || chunkIdx != 0 {
			return
		}
		fired = true
		// Between CatA's unlocked chunk read (where g passed!) and CatA's chunk write tx:
		// 1. Move g to CatB (still advisory)
		_, uErr := ctx.UpdateGroup(&query_models.GroupEditor{
			ID:           g.ID,
			GroupCreator: query_models.GroupCreator{Name: g.Name, CategoryId: catB.ID, Meta: `{"status":"draft"}`},
		})
		require.NoError(t, uErr)
		// 2. Tighten CatB -> flags g with a valid SchemaConflict owned by CatB.
		_, cErr := ctx.UpdateCategory(&query_models.CategoryEditor{
			ID:              catB.ID,
			CategoryCreator: query_models.CategoryCreator{Name: catB.Name, MetaSchema: catBConcrete},
		})
		require.NoError(t, cErr)
	}
	t.Cleanup(func() { schemaConflictScanChunkHook = nil })

	// Tighten CatA -> CatA's scan reads g as passing, hook moves g to CatB and flags it,
	// then CatA's chunk write tx executes. CatB's conflict row MUST survive!
	_, err = ctx.UpdateCategory(&query_models.CategoryEditor{
		ID:              catA.ID,
		CategoryCreator: query_models.CategoryCreator{Name: catA.Name, MetaSchema: concreteCategorySchema},
	})
	require.NoError(t, err)
	require.True(t, fired)

	rec, err := ctx.GetEntitySchemaConflict(models.SchemaEntityGroup, g.ID)
	require.NoError(t, err)
	require.NotNil(t, rec, "CatA's passing scan must not wipe CatB's valid conflict row")
	require.Equal(t, catB.ID, rec.CarrierID)
}

// nopCloseReader adapts bytes.Reader to contracts.File (io.ReadCloser).
type nopCloseReader struct{ *bytes.Reader }

func (nopCloseReader) Close() error { return nil }

// Silence unused import check when types/json are referenced in future tests.
var _ = types.JSON("")
var _ = json.Valid
