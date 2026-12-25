//go:build postgres && json1 && fts5

package application_context

import (
	"bytes"
	"context"
	"image/color"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"gorm.io/gorm"

	"mahresources/models"
)

// TestThumbnail_PostgresCanonicalTimestampLRUHit verifies that after
// SetCustomThumbnail populates nullPreviewDims from Go's in-memory
// Preview.CreatedAt, the immediately following lookup on real PostgreSQL hits
// the LRU without re-reading the canonical (0,0) BLOB — proving UnixMicro()
// matches PostgreSQL timestamptz round-trip truncation.
func TestThumbnail_PostgresCanonicalTimestampLRUHit(t *testing.T) {
	ctx, _ := newMassEditPGContextWithDSN(t)
	ctx.DefaultResourceCategoryID = 1

	res := addJPEGResource(t, ctx, 600, 400, "pg-lru-ts")

	blue := color.RGBA{B: 255, A: 255}
	if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(makeColorJPEG(t, 600, 400, blue))); err != nil {
		t.Fatalf("SetCustomThumbnail: %v", err)
	}

	var nullRow models.Preview
	if err := ctx.db.Select("id", "created_at").
		Where("resource_id = ? AND width = 0 AND height = 0", res.ID).
		First(&nullRow).Error; err != nil {
		t.Fatalf("load canonical null row metadata: %v", err)
	}

	var canonicalBlobReads atomic.Int64
	cbName := "test:pg_count_canonical_blob_reads_" + t.Name()
	if err := ctx.db.Callback().Query().After("gorm:query").Register(cbName, func(db *gorm.DB) {
		if db.Statement == nil {
			return
		}
		sql := strings.ToLower(db.Statement.SQL.String())
		if !strings.Contains(sql, "previews") || !strings.Contains(sql, "data") || strings.Contains(sql, "width =") {
			return
		}
		for _, v := range db.Statement.Vars {
			if id, ok := v.(uint); ok && id == nullRow.ID {
				canonicalBlobReads.Add(1)
				return
			}
		}
	}); err != nil {
		t.Fatalf("register query callback: %v", err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(cbName) })

	// 1. Immediate canonical lookup right after SetCustomThumbnail must hit the
	// LRU populated from Preview.CreatedAt without reading the (0,0) BLOB.
	lookup, err := ctx.lookupCanonicalNullPreview(res.ID, false, context.Background())
	if err != nil {
		t.Fatalf("lookupCanonicalNullPreview: %v", err)
	}
	if !lookup.exists || lookup.id != nullRow.ID || lookup.width != 600 || lookup.height != 400 {
		t.Fatalf("unexpected canonical lookup: %+v (want id=%d 600x400)", lookup, nullRow.ID)
	}
	if len(lookup.data) != 0 {
		t.Fatalf("expected LRU hit to return empty data slice without reading BLOB, got %d bytes", len(lookup.data))
	}
	if got := canonicalBlobReads.Load(); got != 0 {
		t.Fatalf("immediate post-SetCustomThumbnail lookup read (0,0) BLOB %d times, want 0 (timestamp precision mismatch)", got)
	}

	// 2. First derived thumbnail generation reads the (0,0) BLOB exactly once
	// (to resize it, not to resolve dimensions on the fast path).
	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("first derived thumbnail: %v", err)
	}
	if p1.Width != 150 || p1.Height != 100 {
		t.Fatalf("expected 150x100 derived thumbnail, got %dx%d", p1.Width, p1.Height)
	}
	if c := sampleCenterColor(t, p1.Data); !colorClose(c, blue, 25) {
		t.Errorf("expected blue custom thumbnail, got %v", c)
	}
	if got := canonicalBlobReads.Load(); got != 1 {
		t.Fatalf("first derived generation read (0,0) BLOB %d times, want 1", got)
	}

	// 3. Immediately following warm lookup hits both nullPreviewDims LRU and
	// the cached 150x100 variant with zero canonical (0,0) BLOB reads.
	canonicalBlobReads.Store(0)
	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("warm thumbnail lookup: %v", err)
	}
	if p2.ID != p1.ID {
		t.Fatalf("expected warm cache hit (ID=%d), got ID=%d", p1.ID, p2.ID)
	}
	if got := canonicalBlobReads.Load(); got != 0 {
		t.Fatalf("warm thumbnail lookup read (0,0) BLOB %d times, want 0", got)
	}
}

