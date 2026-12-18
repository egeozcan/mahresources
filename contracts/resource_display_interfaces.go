package contracts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// DisplaySource is the stored file GET /v1/resource/display converts, resolved
// through the same scoped lookups as the resource view and version file routes.
type DisplaySource struct {
	Hash        string
	ContentType string
	// Opaque to the handler: the application layer reads the file back from it.
	StorageLocation *string
	Location        string
	FileSize        int64
}

// DisplayImage is a converted copy a browser can decode: JPEG, or PNG when the
// image has alpha, with its long edge at most 2560 px.
type DisplayImage struct {
	Data        []byte
	ContentType string
	// OriginalWidth and OriginalHeight are the stored file's pixel size, which
	// the database often lacks for exactly the formats converted here.
	OriginalWidth  int
	OriginalHeight int
}

// DisplayError is a conversion refusal that carries the HTTP status it maps to:
// 404 (missing, out of scope, wrong version), 415 (not a convertible type) or
// 422 (too large, undecodable, ImageMagick absent).
type DisplayError struct {
	Status  int
	Message string
}

func (e *DisplayError) Error() string { return e.Message }

// NewDisplayError builds a DisplayError.
func NewDisplayError(status int, format string, args ...any) *DisplayError {
	return &DisplayError{Status: status, Message: fmt.Sprintf(format, args...)}
}

// ResourceDisplayConverter converts a resource's (or one of its versions') file
// into an image every browser decodes, for the lightbox's "Converted preview".
type ResourceDisplayConverter interface {
	// AuthEnabled reports whether accounts are on, which decides whether a
	// converted body may be cached without revalidating through the guard.
	AuthEnabled() bool
	// ResolveDisplaySource finds the file under the caller's scope. versionID 0
	// means the resource's current file. It answers 404 for a missing or
	// out-of-scope resource, a version that is not this resource's, or a file in
	// private storage, and 415 for a type outside the conversion allow-list.
	ResolveDisplaySource(resourceID, versionID uint) (*DisplaySource, error)
	// ConvertForDisplay converts a resolved source. Waiting for one of the
	// process-wide conversion slots honors ctx.
	ConvertForDisplay(ctx context.Context, src *DisplaySource) (*DisplayImage, error)
}

// DisplayErrorStatus returns the status a conversion error maps to, or
// http.StatusInternalServerError for one that is not a DisplayError.
func DisplayErrorStatus(err error) int {
	var de *DisplayError
	if errors.As(err, &de) {
		return de.Status
	}
	return http.StatusInternalServerError
}
