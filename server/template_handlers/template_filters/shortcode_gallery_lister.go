package template_filters

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"mahresources/application_context"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/shortcodes"
)

// GalleryListerContext is what [gallery] without query= needs from the
// application: the image listing, the timeout that bounds it, and the logger
// for its failures.
type GalleryListerContext interface {
	IsEntityVisibleForTemplateRelations(entityType string, id uint) (bool, error)
	ListGalleryImagesForTemplate(context.Context, shortcodes.GalleryRequest) ([]shortcodes.GalleryImage, int64, error)
	MRQLQueryTimeout() time.Duration
	Logger() *application_context.Logger
}

// BuildGalleryLister returns the [gallery] lister for one render, or nil when
// appCtx is missing (a nil interface or a typed-nil pointer), which makes
// [gallery] render its "unavailable" comment. A lookup is one statement: it
// takes one unit of the page query budget and runs under the MRQL query
// timeout. One the viewer cannot get an answer to costs nothing.
func BuildGalleryLister(appCtx GalleryListerContext) shortcodes.GalleryLister {
	if appCtx == nil {
		return nil
	}
	if v := reflect.ValueOf(appCtx); v.Kind() == reflect.Ptr && v.IsNil() {
		return nil
	}
	return func(reqCtx context.Context, req shortcodes.GalleryRequest) ([]shortcodes.GalleryImage, int64, error) {
		if ok, err := appCtx.IsEntityVisibleForTemplateRelations(req.EntityType, req.EntityID); !ok {
			return nil, 0, err
		}
		if err := chargeLookupStatement(reqCtx, appCtx); err != nil {
			return nil, 0, err
		}
		bounded, cancel := context.WithTimeout(reqCtx, appCtx.MRQLQueryTimeout())
		defer cancel()
		images, total, err := appCtx.ListGalleryImagesForTemplate(bounded, req)
		if err != nil {
			if bounded.Err() != nil {
				// A driver may report the interrupted statement in its own words.
				err = fmt.Errorf("%w: %v", bounded.Err(), err)
			}
			if !errors.Is(err, shortcodes.ErrRelationsUnavailable) {
				appCtx.Logger().Warning(models.LogActionSystem, "shortcode", nil, "",
					fmt.Sprintf("[gallery] lookup for %s %d failed: %v", req.EntityType, req.EntityID, err),
					map[string]interface{}{"entityType": req.EntityType, "entityId": req.EntityID, "limit": req.Limit})
			}
			return nil, 0, err
		}
		return images, total, nil
	}
}

// EntityListersContext is what WithEntityListers needs from the application.
type EntityListersContext interface {
	RelationListerContext
	GalleryListerContext
	GroupStatsLoaderContext
}

// WithEntityListers installs the lookups [relations], [gallery], and [stats]
// make beyond the query executor. A surface that installs one installs them all.
func WithEntityListers(ctx context.Context, appCtx EntityListersContext, preloadedStats ...*contracts.GroupStatistics) context.Context {
	ctx = shortcodes.WithRelationLister(ctx, BuildRelationLister(appCtx))
	ctx = shortcodes.WithGalleryLister(ctx, BuildGalleryLister(appCtx))
	return shortcodes.WithGroupStatsLoader(ctx, BuildGroupStatsLoader(appCtx, preloadedStats...))
}

// WithoutEntityListers removes them, for a surface that must not look anything
// up beyond its own queries.
func WithoutEntityListers(ctx context.Context) context.Context {
	return shortcodes.WithGroupStatsLoader(shortcodes.WithGalleryLister(shortcodes.WithRelationLister(ctx, nil), nil), nil)
}
