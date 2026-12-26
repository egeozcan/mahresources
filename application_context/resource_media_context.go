package application_context

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"log"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"math"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anthonynsimon/bild/transform"
	"github.com/disintegration/imaging"
	"github.com/spf13/afero"
	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	_ "image/gif"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// Bounds checked on every preview/canonical BLOB before calling image.Decode,
// protecting against oversized or decompression-bomb images (e.g. imported
// via group import without pixel caps). maxPreviewDecodeBytes is a var so tests
// can exercise pre-read byte-limit enforcement without allocating 64 MiB.
var maxPreviewDecodeBytes = 64 << 20

const (
	maxPreviewDecodeEdge   = 65535
	maxPreviewDecodePixels = 40_000_000

	// Bounds on derived thumbnail target dimensions shared by computeActualTargetDims,
	// decodeSVGForTarget, and encodeResizedThumbnail. Keeps auto-derived sizes
	// well below JPEG's 65535 edge limit and avoids giant allocations on extreme
	// aspect ratios while letting lookup and rendering always agree on cache keys.
	maxDerivedThumbnailEdge   = 8192
	maxDerivedThumbnailPixels = 8_000_000

	maxLargerPreviewCandidates = 8
	largerPreviewPageSize      = 64
	maxLargerPreviewMetadata   = 512

	thumbnailMagickMaxStdout = 16 << 20
	thumbnailMagickMaxStderr = 64 << 10
)

// officeDocumentThumbnailTimeout bounds headless LibreOffice conversions; var so
// tests can verify timeout cancellation and lock release promptly.
var officeDocumentThumbnailTimeout = 30 * time.Second

// errCorruptPreviewImage marks preview bytes that fail pre-decode bounds or
// image.Decode (e.g. truncated JPEGs whose header passed DecodeConfig), as
// distinct from context cancellation or database errors.
var errCorruptPreviewImage = errors.New("corrupt preview image")

// dbWithRequestContext returns a *gorm.DB bound to httpContext for cancellation
// and deadlines while preserving the scope filter and acting user already
// installed on ctx.db. Calling ctx.db.WithContext(httpContext) directly would
// replace Statement.Context and silently drop subtree confinement and actor
// attribution.
func (ctx *MahresourcesContext) dbWithRequestContext(httpContext context.Context) *gorm.DB {
	if httpContext == nil {
		return ctx.db
	}
	var baseCtx context.Context
	if ctx.db != nil && ctx.db.Statement != nil {
		baseCtx = ctx.db.Statement.Context
	}
	merged := httpContext
	if sf := scopeFromContext(baseCtx); sf != nil {
		merged = context.WithValue(merged, scopeCtxKey{}, sf)
	}
	if actorID, ok := actingUserFromContext(baseCtx); ok && actorID != 0 {
		merged = context.WithValue(merged, actingUserCtxKey{}, actorID)
	}
	return ctx.db.WithContext(merged)
}

func (ctx *MahresourcesContext) blobLengthExpr() string {
	if ctx.db != nil && ctx.db.Dialector != nil && ctx.db.Dialector.Name() == "postgres" {
		return "COALESCE(OCTET_LENGTH(data), 0)"
	}
	return "COALESCE(LENGTH(data), 0)"
}

