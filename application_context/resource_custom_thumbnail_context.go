package application_context

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"

	"github.com/disintegration/imaging"
	"gorm.io/gorm"

	"mahresources/constants"
	"mahresources/models"
)

// maxCustomThumbnailDimension is the upper bound (long edge, in pixels)
// applied to a user-uploaded custom thumbnail before it is stored. Anything
// larger is resized down; smaller images pass through unchanged. The value
// matches a typical lightbox-ready size and keeps the stored BLOB modest.
const maxCustomThumbnailDimension = 1920

// customThumbnailJPEGQuality is the JPEG quality used when re-encoding a
// user-uploaded image into the canonical Preview format.
const customThumbnailJPEGQuality = 85

// InvalidThumbnailError signals that an uploaded thumbnail could not be
// decoded as an image. Handlers should map this to HTTP 400.
type InvalidThumbnailError struct {
	Err error
}

func (e *InvalidThumbnailError) Error() string {
	if e.Err == nil {
		return "invalid thumbnail image"
	}
	return "invalid thumbnail image: " + e.Err.Error()
}

func (e *InvalidThumbnailError) Unwrap() error {
	return e.Err
}

// SetCustomThumbnail replaces all previews for the given resource with a
// single canonical "null thumbnail" (Width=0, Height=0) generated from the
// user-supplied image data. Resizes the upload down to maxCustomThumbnailDimension
// on its long edge before storing, and re-encodes as JPEG.
//
// The upload is validated by attempting to decode it; undecodable input
// returns *InvalidThumbnailError. Storage is transactional: existing previews
// are deleted only if the new row insert succeeds.
func (ctx *MahresourcesContext) SetCustomThumbnail(
	httpContext context.Context,
	resourceID uint,
	reader io.Reader,
) error {
	if resourceID == 0 {
		return errors.New("resource id is required")
	}

	// RBAC: a group-limited principal may only mutate previews for resources in
	// its subtree. The mutations below re-bind the DB to the bare HTTP request
	// context (for cancellation), which drops the GORM scope filter, and the
	// previews table is not itself owner-scoped — so visibility must be asserted
	// explicitly here. Unscoped/admin principals always pass.
	if !ctx.ResourceVisible(resourceID) {
		return gorm.ErrRecordNotFound
	}

	// Confirm the resource exists so we surface a clean error rather than
	// orphaning a Preview row referencing a missing ID.
	var resource models.Resource
	if err := ctx.db.WithContext(httpContext).First(&resource, resourceID).Error; err != nil {
		return err
	}

	raw, err := io.ReadAll(reader)
	if err != nil {
		return fmt.Errorf("failed to read uploaded thumbnail: %w", err)
	}
	if len(raw) == 0 {
		return &InvalidThumbnailError{Err: errors.New("empty upload")}
	}

	img, _, decodeErr := image.Decode(bytes.NewReader(raw))
	if decodeErr != nil {
		return &InvalidThumbnailError{Err: decodeErr}
	}

	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return &InvalidThumbnailError{Err: errors.New("decoded image has zero dimensions")}
	}

	// Resize down if either edge exceeds the cap. imaging.Resize preserves
	// aspect ratio when one axis is 0.
	if w > maxCustomThumbnailDimension || h > maxCustomThumbnailDimension {
		if w >= h {
			img = imaging.Resize(img, maxCustomThumbnailDimension, 0, imaging.Lanczos)
		} else {
			img = imaging.Resize(img, 0, maxCustomThumbnailDimension, imaging.Lanczos)
		}
	}

	// The stored JPEG has no EXIF, so the pixels themselves must be upright.
	img = makeUpright(img, exifOrientation(raw))

	var buf bytes.Buffer
	if err := imaging.Encode(&buf, img, imaging.JPEG, imaging.JPEGQuality(customThumbnailJPEGQuality)); err != nil {
		return fmt.Errorf("failed to encode custom thumbnail: %w", err)
	}

	resID := resourceID
	preview := &models.Preview{
		Data:        buf.Bytes(),
		Width:       0,
		Height:      0,
		ContentType: "image/jpeg",
		ResourceId:  &resID,
	}

	return ctx.db.WithContext(httpContext).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("resource_id = ?", resourceID).Delete(&models.Preview{}).Error; err != nil {
			return fmt.Errorf("failed to clear existing previews: %w", err)
		}
		if err := tx.Create(preview).Error; err != nil {
			return fmt.Errorf("failed to save custom thumbnail: %w", err)
		}
		return nil
	})
}

// ClearThumbnails deletes every Preview row for the resource. The next
// thumbnail GET re-runs the automatic pipeline (ffmpeg for videos, image
// decode for images, etc.).
func (ctx *MahresourcesContext) ClearThumbnails(
	httpContext context.Context,
	resourceID uint,
) error {
	if resourceID == 0 {
		return errors.New("resource id is required")
	}
	// RBAC: confine a group-limited principal to its subtree. The delete targets
	// the (un-scoped) previews table via the bare request context, so visibility
	// must be asserted explicitly. Unscoped/admin principals always pass.
	if !ctx.ResourceVisible(resourceID) {
		return gorm.ErrRecordNotFound
	}
	if err := ctx.db.WithContext(httpContext).
		Where("resource_id = ?", resourceID).
		Delete(&models.Preview{}).Error; err != nil {
		return fmt.Errorf("failed to clear thumbnails: %w", err)
	}
	return nil
}

// RasterPreviewMatchesRequest reports whether the preview row previewId
// belongs to the resource, is a raster image, and has the stored size the
// request (width, height) asks for. It reads only id, content_type, width and
// height: no data column, no generation lock, no generation. It backs the
// cheap If-None-Match path of the preview endpoint.
//
// The size is compared on the axes the request names, after the same clamp the
// loader applies. An axis left at 0 is derived from the source aspect ratio, so
// it is not compared, and a request naming neither axis never matches. A row
// stored at another size is a different rendition, so it does not match and
// the caller takes the full path.
func (ctx *MahresourcesContext) RasterPreviewMatchesRequest(
	resourceId, previewId, width, height uint,
	httpContext context.Context,
) (bool, error) {
	width = uint(math.Min(constants.MaxThumbWidth, float64(width)))
	height = uint(math.Min(constants.MaxThumbHeight, float64(height)))
	if width == 0 && height == 0 {
		return false, nil
	}
	var rows []models.Preview
	err := ctx.db.WithContext(httpContext).
		Select("id", "content_type", "width", "height").
		Where("id = ? AND resource_id = ?", previewId, resourceId).
		Limit(1).
		Find(&rows).Error
	if err != nil {
		return false, fmt.Errorf("error reading preview row: %w", err)
	}
	if len(rows) == 0 || !models.IsRasterImageContentType(rows[0].ContentType) {
		return false, nil
	}
	if width > 0 && rows[0].Width != width {
		return false, nil
	}
	if height > 0 && rows[0].Height != height {
		return false, nil
	}
	return true, nil
}