// TestThumbnail_PostgresStalePublicationRejectedUnderRowLock verifies on real
// PostgreSQL that publishPreviewIfCurrent and publishCanonicalPreviewIfCurrent
// take a FOR UPDATE row lock on resources, wait for an in-flight resource
// hash/version update, and reject stale preview publication once the concurrent
// update commits.
func TestThumbnail_PostgresStalePublicationRejectedUnderRowLock(t *testing.T) {
	t.Run("ConcurrentHashAndVersionUpdateBlocksAndRejectsStalePublish", func(t *testing.T) {
		ctx, dsn := newMassEditPGContextWithDSN(t)
		ctx.DefaultResourceCategoryID = 1
		res := addJPEGResource(t, ctx, 400, 300, "pg-stale-lock")

		snap := thumbnailSnapshot{
			resourceID:       res.ID,
			hash:             res.Hash,
			currentVersionID: cloneUintPtr(res.CurrentVersionID),
		}

		// Hold a row-level lock on the resource from a separate connection with
		// an uncommitted hash + version update.
		otherConn, err := sqlx.Connect("pgx", dsn)
		if err != nil {
			t.Fatalf("open second postgres connection: %v", err)
		}
		t.Cleanup(func() { _ = otherConn.Close() })

		tx, err := otherConn.Beginx()
		if err != nil {
			t.Fatalf("begin concurrent updater tx: %v", err)
		}
		txCommitted := false
		t.Cleanup(func() {
			if !txCommitted {
				_ = tx.Rollback()
			}
		})
		if _, err := tx.Exec(
			"UPDATE resources SET hash = $1, current_version_id = $2 WHERE id = $3",
			"concurrent-new-hash", 777, res.ID,
		); err != nil {
			t.Fatalf("concurrent update resource: %v", err)
		}

		type publishResult struct {
			persisted bool
			gone      bool
			err       error
		}
		resCh := make(chan publishResult, 1)
		go func() {
			staleDerived := &models.Preview{
				Data:        makeColorJPEG(t, 200, 150, color.RGBA{R: 200, A: 255}),
				Width:       200,
				Height:      150,
				ContentType: "image/jpeg",
				ResourceId:  &res.ID,
			}
			persisted, gone, pubErr := ctx.publishPreviewIfCurrent(snap, staleDerived, context.Background())
			resCh <- publishResult{persisted: persisted, gone: gone, err: pubErr}
		}()

		// Because lockResourceForPreviewPublish takes SELECT ... FOR UPDATE on
		// Postgres, publishPreviewIfCurrent must wait while tx holds the row lock.
		select {
		case got := <-resCh:
			t.Fatalf("publishPreviewIfCurrent returned before concurrent updater committed (missing FOR UPDATE lock?): %+v", got)
		case <-time.After(150 * time.Millisecond):
		}

		if err := tx.Commit(); err != nil {
			t.Fatalf("commit concurrent updater tx: %v", err)
		}
		txCommitted = true

		select {
		case got := <-resCh:
			if got.err != nil || got.persisted || got.gone {
				t.Fatalf("expected stale derived publish rejected (persisted=false, gone=false, err=nil), got %+v", got)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for publishPreviewIfCurrent after concurrent commit")
		}

		// Canonical publication with the stale snapshot must also be rejected.
		staleCanonical := &models.Preview{
			Data:        makeColorJPEG(t, 400, 300, color.RGBA{R: 200, A: 255}),
			Width:       0,
			Height:      0,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		canPersisted, err := ctx.publishCanonicalPreviewIfCurrent(&snap, staleCanonical, 400, 300, context.Background())
		if err != nil || canPersisted {
			t.Fatalf("expected stale canonical publish rejected (persisted=false, err=nil), got persisted=%v err=%v", canPersisted, err)
		}

		var count int64
		if err := ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&count).Error; err != nil {
			t.Fatalf("count previews: %v", err)
		}
		if count != 0 {
			t.Fatalf("expected 0 persisted previews after stale publication, got %d", count)
		}
	})

	t.Run("PublishHoldsForUpdateRowLockAcrossPreviewInsert", func(t *testing.T) {
		ctx, dsn := newMassEditPGContextWithDSN(t)
		ctx.DefaultResourceCategoryID = 1
		res := addJPEGResource(t, ctx, 400, 300, "pg-hold-lock")

		snap := thumbnailSnapshot{
			resourceID:       res.ID,
			hash:             res.Hash,
			currentVersionID: cloneUintPtr(res.CurrentVersionID),
		}

		probeConn, err := sqlx.Connect("pgx", dsn)
		if err != nil {
			t.Fatalf("open probe connection: %v", err)
		}
		t.Cleanup(func() { _ = probeConn.Close() })

		var callbackFired bool
		var nowaitErr error
		cbName := "test:pg_probe_for_update_" + t.Name()
		if err := ctx.db.Callback().Create().Before("gorm:create").Register(cbName, func(tx *gorm.DB) {
			if callbackFired || tx.Statement == nil || tx.Statement.Table != "previews" {
				return
			}
			callbackFired = true
			var id uint
			nowaitErr = probeConn.Get(&id, "SELECT id FROM resources WHERE id = $1 FOR UPDATE NOWAIT", res.ID)
		}); err != nil {
			t.Fatalf("register create callback: %v", err)
		}
		t.Cleanup(func() { _ = ctx.db.Callback().Create().Remove(cbName) })

		fresh := &models.Preview{
			Data:        makeColorJPEG(t, 200, 150, color.RGBA{G: 200, A: 255}),
			Width:       200,
			Height:      150,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		persisted, gone, err := ctx.publishPreviewIfCurrent(snap, fresh, context.Background())
		if err != nil || !persisted || gone {
			t.Fatalf("expected fresh preview publish to succeed, got persisted=%v gone=%v err=%v", persisted, gone, err)
		}
		if !callbackFired {
			t.Fatal("preview insert callback never fired")
		}
		if nowaitErr == nil {
			t.Fatal("expected FOR UPDATE NOWAIT from second connection to fail while publishPreviewIfCurrent holds row lock")
		}
	})

	t.Run("ConcurrentDeleteReportsGone", func(t *testing.T) {
		ctx, _ := newMassEditPGContextWithDSN(t)
		ctx.DefaultResourceCategoryID = 1
		res := addJPEGResource(t, ctx, 400, 300, "pg-gone")

		snap := thumbnailSnapshot{
			resourceID:       res.ID,
			hash:             res.Hash,
			currentVersionID: cloneUintPtr(res.CurrentVersionID),
		}
		if err := ctx.db.Exec("DELETE FROM resources WHERE id = ?", res.ID).Error; err != nil {
			t.Fatalf("delete resource: %v", err)
		}

		derived := &models.Preview{
			Data:        makeColorJPEG(t, 200, 150, color.RGBA{B: 200, A: 255}),
			Width:       200,
			Height:      150,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		persisted, gone, err := ctx.publishPreviewIfCurrent(snap, derived, context.Background())
		if err != nil || persisted || !gone {
			t.Fatalf("expected deleted resource to report gone=true (persisted=false, err=nil), got persisted=%v gone=%v err=%v", persisted, gone, err)
		}
	})
}