func (ctx *MahresourcesContext) resourceVisibleWithContext(resourceID uint, httpContext context.Context) (bool, error) {
	if resourceID == 0 {
		return false, nil
	}
	var count int64
	if err := ctx.dbWithRequestContext(httpContext).
		Model(&models.Resource{}).
		Where("id = ?", resourceID).
		Limit(1).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// verifyScopedResourceVisible ensures a group-scoped principal can still see
// resourceID right before returning a cached preview row. It is a no-op for
// unscoped principals and returns gorm.ErrRecordNotFound when hidden.
func (ctx *MahresourcesContext) verifyScopedResourceVisible(resourceID uint, httpContext context.Context) error {
	if !ctx.isScopedPrincipal() && ctx.groupScopeFilter() == nil {
		return nil
	}
	visible, err := ctx.resourceVisibleWithContext(resourceID, httpContext)
	if err != nil {
		return fmt.Errorf("error verifying resource visibility: %w", err)
	}
	if !visible {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// validatePreviewImageBounds checks byte length, header dimensions, and
// overflow-safe pixel area before any full pixel decode.
func validatePreviewImageBounds(data []byte) (uint, uint, error) {
	if len(data) == 0 {
		return 0, 0, errors.New("empty image data")
	}
	if len(data) > maxPreviewDecodeBytes {
		return 0, 0, fmt.Errorf("preview image exceeds %d byte limit (%d bytes)", maxPreviewDecodeBytes, len(data))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPreviewDecodeEdge || cfg.Height > maxPreviewDecodeEdge {
		return 0, 0, fmt.Errorf("preview image dimensions out of bounds (%dx%d)", cfg.Width, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPreviewDecodePixels {
		return 0, 0, fmt.Errorf("preview image exceeds %d pixel limit (%dx%d)", maxPreviewDecodePixels, cfg.Width, cfg.Height)
	}
	return uint(cfg.Width), uint(cfg.Height), nil
}

// clampDerivedThumbnailDims clamps floating-point target dimensions to
// [1, maxDerivedThumbnailEdge] per axis and total area <= maxDerivedThumbnailPixels,
// preserving aspect ratio. Clamping happens in float64 BEFORE converting to
// int/uint so extreme ratios never overflow.
func clampDerivedThumbnailDims(wF, hF float64) (uint, uint) {
	if math.IsNaN(wF) || math.IsInf(wF, 0) || math.IsNaN(hF) || math.IsInf(hF, 0) || wF <= 0 || hF <= 0 {
		return 0, 0
	}
	maxEdge := math.Max(wF, hF)
	if maxEdge > maxDerivedThumbnailEdge {
		scale := maxDerivedThumbnailEdge / maxEdge
		wF *= scale
		hF *= scale
	}
	if area := wF * hF; area > maxDerivedThumbnailPixels {
		scale := math.Sqrt(maxDerivedThumbnailPixels / area)
		wF *= scale
		hF *= scale
	}
	w := math.Round(wF)
	h := math.Round(hF)
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if w > maxDerivedThumbnailEdge {
		w = maxDerivedThumbnailEdge
	}
	if h > maxDerivedThumbnailEdge {
		h = maxDerivedThumbnailEdge
	}
	if int64(w)*int64(h) > maxDerivedThumbnailPixels {
		scale := math.Sqrt(maxDerivedThumbnailPixels / (w * h))
		w = math.Max(1, math.Floor(w*scale))
		h = math.Max(1, math.Floor(h*scale))
	}
	return uint(w), uint(h)
}

// derivedAxisFromRatio computes the complementary axis for a single-axis
// thumbnail request (req * num / den) without float64 divide-then-multiply
// half-pixel rounding drift (e.g. 131x120 at height=300 -> exact 327.5 -> 328).
func derivedAxisFromRatio(req uint, num, den float64) (uint, uint, bool) {
	// Exact integer half-up arithmetic when both source dimensions are exact
	// positive integers that fit safely in uint64 without overflow.
	const maxExactInt = 1 << 30
	if num >= 1 && den >= 1 && num <= maxExactInt && den <= maxExactInt &&
		num == math.Trunc(num) && den == math.Trunc(den) {
		r, n, d := uint64(req), uint64(num), uint64(den)
		derived := (r*n*2 + d) / (2 * d)
		if derived == 0 {
			derived = 1
		}
		if derived <= maxDerivedThumbnailEdge && r*derived <= maxDerivedThumbnailPixels {
			return req, uint(derived), true
		}
	}
	// Multiply before dividing when safe to avoid intermediate ratio truncation.
	prod := float64(req) * num
	if !math.IsInf(prod, 0) && !math.IsNaN(prod) {
		val := prod / den
		if !math.IsInf(val, 0) && !math.IsNaN(val) {
			w, h := clampDerivedThumbnailDims(float64(req), val)
			return w, h, true
		}
	}
	return 0, 0, false
}

// computeDerivedTargetDims computes target pixel dimensions from source
// dimensions (srcW, srcH) and requested dimensions (reqW, reqH). Shared by
// computeActualTargetDims, decodeSVGForTarget, and encodeResizedThumbnail so
// cache lookup and rendering always agree on dimensions.
func computeDerivedTargetDims(srcW, srcH float64, reqW, reqH uint) (uint, uint) {
	if float64(reqW) > constants.MaxThumbWidth {
		reqW = uint(constants.MaxThumbWidth)
	}
	if float64(reqH) > constants.MaxThumbHeight {
		reqH = uint(constants.MaxThumbHeight)
	}

	knownAspect := srcW > 0 && srcH > 0 &&
		!math.IsNaN(srcW) && !math.IsInf(srcW, 0) &&
		!math.IsNaN(srcH) && !math.IsInf(srcH, 0)

	if reqW > 0 && reqH > 0 {
		return reqW, reqH
	}
	if reqW == 0 && reqH == 0 {
		if !knownAspect {
			return 0, 0
		}
		if srcW <= constants.MaxThumbWidth && srcH <= constants.MaxThumbHeight {
			return clampDerivedThumbnailDims(srcW, srcH)
		}
		if constants.MaxThumbWidth/srcW <= constants.MaxThumbHeight/srcH {
			reqW = uint(constants.MaxThumbWidth)
		} else {
			reqH = uint(constants.MaxThumbHeight)
		}
	}
	if !knownAspect {
		return reqW, reqH
	}
	if reqW > 0 {
		if w, h, ok := derivedAxisFromRatio(reqW, srcH, srcW); ok {
			return w, h
		}
		ratio := srcH / srcW
		if math.IsInf(ratio, 0) || math.IsNaN(ratio) || ratio >= float64(2*maxDerivedThumbnailEdge) {
			return 1, maxDerivedThumbnailEdge
		}
		return clampDerivedThumbnailDims(float64(reqW), float64(reqW)*ratio)
	}
	if h, w, ok := derivedAxisFromRatio(reqH, srcW, srcH); ok {
		return w, h
	}
	ratio := srcW / srcH
	if math.IsInf(ratio, 0) || math.IsNaN(ratio) || ratio >= float64(2*maxDerivedThumbnailEdge) {
		return maxDerivedThumbnailEdge, 1
	}
	return clampDerivedThumbnailDims(float64(reqH)*ratio, float64(reqH))
}

type thumbnailSnapshot struct {
	resourceID       uint
	hash             string
	currentVersionID *uint
	nullPreviewID    uint // non-zero if derived from an existing canonical (0,0) row
	createdNullID    uint // non-zero if this generation itself created a canonical (0,0) row
	sourcePreviewID  uint // non-zero if derived by downscaling a larger cached preview row
}

func cloneUintPtr(p *uint) *uint {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func equalUintPtr(a, b *uint) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// lockResourceForPreviewPublish verifies inside tx (under a FOR UPDATE row lock
// on Postgres) that the resource still exists, is still visible to the current
// principal, and still matches the snapshotted hash and CurrentVersionID.
// Returns (current=true, gone=false, nil) when safe to persist,
// (false, true, nil) when the resource was deleted or moved out of scope, and
// (false, false, nil) when the resource changed concurrently.
func lockResourceForPreviewPublish(tx *gorm.DB, snap thumbnailSnapshot) (current bool, gone bool, err error) {
	if tx.Dialector.Name() == "sqlite" {
		// Acquire SQLite's writer lock before the first read so deferred-BEGIN
		// handles (such as test fixtures) queue through busy_timeout instead of
		// failing a later write with SQLITE_BUSY_SNAPSHOT.
		if err := tx.Exec("UPDATE resources SET id = id WHERE id = ?", snap.resourceID).Error; err != nil {
			return false, false, err
		}
	}
	q := tx.Select("id", "hash", "current_version_id")
	if tx.Dialector.Name() == "postgres" {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var res models.Resource
	err = q.Where("id = ?", snap.resourceID).First(&res).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, true, nil
	}
	if err != nil {
		return false, false, err
	}
	if res.Hash != snap.hash || !equalUintPtr(res.CurrentVersionID, snap.currentVersionID) {
		return false, false, nil
	}
	return true, false, nil
}

// publishCanonicalPreviewIfCurrent persists a newly generated canonical (0,0)
// preview only if the resource still matches snap and no canonical (0,0) row
// has appeared in the meantime (such as a concurrent custom thumbnail upload).
func (ctx *MahresourcesContext) publishCanonicalPreviewIfCurrent(
	snap *thumbnailSnapshot,
	preview *models.Preview,
	dimsW, dimsH uint,
	httpContext context.Context,
) (bool, error) {
	persisted := false
	err := ctx.dbWithRequestContext(httpContext).Transaction(func(tx *gorm.DB) error {
		ok, _, lockErr := lockResourceForPreviewPublish(tx, *snap)
		if lockErr != nil || !ok {
			return lockErr
		}
		var existingCount int64
		if err := tx.Model(&models.Preview{}).
			Where("resource_id = ? AND width = 0 AND height = 0", snap.resourceID).
			Count(&existingCount).Error; err != nil {
			return err
		}
		if existingCount > 0 {
			return nil
		}
		if err := tx.Create(preview).Error; err != nil {
			return err
		}
		persisted = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if persisted {
		snap.createdNullID = preview.ID
		if dimsW > 0 && dimsH > 0 {
			ctx.nullPreviewDims.put(snap.resourceID, preview.ID, previewCacheTimestamp(preview.CreatedAt), dimsW, dimsH)
		}
	}
	return persisted, nil
}

// publishPreviewIfCurrent persists a derived preview row only if the resource
// still exists, is visible, still has the snapshotted hash/version, and its
// canonical (0,0) state has not been invalidated concurrently.
func (ctx *MahresourcesContext) publishPreviewIfCurrent(
	snap thumbnailSnapshot,
	preview *models.Preview,
	httpContext context.Context,
) (persisted bool, gone bool, err error) {
	err = ctx.dbWithRequestContext(httpContext).Transaction(func(tx *gorm.DB) error {
		ok, isGone, lockErr := lockResourceForPreviewPublish(tx, snap)
		if lockErr != nil {
			return lockErr
		}
		if isGone {
			gone = true
			return nil
		}
		if !ok {
			return nil
		}

		expectedCanonicalID := snap.nullPreviewID
		if expectedCanonicalID == 0 {
			expectedCanonicalID = snap.createdNullID
		}
		if expectedCanonicalID != 0 {
			var count int64
			if err := tx.Model(&models.Preview{}).
				Where("id = ? AND resource_id = ? AND width = 0 AND height = 0", expectedCanonicalID, snap.resourceID).
				Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return nil
			}
		} else {
			var count int64
			if err := tx.Model(&models.Preview{}).
				Where("resource_id = ? AND width = 0 AND height = 0", snap.resourceID).
				Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return nil
			}
		}

		if snap.sourcePreviewID != 0 {
			var count int64
			if err := tx.Model(&models.Preview{}).
				Where("id = ? AND resource_id = ?", snap.sourcePreviewID, snap.resourceID).
				Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return nil
			}
		}

		if err := tx.Create(preview).Error; err != nil {
			return err
		}
		persisted = true
		return nil
	})
	return persisted, gone, err
}

// writeResourceDimensionsIfUnset backfills Width and Height when a resource was
// stored with unknown dimensions (width = 0 OR height = 0) and still matches
// snap's hash/version. Best effort: never fails thumbnail delivery.
func (ctx *MahresourcesContext) writeResourceDimensionsIfUnset(
	snap thumbnailSnapshot,
	srcW, srcH uint,
	httpContext context.Context,
) {
	if srcW == 0 || srcH == 0 {
		return
	}
	q := ctx.dbWithRequestContext(httpContext).
		Model(&models.Resource{}).
		Where("id = ? AND hash = ? AND (width = 0 OR height = 0)", snap.resourceID, snap.hash)
	if snap.currentVersionID == nil {
		q = q.Where("current_version_id IS NULL")
	} else {
		q = q.Where("current_version_id = ?", *snap.currentVersionID)
	}
	if err := q.Updates(map[string]any{"width": srcW, "height": srcH}).Error; err != nil {
		log.Printf("warning: could not backfill dimensions for resource %d: %v", snap.resourceID, err)
	}
}

// writeResourceDimensionsIfMatching updates Width and Height only when the row
// still carries the exact expected (oldW, oldH) and snapshotted hash/version
// (used when ImageMagick -auto-orient swaps pre-rotation stored dimensions).
func (ctx *MahresourcesContext) writeResourceDimensionsIfMatching(
	snap thumbnailSnapshot,
	oldW, oldH, newW, newH uint,
	httpContext context.Context,
) {
	if newW == 0 || newH == 0 || (oldW == newW && oldH == newH) {
		return
	}
	q := ctx.dbWithRequestContext(httpContext).
		Model(&models.Resource{}).
		Where("id = ? AND hash = ? AND width = ? AND height = ?", snap.resourceID, snap.hash, oldW, oldH)
	if snap.currentVersionID == nil {
		q = q.Where("current_version_id IS NULL")
	} else {
		q = q.Where("current_version_id = ?", *snap.currentVersionID)
	}
	if err := q.Updates(map[string]any{"width": newW, "height": newH}).Error; err != nil {
		log.Printf("warning: could not update oriented dimensions for resource %d: %v", snap.resourceID, err)
	}
}

type canonicalNullLookup struct {
	exists    bool
	poisoned  bool
	needsLock bool
	id        uint
	createdAt int64
	width     uint
	height    uint
	data      []byte
}

// lookupCanonicalNullPreview checks whether the resource has a canonical (0,0)
// Preview row without reading its BLOB when its pixel dimensions are already in
// the process-wide LRU cache. The metadata query checks byte length in SQL
// before any BLOB read so oversized or empty rows are flagged poisoned without
// allocating their bytes. When allowBlobRead is false (lock-free fast path) and
// the LRU misses, it returns needsLock=true so only one goroutine reads the
// canonical BLOB under ThumbnailGenerationLock.
func (ctx *MahresourcesContext) lookupCanonicalNullPreview(
	resourceID uint,
	allowBlobRead bool,
	httpContext context.Context,
) (canonicalNullLookup, error) {
	type canonicalNullMeta struct {
		ID        uint      `gorm:"column:id"`
		CreatedAt time.Time `gorm:"column:created_at"`
		DataLen   int64     `gorm:"column:data_len"`
	}
	var meta canonicalNullMeta
	err := ctx.dbWithRequestContext(httpContext).
		Model(&models.Preview{}).
		Select("id, created_at, "+ctx.blobLengthExpr()+" AS data_len").
		Where("resource_id = ? AND width = 0 AND height = 0", resourceID).
		First(&meta).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return canonicalNullLookup{}, nil
	}
	if err != nil {
		return canonicalNullLookup{}, err
	}

	if meta.DataLen <= 0 || meta.DataLen > int64(maxPreviewDecodeBytes) {
		return canonicalNullLookup{poisoned: true, id: meta.ID}, nil
	}

	createdAt := previewCacheTimestamp(meta.CreatedAt)
	if w, h, ok := ctx.nullPreviewDims.get(resourceID, meta.ID, createdAt); ok {
		return canonicalNullLookup{
			exists:    true,
			id:        meta.ID,
			createdAt: createdAt,
			width:     w,
			height:    h,
		}, nil
	}

	if !allowBlobRead {
		return canonicalNullLookup{
			exists:    true,
			needsLock: true,
			id:        meta.ID,
			createdAt: createdAt,
		}, nil
	}

	var blob models.Preview
	if err := ctx.dbWithRequestContext(httpContext).
		Select("data").
		Where("id = ?", meta.ID).
		First(&blob).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return canonicalNullLookup{}, nil
		}
		return canonicalNullLookup{}, err
	}

	if len(blob.Data) == 0 || len(blob.Data) > maxPreviewDecodeBytes {
		return canonicalNullLookup{poisoned: true, id: meta.ID}, nil
	}
	cfg, _, decErr := image.DecodeConfig(bytes.NewReader(blob.Data))
	if decErr != nil || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxPreviewDecodeEdge || cfg.Height > maxPreviewDecodeEdge ||
		int64(cfg.Width)*int64(cfg.Height) > maxPreviewDecodePixels {
		return canonicalNullLookup{poisoned: true, id: meta.ID}, nil
	}
	aw, ah := uint(cfg.Width), uint(cfg.Height)
	ctx.nullPreviewDims.put(resourceID, meta.ID, createdAt, aw, ah)
	return canonicalNullLookup{
		exists:    true,
		id:        meta.ID,
		createdAt: createdAt,
		width:     aw,
		height:    ah,
		data:      blob.Data,
	}, nil
}

func resolveThumbnailTargetDims(
	resource models.Resource,
	width, height uint,
	nullInfo canonicalNullLookup,
	isImage, isSVG bool,
) (uint, uint) {
	targetW, targetH := width, height
	if isImage || isSVG || nullInfo.exists {
		srcW, srcH := resource.Width, resource.Height
		if nullInfo.exists && nullInfo.width > 0 && nullInfo.height > 0 {
			srcW, srcH = nullInfo.width, nullInfo.height
		}
		tW, tH := computeActualTargetDims(models.Resource{Width: srcW, Height: srcH}, width, height)
		if tW > 0 || tH > 0 {
			targetW, targetH = tW, tH
		}
	}
	return targetW, targetH
}

// aspectRatioMatches reports whether (w, h) matches the aspect ratio of
// (refW, refH) within 1px rounding tolerance on the longer reference axis.
// Used to ensure we only downscale from cached previews that preserve the
// original image's true aspect ratio (Rule 2).
func aspectRatioMatches(w, h, refW, refH uint) bool {
	if w == 0 || h == 0 || refW == 0 || refH == 0 {
		return false
	}
	hi1, lo1 := bits.Mul64(uint64(w), uint64(refH))
	hi2, lo2 := bits.Mul64(uint64(h), uint64(refW))

	var diffHi, diffLo uint64
	if hi1 > hi2 || (hi1 == hi2 && lo1 >= lo2) {
		var borrow uint64
		diffLo, borrow = bits.Sub64(lo1, lo2, 0)
		diffHi = hi1 - hi2 - borrow
	} else {
		var borrow uint64
		diffLo, borrow = bits.Sub64(lo2, lo1, 0)
		diffHi = hi2 - hi1 - borrow
	}

	tol := uint64(refW)
	if uint64(refH) > tol {
		tol = uint64(refH)
	}
	return diffHi == 0 && diffLo <= tol
}

// tryGenerateFromLargerCachedPreview attempts to satisfy an image thumbnail
// request by downscaling an already-cached preview that is at least as large on
// both axes (Rule 1: no upscaling), matches the original resource's upright
// aspect ratio (Rule 2: no cross-aspect pollution), and already has a compatible
// upright EXIF orientation. Pages through index-ordered metadata in chunks,
// skips oversized BLOBs in SQL before reading data, and tries up to
// maxLargerPreviewCandidates before falling back to the original.
// Returns (resizedBytes, sourcePreviewID, sourceOrientation, ok).
func (ctx *MahresourcesContext) tryGenerateFromLargerCachedPreview(
	resource models.Resource,
	orientation int,
	targetW, targetH uint,
	httpContext context.Context,
) ([]byte, uint, int, bool) {
	if resource.Width == 0 || resource.Height == 0 || targetW == 0 || targetH == 0 {
		return nil, 0, 0, false
	}

	type candidateMeta struct {
		ID          uint   `gorm:"column:id"`
		Width       uint   `gorm:"column:width"`
		Height      uint   `gorm:"column:height"`
		ContentType string `gorm:"column:content_type"`
		Orientation int    `gorm:"column:orientation"`
		DataLen     int64  `gorm:"column:data_len"`
	}

	lenExpr := ctx.blobLengthExpr()
	tried := 0
	scanned := 0
	var lastW, lastH, lastID uint
	hasCursor := false

	for scanned < maxLargerPreviewMetadata && tried < maxLargerPreviewCandidates {
		q := ctx.dbWithRequestContext(httpContext).
			Model(&models.Preview{}).
			Select("id, width, height, content_type, orientation, "+lenExpr+" AS data_len").
			Where("resource_id = ? AND width >= ? AND height >= ?",
				resource.ID, targetW, targetH)
		if hasCursor {
			q = q.Where(
				"width > ? OR (width = ? AND height > ?) OR (width = ? AND height = ? AND id > ?)",
				lastW, lastW, lastH, lastW, lastH, lastID,
			)
		}

		var candidates []candidateMeta
		if err := q.Order("width ASC, height ASC, id ASC").
			Limit(largerPreviewPageSize).
			Find(&candidates).Error; err != nil || len(candidates) == 0 {
			return nil, 0, 0, false
		}

		for _, c := range candidates {
			lastW, lastH, lastID = c.Width, c.Height, c.ID
			hasCursor = true
			scanned++

			if c.DataLen <= 0 || c.DataLen > int64(maxPreviewDecodeBytes) {
				continue
			}
			if !models.IsRasterImageContentType(c.ContentType) {
				continue
			}
			// Never downscale from an unchecked/sideways preview when the image
			// requires an EXIF turn. When file orientation is known (>1), require
			// an exact match; when upright (1), allow 1 or legacy 0; when the file
			// could not be read (0), accept only verified-upright (>0) previews.
			effectiveOrientation := orientation
			switch {
			case orientation > 1:
				if c.Orientation != orientation {
					continue
				}
			case orientation == 1:
				if c.Orientation != 0 && c.Orientation != 1 {
					continue
				}
			default: // orientation == 0 (file unavailable; an unchecked preview is better than none)
				effectiveOrientation = c.Orientation
			}
			refW, refH := resource.Width, resource.Height
			if orientationSwapsAxes(effectiveOrientation) {
				refW, refH = resource.Height, resource.Width
			}
			if !aspectRatioMatches(c.Width, c.Height, refW, refH) {
				continue
			}
			if tried >= maxLargerPreviewCandidates {
				return nil, 0, 0, false
			}
			tried++

			var row models.Preview
			if err := ctx.dbWithRequestContext(httpContext).
				Select("data").
				Where("id = ?", c.ID).
				First(&row).Error; err != nil || len(row.Data) == 0 {
				continue
			}

			// Verify byte/pixel bounds and actual decoded dimensions before full
			// pixel decode (no upscaling from a corrupted/mismatched preview row
			// and no unbounded decode of an oversized imported preview).
			aw, ah, decErr := validatePreviewImageBounds(row.Data)
			if decErr != nil || aw < targetW || ah < targetH || !aspectRatioMatches(aw, ah, refW, refH) {
				continue
			}

			resized, err := ctx.generateImageThumbnail(row.Data, targetW, targetH)
			if err != nil || len(resized) == 0 {
				continue
			}
			return resized, c.ID, effectiveOrientation, true
		}

		if len(candidates) < largerPreviewPageSize {
			break
		}
	}

	return nil, 0, 0, false
}

// LoadOrCreateThumbnailForResource generates or retrieves a thumbnail for a given resource.
// It respects the provided context for cancellation and timeout.
func (ctx *MahresourcesContext) LoadOrCreateThumbnailForResource(
	resourceId, width, height uint,
	httpContext context.Context,
) (*models.Preview, error) {
	return ctx.loadOrCreateThumbnail(resourceId, nil, width, height, httpContext)
}

// LoadOrCreateThumbnailForLoadedResource is LoadOrCreateThumbnailForResource
// for callers that have already fetched and authorized the resource row (such
// as GetResourceThumbnailHandler), avoiding a duplicate SELECT on cache hits
// for unscoped callers. Group-scoped principals always re-verify current
// resource visibility through the scoped handle.
func (ctx *MahresourcesContext) LoadOrCreateThumbnailForLoadedResource(
	resource *models.Resource,
	width, height uint,
	httpContext context.Context,
) (*models.Preview, error) {
	if resource == nil {
		return nil, errors.New("resource is required")
	}
	return ctx.loadOrCreateThumbnail(resource.ID, resource, width, height, httpContext)
}

func (ctx *MahresourcesContext) loadOrCreateThumbnail(
	resourceId uint,
	preloaded *models.Resource,
	width, height uint,
	httpContext context.Context,
) (*models.Preview, error) {
	// Ensure width and height do not exceed maximum allowed values
	width = uint(math.Min(constants.MaxThumbWidth, float64(width)))
	height = uint(math.Min(constants.MaxThumbHeight, float64(height)))

	isScoped := ctx.isScopedPrincipal() || ctx.groupScopeFilter() != nil

	// Lock-free cache-hit fast path: avoid acquiring ThumbnailGenerationLock,
	// re-reading the Resource row (for unscoped callers), or reading the
	// canonical (0,0) BLOB when the requested preview is already cached.
	// Scoped callers never trust a stale preloaded resource and always verify
	// current visibility through the scoped DB handle.
	var fastResource models.Resource
	if preloaded != nil && !isScoped {
		fastResource = *preloaded
	} else {
		var err error
		fastResource, err = ctx.getResourceForThumbnail(resourceId, httpContext)
		if err != nil {
			return nil, fmt.Errorf("error retrieving resource: %w", err)
		}
	}

	isImage := strings.HasPrefix(fastResource.ContentType, "image/") && fastResource.ContentType != "image/svg+xml"
	isSVG := fastResource.ContentType == "image/svg+xml"

	fastNull, err := ctx.lookupCanonicalNullPreview(resourceId, false, httpContext)
	if err != nil {
		return nil, fmt.Errorf("error checking for custom thumbnail: %w", err)
	}
	if !fastNull.poisoned && !fastNull.needsLock {
		if isImage && !fastNull.exists {
			existing, lookupErr := ctx.findImagePreviewFast(fastResource, width, height, httpContext)
			if lookupErr != nil {
				return nil, fmt.Errorf("error retrieving existing thumbnail: %w", lookupErr)
			}
			if existing != nil {
				if err := ctx.verifyScopedResourceVisible(resourceId, httpContext); err != nil {
					return nil, err
				}
				return existing, nil
			}
		} else {
			fastTargetW, fastTargetH := resolveThumbnailTargetDims(fastResource, width, height, fastNull, isImage, isSVG)
			if fastTargetW > 0 && fastTargetH > 0 {
				existing, lookupErr := ctx.getExistingThumbnail(resourceId, fastTargetW, fastTargetH, httpContext)
				if lookupErr == nil {
					if err := ctx.verifyScopedResourceVisible(resourceId, httpContext); err != nil {
						return nil, err
					}
					return &existing, nil
				}
				if !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
					return nil, fmt.Errorf("error retrieving existing thumbnail: %w", lookupErr)
				}
			}
		}
	}

	// Cache miss (or poisoned / cold canonical / unchecked orientation row):
	// serialize per-resource generation.
	if err := ctx.locks.ThumbnailGenerationLock.AcquireContext(httpContext, resourceId); err != nil {
		return nil, fmt.Errorf("failed to acquire thumbnail generation lock: %w", err)
	}
	defer ctx.locks.ThumbnailGenerationLock.Release(resourceId)

	// Re-read the resource under the lock so concurrent edits (rotate/crop/
	// version change) and subtree moves are always observed before generating.
	resource, err := ctx.getResourceForThumbnail(resourceId, httpContext)
	if err != nil {
		return nil, fmt.Errorf("error retrieving resource: %w", err)
	}

	isImage = strings.HasPrefix(resource.ContentType, "image/") && resource.ContentType != "image/svg+xml"
	isSVG = resource.ContentType == "image/svg+xml"
	isAudio := isAudioContentType(resource.ContentType)

	// Double-check canonical (0,0) row under the lock. A (0,0) row only means
	// "canonical source" if its bytes really are an image within safe bounds;
	// repair poisoned/oversized 0x0 rows under the scoped resource lock.
	nullInfo, err := ctx.lookupCanonicalNullPreview(resourceId, true, httpContext)
	if err != nil {
		return nil, fmt.Errorf("error checking for custom thumbnail: %w", err)
	}
	if nullInfo.poisoned {
		if gone := ctx.discardPoisonedPreview(resourceId, nullInfo.id, httpContext); gone {
			return nil, fmt.Errorf("error retrieving resource: %w", gorm.ErrRecordNotFound)
		}
		nullInfo = canonicalNullLookup{}
	}
	hasCustomNull := nullInfo.exists

	snap := thumbnailSnapshot{
		resourceID:       resource.ID,
		hash:             resource.Hash,
		currentVersionID: cloneUintPtr(resource.CurrentVersionID),
		nullPreviewID:    nullInfo.id,
	}

	targetW, targetH := resolveThumbnailTargetDims(resource, width, height, nullInfo, isImage, isSVG)

	// Double-check cache under the lock in case another goroutine generated
	// this exact size while we were waiting. For image files without a custom
	// thumbnail, findImagePreview checks both stored and EXIF-turned shapes
	// and validates/repairs legacy Orientation==0 rows.
	orientation := 0
	if isImage && !hasCustomNull {
		var existing *models.Preview
		existing, orientation, err = ctx.findImagePreview(resource, width, height, httpContext)
		if err != nil {
			return nil, fmt.Errorf("error retrieving existing thumbnail: %w", err)
		}
		if existing != nil {
			if err := ctx.verifyScopedResourceVisible(resourceId, httpContext); err != nil {
				return nil, err
			}
			return existing, nil
		}
		if orientationSwapsAxes(orientation) {
			targetW, targetH = computeActualTargetDims(models.Resource{Width: resource.Height, Height: resource.Width}, width, height)
		}
	} else if targetW > 0 && targetH > 0 {
		existingThumbnail, err := ctx.getExistingThumbnail(resourceId, targetW, targetH, httpContext)
		if err == nil {
			if err := ctx.verifyScopedResourceVisible(resourceId, httpContext); err != nil {
				return nil, err
			}
			return &existingThumbnail, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("error retrieving existing thumbnail: %w", err)
		}
	}

	var fileBytes []byte

	// Custom/canonical thumbnail short-circuit: resize from the canonical null
	// thumbnail. No filesystem access or external converters needed.
	if hasCustomNull {
		nullData := nullInfo.data
		if len(nullData) == 0 {
			var row models.Preview
			loadErr := ctx.dbWithRequestContext(httpContext).
				Select("data").
				Where("id = ?", nullInfo.id).
				First(&row).Error
			if errors.Is(loadErr, gorm.ErrRecordNotFound) {
				// Canonical row was replaced or cleared concurrently; re-resolve once.
				ctx.nullPreviewDims.invalidateResource(resourceId)
				refreshed, refErr := ctx.lookupCanonicalNullPreview(resourceId, true, httpContext)
				if refErr != nil {
					return nil, fmt.Errorf("error re-checking for custom thumbnail: %w", refErr)
				}
				if refreshed.poisoned {
					if gone := ctx.discardPoisonedPreview(resourceId, refreshed.id, httpContext); gone {
						return nil, fmt.Errorf("error retrieving resource: %w", gorm.ErrRecordNotFound)
					}
					refreshed = canonicalNullLookup{}
				}
				nullInfo = refreshed
				hasCustomNull = refreshed.exists
				snap.nullPreviewID = refreshed.id
				targetW, targetH = resolveThumbnailTargetDims(resource, width, height, nullInfo, isImage, isSVG)
				if hasCustomNull {
					if targetW > 0 && targetH > 0 {
						existingThumbnail, exErr := ctx.getExistingThumbnail(resourceId, targetW, targetH, httpContext)
						if exErr == nil {
							if err := ctx.verifyScopedResourceVisible(resourceId, httpContext); err != nil {
								return nil, err
							}
							return &existingThumbnail, nil
						}
						if !errors.Is(exErr, gorm.ErrRecordNotFound) {
							return nil, fmt.Errorf("error retrieving existing thumbnail: %w", exErr)
						}
					}
					nullData = refreshed.data
					if len(nullData) == 0 {
						if err := ctx.dbWithRequestContext(httpContext).
							Select("data").
							Where("id = ?", refreshed.id).
							First(&row).Error; err != nil {
							return nil, fmt.Errorf("error loading custom thumbnail data: %w", err)
						}
						nullData = row.Data
					}
				}
			} else if loadErr != nil {
				return nil, fmt.Errorf("error loading custom thumbnail data: %w", loadErr)
			} else {
				nullData = row.Data
			}
		}
		if hasCustomNull {
			fileBytes, err = ctx.generateImageThumbnail(nullData, targetW, targetH)
			if err != nil {
				if httpContext.Err() != nil {
					return nil, httpContext.Err()
				}
				if errors.Is(err, errCorruptPreviewImage) {
					// Canonical row passed header DecodeConfig (or was cached)
					// but failed full pixel decode (e.g. truncated JPEG): repair
					// it once and fall through to regenerate from the original.
					ctx.nullPreviewDims.invalidateResource(resourceId)
					if gone := ctx.discardPoisonedPreview(resourceId, nullInfo.id, httpContext); gone {
						return nil, fmt.Errorf("error retrieving resource: %w", gorm.ErrRecordNotFound)
					}
					nullInfo = canonicalNullLookup{}
					hasCustomNull = false
					snap.nullPreviewID = 0
					targetW, targetH = resolveThumbnailTargetDims(resource, width, height, nullInfo, isImage, isSVG)
					if isImage {
						var existing *models.Preview
						existing, orientation, err = ctx.findImagePreview(resource, width, height, httpContext)
						if err != nil {
							return nil, fmt.Errorf("error retrieving existing thumbnail: %w", err)
						}
						if existing != nil {
							if err := ctx.verifyScopedResourceVisible(resourceId, httpContext); err != nil {
								return nil, err
							}
							return existing, nil
						}
						if orientationSwapsAxes(orientation) {
							targetW, targetH = computeActualTargetDims(models.Resource{Width: resource.Height, Height: resource.Width}, width, height)
						}
					}
					fileBytes = nil
				} else {
					return nil, fmt.Errorf("error resizing custom thumbnail: %w", err)
				}
			}
			if hasCustomNull {
				saveW, saveH := targetW, targetH
				if aw, ah, decErr := decodeImageDimensions(fileBytes); decErr == nil {
					saveW, saveH = aw, ah
				}
				if saveW == 0 || saveH == 0 {
					// Never cache a degenerate variant; fall back to the placeholder.
					return nil, nil
				}
				preview := &models.Preview{
					Data:        fileBytes,
					Width:       saveW,
					Height:      saveH,
					ContentType: "image/jpeg",
					ResourceId:  &resource.ID,
				}
				_, gone, pubErr := ctx.publishPreviewIfCurrent(snap, preview, httpContext)
				if pubErr != nil {
					return nil, fmt.Errorf("error saving custom thumbnail variant: %w", pubErr)
				}
				if gone {
					return nil, fmt.Errorf("error retrieving resource: %w", gorm.ErrRecordNotFound)
				}
				return preview, nil
			}
		}
	}

	// Fast path for images: reuse a larger cached preview whose aspect ratio
	// matches the original image (Rules 1 & 2: no upscaling, no cross-aspect
	// reuse), avoiding re-reading and re-decoding the full original from disk.
	// Bind publication to the chosen sourcePreviewID so a concurrent thumbnail
	// clear cannot be resurrected; if the source vanished, fall back to the
	// original file for a fresh persisted preview.
	if isImage {
		if reused, sourcePreviewID, sourceOrientation, ok := ctx.tryGenerateFromLargerCachedPreview(resource, orientation, targetW, targetH, httpContext); ok {
			saveW, saveH := targetW, targetH
			if aw, ah, decErr := decodeImageDimensions(reused); decErr == nil {
				saveW, saveH = aw, ah
			}
			if saveW > 0 && saveH > 0 {
				reusedSnap := snap
				reusedSnap.sourcePreviewID = sourcePreviewID
				reusedPreview := &models.Preview{
					Data:        reused,
					Width:       saveW,
					Height:      saveH,
					ContentType: "image/jpeg",
					ResourceId:  &resource.ID,
					Orientation: sourceOrientation,
				}
				persisted, gone, pubErr := ctx.publishPreviewIfCurrent(reusedSnap, reusedPreview, httpContext)
				if pubErr != nil {
					return nil, fmt.Errorf("error saving new thumbnail to database: %w", pubErr)
				}
				if gone {
					return nil, fmt.Errorf("error retrieving resource: %w", gorm.ErrRecordNotFound)
				}
				if persisted {
					return reusedPreview, nil
				}
			}
		}
	}

	var discoveredSrcW, discoveredSrcH uint
	var usedMagick bool

	if fileBytes == nil {
		// Get the filesystem interface for the resource's storage location
		fs, storageError := ctx.GetFsForStorageLocation(resource.StorageLocation)
		if storageError != nil {
			return nil, fmt.Errorf("error getting filesystem: %w", storageError)
		}

		switch {
		case isSVG:
			// Always render SVG from the original file — never resize from a
			// cached thumbnail, satisfying Rules 1 & 2.
			fileBytes, discoveredSrcW, discoveredSrcH, err = ctx.generateSVGThumbnailFromFileWithMeta(fs, resource.GetCleanLocation(), targetW, targetH, httpContext)
			if err != nil {
				return nil, fmt.Errorf("error generating SVG thumbnail from file: %w", err)
			}

		case isImage:
			probeUnknown := resource.Width == 0 || resource.Height == 0
			var genOrientation int
			fileBytes, discoveredSrcW, discoveredSrcH, genOrientation, usedMagick, err = ctx.generateImageThumbnailFromFileWithMeta(
				fs, resource.GetCleanLocation(), resource.ContentType,
				targetW, targetH, width, height, probeUnknown, httpContext,
			)
			if err != nil {
				return nil, fmt.Errorf("error generating image thumbnail from file: %w", err)
			}
			if genOrientation > 0 {
				orientation = genOrientation
			}

		case strings.HasPrefix(resource.ContentType, "video/"):
			// Videos keep the (0,0) canonical-source optimization: ffmpeg output
			// is correctly proportioned by construction, and re-running ffmpeg
			// per request is expensive.
			nullThumbnail, _, nerr := ctx.getOrCreateNullThumbnail(resource, &snap, fs, httpContext)
			if nerr != nil {
				return nil, fmt.Errorf("error handling null thumbnail: %w", nerr)
			}
			if nullThumbnail.ID != 0 {
				fileBytes, err = ctx.generateImageThumbnail(nullThumbnail.Data, targetW, targetH)
				if err != nil {
					return nil, fmt.Errorf("error generating image thumbnail from null thumbnail: %w", err)
				}
			} else {
				// A video that failed to give a frame is remembered like a coverless
				// audio file (in memory only), so a list of audio-only files labelled
				// video/* does not run ffmpeg again on every view.
				if ctx.audioCoverMisses.has(resource.ID, resource.Hash) {
					return nil, nil
				}
				fileBytes, err = ctx.generateVideoThumbnail(resource, &snap, fs, targetW, targetH, httpContext)
				if err != nil {
					switch {
					case httpContext.Err() != nil:
						// The client went away: say nothing about the file.
					case errors.Is(err, errNoVideoStream):
						ctx.audioCoverMisses.add(resource.ID, resource.Hash, coverMissNone)
						return nil, nil
					case errors.Is(err, errTransientVideoThumbnail):
						// A timeout or a busy generation lock says nothing about the file: it is not
						// remembered, so the next request tries again instead of pinning the placeholder
						// for ten minutes. This request still answers "unavailable" through the error.
					default:
						// ffmpeg ran and rejected the file: remembered like a coverless audio file, so a
						// list of broken videos does not run ffmpeg again on every view.
						ctx.audioCoverMisses.add(resource.ID, resource.Hash, coverMissUnavailable)
					}
					return nil, fmt.Errorf("error generating video thumbnail: %w", err)
				}
			}

		case isAudio:
			// Audio: the embedded cover art, extracted once into the canonical (0,0)
			// row like a video's frame. A file with no cover answers nil, nil from the
			// in-memory miss cache and never writes a row.
			fileBytes, err = ctx.generateAudioCoverThumbnail(resource, &snap, fs, targetW, targetH, httpContext)
			if err != nil {
				return nil, fmt.Errorf("error generating audio cover thumbnail: %w", err)
			}
			if fileBytes == nil {
				return nil, nil
			}

		case isOfficeDocument(resource.ContentType):
			// Office documents: same canonical-source pattern as video.
			nullThumbnail, _, nerr := ctx.getOrCreateNullThumbnail(resource, &snap, fs, httpContext)
			if nerr != nil {
				return nil, fmt.Errorf("error handling null thumbnail: %w", nerr)
			}
			if nullThumbnail.ID != 0 {
				fileBytes, err = ctx.generateImageThumbnail(nullThumbnail.Data, targetW, targetH)
				if err != nil {
					return nil, fmt.Errorf("error generating image thumbnail from null thumbnail: %w", err)
				}
			} else {
				fileBytes, err = ctx.generateOfficeDocumentThumbnail(resource, &snap, fs, targetW, targetH, httpContext)
				if err != nil {
					return nil, fmt.Errorf("error generating office document thumbnail: %w", err)
				}
				if fileBytes == nil {
					// LibreOffice not available, skip thumbnail generation
					return nil, nil
				}
			}

		default:
			// Unsupported content type; no thumbnail to generate
			return nil, nil
		}
	}

	// Determine the dimensions to persist. Image/SVG thumbnails record the
	// actual decoded pixel dimensions of the JPEG output so that future
	// lookups by computed target dims hit the cache (and so legacy polluted
	// rows with zero width remain unreachable). Video/office paths preserve
	// the legacy behavior of saving the requested dims.
	saveW, saveH := targetW, targetH
	if isImage || isSVG {
		if aw, ah, decErr := decodeImageDimensions(fileBytes); decErr == nil {
			saveW, saveH = aw, ah
		} else {
			log.Printf("warning: could not decode generated thumbnail dims for resource %d: %v", resource.ID, decErr)
		}
	} else {
		saveW, saveH = width, height
		// A dimensionless request leaves both at zero, which would write a row
		// indistinguishable from the canonical-source sentinel. Record what we
		// actually produced instead.
		if saveW == 0 || saveH == 0 {
			if aw, ah, decErr := decodeImageDimensions(fileBytes); decErr == nil {
				saveW, saveH = aw, ah
			}
		}
	}

	// Invariant: a Preview row never carries a zero dimension unless it is a
	// deliberate canonical-source row written by getOrCreateNullThumbnail.
	// Persisting a derived 0-width or 0-height preview is what poisoned the
	// cache, because such a row is indistinguishable from that sentinel.
	// Returning nil here makes the handler redirect to the placeholder, the
	// same answer .txt and .csv resources already get.
	if saveW == 0 || saveH == 0 {
		return nil, nil
	}

	preview := &models.Preview{
		Data:        fileBytes,
		Width:       saveW,
		Height:      saveH,
		ContentType: "image/jpeg",
		ResourceId:  &resource.ID,
		Orientation: orientation,
	}

	persisted, gone, pubErr := ctx.publishPreviewIfCurrent(snap, preview, httpContext)
	if pubErr != nil {
		return nil, fmt.Errorf("error saving new thumbnail to database: %w", pubErr)
	}
	if gone {
		return nil, fmt.Errorf("error retrieving resource: %w", gorm.ErrRecordNotFound)
	}

	// Backfill unknown or pre-rotation source dimensions once the preview
	// published cleanly, so subsequent requests hit the exact-dimension cache.
	// Never infer orientation or mutate stored dimensions from a forced-aspect
	// (width > 0 && height > 0) thumbnail request; prefer verified upright dims
	// from `identify -ping`.
	if persisted {
		if (isImage || isSVG) && (resource.Width == 0 || resource.Height == 0) && discoveredSrcW > 0 && discoveredSrcH > 0 {
			ctx.writeResourceDimensionsIfUnset(snap, discoveredSrcW, discoveredSrcH, httpContext)
		} else if isImage && usedMagick && !(width > 0 && height > 0) && resource.Width > 0 && resource.Height > 0 &&
			!aspectRatioMatches(saveW, saveH, resource.Width, resource.Height) &&
			aspectRatioMatches(saveW, saveH, resource.Height, resource.Width) {
			if fs, fsErr := ctx.GetFsForStorageLocation(resource.StorageLocation); fsErr == nil {
				if pw, ph, ok := ctx.probeImageMagickDimensions(httpContext, fs, resource.GetCleanLocation(), resource.ContentType); ok {
					if pw == resource.Height && ph == resource.Width {
						ctx.writeResourceDimensionsIfMatching(snap, resource.Width, resource.Height, pw, ph, httpContext)
					}
				} else {
					ctx.writeResourceDimensionsIfMatching(snap, resource.Width, resource.Height, resource.Height, resource.Width, httpContext)
				}
			}
		}
	}

	return preview, nil
}

// ThumbnailUnavailable reports whether the empty answer for this file (a nil
// preview) is a transient failure (ffmpeg missing, timed out or failed), as
// opposed to a file that has no picture. It reads the in-memory miss cache that
// LoadOrCreateThumbnailForResource fills, so it is only meaningful right after
// that call returned nil, nil; a file with no remembered miss is "no picture".
func (ctx *MahresourcesContext) ThumbnailUnavailable(resourceId uint, hash string) bool {
	kind, ok := ctx.audioCoverMisses.lookup(resourceId, hash)
	return ok && kind == coverMissUnavailable
}

// discardPoisonedPreview removes a specific degenerate/oversized canonical row
// scoped by its observed ID inside a transaction that first verifies (and on
// Postgres locks FOR UPDATE) that the parent resource exists and is visible to
// the current principal. Returns gone=true if the parent resource was deleted
// or moved outside the caller's subtree.
func (ctx *MahresourcesContext) discardPoisonedPreview(resourceId, poisonedPreviewID uint, httpContext context.Context) (gone bool) {
	if poisonedPreviewID == 0 || resourceId == 0 {
		return false
	}
	var deleted bool
	err := ctx.dbWithRequestContext(httpContext).Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "sqlite" {
			if err := tx.Exec("UPDATE resources SET id = id WHERE id = ?", resourceId).Error; err != nil {
				return err
			}
		}
		q := tx.Select("id")
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		var res models.Resource
		if err := q.Where("id = ?", resourceId).First(&res).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				gone = true
				return nil
			}
			return err
		}
		if err := tx.
			Where("id = ? AND resource_id = ? AND (width = 0 OR height = 0)", poisonedPreviewID, resourceId).
			Delete(&models.Preview{}).Error; err != nil {
			return err
		}
		deleted = true
		return nil
	})
	if err != nil {
		log.Printf("warning: could not clear degenerate preview row %d for resource %d: %v", poisonedPreviewID, resourceId, err)
		return false
	}
	if deleted {
		ctx.nullPreviewDims.invalidateResource(resourceId)
	}
	return gone
}

