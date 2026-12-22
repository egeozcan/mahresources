package application_context

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"mahresources/shortcodes"
)

// galleryRow is one picture of a gallery, with the capped total beside it.
type galleryRow struct {
	ID          uint
	Name        string
	Hash        string
	ContentType string
	Width       uint
	Height      uint
	Total       int64
}

// galleryQuery is the one statement a gallery of an entity's own images runs.
// A group's images come from two branches, owned and linked; a note's only
// from its links. Each branch keeps its newest limit+1 images, so their union,
// which holds a picture reached both ways once, contains the newest limit.
//
// The total is counted only when there are more than limit, and each branch of
// the count stops one past shortcodes.GalleryTotalCap, so a group with a
// hundred thousand images does not read them all to say so.
//
// db is the unscoped handle: a raw statement gets no scope callback, so the
// predicates are written out. An owned image is visible when its owner is, and
// the caller has checked a group carrier against the scope snapshot. A linked
// image is confined by its own owner, before the limit, and a note carrier is
// checked in the same statement.
func galleryQuery(db *gorm.DB, req shortcodes.GalleryRequest, limit int, scope *scopeFilter) (string, []any) {
	const isImage = "r.content_type LIKE 'image/%'"
	type branch struct {
		from  string
		order string // the creation date, as this branch sorts by it
		args  []any
	}
	var branches []branch

	link := relationLinks[req.EntityType][shortcodes.RelationsKindResources]
	linked := branch{
		from: "FROM " + link.junction + " j JOIN resources r ON r.id = j." + link.far + " WHERE j." + link.near + " = ? AND " + isImage,
		// Not the bare column: with it a planner may walk every resource by date
		// until enough of them turn out to be linked here, which for a gallery
		// of old images is the whole table. This way the links come first.
		order: "COALESCE(r.created_at, r.created_at)",
		args:  []any{req.EntityID},
	}
	if scope != nil {
		owner := "r.owner_id"
		if db.Dialector.Name() != "postgres" {
			// Keep SQLite on the carrier's links. Without the unary + it may
			// walk every resource of every group in the scope instead.
			owner = "+" + owner
		}
		linked.from += " AND " + owner + " IN (" + scopeIDsSubquery(db) + ")"
		linked.args = append(linked.args, scope.relationScopeJSON())
		if carrier, ok := carrierTables[req.EntityType]; ok {
			linked.from += " AND EXISTS (SELECT 1 FROM " + carrier + " cr WHERE cr.id = ? AND cr.owner_id IN (" + scopeIDsSubquery(db) + "))"
			linked.args = append(linked.args, req.EntityID, scope.relationScopeJSON())
		}
	}
	if req.EntityType == "group" {
		branches = append(branches, branch{
			from:  "FROM resources r WHERE r.owner_id = ? AND " + isImage,
			order: "r.created_at",
			args:  []any{req.EntityID},
		})
	}
	branches = append(branches, linked)

	var args []any
	union := func(columns string, tail func(branch) string) string {
		parts := make([]string, len(branches))
		for i, b := range branches {
			parts[i] = "SELECT * FROM (SELECT " + columns + " " + b.from + tail(b) + ") b" + fmt.Sprint(i)
			args = append(args, b.args...)
		}
		return strings.Join(parts, " UNION ")
	}
	newest := func(b branch) string { return fmt.Sprintf(" ORDER BY %s DESC, r.id DESC LIMIT %d", b.order, limit+1) }
	capped := func(branch) string { return fmt.Sprintf(" LIMIT %d", shortcodes.GalleryTotalCap+1) }
	sql := "WITH pics AS MATERIALIZED (" + union("r.id", newest) + ")" +
		" SELECT res.id, res.name, res.hash, res.content_type, res.width, res.height," +
		fmt.Sprintf(" CASE WHEN (SELECT COUNT(*) FROM pics) <= %d THEN (SELECT COUNT(*) FROM pics) ELSE (SELECT COUNT(*) FROM (", limit) +
		union("r.id", capped) + ") counted) END AS total" +
		" FROM pics JOIN resources res ON res.id = pics.id" +
		fmt.Sprintf(" ORDER BY res.created_at DESC, res.id DESC LIMIT %d", limit)
	return sql, args
}

// ListGalleryImagesForTemplate lists the images of a group (owned and linked)
// or a note (linked) for the [gallery] shortcode, newest first and each once,
// as this context's principal sees them. total counts all of them and is above
// shortcodes.GalleryTotalCap when there are more than that. A carrier the
// principal may not see has no images.
//
// reqCtx bounds the statement, as in ListLinkedEntitiesForTemplate.
func (ctx *MahresourcesContext) ListGalleryImagesForTemplate(reqCtx context.Context, req shortcodes.GalleryRequest) ([]shortcodes.GalleryImage, int64, error) {
	if req.EntityType != "group" && req.EntityType != "note" {
		return nil, 0, fmt.Errorf("gallery: a %s has no images of its own", req.EntityType)
	}
	if ok, err := ctx.IsEntityVisibleForTemplateRelations(req.EntityType, req.EntityID); !ok {
		return nil, 0, err
	}
	db := ctx.WithParentContext(reqCtx).unscopedDB()
	sql, args := galleryQuery(db, req, min(max(req.Limit, 1), shortcodes.MaxGalleryLimit), ctx.groupScopeFilter())
	var rows []galleryRow
	if err := db.Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	images := make([]shortcodes.GalleryImage, len(rows))
	var total int64
	for i, r := range rows {
		images[i] = shortcodes.GalleryImage{ID: r.ID, Name: r.Name, Hash: r.Hash, ContentType: r.ContentType, Width: r.Width, Height: r.Height}
		total = r.Total
	}
	return images, total, nil
}
