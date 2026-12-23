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
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

// LoadOrCreateThumbnailForResource generates or retrieves a thumbnail for a given resource.
// It respects the provided context for cancellation and timeout.
func (ctx *MahresourcesContext) LoadOrCreateThumbnailForResource(
	resourceId, width, height uint,
	httpContext context.Context,
) (*models.Preview, error) {
	// Acquire the ThumbnailGenerationLock for the given resourceId with context support
	if err := ctx.locks.ThumbnailGenerationLock.AcquireContext(httpContext, resourceId); err != nil {
		return nil, fmt.Errorf("failed to acquire thumbnail generation lock: %w", err)
	}
	defer ctx.locks.ThumbnailGenerationLock.Release(resourceId)

	// Ensure width and height do not exceed maximum allowed values
	width = uint(math.Min(constants.MaxThumbWidth, float64(width)))
	height = uint(math.Min(constants.MaxThumbHeight, float64(height)))

	// Retrieve the resource from the database (needed to compute target dims and to branch).
	resource, err := ctx.getResourceForThumbnail(resourceId, httpContext)
	if err != nil {
		return nil, fmt.Errorf("error retrieving resource: %w", err)
	}

	isImage := strings.HasPrefix(resource.ContentType, "image/") && resource.ContentType != "image/svg+xml"
	isSVG := resource.ContentType == "image/svg+xml"
	isAudio := isAudioContentType(resource.ContentType)

	// If a canonical/custom null thumbnail (Width=0, Height=0) already exists,
	// every requested size is derived from it instead of re-decoding the
	// original file. For images and SVGs this is how user-uploaded custom
	// thumbnails take precedence; for videos and office docs it is the
	// existing optimization.
	var customNull models.Preview
	hasCustomNull := false
	if err := ctx.db.WithContext(httpContext).
		Where("resource_id = ? AND width = 0 AND height = 0", resourceId).
		Omit(clause.Associations).
		First(&customNull).Error; err == nil {
		// A (0, 0) row only means "canonical source" if its bytes really are
		// an image. Deployments that ran the old pipeline have rows whose
		// data decodes to 0x0 — the degenerate output of
		// imaging.Resize(img, 0, 0) — and treating those as canonical is what
		// made the breakage permanent: every size resized from a 0x0 source
		// and produced another 0x0 (findings 72, 73). Repair them on read.
		if hasPixels(customNull.Data) {
			hasCustomNull = true
		} else {
			ctx.discardPoisonedPreviews(resourceId, httpContext)
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("error checking for custom thumbnail: %w", err)
	}

	// For images and SVGs, derive the actual target dimensions from the
	// resource's known aspect ratio. Lookups and saves use these so callers
	// requesting only height never collide with the legacy (0, H) rows.
	targetW, targetH := width, height
	if isImage || isSVG || hasCustomNull {
		srcW, srcH := resource.Width, resource.Height
		if hasCustomNull {
			if aw, ah, decErr := decodeImageDimensions(customNull.Data); decErr == nil {
				srcW, srcH = aw, ah
			}
		}
		tW, tH := computeActualTargetDims(models.Resource{Width: srcW, Height: srcH}, width, height)
		if tW > 0 || tH > 0 {
			targetW, targetH = tW, tH
		}
	}

	// Attempt to retrieve an existing thumbnail with the target dimensions.
	// A thumbnail made from an image file has the upright shape, which only
	// the file's EXIF orientation tells.
	orientation := 0
	if isImage && !hasCustomNull {
		var existing *models.Preview
		existing, orientation, err = ctx.findImagePreview(resource, width, height, httpContext)
		if err != nil {
			return nil, fmt.Errorf("error retrieving existing thumbnail: %w", err)
		}
		if existing != nil {
			return existing, nil
		}
		if orientationSwapsAxes(orientation) {
			targetW, targetH = computeActualTargetDims(models.Resource{Width: resource.Height, Height: resource.Width}, width, height)
		}
	} else {
		existingThumbnail, err := ctx.getExistingThumbnail(resourceId, targetW, targetH, httpContext)
		if err == nil {
			return &existingThumbnail, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("error retrieving existing thumbnail: %w", err)
		}
	}

	var fileBytes []byte

	// Custom thumbnail short-circuit: resize from the canonical null thumbnail.
	// No filesystem access or external converters needed.
	if hasCustomNull {
		fileBytes, err = ctx.generateImageThumbnail(customNull.Data, targetW, targetH)
		if err != nil {
			return nil, fmt.Errorf("error resizing custom thumbnail: %w", err)
		}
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
		if err := ctx.db.WithContext(httpContext).Create(preview).Error; err != nil {
			return nil, fmt.Errorf("error saving custom thumbnail variant: %w", err)
		}
		return preview, nil
	}

	// Get the filesystem interface for the resource's storage location
	fs, storageError := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if storageError != nil {
		return nil, fmt.Errorf("error getting filesystem: %w", storageError)
	}

	switch {
	case isSVG:
		// Always render SVG from the original file — never resize from a
		// cached thumbnail, satisfying Rules 1 & 2 (no smaller, no different
		// aspect ratio sources).
		fileBytes, err = ctx.generateSVGThumbnailFromFile(fs, resource.GetCleanLocation(), targetW, targetH, httpContext)
		if err != nil {
			return nil, fmt.Errorf("error generating SVG thumbnail from file: %w", err)
		}

	case isImage:
		// Always decode from the original image file. Skipping the null
		// thumbnail / cached-preview source path eliminates any chance of
		// resizing from a polluted cached preview (Rules 1 & 2).
		fileBytes, err = ctx.generateImageThumbnailFromFile(fs, resource.GetCleanLocation(), targetW, targetH, httpContext)
		if err != nil {
			return nil, fmt.Errorf("error generating image thumbnail from file: %w", err)
		}

	case strings.HasPrefix(resource.ContentType, "video/"):
		// Videos keep the (0,0) canonical-source optimization: ffmpeg output
		// is correctly proportioned by construction, and re-running ffmpeg
		// per request is expensive.
		nullThumbnail, _, nerr := ctx.getOrCreateNullThumbnail(resource, fs, httpContext)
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
			fileBytes, err = ctx.generateVideoThumbnail(resource, fs, targetW, targetH, httpContext)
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
		fileBytes, err = ctx.generateAudioCoverThumbnail(resource, fs, targetW, targetH, httpContext)
		if err != nil {
			return nil, fmt.Errorf("error generating audio cover thumbnail: %w", err)
		}
		if fileBytes == nil {
			return nil, nil
		}

	case isOfficeDocument(resource.ContentType):
		// Office documents: same canonical-source pattern as video.
		nullThumbnail, _, nerr := ctx.getOrCreateNullThumbnail(resource, fs, httpContext)
		if nerr != nil {
			return nil, fmt.Errorf("error handling null thumbnail: %w", nerr)
		}
		if nullThumbnail.ID != 0 {
			fileBytes, err = ctx.generateImageThumbnail(nullThumbnail.Data, targetW, targetH)
			if err != nil {
				return nil, fmt.Errorf("error generating image thumbnail from null thumbnail: %w", err)
			}
		} else {
			fileBytes, err = ctx.generateOfficeDocumentThumbnail(resource, fs, targetW, targetH, httpContext)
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

	if err := ctx.db.WithContext(httpContext).Create(preview).Error; err != nil {
		return nil, fmt.Errorf("error saving new thumbnail to database: %w", err)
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

// discardPoisonedPreviews removes the degenerate rows left behind by the old
// pipeline for a resource, so the next request regenerates from the original
// file. Best effort: a failure here only costs a placeholder instead of a
// preview, so it is logged rather than propagated.
func (ctx *MahresourcesContext) discardPoisonedPreviews(resourceId uint, httpContext context.Context) {
	if err := ctx.db.WithContext(httpContext).
		Where("resource_id = ? AND (width = 0 OR height = 0)", resourceId).
		Delete(&models.Preview{}).Error; err != nil {
		log.Printf("warning: could not clear degenerate preview rows for resource %d: %v", resourceId, err)
	}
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
	err := ctx.db.WithContext(httpContext).
		Where("resource_id = ? AND width = ? AND height = ?", resourceId, width, height).
		Omit(clause.Associations).
		First(&thumbnail).Error
	return thumbnail, err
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

	var rows []models.Preview
	if err := ctx.db.WithContext(httpContext).
		Where("(resource_id = ? AND width = ? AND height = ?) OR (resource_id = ? AND width = ? AND height = ?)",
			resource.ID, storedW, storedH, resource.ID, turnedW, turnedH).
		Order("id").
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	var unchecked []models.Preview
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
			if err := ctx.db.WithContext(httpContext).Delete(&models.Preview{}, row.ID).Error; err != nil {
				log.Printf("warning: could not delete preview %d, made without its orientation: %v", row.ID, err)
			}
			continue
		}
		if row.Width == storedW && row.Height == storedH {
			if err := ctx.db.WithContext(httpContext).Model(&models.Preview{}).Where("id = ?", row.ID).
				UpdateColumn("orientation", orientation).Error; err != nil {
				log.Printf("warning: could not mark preview %d as upright: %v", row.ID, err)
			}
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
	err := ctx.db.WithContext(httpContext).
		Omit(clause.Associations).
		First(&resource, resourceId).Error
	return resource, err
}

// getOrCreateNullThumbnail attempts to retrieve a null thumbnail or create one if it doesn't exist.
func (ctx *MahresourcesContext) getOrCreateNullThumbnail(
	resource models.Resource,
	fs afero.Fs,
	httpContext context.Context,
) (models.Preview, []byte, error) {
	var nullThumbnail models.Preview
	var fileBytes []byte

	// Use raw SQL: GORM's struct Where would drop the Width=0 and Height=0
	// conditions and return any preview row for the resource.
	err := ctx.db.WithContext(httpContext).
		Where("resource_id = ? AND width = 0 AND height = 0", resource.ID).
		Omit(clause.Associations).
		First(&nullThumbnail).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Null thumbnail doesn't exist; attempt to create it from the original image
		name := resource.GetCleanLocation() + constants.ThumbFileSuffix
		file, fopenErr := fs.Open(name)
		if fopenErr != nil {
			return nullThumbnail, fileBytes, nil // Return empty fileBytes; no null thumbnail
		}
		defer file.Close()

		// Read the file bytes
		fileBytes, readErr := io.ReadAll(file)
		if readErr != nil {
			return nullThumbnail, fileBytes, fmt.Errorf("failed to read null thumbnail file: %w", readErr)
		}

		// Initialize nullThumbnail correctly
		nullThumbnail = models.Preview{
			Data:        fileBytes,
			Width:       0,
			Height:      0,
			ContentType: "image/jpeg",
			ResourceId:  &resource.ID,
		}

		// Save the null thumbnail to the database
		if saveErr := ctx.db.WithContext(httpContext).Create(&nullThumbnail).Error; saveErr != nil {
			return nullThumbnail, fileBytes, fmt.Errorf("failed to save null thumbnail to database: %w", saveErr)
		}
	} else if err != nil {
		// An unexpected error occurred while retrieving the null thumbnail
		return nullThumbnail, fileBytes, fmt.Errorf("error retrieving null thumbnail: %w", err)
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
// actually have. Mirrors the legacy behavior of capping the explicitly
// requested axes against MaxThumbWidth/MaxThumbHeight while letting the
// auto-derived axis follow the source aspect ratio (which may itself
// exceed MaxThumb for extreme aspect ratios — same as imaging.Resize
// would produce when given a zero axis).
//
// Returns zero-bearing requested values unchanged when the resource has
// unknown dims, so callers pass those zeros to the resize library which
// derives the missing axis from the source image.
func computeActualTargetDims(resource models.Resource, reqW, reqH uint) (uint, uint) {
	// Cap requested dims first — matches the previous LoadOrCreateThumbnailForResource
	// behavior of clamping the user-provided width/height up front.
	if float64(reqW) > constants.MaxThumbWidth {
		reqW = uint(constants.MaxThumbWidth)
	}
	if float64(reqH) > constants.MaxThumbHeight {
		reqH = uint(constants.MaxThumbHeight)
	}

	rW, rH := resource.Width, resource.Height
	knownAspect := rW > 0 && rH > 0

	if reqW > 0 && reqH > 0 {
		return reqW, reqH
	}
	if reqW == 0 && reqH == 0 {
		if !knownAspect {
			return 0, 0
		}
		// Both axes auto: scale the source down so neither exceeds its cap.
		iW, iH := float64(rW), float64(rH)
		scale := math.Min(1.0, math.Min(constants.MaxThumbWidth/iW, constants.MaxThumbHeight/iH))
		return uint(math.Round(iW * scale)), uint(math.Round(iH * scale))
	}
	if !knownAspect {
		return reqW, reqH
	}
	// One axis specified; derive the other from the resource aspect ratio.
	// The derived axis is intentionally NOT clamped to MaxThumb so we match
	// imaging.Resize's existing behavior when called with one zero axis.
	if reqW > 0 {
		h := float64(reqW) * float64(rH) / float64(rW)
		return reqW, uint(math.Round(h))
	}
	w := float64(reqH) * float64(rW) / float64(rH)
	return uint(math.Round(w)), reqH
}

// generateImageThumbnail resizes the provided image data to the desired dimensions.
func (ctx *MahresourcesContext) generateImageThumbnail(
	imageData []byte,
	width, height uint,
) ([]byte, error) {
	originalImage, _, err := image.Decode(bytes.NewReader(imageData))
	if err != nil {
		return nil, fmt.Errorf("failed to decode image data: %w", err)
	}

	// Derive any axis the caller left at zero from the source image rather
	// than passing the zero to imaging.Resize, which returns a 0x0 image.
	newImage := resizeForThumbnail(originalImage, width, height)

	// Use adaptive JPEG quality based on dimensions
	quality := getJPEGQuality(width, height)
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, newImage, imaging.JPEG, imaging.JPEGQuality(quality)); err != nil {
		return nil, fmt.Errorf("failed to encode resized image: %w", err)
	}

	return buf.Bytes(), nil
}

// decodeImageWithFallback attempts to decode an image using Go's standard decoders,
// falling back to ImageMagick for unsupported formats like HEIC/AVIF.
func (ctx *MahresourcesContext) decodeImageWithFallback(
	httpContext context.Context,
	file io.ReadSeeker,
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
	img, fallbackErr := ctx.decodeWithImageMagick(httpContext, file)
	if fallbackErr == nil {
		return img, nil
	}

	// Return original error if all decoders fail
	return nil, fmt.Errorf("failed to decode image (tried standard decoders and ImageMagick): %w", err)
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

// decodeWithImageMagick uses ImageMagick's convert command to decode unsupported formats.
func (ctx *MahresourcesContext) decodeWithImageMagick(
	httpContext context.Context,
	file io.Reader,
) (image.Image, error) {
	// Check if ImageMagick is available by looking for 'convert' or 'magick' command
	convertPath := "convert"
	if _, err := exec.LookPath("magick"); err == nil {
		convertPath = "magick"
	} else if _, err := exec.LookPath("convert"); err == nil {
		convertPath = "convert"
	} else {
		fmt.Println("Warning: ImageMagick not found. Install ImageMagick to enable HEIC/AVIF thumbnail support.")
		return nil, errors.New("ImageMagick not available (install ImageMagick for HEIC/AVIF support)")
	}

	// Use ImageMagick to convert to PNG (lossless, supports transparency)
	cmd := exec.CommandContext(httpContext, convertPath,
		"-",      // read from stdin
		"-strip", // remove metadata for smaller output
		"png:-",  // output PNG to stdout
	)

	cmd.Stdin = file
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if httpContext.Err() != nil {
			return nil, httpContext.Err()
		}
		return nil, fmt.Errorf("ImageMagick conversion failed: %w (stderr: %s)", err, truncateStderr(stderr.String(), 200))
	}

	// Decode the PNG output
	img, _, err := image.Decode(&stdout)
	if err != nil {
		return nil, fmt.Errorf("failed to decode ImageMagick output: %w", err)
	}

	return img, nil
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

// decodeSVG renders an SVG file to a raster image using the oksvg/rasterx libraries.
// It reads the SVG, determines its dimensions, and rasterizes it to an RGBA image.
func (ctx *MahresourcesContext) decodeSVG(file io.Reader) (image.Image, error) {
	// Read all SVG data for preprocessing
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read SVG data: %w", err)
	}

	// Preprocess to fix oksvg limitations with percentage dimensions
	data = preprocessSVG(data)

	icon, err := oksvg.ReadIconStream(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to parse SVG: %w", err)
	}

	// Get the SVG's viewbox dimensions
	w := int(icon.ViewBox.W)
	h := int(icon.ViewBox.H)

	// Track if we have a valid viewbox for scaling
	hasViewBox := w > 0 && h > 0

	// Use default dimensions if viewbox is missing
	if !hasViewBox {
		w = 800
		h = 600
	}

	// Cap dimensions to prevent excessive memory usage
	maxDim := 2000
	if w > maxDim || h > maxDim {
		scale := float64(maxDim) / math.Max(float64(w), float64(h))
		w = int(float64(w) * scale)
		h = int(float64(h) * scale)
	}

	// Only set target if we have a valid viewbox to scale from.
	// When viewbox is 0x0, SetTarget breaks scaling math - let content render at natural coords.
	if hasViewBox {
		icon.SetTarget(0, 0, float64(w), float64(h))
	}

	// Create an RGBA image to draw onto
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))

	// Fill with white background (SVGs often have transparent backgrounds)
	draw.Draw(rgba, rgba.Bounds(), image.White, image.Point{}, draw.Src)

	// Create a scanner/rasterizer and draw the SVG
	scanner := rasterx.NewScannerGV(w, h, rgba, rgba.Bounds())
	raster := rasterx.NewDasher(w, h, scanner)
	icon.Draw(raster, 1.0)

	return rgba, nil
}

// generateSVGThumbnailFromFile generates a thumbnail from an SVG file.
func (ctx *MahresourcesContext) generateSVGThumbnailFromFile(
	fs afero.Fs,
	location string,
	width, height uint,
	httpContext context.Context,
) ([]byte, error) {
	file, err := fs.Open(location)
	if err != nil {
		return nil, fmt.Errorf("failed to open SVG file: %w", err)
	}
	defer file.Close()

	// Decode SVG to raster image
	originalImage, err := ctx.decodeSVG(file)
	if err != nil {
		return nil, fmt.Errorf("failed to decode SVG file: %w", err)
	}

	// Derive any axis the caller left at zero from the rasterised SVG. An
	// SVG's stored Width/Height are 0 unless the upload path read its viewBox,
	// so this path is the one that produced the 591-byte 0x0 JPEG.
	newImage := resizeForThumbnail(originalImage, width, height)

	// Encode as JPEG with adaptive quality
	quality := getJPEGQuality(width, height)
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, newImage, imaging.JPEG, imaging.JPEGQuality(quality)); err != nil {
		return nil, fmt.Errorf("failed to encode resized SVG image: %w", err)
	}

	return buf.Bytes(), nil
}

// generateImageThumbnailFromFile generates an upright thumbnail from the image file at the
// given location. width and height are those of the upright picture.
func (ctx *MahresourcesContext) generateImageThumbnailFromFile(
	fs afero.Fs,
	location string,
	width, height uint,
	httpContext context.Context,
) ([]byte, error) {
	file, err := fs.Open(location)
	if err != nil {
		return nil, fmt.Errorf("failed to open image file: %w", err)
	}
	defer file.Close()

	orientation, err := readExifOrientation(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read image file: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("failed to seek image file: %w", err)
	}

	// Use fallback decoder for better format support (HEIC, AVIF, etc.)
	originalImage, err := ctx.decodeImageWithFallback(httpContext, file)
	if err != nil {
		return nil, fmt.Errorf("failed to decode image file: %w", err)
	}

	// Derive any axis the caller left at zero from the source image rather
	// than passing the zero to imaging.Resize, which returns a 0x0 image.
	// The small copy is turned, not the original.
	storedW, storedH := width, height
	if orientationSwapsAxes(orientation) {
		storedW, storedH = height, width
	}
	newImage := makeUpright(resizeForThumbnail(originalImage, storedW, storedH), orientation)

	// Use adaptive JPEG quality based on dimensions
	quality := getJPEGQuality(width, height)
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, newImage, imaging.JPEG, imaging.JPEGQuality(quality)); err != nil {
		return nil, fmt.Errorf("failed to encode resized image: %w", err)
	}

	return buf.Bytes(), nil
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
			select {
			case <-httpContext.Done():
				return httpContext.Err()
			default:
			}

			// Try to extract a frame from the video
			resultBuffer := bytes.NewBuffer([]byte{})
			var extractErr error

			// Priority 1: Try direct file path with fast seeking (local filesystems only)
			if localPath, ok := resolveLocalFilePath(fs, resource.GetCleanLocation()); ok {
				extractErr = ctx.createThumbFromVideoFileAtTime(httpContext, localPath, resultBuffer, 1)
				if extractErr != nil || resultBuffer.Len() == 0 {
					resultBuffer.Reset()
					extractErr = ctx.createThumbFromVideoFileAtTime(httpContext, localPath, resultBuffer, 0)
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

				extractErr = ctx.createThumbFromVideo(httpContext, file, resultBuffer, &resource)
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
			nullPreview := &models.Preview{
				Data:        nullThumbData,
				Width:       0,
				Height:      0,
				ContentType: "image/jpeg",
				ResourceId:  &resource.ID,
			}

			if err := ctx.db.WithContext(httpContext).Create(nullPreview).Error; err != nil {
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
	if err := ctx.db.WithContext(httpContext).Create(nullPreview).Error; err != nil {
		log.Printf("Warning: failed to save audio cover for resource %d: %v", resource.ID, err)
		// Continue anyway: this request can still be answered from the bytes.
	}

	resized, err := ctx.generateImageThumbnail(jpegBuf.Bytes(), width, height)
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
		"-protocol_whitelist", ffmpegPipeInputProtocols,
		"-i", "pipe:0", // input from stdin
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
		"-ss", fmt.Sprintf("%d", secondsIn), // Seek BEFORE input (fast input seeking)
		"-protocol_whitelist", ffmpegLocalInputProtocols,
		"-i", filePath, // File input (enables seeking)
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
	fs afero.Fs,
	width, height uint,
	httpContext context.Context,
) ([]byte, error) {
	libreOfficePath := ctx.findLibreOfficePath()
	if libreOfficePath == "" {
		// LibreOffice not available, skip silently
		return nil, nil
	}

	// Determine runTimeout based on context's deadline
	runTimeout := 30 * time.Second // default timeout for office documents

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
			// Open the source file from the filesystem
			file, openErr := fs.Open(resource.GetCleanLocation())
			if openErr != nil {
				return fmt.Errorf("failed to open office document: %w", openErr)
			}
			defer file.Close()

			select {
			case <-httpContext.Done():
				return httpContext.Err()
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
			case <-httpContext.Done():
				return httpContext.Err()
			default:
			}

			// Run LibreOffice to convert to PNG
			outputDir := filepath.Join(tempDir, "output")
			if err := os.MkdirAll(outputDir, 0755); err != nil {
				return fmt.Errorf("failed to create output directory: %w", err)
			}

			cmd := exec.CommandContext(httpContext, libreOfficePath,
				"--headless",
				"--convert-to", "png",
				"--outdir", outputDir,
				tempFile,
			)

			var stderr bytes.Buffer
			cmd.Stderr = &stderr

			if err := cmd.Run(); err != nil {
				if httpContext.Err() != nil {
					return httpContext.Err()
				}
				return fmt.Errorf("LibreOffice conversion failed: %w (stderr: %s)", err, truncateStderr(stderr.String(), 200))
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

			newImage := resizeForThumbnail(img, width, height)

			quality := getJPEGQuality(width, height)
			var buf bytes.Buffer
			if err := imaging.Encode(&buf, newImage, imaging.JPEG, imaging.JPEGQuality(quality)); err != nil {
				return fmt.Errorf("failed to encode resized image: %w", err)
			}

			fileBytes = buf.Bytes()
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
		fallbackImg, fbErr := ctx.decodeImageWithFallback(httpContext, bytes.NewReader(srcBytes))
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
		fallbackImg, fbErr := ctx.decodeImageWithFallback(httpContext, bytes.NewReader(srcBytes))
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
	return ctx.generateImageThumbnailFromFile(fs, version.Location, width, height, httpCtx)
}