////////////////////////////////////////////////////////////////////////////////
// Helper Functions
////////////////////////////////////////////////////////////////////////////////

// getExistingThumbnail retrieves an existing thumbnail with the specified dimensions.
func (ctx *MahresourcesContext) getExistingThumbnail(
	resourceId, width, height uint,
	httpContext context.Context,
) (models.Preview, error) {
	var thumbnail models.Preview
	// Use raw SQL conditions: GORM's struct-based Where silently drops zero-valued
	// fields, which would cause width=0 or height=0 to match arbitrary rows.
	err := ctx.dbWithRequestContext(httpContext).
		Where("resource_id = ? AND width = ? AND height = ?", resourceId, width, height).
		Omit(clause.Associations).
		First(&thumbnail).Error
	return thumbnail, err
}

// findImagePreviewFast is the read-only lock-free cache check for image
// resources without a custom thumbnail. It only returns a row whose Orientation
// is already recorded (!= 0) and matches its stored/turned shape. Legacy
// Orientation==0 rows fall through to findImagePreview under
// ThumbnailGenerationLock so they are checked and marked/deleted once.
func (ctx *MahresourcesContext) findImagePreviewFast(
	resource models.Resource,
	width, height uint,
	httpContext context.Context,
) (*models.Preview, error) {
	storedW, storedH := computeActualTargetDims(resource, width, height)
	if storedW == 0 || storedH == 0 {
		return nil, nil
	}
	turnedW, turnedH := computeActualTargetDims(models.Resource{Width: resource.Height, Height: resource.Width}, width, height)
	oneShape := storedW == turnedW && storedH == turnedH

	var rows []models.Preview
	q := ctx.dbWithRequestContext(httpContext).Omit(clause.Associations)
	if oneShape {
		q = q.Where("resource_id = ? AND width = ? AND height = ?", resource.ID, storedW, storedH)
	} else {
		q = q.Where("(resource_id = ? AND width = ? AND height = ?) OR (resource_id = ? AND width = ? AND height = ?)",
			resource.ID, storedW, storedH, resource.ID, turnedW, turnedH)
	}
	if err := q.Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	for i, row := range rows {
		if row.Orientation == 0 {
			continue
		}
		isTurned := row.Width == turnedW && row.Height == turnedH
		if oneShape || isTurned == orientationSwapsAxes(row.Orientation) {
			return &rows[i], nil
		}
	}
	return nil, nil
}

// findImagePreview returns the cached preview of an image resource without a
// custom thumbnail, or nil and the orientation of its file (0 when the file
// cannot be read) for the caller to make one.
//
// The upright shape is not known before the file is read, so the lookup asks for
// the stored shape and the turned one, and the orientation a row was made with
// says whether its shape is the right one. That keeps a hit to one indexed query.
//
// A row that records no orientation was written before previews were turned, or
// was imported. It is checked against the file once: kept and marked when the
// file needs no turn, deleted when it does.
func (ctx *MahresourcesContext) findImagePreview(
	resource models.Resource,
	width, height uint,
	httpContext context.Context,
) (*models.Preview, int, error) {
	storedW, storedH := computeActualTargetDims(resource, width, height)
	turnedW, turnedH := computeActualTargetDims(models.Resource{Width: resource.Height, Height: resource.Width}, width, height)
	oneShape := storedW == turnedW && storedH == turnedH

	var unchecked []models.Preview
	// Require both derived dimensions > 0 so legacy zero-axis rows can never
	// match an ordinary exact-size lookup (R2-10).
	if storedW > 0 && storedH > 0 {
		var rows []models.Preview
		q := ctx.dbWithRequestContext(httpContext).Omit(clause.Associations)
		if oneShape {
			q = q.Where("resource_id = ? AND width = ? AND height = ?", resource.ID, storedW, storedH)
		} else {
			q = q.Where("(resource_id = ? AND width = ? AND height = ?) OR (resource_id = ? AND width = ? AND height = ?)",
				resource.ID, storedW, storedH, resource.ID, turnedW, turnedH)
		}
		if err := q.Order("id").Find(&rows).Error; err != nil {
			return nil, 0, err
		}

		for i, row := range rows {
			if row.Orientation == 0 {
				unchecked = append(unchecked, row)
				continue
			}
			isTurned := row.Width == turnedW && row.Height == turnedH
			if oneShape || isTurned == orientationSwapsAxes(row.Orientation) {
				return &rows[i], row.Orientation, nil
			}
		}
	}

	orientation, err := ctx.resourceFileOrientation(resource)
	if err != nil {
		// The file is gone or its storage is not attached. An unchecked preview is
		// better than none.
		if len(unchecked) > 0 {
			return &unchecked[0], 0, nil
		}
		return nil, 0, nil
	}

	for i, row := range unchecked {
		if orientation > 1 {
			if visErr := ctx.verifyScopedResourceVisible(resource.ID, httpContext); visErr != nil {
				return nil, 0, visErr
			}
			if err := ctx.dbWithRequestContext(httpContext).
				Where("id = ? AND resource_id = ?", row.ID, resource.ID).
				Delete(&models.Preview{}).Error; err != nil {
				log.Printf("warning: could not delete preview %d, made without its orientation: %v", row.ID, err)
			}
			continue
		}
		if row.Width == storedW && row.Height == storedH {
			if visErr := ctx.verifyScopedResourceVisible(resource.ID, httpContext); visErr != nil {
				return nil, 0, visErr
			}
			if err := ctx.dbWithRequestContext(httpContext).Model(&models.Preview{}).
				Where("id = ? AND resource_id = ?", row.ID, resource.ID).
				UpdateColumn("orientation", orientation).Error; err != nil {
				log.Printf("warning: could not mark preview %d as upright: %v", row.ID, err)
			}
			unchecked[i].Orientation = orientation
			return &unchecked[i], orientation, nil
		}
	}
	return nil, orientation, nil
}

// resourceFileOrientation reads the EXIF orientation from the resource's file.
func (ctx *MahresourcesContext) resourceFileOrientation(resource models.Resource) (int, error) {
	fs, err := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return 0, err
	}
	file, err := fs.Open(resource.GetCleanLocation())
	if err != nil {
		return 0, err
	}
	defer file.Close()
	return readExifOrientation(file)
}

// getResourceForThumbnail retrieves the resource from the database for thumbnail generation.
func (ctx *MahresourcesContext) getResourceForThumbnail(
	resourceId uint,
	httpContext context.Context,
) (models.Resource, error) {
	var resource models.Resource
	err := ctx.dbWithRequestContext(httpContext).
		Omit(clause.Associations).
		First(&resource, resourceId).Error
	return resource, err
}

// getOrCreateNullThumbnail attempts to retrieve a null thumbnail or create one if it doesn't exist.
func (ctx *MahresourcesContext) getOrCreateNullThumbnail(
	resource models.Resource,
	snap *thumbnailSnapshot,
	fs afero.Fs,
	httpContext context.Context,
) (models.Preview, []byte, error) {
	var nullThumbnail models.Preview
	var fileBytes []byte

	// Use raw SQL: GORM's struct Where would drop the Width=0 and Height=0
	// conditions and return any preview row for the resource.
	err := ctx.dbWithRequestContext(httpContext).
		Where("resource_id = ? AND width = 0 AND height = 0", resource.ID).
		Omit(clause.Associations).
		First(&nullThumbnail).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Null thumbnail doesn't exist; attempt to create it from a sidecar thumbnail file
		name := resource.GetCleanLocation() + constants.ThumbFileSuffix
		file, fopenErr := fs.Open(name)
		if fopenErr != nil {
			return nullThumbnail, fileBytes, nil // Return empty fileBytes; no null thumbnail
		}
		defer file.Close()

		// Read the file bytes within decode bounds
		fileBytes, readErr := io.ReadAll(io.LimitReader(file, int64(maxPreviewDecodeBytes)+1))
		if readErr != nil {
			return nullThumbnail, fileBytes, fmt.Errorf("failed to read null thumbnail file: %w", readErr)
		}
		aw, ah, boundErr := validatePreviewImageBounds(fileBytes)
		if boundErr != nil {
			return models.Preview{}, nil, nil
		}

		// Initialize nullThumbnail correctly
		nullThumbnail = models.Preview{
			Data:        fileBytes,
			Width:       0,
			Height:      0,
			ContentType: "image/jpeg",
			ResourceId:  &resource.ID,
		}

		// Save the null thumbnail to the database only if the resource is still current
		if _, saveErr := ctx.publishCanonicalPreviewIfCurrent(snap, &nullThumbnail, aw, ah, httpContext); saveErr != nil {
			return nullThumbnail, fileBytes, fmt.Errorf("failed to save null thumbnail to database: %w", saveErr)
		}
	} else if err != nil {
		// An unexpected error occurred while retrieving the null thumbnail
		return nullThumbnail, fileBytes, fmt.Errorf("error retrieving null thumbnail: %w", err)
	} else if nullThumbnail.ID != 0 {
		// Verify existing null thumbnail is within safe decode bounds
		if _, _, boundErr := validatePreviewImageBounds(nullThumbnail.Data); boundErr != nil {
			return models.Preview{}, nil, nil
		}
		snap.nullPreviewID = nullThumbnail.ID
	}

	return nullThumbnail, fileBytes, nil
}

// getJPEGQuality returns an appropriate JPEG quality based on thumbnail dimensions.
// Smaller thumbnails can use lower quality without noticeable artifacts.
func getJPEGQuality(width, height uint) int {
	maxDim := width
	if height > width {
		maxDim = height
	}

	switch {
	case maxDim <= 100:
		return 70
	case maxDim <= 200:
		return 75
	case maxDim <= 400:
		return 80
	default:
		return 85
	}
}

// decodeImageDimensions reads only the header of a JPEG/PNG to get pixel dims.
// Cheaper than image.Decode; used on our own re-encoded JPEG output to record
// the actual stored size in Preview rows.
func decodeImageDimensions(data []byte) (uint, uint, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, err
	}
	return uint(cfg.Width), uint(cfg.Height), nil
}

// computeActualTargetDims derives the pixel dimensions a thumbnail should
// actually have, bounded by clampDerivedThumbnailDims so extreme aspect ratios
// never exceed JPEG limits or allocate giant rasters.
//
// Returns zero-bearing requested values unchanged when the resource has
// unknown dims, so callers pass those zeros to the resize/raster layer which
// derives and clamps the missing axis from the source image.
func computeActualTargetDims(resource models.Resource, reqW, reqH uint) (uint, uint) {
	return computeDerivedTargetDims(float64(resource.Width), float64(resource.Height), reqW, reqH)
}

