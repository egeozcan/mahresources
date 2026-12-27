//go:build postgres && json1 && fts5

package application_context

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/schemaconcrete"
)

func newSchemaConcretePGContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx := newMassEditPGContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.SchemaConflict{}, &models.SchemaCheckState{}))
	return ctx
}

func TestConcreteSchemaPG_ConcurrentTightenAndWritesNoDeadlock(t *testing.T) {
	ctx := newSchemaConcretePGContext(t)

	cat, err := ctx.CreateCategory(&query_models.CategoryCreator{
		Name:       "PGProjects",
		MetaSchema: advisoryOnlySchema,
	})
	require.NoError(t, err)

	groups := make([]*models.Group, 0, 8)
	for i := 0; i < 8; i++ {
		g, err := ctx.CreateGroup(&query_models.GroupCreator{
			Name:       fmt.Sprintf("PGGroup-%d", i),
			CategoryId: cat.ID,
			Meta:       `{"status":"draft","priority":2}`,
		})
		require.NoError(t, err)
		groups = append(groups, g)
	}

	writer := NewEntityWriter[models.Group](ctx)
	var wg sync.WaitGroup
	errCh := make(chan error, 32)

	// Concurrently tighten/relax the category while multiple goroutines run
	// UpdateGroup, UpdateMetaAtPath, and BulkAddMetaToGroups.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 6; i++ {
			schema := concreteCategorySchema
			if i%2 == 1 {
				schema = advisoryOnlySchema
			}
			if _, err := ctx.UpdateCategory(&query_models.CategoryEditor{
				ID:              cat.ID,
				CategoryCreator: query_models.CategoryCreator{Name: cat.Name, MetaSchema: schema},
			}); err != nil {
				errCh <- fmt.Errorf("UpdateCategory iter %d: %w", i, err)
			}
		}
	}()

	for idx, g := range groups[:4] {
		wg.Add(1)
		go func(i int, grp *models.Group) {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				if _, err := writer.UpdateMetaAtPath(grp.ID, "priority", json.RawMessage(fmt.Sprintf("%d", (j%5)+1))); err != nil {
					errCh <- fmt.Errorf("UpdateMetaAtPath %d.%d: %w", i, j, err)
				}
			}
		}(idx, g)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		ids := []uint{groups[4].ID, groups[5].ID, groups[6].ID, groups[7].ID}
		for j := 0; j < 4; j++ {
			if err := ctx.BulkAddMetaToGroups(&query_models.BulkEditMetaQuery{
				ID:   ids,
				Meta: `{"status":"published","priority":3}`,
			}); err != nil {
				errCh <- fmt.Errorf("BulkAddMetaToGroups %d: %w", j, err)
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}
}

func TestConcreteSchemaPG_WriteSkewGuardDoesNotFlagFixedRecord(t *testing.T) {
	ctx := newSchemaConcretePGContext(t)

	cat, err := ctx.CreateCategory(&query_models.CategoryCreator{
		Name:       "SkewCat",
		MetaSchema: advisoryOnlySchema,
	})
	require.NoError(t, err)

	g, err := ctx.CreateGroup(&query_models.GroupCreator{
		Name:       "SkewGroup",
		CategoryId: cat.ID,
		Meta:       `{"status":"bad"}`,
	})
	require.NoError(t, err)

	// Install the chunk seam: right after the scanner reads the chunk (seeing
	// {"status":"bad"}) and BEFORE its short write tx locks failing rows, fix g
	// so it conforms. The bytes.Equal write-skew guard must detect the newer Meta
	// and skip flagging g as a conflict.
	var once sync.Once
	schemaConflictScanChunkHook = func(carrierType string, carrierID uint, chunkIndex int) {
		if carrierType == models.TemplateCarrierCategory && carrierID == cat.ID {
			once.Do(func() {
				_, fixErr := ctx.UpdateGroup(&query_models.GroupEditor{
					ID: g.ID,
					GroupCreator: query_models.GroupCreator{
						Name:       g.Name,
						CategoryId: cat.ID,
						Meta:       `{"status":"published","priority":2}`,
					},
				})
				require.NoError(t, fixErr)
			})
		}
	}
	t.Cleanup(func() { schemaConflictScanChunkHook = nil })

	_, err = ctx.UpdateCategory(&query_models.CategoryEditor{
		ID:              cat.ID,
		CategoryCreator: query_models.CategoryCreator{Name: cat.Name, MetaSchema: concreteCategorySchema},
	})
	require.NoError(t, err)

	rec, err := ctx.GetEntitySchemaConflict(models.SchemaEntityGroup, g.ID)
	require.NoError(t, err)
	require.Nil(t, rec, "record fixed mid-scan must not be falsely flagged as conflicting")
}

func TestConcreteSchemaPG_SeriesAndResourceParity(t *testing.T) {
	ctx := newSchemaConcretePGContext(t)

	rc, err := ctx.CreateResourceCategory(&query_models.ResourceCategoryCreator{
		Name:       "PGReceipts",
		MetaSchema: concreteCategorySchema,
	})
	require.NoError(t, err)

	res, err := ctx.AddResource(
		nopCloseReader{bytes.NewReader([]byte("pg-receipt-bytes"))},
		"pg-receipt.txt",
		&query_models.ResourceCreator{
			ResourceQueryBase: query_models.ResourceQueryBase{
				Name:               "PG Receipt",
				ResourceCategoryId: rc.ID,
				Meta:               `{"status":"draft","priority":1}`,
				SeriesSlug:         "pg-receipts",
			},
		},
	)
	require.NoError(t, err)
	require.NotNil(t, res.SeriesID)

	var ve *schemaconcrete.ViolationError
	_, err = ctx.UpdateSeries(&query_models.SeriesEditor{
		ID:   *res.SeriesID,
		Meta: `{"status":"invalid"}`,
	})
	require.ErrorAs(t, err, &ve)

	// Non-meta rename on Series succeeds even when member has concrete schema.
	_, err = ctx.UpdateSeries(&query_models.SeriesEditor{
		ID:   *res.SeriesID,
		Name: "PG Receipts Renamed",
	})
	require.NoError(t, err)
}

func TestConcreteSchemaPG_BulkAddMetaToResourcesExplicitNullParity(t *testing.T) {
	ctx := newSchemaConcretePGContext(t)

	rc, err := ctx.CreateResourceCategory(&query_models.ResourceCategoryCreator{
		Name: "PG Optional Integer Score",
		MetaSchema: `{
			"type": "object",
			"properties": {
				"score": {"type": "integer", "minimum": 1, "x-concrete": true}
			}
		}`,
	})
	require.NoError(t, err)

	res, err := ctx.AddResource(
		nopCloseReader{bytes.NewReader([]byte("pg-null-parity-payload"))},
		"score.txt",
		&query_models.ResourceCreator{
			ResourceQueryBase: query_models.ResourceQueryBase{
				Name:               "Scored",
				ResourceCategoryId: rc.ID,
				Meta:               `{"score": 5}`,
			},
		},
	)
	require.NoError(t, err)

	// Clearing optional concrete integer key via explicit null must REMOVE the key
	// on Postgres (matching SQLite json_patch) rather than storing "score": null
	// and failing integer type validation.
	err = ctx.BulkAddMetaToResources(&query_models.BulkEditMetaQuery{
		ID:   []uint{res.ID},
		Meta: `{"score": null}`,
	})
	require.NoError(t, err)

	reloaded, err := ctx.GetResource(res.ID)
	require.NoError(t, err)
	require.NotContains(t, string(reloaded.Meta), `"score"`)
}