// encodeResizedThumbnail resizes an already-decoded image and encodes it as
// JPEG using adaptive quality.
func encodeResizedThumbnail(img image.Image, width, height uint) ([]byte, error) {
	b := img.Bounds()
	if b.Dx() > 0 && b.Dy() > 0 {
		if width == 0 || height == 0 {
			if tw, th := computeDerivedTargetDims(float64(b.Dx()), float64(b.Dy()), width, height); tw > 0 && th > 0 {
				width, height = tw, th
			}
		} else {
			if tw, th := clampDerivedThumbnailDims(float64(width), float64(height)); tw > 0 && th > 0 {
				width, height = tw, th
			}
		}
	}
	newImage := resizeForThumbnail(img, width, height)
	quality := getJPEGQuality(width, height)
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, newImage, imaging.JPEG, imaging.JPEGQuality(quality)); err != nil {
		return nil, fmt.Errorf("failed to encode resized image: %w", err)
	}
	return buf.Bytes(), nil
}

// generateImageThumbnail resizes the provided image data to the desired dimensions.
func (ctx *MahresourcesContext) generateImageThumbnail(
	imageData []byte,
	width, height uint,
) ([]byte, error) {
	if _, _, err := validatePreviewImageBounds(imageData); err != nil {
		return nil, fmt.Errorf("%w: preview image failed safety bounds: %v", errCorruptPreviewImage, err)
	}
	originalImage, _, err := image.Decode(bytes.NewReader(imageData))
	if err != nil {
		return nil, fmt.Errorf("%w: failed to decode image data: %v", errCorruptPreviewImage, err)
	}

	return encodeResizedThumbnail(originalImage, width, height)
}

// decodeImageWithFallback attempts to decode an image using Go's standard decoders,
// falling back to ImageMagick for unsupported formats like HEIC/AVIF.
func (ctx *MahresourcesContext) decodeImageWithFallback(
	httpContext context.Context,
	file io.ReadSeeker,
	contentType string,
) (image.Image, error) {
	// First, try standard Go decoders (PNG, JPEG, GIF, WebP, BMP, TIFF)
	img, _, err := image.Decode(file)
	if err == nil {
		return img, nil
	}

	// Reset file position for fallback attempt
	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		return nil, fmt.Errorf("failed to seek file: %w", seekErr)
	}

	// Try ImageMagick as fallback for HEIC, AVIF, and other formats
	img, fallbackErr := ctx.decodeWithImageMagick(httpContext, file, contentType)
	if fallbackErr == nil {
		return img, nil
	}

	// Return original error if all decoders fail
	return nil, fmt.Errorf("failed to decode image (tried standard decoders and ImageMagick: %v): %w", truncateStderr(fallbackErr.Error(), 200), err)
}

// truncateStderr limits stderr output to a reasonable length for error messages.
func truncateStderr(stderr string, maxLen int) string {
	if len(stderr) <= maxLen {
		return stderr
	}
	return stderr[:maxLen] + "... (truncated)"
}

// errTransientVideoThumbnail marks a thumbnail failure that is about the server's moment (the run
// timed out, the generation lock stayed busy) and not about the file.
var errTransientVideoThumbnail = errors.New("transient video thumbnail failure")

func errVideoThumbnailTransient(msg string) error {
	return fmt.Errorf("%s: %w", msg, errTransientVideoThumbnail)
}

// The protocols ffmpeg may open for an input that is a stored file. Without a whitelist a file
// that probes as a playlist (HLS, concat) can name http, tcp or other targets and make the
// server fetch them, with none of the egress policy applied; see hls/mux.go, which does the same.
// A stdin input needs pipe as well. Whitelisting is per input and must precede its -i.
const (
	ffmpegLocalInputProtocols = "file,crypto"
	ffmpegPipeInputProtocols  = "file,pipe,crypto"
)

// errNoVideoStream marks an ffmpeg failure that means the file has no video
// stream to take a frame from (an Opus-only WebM labelled video/webm). It is not a
// generation failure: the file has no picture.
var errNoVideoStream = errors.New("the file has no video stream")

// noVideoStreamError is the ffmpeg error with the message it always had, plus
// errNoVideoStream for errors.Is.
type noVideoStreamError struct{ err error }

func (e *noVideoStreamError) Error() string { return e.err.Error() }
func (e *noVideoStreamError) Unwrap() []error {
	return []error{e.err, errNoVideoStream}
}

// ffmpegVideoError tags err as errNoVideoStream when ffmpeg's own stderr says it
// had nothing to write: with a video-only mapping and no video stream it ends
// "Output file does not contain any stream".
func ffmpegVideoError(err error, stderr string) error {
	if strings.Contains(strings.ToLower(stderr), "does not contain any stream") {
		return &noVideoStreamError{err}
	}
	return err
}

// parseFFmpegError analyzes ffmpeg stderr to determine if the error indicates
// that the video format requires seeking (and thus needs temp file fallback).
// Returns true if temp file fallback should be attempted, along with an error category.
func parseFFmpegError(stderr string) (needsTempFile bool, errorCategory string) {
	stderrLower := strings.ToLower(stderr)

	// Patterns indicating the format requires seeking (temp file needed)
	seekPatterns := []struct {
		pattern  string
		category string
	}{
		{"moov atom not found", "moov atom not found"},
		{"invalid data found when processing input", "invalid input data"},
		{"could not find codec parameters", "codec parameters not found"},
		{"error while opening encoder", "encoder error"},
		{"pipe:: end of file", "pipe EOF"},
		{"pipe:: invalid data", "pipe invalid data"},
		{"immediate exit requested", "immediate exit"},
		{"invalid argument", "invalid argument"},
	}

	for _, p := range seekPatterns {
		if strings.Contains(stderrLower, p.pattern) {
			return true, p.category
		}
	}

	return false, ""
}

// thumbnailCoders is the explicit allowlist of content types permitted to fall
// back to ImageMagick for thumbnailing or transform decoding. Every invocation
// prefixes stdin with "<coder>:-[0]" so ImageMagick never sniffs MVG, MSL, SVG,
// or text payloads.
var thumbnailCoders = map[string]string{
	"image/tiff":                "tiff",
	"image/heic":                "heic",
	"image/heif":                "heic",
	"image/vnd.adobe.photoshop": "psd",
	"image/x-photoshop":         "psd",
	"image/jxl":                 "jxl",
	"image/jp2":                 "jp2",
	"image/avif":                "avif",
	"image/bmp":                 "bmp",
	"image/webp":                "webp",
	"image/x-icon":              "ico",
	"image/vnd.microsoft.icon":  "ico",
}

func thumbnailCoder(contentType string) (string, bool) {
	coder, ok := thumbnailCoders[models.BaseContentType(contentType)]
	return coder, ok
}

var (
	imageMagickNegativeCacheTTL = 30 * time.Second
	imageMagickNow              = time.Now
)

// imageMagickConvertCache caches the resolved `magick` or `convert` binary
// keyed by the current PATH environment variable so repeated calls avoid
// LookPath stat syscalls while tests that override PATH still take effect.
// Negative entries expire after imageMagickNegativeCacheTTL, and positive
// entries are invalidated if execution fails with os.ErrNotExist/exec.ErrNotFound.
var imageMagickConvertCache struct {
	mu        sync.Mutex
	envPath   string
	bin       string
	checked   bool
	checkedAt time.Time
}

func resetImageMagickConvertCache() {
	imageMagickConvertCache.mu.Lock()
	imageMagickConvertCache.envPath = ""
	imageMagickConvertCache.bin = ""
	imageMagickConvertCache.checked = false
	imageMagickConvertCache.checkedAt = time.Time{}
	imageMagickConvertCache.mu.Unlock()
}

func invalidateImageMagickConvertCache(failedPath string) {
	imageMagickConvertCache.mu.Lock()
	if imageMagickConvertCache.checked && imageMagickConvertCache.bin == failedPath {
		imageMagickConvertCache.bin = ""
		imageMagickConvertCache.checked = false
		imageMagickConvertCache.checkedAt = time.Time{}
	}
	imageMagickConvertCache.mu.Unlock()
}

func findImageMagickConvertPath() (string, error) {
	envPath := os.Getenv("PATH")
	now := imageMagickNow()
	imageMagickConvertCache.mu.Lock()
	if imageMagickConvertCache.checked && imageMagickConvertCache.envPath == envPath {
		if imageMagickConvertCache.bin != "" {
			bin := imageMagickConvertCache.bin
			imageMagickConvertCache.mu.Unlock()
			return bin, nil
		}
		if now.Sub(imageMagickConvertCache.checkedAt) < imageMagickNegativeCacheTTL {
			imageMagickConvertCache.mu.Unlock()
			return "", errors.New("ImageMagick not available (install ImageMagick for HEIC/AVIF support)")
		}
	}
	imageMagickConvertCache.mu.Unlock()

	var found string
	if p, err := exec.LookPath("magick"); err == nil {
		found = p
	} else if p, err := exec.LookPath("convert"); err == nil {
		found = p
	}

	imageMagickConvertCache.mu.Lock()
	imageMagickConvertCache.envPath = envPath
	imageMagickConvertCache.bin = found
	imageMagickConvertCache.checked = true
	imageMagickConvertCache.checkedAt = imageMagickNow()
	imageMagickConvertCache.mu.Unlock()

	if found == "" {
		return "", errors.New("ImageMagick not available (install ImageMagick for HEIC/AVIF support)")
	}
	return found, nil
}

// decodeWithImageMagick uses ImageMagick's convert command to decode unsupported formats.
func (ctx *MahresourcesContext) decodeWithImageMagick(
	httpContext context.Context,
	file io.Reader,
	contentType string,
) (image.Image, error) {
	coder, ok := thumbnailCoder(contentType)
	if !ok {
		return nil, fmt.Errorf("ImageMagick decode unsupported content type %q", contentType)
	}
	convertPath, err := findImageMagickConvertPath()
	if err != nil {
		return nil, err
	}

	// Use ImageMagick to convert to PNG (lossless, supports transparency)
	args := append(imageMagickLimitArgs(),
		coder+":-[0]", // explicit coder on first frame from stdin
		"-auto-orient",
		"-colorspace", "sRGB",
		"-depth", "8",
		"-strip", // remove metadata for smaller output
		"png:-",  // output PNG to stdout
	)
	runCtx, cancel := context.WithTimeout(httpContext, displayMagickLimit)
	defer cancel()

	cmd := exec.CommandContext(runCtx, convertPath, args...)
	cmd.Stdin = file
	stdout := &cappedBuffer{max: displayMaxOutput}
	stderr := &cappedBuffer{max: thumbnailMagickMaxStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if httpContext.Err() != nil {
			return nil, httpContext.Err()
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			invalidateImageMagickConvertCache(convertPath)
		}
		if runCtx.Err() != nil {
			return nil, fmt.Errorf("ImageMagick conversion timed out: %w", runCtx.Err())
		}
		if stdout.overflowed {
			return nil, fmt.Errorf("ImageMagick output exceeded %d byte limit", displayMaxOutput)
		}
		return nil, fmt.Errorf("ImageMagick conversion failed: %w (stderr: %s)", err, truncateStderr(stderr.String(), 200))
	}

	out := stdout.Bytes()
	cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(out))
	if cfgErr != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > displayMaxPixels {
		return nil, errors.New("ImageMagick produced invalid or oversized output")
	}

	// Decode the PNG output
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("failed to decode ImageMagick output: %w", err)
	}

	return img, nil
}

// generateThumbnailWithImageMagick resizes and encodes an unsupported image
// format (HEIC, AVIF, PSD, JXL, etc.) directly inside ImageMagick instead of
// streaming a full-resolution lossless PNG to Go and re-decoding it.
// reqW/reqH are the caller's clamped requested dimensions (0 means auto axis),
// so -auto-orient preserves upright aspect ratio when only one axis is given.
func (ctx *MahresourcesContext) generateThumbnailWithImageMagick(
	httpContext context.Context,
	file io.Reader,
	contentType string,
	reqW, reqH uint,
) ([]byte, error) {
	return ctx.generateThumbnailWithImageMagickWithQualityDims(httpContext, file, contentType, reqW, reqH, 0, 0)
}

func (ctx *MahresourcesContext) generateThumbnailWithImageMagickWithQualityDims(
	httpContext context.Context,
	file io.Reader,
	contentType string,
	reqW, reqH uint,
	resolvedW, resolvedH uint,
) ([]byte, error) {
	coder, ok := thumbnailCoder(contentType)
	if !ok {
		return nil, fmt.Errorf("ImageMagick thumbnail unsupported content type %q", contentType)
	}
	convertPath, err := findImageMagickConvertPath()
	if err != nil {
		return nil, err
	}

	inputSpec := coder + ":-[0]"

	var geom string
	switch {
	case reqW > 0 && reqH > 0:
		geom = fmt.Sprintf("%dx%d!", reqW, reqH)
	case reqW > 0:
		maxH := min(uint(maxDerivedThumbnailEdge), max(uint(1), uint(maxDerivedThumbnailPixels)/reqW))
		geom = fmt.Sprintf("%dx%d", reqW, maxH)
	case reqH > 0:
		maxW := min(uint(maxDerivedThumbnailEdge), max(uint(1), uint(maxDerivedThumbnailPixels)/reqH))
		geom = fmt.Sprintf("%dx%d", maxW, reqH)
	default:
		geom = fmt.Sprintf("%dx%d>", int(constants.MaxThumbWidth), int(constants.MaxThumbHeight))
	}

	var quality int
	switch {
	case resolvedW > 0 || resolvedH > 0:
		quality = getJPEGQuality(resolvedW, resolvedH)
	case reqW == 0 && reqH == 0:
		quality = getJPEGQuality(uint(constants.MaxThumbWidth), uint(constants.MaxThumbHeight))
	default:
		quality = getJPEGQuality(reqW, reqH)
	}
	args := append(imageMagickLimitArgs(),
		inputSpec,
		"-auto-orient",
		"-colorspace", "sRGB",
		"-depth", "8",
		"-strip",
		"-background", "black",
		"-alpha", "remove",
		"-alpha", "off",
		"-thumbnail", geom,
		"-quality", strconv.Itoa(quality),
		"jpeg:-",
	)
	runCtx, cancel := context.WithTimeout(httpContext, displayMagickLimit)
	defer cancel()

	cmd := exec.CommandContext(runCtx, convertPath, args...)
	cmd.Stdin = file
	stdout := &cappedBuffer{max: thumbnailMagickMaxStdout}
	stderr := &cappedBuffer{max: thumbnailMagickMaxStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if httpContext.Err() != nil {
			return nil, httpContext.Err()
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			invalidateImageMagickConvertCache(convertPath)
		}
		if runCtx.Err() != nil {
			return nil, fmt.Errorf("ImageMagick thumbnail timed out: %w", runCtx.Err())
		}
		if stdout.overflowed {
			return nil, fmt.Errorf("ImageMagick thumbnail output exceeded %d byte limit", thumbnailMagickMaxStdout)
		}
		return nil, fmt.Errorf("ImageMagick thumbnail failed: %w (stderr: %s)", err, truncateStderr(stderr.String(), 200))
	}
	if stdout.overflowed {
		return nil, fmt.Errorf("ImageMagick thumbnail output exceeded %d byte limit", thumbnailMagickMaxStdout)
	}

	out := stdout.Bytes()
	cfg, format, cfgErr := image.DecodeConfig(bytes.NewReader(out))
	if cfgErr != nil || format != "jpeg" || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxDerivedThumbnailEdge || cfg.Height > maxDerivedThumbnailEdge ||
		int64(cfg.Width)*int64(cfg.Height) > maxDerivedThumbnailPixels {
		return nil, errors.New("ImageMagick produced no valid JPEG image output")
	}
	return out, nil
}

// probeImageMagickDimensions reads upright source dimensions via ImageMagick
// `identify -ping` without decoding pixels, used to backfill unknown (0x0)
// resource dimensions so subsequent requests hit the exact-dimension cache.
func (ctx *MahresourcesContext) probeImageMagickDimensions(
	httpContext context.Context,
	fs afero.Fs,
	location string,
	contentType string,
) (uint, uint, bool) {
	coder, ok := thumbnailCoder(contentType)
	if !ok {
		return 0, 0, false
	}
	convertPath, err := findImageMagickConvertPath()
	if err != nil {
		return 0, 0, false
	}
	var cmdName string
	var prefixArgs []string
	if strings.EqualFold(strings.TrimSuffix(filepath.Base(convertPath), filepath.Ext(convertPath)), "magick") {
		cmdName = convertPath
		prefixArgs = []string{"identify"}
	} else {
		p, lookErr := exec.LookPath("identify")
		if lookErr != nil {
			return 0, 0, false
		}
		cmdName = p
	}
	f, err := fs.Open(location)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()

	args := append(prefixArgs, imageMagickLimitArgs()...)
	args = append(args, "-ping", "-format", "%w %h %[orientation]", coder+":-[0]")

	runCtx, cancel := context.WithTimeout(httpContext, displayMagickLimit)
	defer cancel()
	cmd := exec.CommandContext(runCtx, cmdName, args...)
	cmd.Stdin = io.LimitReader(f, displayMaxFileBytes+1)
	stdout := &cappedBuffer{max: 64 << 10}
	stderr := &cappedBuffer{max: thumbnailMagickMaxStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return 0, 0, false
	}
	w, h, err := parseMagickProbe(stdout.Bytes())
	if err != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return uint(w), uint(h), true
}

// preprocessSVG cleans up SVG content to work around oksvg limitations.
// Specifically, it removes percentage-based width/height attributes which
// cause oksvg to fail reading the viewBox.
func preprocessSVG(data []byte) []byte {
	content := string(data)

	// Remove width="100%" or width='100%' (and similar percentages)
	// This allows oksvg to fall back to viewBox dimensions
	for _, attr := range []string{"width", "height"} {
		for _, quote := range []string{`"`, `'`} {
			// Match patterns like width="100%" or height="50%"
			start := 0
			for {
				attrStart := strings.Index(content[start:], attr+"="+quote)
				if attrStart == -1 {
					break
				}
				attrStart += start
				valueStart := attrStart + len(attr) + 2 // skip attr="
				valueEnd := strings.Index(content[valueStart:], quote)
				if valueEnd == -1 {
					break
				}
				valueEnd += valueStart
				value := content[valueStart:valueEnd]

				// If value contains %, remove the entire attribute
				if strings.Contains(value, "%") {
					// Remove from attr= to closing quote (inclusive)
					content = content[:attrStart] + content[valueEnd+1:]
					// Don't advance start since we removed content
				} else {
					start = valueEnd + 1
				}
			}
		}
	}

	return []byte(content)
}

// decodeSVGForTarget renders an SVG file directly at the requested thumbnail
// dimensions when a valid viewBox is present, avoiding an unnecessary 2000x2000
// intermediate rasterization and Lanczos resize. Returns (img, alreadySized, err).
func (ctx *MahresourcesContext) decodeSVGForTarget(file io.Reader, targetW, targetH uint) (image.Image, bool, error) {
	img, alreadySized, _, _, err := ctx.decodeSVGForTargetWithMeta(file, targetW, targetH)
	return img, alreadySized, err
}

// scaleSVGPathStrokes scales every path's stroke width, dash array, and dash
// offset by uniform scale s. oksvg applies icon.Transform to path geometry but
// passes LineWidth/Dash/DashOffset unscaled to rasterx.
func scaleSVGPathStrokes(icon *oksvg.SvgIcon, scale float64) {
	if icon == nil || math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 || math.Abs(scale-1.0) <= 1e-9 {
		return
	}
	for i := range icon.SVGPaths {
		p := &icon.SVGPaths[i]
		if p.LineWidth > 0 {
			p.LineWidth *= scale
		}
		if len(p.Dash) > 0 {
			scaledDash := make([]float64, len(p.Dash))
			for j, d := range p.Dash {
				scaledDash[j] = d * scale
			}
			p.Dash = scaledDash
		}
		if p.DashOffset != 0 {
			p.DashOffset *= scale
		}
	}
}

// normalizeSVGSourceDims converts a valid SVG viewBox (including fractional or
// very large viewBoxes) into positive integer dimensions preserving aspect
// ratio so resources.width/height can be persisted and reused for cache lookups.
func normalizeSVGSourceDims(vbW, vbH float64) (uint, uint) {
	if math.IsNaN(vbW) || math.IsInf(vbW, 0) || math.IsNaN(vbH) || math.IsInf(vbH, 0) || vbW <= 0 || vbH <= 0 {
		return 0, 0
	}
	const maxSVGDimension = float64(1 << 20)
	if vbW >= 1 && vbH >= 1 && vbW <= maxSVGDimension && vbH <= maxSVGDimension &&
		math.Abs(vbW-math.Round(vbW)) <= 1e-6 && math.Abs(vbH-math.Round(vbH)) <= 1e-6 {
		return uint(math.Round(vbW)), uint(math.Round(vbH))
	}
	maxVB := math.Max(vbW, vbH)
	minVB := math.Min(vbW, vbH)
	scale := 1.0
	if maxVB > maxSVGDimension {
		scale = maxSVGDimension / maxVB
	} else if minVB < 1000.0 {
		scale = math.Min(1000.0/minVB, maxSVGDimension/maxVB)
	}
	rw := math.Round(vbW * scale)
	rh := math.Round(vbH * scale)
	if rw < 1 {
		rw = 1
	}
	if rh < 1 {
		rh = 1
	}
	if rw > maxSVGDimension {
		rw = maxSVGDimension
	}
	if rh > maxSVGDimension {
		rh = maxSVGDimension
	}
	return uint(rw), uint(rh)
}

func (ctx *MahresourcesContext) decodeSVGForTargetWithMeta(file io.Reader, targetW, targetH uint) (image.Image, bool, uint, uint, error) {
	// Read all SVG data for preprocessing
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, false, 0, 0, fmt.Errorf("failed to read SVG data: %w", err)
	}

	// Preprocess to fix oksvg limitations with percentage dimensions
	data = preprocessSVG(data)

	icon, err := oksvg.ReadIconStream(bytes.NewReader(data))
	if err != nil {
		return nil, false, 0, 0, fmt.Errorf("failed to parse SVG: %w", err)
	}

	// Validate viewBox values before arithmetic so NaN/Inf/non-positive values
	// never overflow int conversions or panic rasterx/image.NewRGBA.
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	vbX, vbY := icon.ViewBox.X, icon.ViewBox.Y
	vbW, vbH := icon.ViewBox.W, icon.ViewBox.H
	hasViewBox := finite(vbW) && finite(vbH) && vbW > 0 && vbH > 0 && finite(vbX) && finite(vbY)

	var w, h int
	var srcW, srcH uint
	alreadySized := false
	if hasViewBox {
		srcW, srcH = normalizeSVGSourceDims(vbW, vbH)

		var tw, th uint
		if targetW > 0 && targetH > 0 {
			tw, th = clampDerivedThumbnailDims(float64(targetW), float64(targetH))
		} else {
			tw, th = computeDerivedTargetDims(vbW, vbH, targetW, targetH)
		}
		if tw == 0 || th == 0 {
			return nil, false, 0, 0, errors.New("could not compute valid SVG target dimensions")
		}
		w, h = int(tw), int(th)

		// Apply Scale then Translate so non-zero ViewBox origins (both positive
		// and negative) map (x, y) -> ((x - vbX)*scaleW, (y - vbY)*scaleH).
		// oksvg.SetTarget multiplies Translate before Scale, which omits the
		// scale factor on the origin offset whenever scale != 1.
		scaleW := float64(w) / vbW
		scaleH := float64(h) / vbH
		maxScale := math.Max(scaleW, scaleH)
		uniform := math.Abs(scaleW-scaleH) <= 1e-3*maxScale
		if uniform {
			scaleSVGPathStrokes(icon, (scaleW+scaleH)/2)
			icon.Transform = rasterx.Identity.Scale(scaleW, scaleH).Translate(-vbX, -vbY)
			alreadySized = true
		} else if targetW > 0 && targetH > 0 {
			// Forced non-uniform aspect ratio: rasterize uniformly (capped at
			// 2000px longest edge) with strokes scaled uniformly, then let
			// resizeForThumbnail apply the non-uniform stretch to fills and strokes.
			const maxUniformRasterEdge = 2000.0
			maxVB := math.Max(vbW, vbH)
			uScale := 1.0
			if maxVB > maxUniformRasterEdge {
				uScale = maxUniformRasterEdge / maxVB
			} else if maxVB < float64(max(tw, th)) {
				uScale = math.Min(maxUniformRasterEdge, float64(max(tw, th))) / maxVB
			}
			uw, uh := clampDerivedThumbnailDims(vbW*uScale, vbH*uScale)
			if uw == 0 || uh == 0 {
				uw, uh = tw, th
			}
			uScaleW := float64(uw) / vbW
			uScaleH := float64(uh) / vbH
			scaleSVGPathStrokes(icon, math.Min(uScaleW, uScaleH))
			icon.Transform = rasterx.Identity.Scale(uScaleW, uScaleH).Translate(-vbX, -vbY)
			w, h = int(uw), int(uh)
			alreadySized = false
		} else {
			scaleSVGPathStrokes(icon, math.Min(scaleW, scaleH))
			icon.Transform = rasterx.Identity.Scale(scaleW, scaleH).Translate(-vbX, -vbY)
			alreadySized = true
		}
	} else {
		// When viewbox is 0x0 or invalid, render at effective 800x600 fallback
		// and return those effective dims so subsequent single-axis requests hit cache.
		w = 800
		h = 600
		srcW = 800
		srcH = 600
	}

	// Create an RGBA image to draw onto
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))

	// Fill with white background (SVGs often have transparent backgrounds)
	draw.Draw(rgba, rgba.Bounds(), image.White, image.Point{}, draw.Src)

	// Create a scanner/rasterizer and draw the SVG
	scanner := rasterx.NewScannerGV(w, h, rgba, rgba.Bounds())
	raster := rasterx.NewDasher(w, h, scanner)
	icon.Draw(raster, 1.0)

	return rgba, alreadySized, srcW, srcH, nil
}

// generateSVGThumbnailFromFile generates a thumbnail from an SVG file.
func (ctx *MahresourcesContext) generateSVGThumbnailFromFile(
	fs afero.Fs,
	location string,
	width, height uint,
	httpContext context.Context,
) ([]byte, error) {
	out, _, _, err := ctx.generateSVGThumbnailFromFileWithMeta(fs, location, width, height, httpContext)
	return out, err
}

func (ctx *MahresourcesContext) generateSVGThumbnailFromFileWithMeta(
	fs afero.Fs,
	location string,
	width, height uint,
	httpContext context.Context,
) ([]byte, uint, uint, error) {
	file, err := fs.Open(location)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("failed to open SVG file: %w", err)
	}
	defer file.Close()

	// Rasterize directly at the target dimensions when viewBox is available.
	rendered, alreadySized, srcW, srcH, err := ctx.decodeSVGForTargetWithMeta(file, width, height)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("failed to decode SVG file: %w", err)
	}

	outImg := rendered
	if !alreadySized {
		b := rendered.Bounds()
		rw, rh := width, height
		if b.Dx() > 0 && b.Dy() > 0 {
			if rw == 0 || rh == 0 {
				if tw, th := computeDerivedTargetDims(float64(b.Dx()), float64(b.Dy()), rw, rh); tw > 0 && th > 0 {
					rw, rh = tw, th
				}
			} else if tw, th := clampDerivedThumbnailDims(float64(rw), float64(rh)); tw > 0 && th > 0 {
				rw, rh = tw, th
			}
		}
		outImg = resizeForThumbnail(rendered, rw, rh)
	}

	// Encode as JPEG with adaptive quality based on actual rendered dimensions
	outBounds := outImg.Bounds()
	quality := getJPEGQuality(uint(outBounds.Dx()), uint(outBounds.Dy()))
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, outImg, imaging.JPEG, imaging.JPEGQuality(quality)); err != nil {
		return nil, 0, 0, fmt.Errorf("failed to encode resized SVG image: %w", err)
	}

	return buf.Bytes(), srcW, srcH, nil
}

// generateImageThumbnailFromFile generates an upright thumbnail from the image file at the
// given location. width and height are those of the upright picture.
func (ctx *MahresourcesContext) generateImageThumbnailFromFile(
	fs afero.Fs,
	location string,
	contentType string,
	width, height uint,
	httpContext context.Context,
) ([]byte, error) {
	out, _, _, _, _, err := ctx.generateImageThumbnailFromFileWithMeta(
		fs, location, contentType, width, height, width, height, false, httpContext,
	)
	return out, err
}

func (ctx *MahresourcesContext) generateImageThumbnailFromFileWithMeta(
	fs afero.Fs,
	location string,
	contentType string,
	targetW, targetH uint,
	reqW, reqH uint,
	probeUnknownDims bool,
	httpContext context.Context,
) ([]byte, uint, uint, int, bool, error) {
	file, err := fs.Open(location)
	if err != nil {
		return nil, 0, 0, 0, false, fmt.Errorf("failed to open image file: %w", err)
	}
	defer file.Close()

	orientation, err := readExifOrientation(file)
	if err != nil {
		return nil, 0, 0, 0, false, fmt.Errorf("failed to read image file: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, 0, false, fmt.Errorf("failed to seek image file: %w", err)
	}

	// Try standard Go decoders first (JPEG, PNG, GIF, WebP, BMP, TIFF).
	originalImage, _, decErr := image.Decode(file)
	if decErr == nil {
		b := originalImage.Bounds()
		var srcW, srcH uint
		if b.Dx() > 0 && b.Dy() > 0 {
			srcW, srcH = uint(b.Dx()), uint(b.Dy())
		}
		// Resize in stored coordinates first, then turn the small copy upright.
		storedW, storedH := targetW, targetH
		if orientationSwapsAxes(orientation) {
			storedW, storedH = targetH, targetW
		}
		newImage := makeUpright(resizeForThumbnail(originalImage, storedW, storedH), orientation)
		quality := getJPEGQuality(targetW, targetH)
		var buf bytes.Buffer
		if encErr := imaging.Encode(&buf, newImage, imaging.JPEG, imaging.JPEGQuality(quality)); encErr != nil {
			return nil, 0, 0, 0, false, fmt.Errorf("failed to encode resized image: %w", encErr)
		}
		return buf.Bytes(), srcW, srcH, orientation, false, nil
	}

	// Fallback to ImageMagick for unsupported formats (HEIC, AVIF, PSD, etc.),
	// resizing directly inside ImageMagick to avoid piping a full-res PNG.
	// Probe unknown source dims first when needed so we can backfill verified
	// upright dimensions and pick the right JPEG quality tier.
	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		return nil, 0, 0, 0, false, fmt.Errorf("failed to seek image file: %w", seekErr)
	}
	var srcW, srcH uint
	qualityW, qualityH := targetW, targetH
	if probeUnknownDims {
		if pw, ph, ok := ctx.probeImageMagickDimensions(httpContext, fs, location, contentType); ok {
			srcW, srcH = pw, ph
			if rw, rh := computeDerivedTargetDims(float64(pw), float64(ph), reqW, reqH); rw > 0 || rh > 0 {
				qualityW, qualityH = rw, rh
			}
		}
	}
	thumbBytes, magickErr := ctx.generateThumbnailWithImageMagickWithQualityDims(
		httpContext, file, contentType, reqW, reqH, qualityW, qualityH,
	)
	if magickErr == nil {
		// ImageMagick applied -auto-orient, so the generated JPEG is upright.
		magickOrientation := orientation
		if magickOrientation == 0 {
			magickOrientation = 1
		}
		return thumbBytes, srcW, srcH, magickOrientation, true, nil
	}
	if httpContext.Err() != nil {
		return nil, 0, 0, 0, false, httpContext.Err()
	}

	return nil, 0, 0, 0, false, fmt.Errorf("failed to decode image file: %w (ImageMagick fallback: %s)", decErr, truncateStderr(magickErr.Error(), 300))
}

// resolveLocalFilePath attempts to resolve the real OS path for a file in an afero filesystem.
// Returns the absolute path and true if the filesystem is a BasePathFs wrapping a real OS filesystem.
// Returns ("", false) for non-local filesystems (MemMapFs, CopyOnWriteFs, etc.).
func resolveLocalFilePath(fs afero.Fs, name string) (string, bool) {
	bpFs, ok := fs.(*afero.BasePathFs)
	if !ok {
		return "", false
	}

	realPath, err := bpFs.RealPath(name)
	if err != nil {
		return "", false
	}

	if _, err := os.Stat(realPath); err != nil {
		return "", false
	}

	return realPath, true
}

// generateVideoThumbnail generates a thumbnail from the video resource.
// It produces a "null thumbnail" (full-width JPEG) and stores it in the DB,
// so subsequent requests for any size can resize from the cached version without ffmpeg.
func (ctx *MahresourcesContext) generateVideoThumbnail(
	resource models.Resource,
	snap *thumbnailSnapshot,
	fs afero.Fs,
	width, height uint,
	httpContext context.Context,
) ([]byte, error) {
	// Determine runTimeout based on config and context's deadline
	runTimeout := ctx.Config.VideoThumbnailTimeout

	// Check if the context has a deadline and adjust the runTimeout accordingly
	if deadline, ok := httpContext.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining < runTimeout {
			runTimeout = remaining
		}
	}

	var fileBytes []byte

	// Execute thumbnail generation with lock and timeout using RunWithLockTimeout
	lockAcquired, err := ctx.locks.VideoThumbnailGenerationLock.RunWithLockTimeout(
		resource.ID,
		ctx.Config.VideoThumbnailLockTimeout,
		runTimeout,
		func() error {
			// Bound ffmpeg itself with runTimeout so a stalled subprocess is
			// terminated promptly and releases both VideoThumbnailGenerationLock
			// and the outer ThumbnailGenerationLock.
			runCtx, cancelRun := context.WithTimeout(httpContext, runTimeout)
			defer cancelRun()

			select {
			case <-runCtx.Done():
				return runCtx.Err()
			default:
			}

			// Try to extract a frame from the video
			resultBuffer := bytes.NewBuffer([]byte{})
			var extractErr error

			// Priority 1: Try direct file path with fast seeking (local filesystems only)
			if localPath, ok := resolveLocalFilePath(fs, resource.GetCleanLocation()); ok {
				extractErr = ctx.createThumbFromVideoFileAtTime(runCtx, localPath, resultBuffer, 1)
				if runCtx.Err() != nil {
					return runCtx.Err()
				}
				if extractErr != nil || resultBuffer.Len() == 0 {
					resultBuffer.Reset()
					extractErr = ctx.createThumbFromVideoFileAtTime(runCtx, localPath, resultBuffer, 0)
					if runCtx.Err() != nil {
						return runCtx.Err()
					}
				}
			}

			// A file with no video stream says so the same way on every path.
			if resultBuffer.Len() == 0 && errors.Is(extractErr, errNoVideoStream) {
				return fmt.Errorf("failed to create thumbnail from video: %w", extractErr)
			}

			// Priority 2: Fall back to stdin-based approach (non-local filesystems or if local failed)
			if resultBuffer.Len() == 0 {
				resultBuffer.Reset()
				file, err := fs.Open(resource.GetCleanLocation())
				if err != nil {
					return fmt.Errorf("failed to open video file: %w", err)
				}
				defer file.Close()

				extractErr = ctx.createThumbFromVideo(runCtx, file, resultBuffer, &resource)
				if runCtx.Err() != nil {
					return runCtx.Err()
				}
				if extractErr != nil {
					return fmt.Errorf("failed to create thumbnail from video: %w", extractErr)
				}
			}

			if resultBuffer.Len() == 0 {
				return fmt.Errorf("ffmpeg produced no output for video: %w", extractErr)
			}

			select {
			case <-httpContext.Done():
				return httpContext.Err()
			default:
			}

			// The ffmpeg output is now JPEG. Store it as a null thumbnail (width=0, height=0)
			// so subsequent requests for any size can resize from this cached version.
			nullThumbData := resultBuffer.Bytes()
			aw, ah, boundErr := validatePreviewImageBounds(nullThumbData)
			if boundErr != nil {
				return fmt.Errorf("ffmpeg output failed image validation: %w", boundErr)
			}
			nullPreview := &models.Preview{
				Data:        nullThumbData,
				Width:       0,
				Height:      0,
				ContentType: "image/jpeg",
				ResourceId:  &resource.ID,
			}

			if _, err := ctx.publishCanonicalPreviewIfCurrent(snap, nullPreview, aw, ah, httpContext); err != nil {
				log.Printf("Warning: failed to save null thumbnail for resource %d: %v", resource.ID, err)
				// Continue anyway - we can still resize for this request
			}

			// Resize the null thumbnail to the requested dimensions
			resized, err := ctx.generateImageThumbnail(nullThumbData, width, height)
			if err != nil {
				return fmt.Errorf("failed to resize video thumbnail: %w", err)
			}

			fileBytes = resized
			return nil
		},
	)

	// Check if the lock was successfully acquired
	if !lockAcquired {
		return nil, errVideoThumbnailTransient("failed to acquire video thumbnail generation lock")
	}

	// Handle potential errors from thumbnail generation
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errVideoThumbnailTransient("video thumbnail generation timed out")
		}
		return nil, fmt.Errorf("video thumbnail generation error: %w", err)
	}

	return fileBytes, nil
}

// isAudioContentType reports whether the stored content type is audio. Go's own
// sniffer names an Ogg stream application/ogg, so that counts too.
func isAudioContentType(contentType string) bool {
	base := models.BaseContentType(contentType)
	return strings.HasPrefix(base, "audio/") || base == "application/ogg"
}

// generateAudioCoverThumbnail extracts an audio file's embedded cover picture and
// returns it resized to width x height as JPEG bytes. It returns (nil, nil) when
// there is no cover to show: the file has none, or ffmpeg is missing, timed out or
// failed. Both are remembered in audioCoverMisses (24 h for "no cover", 10 min for
// "unavailable"), so a list page of coverless files runs ffmpeg once per file, not
// once per view.
//
// On success the cover is stored as the canonical (0,0) JPEG row (alpha flattened
// onto black, quality 90), exactly where a video's frame goes, so every later size
// resizes from it and ffmpeg never runs again.
func (ctx *MahresourcesContext) generateAudioCoverThumbnail(
	resource models.Resource,
	snap *thumbnailSnapshot,
	fs afero.Fs,
	width, height uint,
	httpContext context.Context,
) ([]byte, error) {
	if ctx.audioCoverMisses.has(resource.ID, resource.Hash) {
		return nil, nil
	}

	runTimeout := ctx.Config.VideoThumbnailTimeout
	if deadline, ok := httpContext.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < runTimeout {
			runTimeout = remaining
		}
	}

	// The run timeout bounds ffmpeg itself, so a hung process is killed rather
	// than only abandoned.
	runCtx, cancelRun := context.WithTimeout(httpContext, runTimeout)
	defer cancelRun()

	var coverPNG []byte
	var extractErr error
	lockAcquired, err := ctx.locks.VideoThumbnailGenerationLock.RunWithLockTimeout(
		resource.ID,
		ctx.Config.VideoThumbnailLockTimeout,
		runTimeout,
		func() error {
			select {
			case <-httpContext.Done():
				return httpContext.Err()
			default:
			}
			coverPNG, extractErr = ctx.extractAudioCoverPNG(runCtx, fs, &resource)
			return nil
		},
	)
	if httpContext.Err() != nil {
		// The client went away: say nothing about the file.
		return nil, httpContext.Err()
	}
	if !lockAcquired || err != nil {
		// Lock wait or run timeout: the file may be fine, so try again soon.
		ctx.audioCoverMisses.add(resource.ID, resource.Hash, coverMissUnavailable)
		return nil, nil
	}
	if extractErr != nil {
		var exitErr *exec.ExitError
		if errors.As(extractErr, &exitErr) {
			// ffmpeg ran and produced nothing: no attached picture.
			ctx.audioCoverMisses.add(resource.ID, resource.Hash, coverMissNone)
		} else {
			log.Printf("audio cover for resource %d unavailable: %v", resource.ID, extractErr)
			ctx.audioCoverMisses.add(resource.ID, resource.Hash, coverMissUnavailable)
		}
		return nil, nil
	}
	if len(coverPNG) == 0 {
		ctx.audioCoverMisses.add(resource.ID, resource.Hash, coverMissNone)
		return nil, nil
	}

	cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(coverPNG))
	if cfgErr != nil || int64(cfg.Width)*int64(cfg.Height) > audioCoverMaxPixels {
		log.Printf("audio cover for resource %d is unreadable or too large: %v", resource.ID, cfgErr)
		ctx.audioCoverMisses.add(resource.ID, resource.Hash, coverMissUnavailable)
		return nil, nil
	}
	img, _, decErr := image.Decode(bytes.NewReader(coverPNG))
	if decErr != nil || img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
		log.Printf("audio cover for resource %d did not decode: %v", resource.ID, decErr)
		ctx.audioCoverMisses.add(resource.ID, resource.Hash, coverMissUnavailable)
		return nil, nil
	}
	// Flatten alpha onto black, as the video path's JPEG would have.
	flat := image.NewRGBA(img.Bounds())
	draw.Draw(flat, flat.Bounds(), image.Black, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, img.Bounds().Min, draw.Over)
	var jpegBuf bytes.Buffer
	if err := imaging.Encode(&jpegBuf, flat, imaging.JPEG, imaging.JPEGQuality(90)); err != nil {
		return nil, fmt.Errorf("failed to encode audio cover: %w", err)
	}

	nullPreview := &models.Preview{
		Data:        jpegBuf.Bytes(),
		Width:       0,
		Height:      0,
		ContentType: "image/jpeg",
		ResourceId:  &resource.ID,
	}
	fb := flat.Bounds()
	if _, err := ctx.publishCanonicalPreviewIfCurrent(snap, nullPreview, uint(fb.Dx()), uint(fb.Dy()), httpContext); err != nil {
		log.Printf("Warning: failed to save audio cover for resource %d: %v", resource.ID, err)
		// Continue anyway: this request can still be answered from the bytes.
	}

	resized, err := encodeResizedThumbnail(flat, width, height)
	if err != nil {
		return nil, fmt.Errorf("failed to resize audio cover: %w", err)
	}
	return resized, nil
}

// Bounds on an audio cover picture. They are variables so a test can lower them.
var (
	// audioCoverMaxBytes caps the PNG ffmpeg may write to stdout.
	audioCoverMaxBytes = 64 << 20
	// audioCoverMaxPixels caps the decoded cover, checked from the header first.
	audioCoverMaxPixels int64 = 40_000_000
)

// errAudioCoverTooLarge marks a cover that exceeds a bound; it is "unavailable",
// not "no cover", so it is retried after the short TTL like any other failure.
var errAudioCoverTooLarge = errors.New("audio cover exceeds the size limit")

// extractAudioCoverPNG asks ffmpeg for the audio file's first video stream, the
// attached picture, as a PNG on stdout. A local file is read in place; any other
// filesystem is copied to a temp file first (many containers need seeking). PNG
// avoids the pixel-format range errors an mjpeg encode raises for PNG or alpha
// covers. An *exec.ExitError means ffmpeg ran and found nothing.
func (ctx *MahresourcesContext) extractAudioCoverPNG(
	httpContext context.Context, // already bounded by the run timeout
	fs afero.Fs,
	resource *models.Resource,
) ([]byte, error) {
	if err := ctx.requireFfmpeg(); err != nil {
		return nil, err
	}
	inputPath, ok := resolveLocalFilePath(fs, resource.GetCleanLocation())
	if !ok {
		file, err := fs.Open(resource.GetCleanLocation())
		if err != nil {
			return nil, fmt.Errorf("failed to open audio file: %w", err)
		}
		defer file.Close()

		ext := filepath.Ext(resource.GetCleanLocation())
		tempFile, err := os.CreateTemp("", "audio-cover-*"+ext)
		if err != nil {
			return nil, fmt.Errorf("failed to create temp file: %w", err)
		}
		inputPath = tempFile.Name()
		defer os.Remove(inputPath)
		if _, err := io.Copy(tempFile, file); err != nil {
			tempFile.Close()
			return nil, fmt.Errorf("failed to copy to temp file: %w", err)
		}
		if err := tempFile.Close(); err != nil {
			return nil, fmt.Errorf("failed to close temp file: %w", err)
		}
	}

	cmd := exec.CommandContext(httpContext, ctx.Config.FfmpegPath,
		"-v", "error",
		"-protocol_whitelist", ffmpegLocalInputProtocols,
		"-i", inputPath,
		"-map", "0:v:0",
		"-frames:v", "1",
		"-c:v", "png",
		"-f", "image2pipe",
		"pipe:1",
	)
	stdout := &cappedBuffer{max: audioCoverMaxBytes}
	var stderr bytes.Buffer
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// A process killed by the timeout also reports an ExitError; the context
		// tells the two apart, so a timeout is never read as "no cover".
		if httpContext.Err() != nil {
			return nil, httpContext.Err()
		}
		if stdout.overflowed {
			return nil, errAudioCoverTooLarge
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// createThumbFromVideo generates a thumbnail from a video file.
// It attempts to create a thumbnail at 1 second using stdin piping, and if that fails
// or returns no data, it retries at 0 seconds. If stdin piping fails due to format
// limitations (e.g., MOV with moov atom at end), it falls back to using a temp file.
func (ctx *MahresourcesContext) createThumbFromVideo(
	httpContext context.Context,
	file io.ReadSeeker,
	resultBuffer *bytes.Buffer,
	resource *models.Resource,
) error {
	// First attempt: stdin-based extraction at 1 second
	var stdinErr error
	var stderrContent string

	stdinErr = ctx.createThumbFromVideoAtGivenTime(httpContext, file, resultBuffer, 1)
	if httpContext.Err() != nil {
		return httpContext.Err()
	}

	// Check if we got a result
	if stdinErr == nil && resultBuffer.Len() > 0 {
		return nil
	}

	// Capture error details for analysis
	if stdinErr != nil {
		stderrContent = stdinErr.Error()
	}

	// Check if the error indicates we need temp file fallback
	needsTempFile, errorCategory := parseFFmpegError(stderrContent)

	// If not a seek-related error, try at 0 seconds with stdin
	if !needsTempFile {
		resultBuffer.Reset()
		if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
			return fmt.Errorf("failed to seek video file: %w", seekErr)
		}

		stdinErr = ctx.createThumbFromVideoAtGivenTime(httpContext, file, resultBuffer, 0)
		if httpContext.Err() != nil {
			return httpContext.Err()
		}
		if stdinErr == nil && resultBuffer.Len() > 0 {
			return nil
		}

		// Re-check error after second attempt
		if stdinErr != nil {
			stderrContent = stdinErr.Error()
			needsTempFile, errorCategory = parseFFmpegError(stderrContent)
		}
	}

	// Fallback: use temp file for formats that require seeking
	if needsTempFile || resultBuffer.Len() == 0 {
		if errorCategory != "" {
			log.Printf("Video thumbnail stdin failed (reason: %s), trying temp file fallback for resource %d", errorCategory, resource.ID)
		} else {
			log.Printf("Video thumbnail stdin produced no output, trying temp file fallback for resource %d", resource.ID)
		}

		resultBuffer.Reset()
		return ctx.createThumbFromVideoWithTempFile(httpContext, file, resultBuffer, resource)
	}

	return fmt.Errorf("failed to create thumbnail: %w", stdinErr)
}

// createThumbFromVideoAtGivenTime generates a thumbnail from a specific time in the video.
func (ctx *MahresourcesContext) createThumbFromVideoAtGivenTime(
	context context.Context,
	file io.Reader,
	resultBuffer *bytes.Buffer,
	secondsIn int,
) error {
	if err := ctx.requireFfmpeg(); err != nil {
		return fmt.Errorf("cannot create video thumbnail: %w", err)
	}

	// Construct the ffmpeg command with context support
	cmd := exec.CommandContext(context, ctx.Config.FfmpegPath,
		"-v", "error",
		"-threads", "2",
		"-protocol_whitelist", ffmpegPipeInputProtocols,
		"-i", "pipe:0", // input from stdin
		"-an", "-sn", "-dn", // skip audio, subtitle, and data streams
		"-ss", fmt.Sprintf("00:00:%02d", secondsIn), // capture frame at secondsIn
		"-vframes", "1", // grab one frame
		"-vf", "scale=640:-1", // scale the image if needed
		"-c:v", "mjpeg", // encode to JPEG (faster than PNG)
		"-q:v", "3", // JPEG quality (lower = better, 2-5 is good)
		"-f", "image2pipe", // output format
		"pipe:1", // output to stdout (pipe)
	)

	// Pipe the video data to ffmpeg's stdin
	cmd.Stdin = file

	// Set ffmpeg's stdout to write to resultBuffer
	cmd.Stdout = resultBuffer

	// Optionally, capture stderr for debugging purposes
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 500 * time.Millisecond

	// Run the ffmpeg command
	err := cmd.Run()
	if err != nil {
		// Check if the error is due to context cancellation
		if context.Err() != nil {
			return context.Err()
		}
		return ffmpegVideoError(fmt.Errorf("ffmpeg error: %w, stderr: %s", err, stderr.String()), stderr.String())
	}

	return nil
}

// createThumbFromVideoWithTempFile copies the video to a temp file and generates
// a thumbnail using file-based ffmpeg input. This handles video formats that require
// seeking (like MOV with moov atom at end) which don't work with stdin piping.
func (ctx *MahresourcesContext) createThumbFromVideoWithTempFile(
	httpContext context.Context,
	file io.ReadSeeker,
	resultBuffer *bytes.Buffer,
	resource *models.Resource,
) error {
	// Determine file extension for ffmpeg format detection
	ext := filepath.Ext(resource.GetCleanLocation())
	if ext == "" {
		ext = ".mp4" // Default extension
	}

	// Create temp file with appropriate extension
	tempFile, err := os.CreateTemp("", "video-thumb-*"+ext)
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)

	// Reset source file position
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		tempFile.Close()
		return fmt.Errorf("failed to seek source file: %w", err)
	}

	// Check context before copying
	select {
	case <-httpContext.Done():
		tempFile.Close()
		return httpContext.Err()
	default:
	}

	// Copy video data from Afero file to temp file
	if _, err := io.Copy(tempFile, file); err != nil {
		tempFile.Close()
		return fmt.Errorf("failed to copy to temp file: %w", err)
	}

	// Close temp file before ffmpeg reads it
	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("failed to close temp file: %w", err)
	}

	// Try at 1 second first
	err = ctx.createThumbFromVideoFileAtTime(httpContext, tempPath, resultBuffer, 1)
	if httpContext.Err() != nil {
		return httpContext.Err()
	}
	if err == nil && resultBuffer.Len() > 0 {
		return nil
	}

	// If first attempt failed, try at 0 seconds
	resultBuffer.Reset()
	err = ctx.createThumbFromVideoFileAtTime(httpContext, tempPath, resultBuffer, 0)
	if err != nil {
		return fmt.Errorf("failed to create thumbnail from temp file: %w", err)
	}

	return nil
}

// createThumbFromVideoFileAtTime generates a thumbnail from a video file path at a specific time.
// Uses -ss before -i for fast seeking (only works reliably with file input, not stdin).
func (ctx *MahresourcesContext) createThumbFromVideoFileAtTime(
	httpContext context.Context,
	filePath string,
	resultBuffer *bytes.Buffer,
	secondsIn int,
) error {
	if err := ctx.requireFfmpeg(); err != nil {
		return fmt.Errorf("cannot create video thumbnail: %w", err)
	}

	// Construct ffmpeg command with -ss BEFORE -i for fast seeking
	cmd := exec.CommandContext(httpContext, ctx.Config.FfmpegPath,
		"-v", "error",
		"-threads", "2",
		"-ss", fmt.Sprintf("%d", secondsIn), // Seek BEFORE input (fast input seeking)
		"-protocol_whitelist", ffmpegLocalInputProtocols,
		"-i", filePath, // File input (enables seeking)
		"-an", "-sn", "-dn", // skip audio, subtitle, and data streams
		"-vframes", "1", // Grab one frame
		"-vf", "scale=640:-1", // Scale the image
		"-c:v", "mjpeg", // Encode to JPEG (faster than PNG)
		"-q:v", "3", // JPEG quality (lower = better, 2-5 is good)
		"-f", "image2pipe", // Output format
		"pipe:1", // Output to stdout
	)

	cmd.Stdout = resultBuffer

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 500 * time.Millisecond

	err := cmd.Run()
	if err != nil {
		if httpContext.Err() != nil {
			return httpContext.Err()
		}
		return ffmpegVideoError(fmt.Errorf("ffmpeg error: %w, stderr: %s", err, truncateStderr(stderr.String(), 500)), stderr.String())
	}

	return nil
}

// isOfficeDocument checks if the content type is a supported office document format.
func isOfficeDocument(contentType string) bool {
	officeTypes := []string{
		// Microsoft Office (OpenXML)
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",   // docx
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",         // xlsx
		"application/vnd.openxmlformats-officedocument.presentationml.presentation", // pptx
		// OpenDocument
		"application/vnd.oasis.opendocument.text",         // odt
		"application/vnd.oasis.opendocument.spreadsheet",  // ods
		"application/vnd.oasis.opendocument.presentation", // odp
		// Legacy Microsoft Office
		"application/msword",            // doc
		"application/vnd.ms-excel",      // xls
		"application/vnd.ms-powerpoint", // ppt
	}

	for _, t := range officeTypes {
		if contentType == t {
			return true
		}
	}
	return false
}

// findLibreOfficePath returns the path to the LibreOffice executable.
// It first checks the configured path, then looks for 'soffice' or 'libreoffice' in PATH.
func (ctx *MahresourcesContext) findLibreOfficePath() string {
	// Use configured path if provided
	if ctx.Config.LibreOfficePath != "" {
		return ctx.Config.LibreOfficePath
	}

	// Try to find in PATH
	if path, err := exec.LookPath("soffice"); err == nil {
		return path
	}
	if path, err := exec.LookPath("libreoffice"); err == nil {
		return path
	}

	return ""
}

// generateOfficeDocumentThumbnail generates a thumbnail from an office document using LibreOffice.
// Returns nil, nil if LibreOffice is not available.
func (ctx *MahresourcesContext) generateOfficeDocumentThumbnail(
	resource models.Resource,
	snap *thumbnailSnapshot,
	fs afero.Fs,
	width, height uint,
	httpContext context.Context,
) ([]byte, error) {
	libreOfficePath := ctx.findLibreOfficePath()
	if libreOfficePath == "" {
		// LibreOffice not available, skip silently
		return nil, nil
	}

	// Determine runTimeout based on default timeout and context's deadline
	runTimeout := officeDocumentThumbnailTimeout

	if deadline, ok := httpContext.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining < runTimeout {
			runTimeout = remaining
		}
	}

	var fileBytes []byte

	// Execute thumbnail generation with lock and timeout
	lockAcquired, err := ctx.locks.OfficeDocumentGenerationLock.RunWithLockTimeout(
		resource.ID,
		30*time.Second, // lockTimeout
		runTimeout,     // runTimeout
		func() error {
			// Bound LibreOffice itself with runTimeout so a stalled soffice
			// process is terminated promptly and releases locks.
			runCtx, cancelRun := context.WithTimeout(httpContext, runTimeout)
			defer cancelRun()

			// Open the source file from the filesystem
			file, openErr := fs.Open(resource.GetCleanLocation())
			if openErr != nil {
				return fmt.Errorf("failed to open office document: %w", openErr)
			}
			defer file.Close()

			select {
			case <-runCtx.Done():
				return runCtx.Err()
			default:
			}

			// Create temp directory for input and output
			tempDir, err := os.MkdirTemp("", "office-thumb-*")
			if err != nil {
				return fmt.Errorf("failed to create temp directory: %w", err)
			}
			defer os.RemoveAll(tempDir)

			// Determine file extension from original filename or content type
			ext := filepath.Ext(resource.GetCleanLocation())
			if ext == "" {
				ext = getOfficeExtension(resource.ContentType)
			}

			// Copy file to temp location (LibreOffice needs file path)
			tempFile := filepath.Join(tempDir, "input"+ext)
			dst, err := os.Create(tempFile)
			if err != nil {
				return fmt.Errorf("failed to create temp file: %w", err)
			}

			if _, err := io.Copy(dst, file); err != nil {
				dst.Close()
				return fmt.Errorf("failed to copy to temp file: %w", err)
			}
			dst.Close()

			select {
			case <-runCtx.Done():
				return runCtx.Err()
			default:
			}

			// Run LibreOffice to convert to PNG
			outputDir := filepath.Join(tempDir, "output")
			if err := os.MkdirAll(outputDir, 0755); err != nil {
				return fmt.Errorf("failed to create output directory: %w", err)
			}

			cmd := exec.CommandContext(runCtx, libreOfficePath,
				"--headless",
				"--convert-to", "png",
				"--outdir", outputDir,
				tempFile,
			)

			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			cmd.WaitDelay = 500 * time.Millisecond

			if err := cmd.Run(); err != nil {
				if httpContext.Err() != nil {
					return httpContext.Err()
				}
				if runCtx.Err() != nil {
					return runCtx.Err()
				}
				return fmt.Errorf("LibreOffice conversion failed: %w (stderr: %s)", err, truncateStderr(stderr.String(), 200))
			}

			select {
			case <-httpContext.Done():
				return httpContext.Err()
			default:
			}

			// Find the generated PNG file
			pngFiles, err := filepath.Glob(filepath.Join(outputDir, "*.png"))
			if err != nil || len(pngFiles) == 0 {
				return errors.New("LibreOffice did not generate a PNG file")
			}

			// Read the generated PNG
			pngData, err := os.ReadFile(pngFiles[0])
			if err != nil {
				return fmt.Errorf("failed to read generated PNG: %w", err)
			}

			// Decode and resize to requested dimensions
			img, _, err := image.Decode(bytes.NewReader(pngData))
			if err != nil {
				return fmt.Errorf("failed to decode generated PNG: %w", err)
			}

			// Persist a canonical (0,0) JPEG preview so subsequent thumbnail
			// sizes resize directly from DB without launching LibreOffice again.
			canonicalImg := img
			cb := canonicalImg.Bounds()
			if cb.Dx() > maxCustomThumbnailDimension || cb.Dy() > maxCustomThumbnailDimension {
				if cb.Dx() >= cb.Dy() {
					canonicalImg = resizeForThumbnail(canonicalImg, maxCustomThumbnailDimension, 0)
				} else {
					canonicalImg = resizeForThumbnail(canonicalImg, 0, maxCustomThumbnailDimension)
				}
			}
			var nullBuf bytes.Buffer
			if encErr := imaging.Encode(&nullBuf, canonicalImg, imaging.JPEG, imaging.JPEGQuality(90)); encErr == nil && nullBuf.Len() > 0 {
				nullPreview := &models.Preview{
					Data:        nullBuf.Bytes(),
					Width:       0,
					Height:      0,
					ContentType: "image/jpeg",
					ResourceId:  &resource.ID,
				}
				nb := canonicalImg.Bounds()
				if _, saveErr := ctx.publishCanonicalPreviewIfCurrent(snap, nullPreview, uint(nb.Dx()), uint(nb.Dy()), httpContext); saveErr != nil {
					log.Printf("Warning: failed to save office canonical thumbnail for resource %d: %v", resource.ID, saveErr)
				}
			}

			// Derive the first returned variant from canonicalImg so the first
			// request and subsequent requests (which resize from the canonical
			// (0,0) row) produce identical dimensions and hit the cache.
			resized, err := encodeResizedThumbnail(canonicalImg, width, height)
			if err != nil {
				return err
			}

			fileBytes = resized
			return nil
		},
	)

	if !lockAcquired {
		return nil, errors.New("failed to acquire office document generation lock")
	}

	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("office document thumbnail generation timed out")
		}
		return nil, fmt.Errorf("office document thumbnail generation error: %w", err)
	}

	return fileBytes, nil
}

// getOfficeExtension returns the file extension for a given office document content type.
func getOfficeExtension(contentType string) string {
	extensions := map[string]string{
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   ".docx",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
		"application/vnd.oasis.opendocument.text":                                   ".odt",
		"application/vnd.oasis.opendocument.spreadsheet":                            ".ods",
		"application/vnd.oasis.opendocument.presentation":                           ".odp",
		"application/msword":            ".doc",
		"application/vnd.ms-excel":      ".xls",
		"application/vnd.ms-powerpoint": ".ppt",
	}

	if ext, ok := extensions[contentType]; ok {
		return ext
	}
	return ".tmp"
}

func (ctx *MahresourcesContext) GetFsForStorageLocation(storageLocation *string) (afero.Fs, error) {
	if storageLocation != nil {
		altFs, ok := ctx.altFileSystems[*storageLocation]

		if !ok {
			return nil, fmt.Errorf("alt fs '%v' is not attached", *storageLocation)
		}

		return altFs, nil
	}

	return ctx.fs, nil
}

func (ctx *MahresourcesContext) RecalculateResourceDimensions(query *query_models.EntityIdQuery) error {
	var resource models.Resource

	if err := ctx.db.First(&resource, query.ID).Error; err != nil {
		return err
	}

	// This had no content-type check at all, so text, JSON and zero-byte
	// resources ran straight into the decoder and came back as a 500
	// (finding 10).
	if !resource.IsRasterImage() {
		return errNotRasterImage("dimension recalculation", resource.ContentType)
	}

	fs, storageErr := ctx.GetFsForStorageLocation(resource.StorageLocation)

	if storageErr != nil {
		return storageErr
	}

	file, openErr := fs.Open(resource.GetCleanLocation())

	if openErr != nil {
		return openErr
	}

	defer file.Close()

	img, _, err := image.Decode(file)

	if err != nil {
		return errUndecodableImage("dimension recalculation", resource.ContentType, err)
	}

	bounds := img.Bounds()

	return ctx.writeResourceDimensions(resource.ID, uint(bounds.Max.X), uint(bounds.Max.Y))
}

func (ctx *MahresourcesContext) SetResourceDimensions(resourceId uint, width, height uint) error {
	var resource models.Resource

	if err := ctx.db.First(&resource, resourceId).Error; err != nil {
		return err
	}

	return ctx.writeResourceDimensions(resource.ID, width, height)
}

// writeResourceDimensions writes width and height and no other column. The
// dimension writers read the whole resource first; saving that copy back
// would undo anything committed in between, a group delete's re-own included,
// leaving owner_id on a group that no longer exists. A resource deleted, or
// moved out of the caller's subtree, after that read matches no row here; that
// answers not found, as the read would have, not a success that stored nothing.
func (ctx *MahresourcesContext) writeResourceDimensions(id, width, height uint) error {
	result := ctx.db.Model(&models.Resource{}).Where("id = ?", id).
		Updates(map[string]any{"width": width, "height": height})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (ctx *MahresourcesContext) RotateResource(httpContext context.Context, resourceId uint, degrees int) error {
	// Acquire version lock to prevent concurrent version operations
	ctx.locks.VersionUploadLock.Acquire(resourceId)
	defer ctx.locks.VersionUploadLock.Release(resourceId)

	var resource models.Resource
	if err := ctx.db.First(&resource, resourceId).Error; err != nil {
		return err
	}

	// Gate on what we can actually decode, not on a bare "image/" prefix.
	// IsImage() also matches image/svg+xml, which reached the decoder below
	// and surfaced as a 500 carrying "image: unknown format" (finding 11).
	if !resource.IsRasterImage() {
		return errNotRasterImage("rotation", resource.ContentType)
	}

	// Use correct filesystem for this resource's storage location
	fs, err := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return err
	}

	f, err := fs.Open(resource.GetCleanLocation())
	if err != nil {
		return err
	}
	srcBytes, readErr := io.ReadAll(f)
	f.Close()
	if readErr != nil {
		return fmt.Errorf("failed to read source image: %w", readErr)
	}

	img, format, decodeErr := decodeFirstFrame(srcBytes)
	if decodeErr != nil {
		// Same fallback CropResource uses, so the allowlist above can honestly
		// include the formats Go has no native decoder for (HEIC, AVIF, …).
		fallbackImg, fbErr := ctx.decodeImageWithFallback(httpContext, bytes.NewReader(srcBytes), resource.ContentType)
		if fbErr != nil {
			return errUndecodableImage("rotation", resource.ContentType, decodeErr)
		}
		img = fallbackImg
		format = decodeFallbackFormat
	}

	// The new file has no EXIF, so the turn starts from the picture as it is shown.
	img = makeUpright(img, exifOrientation(srcBytes))

	rotatedImage := transform.Rotate(img, float64(degrees), &transform.RotationOptions{ResizeBounds: true})

	// Preserve the source format. This used to be an unconditional
	// imgio.JPEGEncoder(100), so rotating a 1.4 KB transparent PNG produced a
	// 10 KB JPEG with its alpha channel flattened onto black (finding 12).
	encoded, encodeErr := encodeInSourceFormat(rotatedImage, format)
	if encodeErr != nil {
		return fmt.Errorf("failed to encode rotated image: %w", encodeErr)
	}

	// Create a new version with the rotated content instead of overwriting in place.
	// This preserves the original, updates the hash, and respects the versioning system.
	rotatedBytes := encoded.Data
	hash := computeSHA1(rotatedBytes)
	contentType := detectContentType(rotatedBytes)
	width, height := getDimensionsFromContent(rotatedBytes, contentType)
	// Take the extension from the format we just encoded, never from the
	// resource's name: getExtensionFromFilename prefers path.Ext(name), so a
	// re-encoded "foo.png" kept a .png path while holding JPEG bytes.
	location := buildVersionResourcePath(hash, encoded.Ext)

	// Store the rotated file (deduplication: skip if already exists)
	if exists, _ := afero.Exists(ctx.fs, location); !exists {
		if err := ctx.storeVersionFile(location, rotatedBytes); err != nil {
			return err
		}
	}

	// Ensure resource has versions (lazy migration)
	// One transaction covers every write below. The lazy v1 back-fill used to
	// run on ctx.db, outside it, so a failure while writing the new version
	// left that back-fill committed on its own — inventing a version history
	// for a transform that never happened.
	tx := ctx.db.Begin()
	if tx.Error != nil {
		return tx.Error
	}

	var versionCount int64
	if err := tx.Model(&models.ResourceVersion{}).Where("resource_id = ?", resourceId).Count(&versionCount).Error; err != nil {
		tx.Rollback()
		return err
	}
	if versionCount == 0 {
		v1 := models.ResourceVersion{
			ResourceID:      resourceId,
			VersionNumber:   1,
			Hash:            resource.Hash,
			HashType:        resource.HashType,
			FileSize:        resource.FileSize,
			ContentType:     resource.ContentType,
			Width:           resource.Width,
			Height:          resource.Height,
			Location:        resource.Location,
			StorageLocation: resource.StorageLocation,
			Comment:         "Original (before rotation)",
		}
		if err := tx.Create(&v1).Error; err != nil {
			tx.Rollback()
			return fmt.Errorf("failed to create initial version: %w", err)
		}
	}

	// Get next version number
	var maxVersion int
	if err := tx.Model(&models.ResourceVersion{}).Where("resource_id = ?", resourceId).Select("COALESCE(MAX(version_number), 0)").Scan(&maxVersion).Error; err != nil {
		tx.Rollback()
		return err
	}

	version := models.ResourceVersion{
		ResourceID:    resourceId,
		VersionNumber: maxVersion + 1,
		Hash:          hash,
		HashType:      "SHA1",
		FileSize:      int64(len(rotatedBytes)),
		ContentType:   contentType,
		Width:         width,
		Height:        height,
		Location:      location,
		Comment:       fmt.Sprintf("Rotated %d degrees", degrees) + encoded.Note,
	}

	if err := tx.Create(&version).Error; err != nil {
		tx.Rollback()
		return err
	}

	resourceUpdates := map[string]interface{}{
		"current_version_id": version.ID,
		"hash":               version.Hash,
		"hash_type":          version.HashType,
		"location":           version.Location,
		"storage_location":   version.StorageLocation,
		"content_type":       version.ContentType,
		"width":              version.Width,
		"height":             version.Height,
		"file_size":          version.FileSize,
	}
	if err := tx.Model(&models.Resource{}).Where("id = ?", resourceId).Updates(resourceUpdates).Error; err != nil {
		tx.Rollback()
		return err
	}

	// Delete cached thumbnails
	if err := tx.Where("resource_id = ?", resourceId).Delete(&models.Preview{}).Error; err != nil {
		tx.Rollback()
		return err
	}

	if err := tx.Commit().Error; err != nil {
		return err
	}

	ctx.OnResourceFileChanged(resourceId)

	return nil
}

// croppedImage is the output of the shared crop pipeline: the re-encoded
// rectangle plus the source resource it was taken from. Both crop modes (new
// version, new resource) produce one of these and then diverge on where it is
// stored.
type croppedImage struct {
	source models.Resource
	data   []byte
	ext    string
	// note explains a format change ("re-encoded as PNG"), appended to the
	// version comment or the new resource's description.
	note string
}

// cropResourceImage validates the rectangle, decodes the resource's current
// image, crops it and re-encodes it. Source format is preserved where an
// encoder is available (JPEG, PNG); GIF and WebP sources are re-encoded as PNG
// because we have no encoder for them and quantizing GIF output would hurt
// quality. Animation is dropped.
//
// The caller owns locks.VersionUploadLock: the version path holds it across the
// write too, the new-resource path only needs it for this read.
func (ctx *MahresourcesContext) cropResourceImage(
	httpContext context.Context,
	resourceId uint,
	x, y, width, height int,
) (*croppedImage, error) {
	if width <= 0 {
		return nil, errors.New("crop width must be positive")
	}
	if height <= 0 {
		return nil, errors.New("crop height must be positive")
	}
	if x < 0 || y < 0 {
		return nil, errors.New("crop origin must be non-negative")
	}

	var resource models.Resource
	if err := ctx.db.First(&resource, resourceId).Error; err != nil {
		return nil, err
	}

	// Gate on what the pipeline can decode, exactly as rotate and dimension
	// recalculation do. This used to be `!resource.IsImage()` — a bare "image/"
	// prefix test — returning a bare "resource is not an image", which
	// statusCodeForError could not classify, so cropping a text, JSON, PDF,
	// video or audio resource answered HTTP 500. Findings 10 and 11 closed that
	// class on the other two pixel endpoints and left it open on this one; the
	// Phase 3 sweep over all three found it.
	if !resource.IsRasterImage() {
		return nil, errNotRasterImage("cropping", resource.ContentType)
	}

	fs, err := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return nil, err
	}

	f, err := fs.Open(resource.GetCleanLocation())
	if err != nil {
		return nil, err
	}
	srcBytes, readErr := io.ReadAll(f)
	f.Close()
	if readErr != nil {
		return nil, fmt.Errorf("failed to read source image: %w", readErr)
	}
	if len(srcBytes) == 0 {
		return nil, errUndecodableImage("cropping", resource.ContentType,
			fmt.Errorf("the stored file at %q is empty (recorded size %d)", resource.GetCleanLocation(), resource.FileSize))
	}

	img, format, decodeErr := decodeFirstFrame(srcBytes)
	if decodeErr != nil {
		// Fall back to ImageMagick for formats Go doesn't handle natively
		// (HEIC, AVIF, etc.) — same path used by the thumbnail pipeline.
		fallbackImg, fbErr := ctx.decodeImageWithFallback(httpContext, bytes.NewReader(srcBytes), resource.ContentType)
		if fbErr != nil {
			return nil, errUndecodableImage("cropping", resource.ContentType,
				fmt.Errorf("source is %d bytes: %w", len(srcBytes), decodeErr))
		}
		img = fallbackImg
		format = decodeFallbackFormat
	}

	// The rectangle was drawn on the picture as it is shown, and the new file has
	// no EXIF.
	img = makeUpright(img, exifOrientation(srcBytes))

	bounds := img.Bounds()
	imgW, imgH := bounds.Dx(), bounds.Dy()
	if x+width > imgW || y+height > imgH {
		return nil, fmt.Errorf(
			"crop rectangle must be within image bounds (image is %dx%d, requested %d,%d %dx%d)",
			imgW, imgH, x, y, width, height,
		)
	}

	// imaging.Crop uses absolute coordinates from the image origin; translate
	// from (x, y, w, h) relative to the image bounds' top-left.
	cropRect := image.Rect(bounds.Min.X+x, bounds.Min.Y+y, bounds.Min.X+x+width, bounds.Min.Y+y+height)
	cropped := imaging.Crop(img, cropRect)

	encoded, encodeErr := encodeInSourceFormat(cropped, format)
	if encodeErr != nil {
		return nil, fmt.Errorf("failed to encode cropped image: %w", encodeErr)
	}

	return &croppedImage{
		source: resource,
		data:   encoded.Data,
		ext:    encoded.Ext,
		note:   encoded.Note,
	}, nil
}

// CropResource crops the resource's current image to the given rectangle
// (in the pixel coordinates of the upright image, as a browser shows it) and stores the result
// as a new ResourceVersion that becomes the current version.
func (ctx *MahresourcesContext) CropResource(
	httpContext context.Context,
	resourceId uint,
	x, y, width, height int,
	userComment string,
) error {
	// Serialize per-resource version operations.
	ctx.locks.VersionUploadLock.Acquire(resourceId)
	defer ctx.locks.VersionUploadLock.Release(resourceId)

	crop, err := ctx.cropResourceImage(httpContext, resourceId, x, y, width, height)
	if err != nil {
		return err
	}
	resource := crop.source
	outExt := crop.ext
	formatNote := crop.note

	croppedBytes := crop.data
	hash := computeSHA1(croppedBytes)
	contentType := detectContentType(croppedBytes)
	outW, outH := getDimensionsFromContent(croppedBytes, contentType)
	location := buildVersionResourcePath(hash, outExt)

	if exists, _ := afero.Exists(ctx.fs, location); !exists {
		if err := ctx.storeVersionFile(location, croppedBytes); err != nil {
			return err
		}
	}

	// Lazy migration: materialize v1 if this resource was created before the
	// versioning system existed.
	// One transaction covers every write below. The lazy v1 back-fill used to
	// run on ctx.db, outside it, so a failure while writing the new version
	// left that back-fill committed on its own — inventing a version history
	// for a transform that never happened.
	tx := ctx.db.Begin()
	if tx.Error != nil {
		return tx.Error
	}

	var versionCount int64
	if err := tx.Model(&models.ResourceVersion{}).Where("resource_id = ?", resourceId).Count(&versionCount).Error; err != nil {
		tx.Rollback()
		return err
	}
	if versionCount == 0 {
		v1 := models.ResourceVersion{
			ResourceID:      resourceId,
			VersionNumber:   1,
			Hash:            resource.Hash,
			HashType:        resource.HashType,
			FileSize:        resource.FileSize,
			ContentType:     resource.ContentType,
			Width:           resource.Width,
			Height:          resource.Height,
			Location:        resource.Location,
			StorageLocation: resource.StorageLocation,
			Comment:         "Original (before crop)",
		}
		if err := tx.Create(&v1).Error; err != nil {
			tx.Rollback()
			return fmt.Errorf("failed to create initial version: %w", err)
		}
	}

	var maxVersion int
	if err := tx.Model(&models.ResourceVersion{}).Where("resource_id = ?", resourceId).Select("COALESCE(MAX(version_number), 0)").Scan(&maxVersion).Error; err != nil {
		tx.Rollback()
		return err
	}

	comment := strings.TrimSpace(userComment)
	if comment == "" {
		comment = fmt.Sprintf("Cropped to %d×%d", outW, outH)
	}
	comment += formatNote

	version := models.ResourceVersion{
		ResourceID:    resourceId,
		VersionNumber: maxVersion + 1,
		Hash:          hash,
		HashType:      "SHA1",
		FileSize:      int64(len(croppedBytes)),
		ContentType:   contentType,
		Width:         outW,
		Height:        outH,
		Location:      location,
		Comment:       comment,
	}

	if err := tx.Create(&version).Error; err != nil {
		tx.Rollback()
		return err
	}

	resourceUpdates := map[string]interface{}{
		"current_version_id": version.ID,
		"hash":               version.Hash,
		"hash_type":          version.HashType,
		"location":           version.Location,
		"storage_location":   version.StorageLocation,
		"content_type":       version.ContentType,
		"width":              version.Width,
		"height":             version.Height,
		"file_size":          version.FileSize,
	}
	if err := tx.Model(&models.Resource{}).Where("id = ?", resourceId).Updates(resourceUpdates).Error; err != nil {
		tx.Rollback()
		return err
	}

	if err := tx.Where("resource_id = ?", resourceId).Delete(&models.Preview{}).Error; err != nil {
		tx.Rollback()
		return err
	}

	if err := tx.Commit().Error; err != nil {
		return err
	}

	ctx.OnResourceFileChanged(resourceId)

	return nil
}

// CropResourceToNewResource crops the resource's current image to the given
// rectangle and stores the result as a brand-new Resource, leaving the source
// completely untouched — no version, no hash change, no thumbnail invalidation.
// This is the "extract" case: lifting a face out of a group photo or a panel out
// of a scan, where the original has to survive.
//
// The cropped bytes go through the ordinary AddResource upload path rather than
// a hand-rolled insert, so the new resource gets the resource-create plugin
// hooks, resource-category detection, its v1 ResourceVersion, creator
// attribution and search-cache invalidation for free. A crop whose bytes already
// exist is refused with a *ResourceExistsError naming the resource that holds
// them — see the collision comment below for why this path checks that itself
// rather than leaving it to AddResource.
//
// Owner, groups, tags and resource category carry over from the source. Owner and
// groups are not merely a convenience: they keep a group-scoped principal's crop
// inside the subtree it is allowed to see.
func (ctx *MahresourcesContext) CropResourceToNewResource(
	httpContext context.Context,
	resourceId uint,
	x, y, width, height int,
	userComment string,
) (*models.Resource, error) {
	// The source's version lock is held only for the read: nothing below writes
	// to the source, and AddResource takes its own locks. Holding it across the
	// upload would block unrelated version work on the source for no reason.
	crop, err := func() (*croppedImage, error) {
		ctx.locks.VersionUploadLock.Acquire(resourceId)
		defer ctx.locks.VersionUploadLock.Release(resourceId)
		return ctx.cropResourceImage(httpContext, resourceId, x, y, width, height)
	}()
	if err != nil {
		return nil, err
	}
	source := crop.source

	baseName := derivedBaseName(source)
	name := TrimEntityName(baseName + " (cropped)")
	fileName := baseName + "-cropped" + crop.ext

	description := fmt.Sprintf("Cropped from %s (#%d) at %d,%d %d×%d", source.Name, source.ID, x, y, width, height)
	if crop.note != "" {
		// crop.note already reads as a sentence fragment (", re-encoded as PNG").
		description += crop.note
	}
	if comment := strings.TrimSpace(userComment); comment != "" {
		description += "\n\n" + comment
	}

	return ctx.addDerivedResource(source, crop.data, fileName, name, description)
}

// derivedBaseName is the source's name without its extension, the stem the
// names of a crop or a saved frame are built from.
func derivedBaseName(source models.Resource) string {
	baseName := strings.TrimSuffix(source.Name, filepath.Ext(source.Name))
	if strings.TrimSpace(baseName) == "" {
		baseName = fmt.Sprintf("resource-%d", source.ID)
	}
	return baseName
}

// addDerivedResource stores bytes made from source (a crop, a video frame) as a
// new Resource. Owner, groups, tags, resource category and storage location
// carry over from the source. Owner and groups are not merely a convenience:
// they keep a group-scoped principal's result inside the subtree it is allowed
// to see, and the groups are read through the scoped handle, so only the ones
// the caller can see carry over.
func (ctx *MahresourcesContext) addDerivedResource(source models.Resource, data []byte, fileName, name, description string) (*models.Resource, error) {
	var groups []models.Group
	if err := ctx.db.Model(&source).Association("Groups").Find(&groups); err != nil {
		return nil, err
	}
	var tags []models.Tag
	if err := ctx.db.Model(&source).Association("Tags").Find(&tags); err != nil {
		return nil, err
	}
	groupIDs := make([]uint, 0, len(groups))
	for _, g := range groups {
		groupIDs = append(groupIDs, g.ID)
	}
	tagIDs := make([]uint, 0, len(tags))
	for _, t := range tags {
		tagIDs = append(tagIDs, t.ID)
	}

	// AddResource's collision handling is written for uploads: when the colliding
	// resource has a *different* owner it files that resource into the caller's
	// owner group and hands it back with no error. For a derived image that is
	// wrong twice over — the caller asked to create something, so it would be told "saved as
	// a new resource" about a resource that predates the request, and an
	// unrelated resource would quietly gain a group it was never meant to be in.
	// Answer the collision here instead.
	//
	// This closes the ordinary case, not the race: two byte-identical crops of
	// differently-owned sources in flight at once can both pass this check, and
	// the one AddResource serializes second still takes that branch. Closing it
	// would mean holding the same per-hash lock AddResource takes, which is not
	// re-entrant. The check is also principal-scoped, so a scoped caller does not
	// see — and will not be refused by — a match outside its subtree.
	hash := computeSHA1(data)
	var existing models.Resource
	switch err := ctx.db.Select("id").Where("hash = ?", hash).First(&existing).Error; {
	case err == nil:
		return nil, &ResourceExistsError{ResourceID: existing.ID, Reason: ReasonSameParent}
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return nil, err
	}

	creator := &query_models.ResourceCreator{
		ResourceQueryBase: query_models.ResourceQueryBase{
			Name:               name,
			Description:        description,
			Groups:             groupIDs,
			Tags:               tagIDs,
			ResourceCategoryId: source.ResourceCategoryId,
		},
	}
	if source.OwnerId != nil {
		creator.OwnerId = *source.OwnerId
	}
	// Keep the result on whatever filesystem the source lives on, so cropping an
	// alt-fs resource doesn't silently relocate its output to the default one.
	if source.StorageLocation != nil {
		creator.PathName = *source.StorageLocation
	}

	return ctx.AddResource(io.NopCloser(bytes.NewReader(data)), fileName, creator)
}

// SaveVideoFrameAsResource stores one frame of a video or an animated image as a
// new image Resource, leaving the source untouched. The caller supplies the
// frame's pixels (the lightbox draws the paused <video>, or the composited
// animation frame, onto a canvas) rather than the server extracting it with
// ffmpeg: a paused player sits between two frame timestamps and `ffmpeg -ss`
// returns the first frame at or after the time it is given, so a server-side
// extraction usually saved the frame after the one on screen. A video's frame is
// named by its time in seconds, an animation's by its 1-based frame index (which
// only names the result: the server does not check it against the animation).
//
// The source is read through the caller's scoped handle, so a group-scoped
// principal can only save frames of what it can see. source.VersionID captures
// from one of the resource's historical versions; its content type, not the
// resource's current one, decides what the source is. Everything else, the
// carry-over and the duplicate refusal, is the crop-as-new-resource path.
func (ctx *MahresourcesContext) SaveVideoFrameAsResource(
	resourceId uint,
	frameSource query_models.FrameSource,
	frame io.Reader,
	userComment string,
) (*models.Resource, error) {
	var source models.Resource
	if err := ctx.db.First(&source, resourceId).Error; err != nil {
		return nil, err
	}

	sourceType := source.ContentType
	if frameSource.VersionID != 0 {
		version, err := ctx.GetVersion(frameSource.VersionID)
		if err != nil {
			return nil, err
		}
		if version.ResourceID != source.ID {
			return nil, errors.New("the version must be one of this resource's versions")
		}
		sourceType = version.ContentType
	}

	var label, fileLabel, description string
	switch {
	case strings.HasPrefix(sourceType, "video/"):
		if frameSource.TimeInvalid {
			return nil, errors.New("frame time must be a number of seconds")
		}
		if !frameSource.HasTime {
			return nil, errors.New("frame time is required for a video")
		}
		if frameSource.HasFrameIndex {
			return nil, errors.New("frameIndex cannot be used with a video; send time")
		}
		timeSeconds := frameSource.TimeSeconds
		if math.IsNaN(timeSeconds) || math.IsInf(timeSeconds, 0) || timeSeconds < 0 {
			return nil, errors.New("frame time must be a non-negative number of seconds")
		}
		label, fileLabel = formatFrameTime(timeSeconds)
		description = fmt.Sprintf("Frame at %s of %s (#%d)", label, source.Name, source.ID)
	case isAnimatedImageContentType(sourceType):
		if !frameSource.HasFrameIndex || frameSource.FrameIndex < 1 || frameSource.FrameIndex > maxFrameIndex {
			return nil, fmt.Errorf("frameIndex must be a number from 1 to %d for an animated image", maxFrameIndex)
		}
		label = strconv.Itoa(frameSource.FrameIndex)
		fileLabel = label
		description = fmt.Sprintf("Frame %s of %s (#%d)", label, source.Name, source.ID)
	default:
		return nil, fmt.Errorf("the source resource must be a video or an animated image, but its content type is %q", sourceType)
	}

	// Bounded independently of the upload limit, which may be unlimited: the
	// bytes are held in memory, and AddResource decodes every pixel. An 8K frame
	// is 33 megapixels and well under both caps.
	data, err := io.ReadAll(io.LimitReader(frame, maxVideoFrameBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxVideoFrameBytes {
		return nil, fmt.Errorf("the frame must be at most %d MB", maxVideoFrameBytes>>20)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("the frame must be a PNG or JPEG image")
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxVideoFramePixels {
		return nil, fmt.Errorf("the frame must be at most %d pixels", maxVideoFramePixels)
	}
	ext := ".png"
	if format == "jpeg" {
		ext = ".jpg"
	}

	baseName := derivedBaseName(source)
	name := TrimEntityName(baseName + " (frame " + label + ")")
	fileName := baseName + "-frame-" + fileLabel + ext

	if comment := strings.TrimSpace(userComment); comment != "" {
		description += "\n\n" + comment
	}

	return ctx.addDerivedResource(source, data, fileName, name, description)
}

// Caps on a saved video frame: 256 MB of encoded bytes and 16384×16384 pixels.
const (
	maxVideoFrameBytes  = 256 << 20
	maxVideoFramePixels = 16384 * 16384
	// maxFrameIndex bounds the 1-based index that names a frame saved from an animated image.
	maxFrameIndex = 100000
)

// isAnimatedImageContentType reports the types the viewer can step through frame by frame: GIF,
// WebP, AVIF and APNG (stored as image/vnd.mozilla.apng, or image/apng).
func isAnimatedImageContentType(contentType string) bool {
	switch models.BaseContentType(contentType) {
	case "image/gif", "image/webp", "image/avif", "image/apng", "image/vnd.mozilla.apng":
		return true
	}
	return false
}

// formatFrameTime renders a position in a video to the millisecond, once for
// reading ("1:23.457", "1:02:03.040") and once for a file name, which cannot
// hold a colon on every filesystem ("1m23.457s", "1h02m03.040s").
func formatFrameTime(seconds float64) (label, fileLabel string) {
	ms := int64(math.Round(seconds * 1000))
	h, m, s, frac := ms/3_600_000, ms/60_000%60, ms/1000%60, ms%1000
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d.%03d", h, m, s, frac), fmt.Sprintf("%dh%02dm%02d.%03ds", h, m, s, frac)
	}
	return fmt.Sprintf("%d:%02d.%03d", m, s, frac), fmt.Sprintf("%dm%02d.%03ds", m, s, frac)
}

// TrimVideo trims a video resource to the given time range and stores the result
// as a new ResourceVersion, following the same pattern as CropResource for images.
// ErrFfmpegUnavailable is returned by the video operations when no ffmpeg was
// configured and none was auto-detected on PATH, so Config.FfmpegPath is empty.
//
// A typed sentinel rather than a message, because statusCodeForError matches
// typed refusals before it scans wording, and the natural phrasing for this
// ("ffmpeg not found") contains "not found" -- which that scan answers with
// 404, telling the caller their resource does not exist when what is actually
// missing is a binary on the server.
var ErrFfmpegUnavailable = errors.New("ffmpeg is not available on this server; install ffmpeg on PATH or start the server with -ffmpeg-path")

// requireFfmpeg refuses an operation that would otherwise reach
// exec.CommandContext with an empty name. Note that ffprobePath degrades to the
// bare name "ffprobe" when nothing is configured, so it fails with something
// legible on its own; the ffmpeg path has no such fallback.
func (ctx *MahresourcesContext) requireFfmpeg() error {
	if ctx.Config.FfmpegPath == "" {
		return ErrFfmpegUnavailable
	}
	return nil
}

// trimVideoBytes cuts a clip out of a video and returns the encoded MP4.
//
// Extracted so the two things that can be done with a clip -- replace the
// resource's current content (TrimVideo) and file it as a new resource
// (TrimVideoToNewResource) -- share one definition of what "the clip" is. The
// caller has already validated the times and confirmed ffmpeg is available.
func (ctx *MahresourcesContext) trimVideoBytes(httpContext context.Context, resource *models.Resource, start string, seconds float64) ([]byte, error) {
	fs, err := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return nil, err
	}

	// Determine if we can use a local file path (fast seeking) or need stdin fallback
	localPath, isLocal := resolveLocalFilePath(fs, resource.GetCleanLocation())

	// Pass the clip length to ffmpeg as -t (duration) rather than -to (end time).
	duration := fmt.Sprintf("%.3f", seconds)

	var outBuf bytes.Buffer
	var trimErr error

	if isLocal {
		trimErr = ctx.trimVideoFile(httpContext, localPath, start, duration, &outBuf)
	} else {
		trimErr = ctx.trimVideoReader(httpContext, fs, resource.GetCleanLocation(), start, duration, &outBuf)
	}

	if trimErr != nil {
		return nil, fmt.Errorf("failed to trim video: %w", trimErr)
	}
	if outBuf.Len() == 0 {
		return nil, errors.New("ffmpeg produced no output")
	}
	return outBuf.Bytes(), nil
}

func (ctx *MahresourcesContext) TrimVideo(
	httpContext context.Context,
	resourceId uint,
	start, end, comment string,
) error {
	startSec, endSec, err := parseTrimRange(start, end)
	if err != nil {
		return err
	}

	// Checked here on purpose: below the time validation, so a caller who sent a
	// bad range is told that whatever the server has installed, and above the
	// lock and the resource read, so a request that cannot succeed neither reads
	// the resource nor holds that resource's version lock while failing.
	if err := ctx.requireFfmpeg(); err != nil {
		return fmt.Errorf("cannot trim video: %w", err)
	}

	// Serialize per-resource version operations
	ctx.locks.VersionUploadLock.Acquire(resourceId)
	defer ctx.locks.VersionUploadLock.Release(resourceId)

	var resource models.Resource
	if err := ctx.db.First(&resource, resourceId).Error; err != nil {
		return err
	}

	if !resource.IsVideo() {
		return errors.New("resource must be a video")
	}

	trimmedBytes, err := ctx.trimVideoBytes(httpContext, &resource, start, endSec-startSec)
	if err != nil {
		return err
	}

	// ffmpeg always transcodes to an MP4 container (libx264/aac, -f mp4), so the
	// output extension and content type are MP4 regardless of the source format.
	// Storing them with the original (e.g. .webm) extension would serve MP4 bytes
	// under a mismatched content type and break playback/downloads.
	ext := ".mp4"
	contentType := "video/mp4"

	hash := computeSHA1(trimmedBytes)
	location := buildVersionResourcePath(hash, ext)

	if exists, _ := afero.Exists(ctx.fs, location); !exists {
		if err := ctx.storeVersionFile(location, trimmedBytes); err != nil {
			return err
		}
	}

	// Lazy migration: materialize v1 if this resource predates versioning
	// One transaction covers every write below. The lazy v1 back-fill used to
	// run on ctx.db, outside it, so a failure while writing the new version
	// left that back-fill committed on its own — inventing a version history
	// for a transform that never happened.
	tx := ctx.db.Begin()
	if tx.Error != nil {
		return tx.Error
	}

	var versionCount int64
	if err := tx.Model(&models.ResourceVersion{}).Where("resource_id = ?", resourceId).Count(&versionCount).Error; err != nil {
		tx.Rollback()
		return err
	}
	if versionCount == 0 {
		v1 := models.ResourceVersion{
			ResourceID:      resourceId,
			VersionNumber:   1,
			Hash:            resource.Hash,
			HashType:        resource.HashType,
			FileSize:        resource.FileSize,
			ContentType:     resource.ContentType,
			Width:           resource.Width,
			Height:          resource.Height,
			Location:        resource.Location,
			StorageLocation: resource.StorageLocation,
			Comment:         "Original (before trim)",
		}
		if err := tx.Create(&v1).Error; err != nil {
			tx.Rollback()
			return fmt.Errorf("failed to create initial version: %w", err)
		}
	}

	var maxVersion int
	if err := tx.Model(&models.ResourceVersion{}).Where("resource_id = ?", resourceId).
		Select("COALESCE(MAX(version_number), 0)").Scan(&maxVersion).Error; err != nil {
		tx.Rollback()
		return err
	}

	versionComment := strings.TrimSpace(comment)
	if versionComment == "" {
		versionComment = fmt.Sprintf("Trimmed from %s to %s", start, end)
	}

	version := models.ResourceVersion{
		ResourceID:    resourceId,
		VersionNumber: maxVersion + 1,
		Hash:          hash,
		HashType:      "SHA1",
		FileSize:      int64(len(trimmedBytes)),
		ContentType:   contentType,
		Width:         resource.Width,
		Height:        resource.Height,
		Location:      location,
		Comment:       versionComment,
	}

	if err := tx.Create(&version).Error; err != nil {
		tx.Rollback()
		return err
	}

	resourceUpdates := map[string]interface{}{
		"current_version_id": version.ID,
		"hash":               version.Hash,
		"hash_type":          version.HashType,
		"location":           version.Location,
		"storage_location":   version.StorageLocation,
		"content_type":       version.ContentType,
		"width":              version.Width,
		"height":             version.Height,
		"file_size":          version.FileSize,
	}
	if err := tx.Model(&models.Resource{}).Where("id = ?", resourceId).
		Updates(resourceUpdates).Error; err != nil {
		tx.Rollback()
		return err
	}

	if err := tx.Where("resource_id = ?", resourceId).Delete(&models.Preview{}).Error; err != nil {
		tx.Rollback()
		return err
	}

	if err := tx.Commit().Error; err != nil {
		return err
	}

	ctx.OnResourceFileChanged(resourceId)

	return nil
}

// parseTimeToSeconds parses a time string (e.g. "90", "1.5", "1:30", "00:01:30") into seconds.
// parseTrimRange validates a clip's endpoints and returns them in seconds.
//
// Shared so the two entry points cannot drift on what a valid range is: one of
// them refusing a negative start while the other accepted it would be a
// difference nobody would notice until ffmpeg produced something strange.
func parseTrimRange(start, end string) (startSec, endSec float64, err error) {
	if start == "" {
		return 0, 0, errors.New("start time is required")
	}
	if end == "" {
		return 0, 0, errors.New("end time is required")
	}
	if startSec, err = parseTimeToSeconds(start); err != nil {
		return 0, 0, fmt.Errorf("invalid start time %q: %w", start, err)
	}
	if endSec, err = parseTimeToSeconds(end); err != nil {
		return 0, 0, fmt.Errorf("invalid end time %q: %w", end, err)
	}
	if startSec < 0 {
		return 0, 0, fmt.Errorf("start time cannot be negative: %s", start)
	}
	if endSec <= startSec {
		return 0, 0, fmt.Errorf("end time (%s) must be after start time (%s)", end, start)
	}
	return startSec, endSec, nil
}

func parseTimeToSeconds(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty time string")
	}

	// Try HH:MM:SS or MM:SS format first
	if strings.Contains(s, ":") {
		parts := strings.Split(s, ":")
		if len(parts) < 2 || len(parts) > 3 {
			return 0, fmt.Errorf("invalid time format %q (expected HH:MM:SS, MM:SS, or seconds)", s)
		}
		if len(parts) == 3 {
			h, err1 := strconv.ParseFloat(parts[0], 64)
			m, err2 := strconv.ParseFloat(parts[1], 64)
			sec, err3 := strconv.ParseFloat(parts[2], 64)
			if err1 != nil || err2 != nil || err3 != nil {
				return 0, fmt.Errorf("time must be a valid HH:MM:SS duration, got %q", s)
			}
			return h*3600 + m*60 + sec, nil
		}
		// MM:SS
		m, err1 := strconv.ParseFloat(parts[0], 64)
		sec, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 != nil || err2 != nil {
			return 0, fmt.Errorf("time must be a valid MM:SS duration, got %q", s)
		}
		return m*60 + sec, nil
	}

	// Plain seconds
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("time must be a valid duration, got %q", s)
	}
	return f, nil
}

// trimVideoFile trims a video using a local file path with re-encoding.
// Stream copy (-c copy) is unreliable for accurate trimming due to keyframe
// alignment issues, so we always re-encode with a fast preset.
func (ctx *MahresourcesContext) trimVideoFile(
	httpContext context.Context,
	filePath, start, duration string,
	outBuf *bytes.Buffer,
) error {
	cmd := exec.CommandContext(httpContext, ctx.Config.FfmpegPath,
		"-y",
		"-ss", start,
		"-protocol_whitelist", ffmpegLocalInputProtocols,
		"-i", filePath,
		"-t", duration,
		"-c:v", "libx264",
		"-preset", "fast",
		"-crf", "23",
		"-c:a", "aac",
		"-movflags", "frag_keyframe+empty_moov",
		"-f", "mp4",
		"pipe:1",
	)

	var stderr bytes.Buffer
	cmd.Stdout = outBuf
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if httpContext.Err() != nil {
			return httpContext.Err()
		}
		return fmt.Errorf("ffmpeg error: %w (stderr: %s)", err, truncateStderr(stderr.String(), 500))
	}

	return nil
}

// trimVideoReader trims a video from an afero filesystem reader (stdin-based ffmpeg).
func (ctx *MahresourcesContext) trimVideoReader(
	httpContext context.Context,
	fs afero.Fs,
	location, start, duration string,
	outBuf *bytes.Buffer,
) error {
	select {
	case <-httpContext.Done():
		return httpContext.Err()
	default:
	}

	file, err := fs.Open(location)
	if err != nil {
		return fmt.Errorf("failed to open video file: %w", err)
	}
	defer file.Close()

	cmd := exec.CommandContext(httpContext, ctx.Config.FfmpegPath,
		"-y",
		"-protocol_whitelist", ffmpegPipeInputProtocols,
		"-i", "pipe:0",
		"-ss", start,
		"-t", duration,
		"-c:v", "libx264",
		"-preset", "fast",
		"-crf", "23",
		"-c:a", "aac",
		"-movflags", "frag_keyframe+empty_moov",
		"-f", "mp4",
		"pipe:1",
	)

	cmd.Stdin = file
	cmd.Stdout = outBuf
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if httpContext.Err() != nil {
			return httpContext.Err()
		}
		return fmt.Errorf("ffmpeg error: %w (stderr: %s)", err, truncateStderr(stderr.String(), 500))
	}

	return nil
}

// ffprobePath derives the ffprobe binary path from the configured ffmpeg path.
// It only rewrites the basename, so a path like "/opt/ffmpeg-6.0/bin/ffmpeg"
// resolves to "/opt/ffmpeg-6.0/bin/ffprobe" rather than mangling a parent dir.
func (ctx *MahresourcesContext) ffprobePath() string {
	if ctx.Config.FfmpegPath == "" || ctx.Config.FfmpegPath == "ffmpeg" {
		return "ffprobe"
	}
	dir, base := filepath.Split(ctx.Config.FfmpegPath)
	return dir + strings.Replace(base, "ffmpeg", "ffprobe", 1)
}

// ProbeVideoDuration returns the duration of a video resource in seconds.
// Uses ffprobe to probe the file. Returns 0 and an error if the resource
// is not a video or probing fails.
func (ctx *MahresourcesContext) ProbeVideoDuration(resourceId uint) (float64, error) {
	var resource models.Resource
	if err := ctx.db.First(&resource, resourceId).Error; err != nil {
		return 0, err
	}

	if !resource.IsVideo() {
		return 0, errors.New("resource is not a video")
	}

	fs, err := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return 0, err
	}

	localPath, isLocal := resolveLocalFilePath(fs, resource.GetCleanLocation())
	if !isLocal {
		return 0, errors.New("video duration probing requires a local filesystem")
	}

	// Bound the probe so a corrupt or pathological file can't hang the request
	// goroutine that renders the resource detail page.
	probeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, ctx.ffprobePath(),
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "csv=p=0",
		"-protocol_whitelist", ffmpegLocalInputProtocols,
		localPath,
	)

	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	if err := cmd.Run(); err != nil {
		if probeCtx.Err() != nil {
			return 0, fmt.Errorf("ffprobe timed out: %w", probeCtx.Err())
		}
		return 0, fmt.Errorf("ffprobe failed: %w", err)
	}

	duration, err := strconv.ParseFloat(strings.TrimSpace(stdout.String()), 64)
	if err != nil {
		return 0, fmt.Errorf("failed to parse duration: %w", err)
	}

	return duration, nil
}

// LoadVersionThumbnail renders immutable version content without creating Preview rows.
func (ctx *MahresourcesContext) LoadVersionThumbnail(versionID, width, height uint, httpCtx context.Context) ([]byte, error) {
	version, err := ctx.GetVersion(versionID)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(version.ContentType, "image/") {
		return nil, fmt.Errorf("version is not an image")
	}
	if err := ctx.locks.ThumbnailGenerationLock.AcquireContext(httpCtx, version.ResourceID); err != nil {
		return nil, err
	}
	defer ctx.locks.ThumbnailGenerationLock.Release(version.ResourceID)
	width = min(width, uint(constants.MaxThumbWidth))
	height = min(height, uint(constants.MaxThumbHeight))
	fs, err := ctx.GetFsForStorageLocation(version.StorageLocation)
	if err != nil {
		return nil, err
	}
	if version.ContentType == "image/svg+xml" {
		return ctx.generateSVGThumbnailFromFile(fs, version.Location, width, height, httpCtx)
	}
	return ctx.generateImageThumbnailFromFile(fs, version.Location, version.ContentType, width, height, httpCtx)
}
