package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"

	"mahresources/mrql"
)

const (
	defaultGalleryLimit = 12
	// MaxGalleryLimit caps limit=.
	MaxGalleryLimit = 60
	// GalleryTotalCap is the largest exact total an own-image lookup counts to.
	GalleryTotalCap     = 1000
	defaultGalleryLabel = "Gallery"

	galleryUnavailable    = "gallery unavailable in this context"
	galleryBodyProblem    = "[gallery] has no body; use default= for the empty text, or [mrql] with [thumbnail] for your own layout"
	galleryReloadProblem  = "[gallery] cannot be used inside a [reload] button face"
	galleryLinkProblem    = "[gallery] cannot be used inside a [link]; its tiles are links of their own"
	galleryImagePredicate = `contentType ~ "image/*"`
)

// GalleryImage is one picture of a [gallery].
type GalleryImage struct {
	ID          uint
	Name        string
	Hash        string
	ContentType string
	Width       uint
	Height      uint
}

// GalleryRequest asks for the images of one group or note.
type GalleryRequest struct {
	EntityType string // "group" or "note"
	EntityID   uint
	Limit      int // 1..MaxGalleryLimit
}

// GalleryLister lists an entity's own images, newest first and each once, as
// the request's principal sees them: a group's owned and linked images, a
// note's linked images. total counts all of them, and is above GalleryTotalCap
// when there are more than that. It is injected per render with
// WithGalleryLister so this package stays free of DB imports.
//
// It shares two errors with RelationLister: ErrRelationsBudget when the page
// query budget refused the statement, and ErrRelationsUnavailable when the
// handle cannot confine the viewer.
type GalleryLister func(ctx context.Context, req GalleryRequest) (images []GalleryImage, total int64, err error)

type galleryListerKey struct{}

// WithGalleryLister returns a context carrying l for [gallery] without query=.
// A nil l makes it render its "unavailable" comment.
func WithGalleryLister(ctx context.Context, l GalleryLister) context.Context {
	return context.WithValue(ctx, galleryListerKey{}, l)
}

func galleryListerFrom(ctx context.Context) GalleryLister {
	if ctx == nil {
		return nil
	}
	l, _ := ctx.Value(galleryListerKey{}).(GalleryLister)
	return l
}

type lightboxKey struct{}

// WithinLightbox marks a render shown inside the lightbox's own info panel. A
// tile there cannot open a second lightbox, so [gallery] links to the
// resource pages instead.
func WithinLightbox(ctx context.Context) context.Context {
	return context.WithValue(ctx, lightboxKey{}, true)
}

// IsWithinLightbox reports whether this render is for the lightbox's panel.
func IsWithinLightbox(ctx context.Context) bool {
	return ctx != nil && ctx.Value(lightboxKey{}) != nil
}

type galleryOptions struct {
	query string
	scope string
	limit int
	size  string // "sm", "md" or "lg"
	label string
	empty string // default=: the text shown when there is no image
}

// parseGalleryAttrs validates a [gallery] opener's attributes. problem is the
// author-facing message for the first invalid one, shared by the renderer and
// the linter. A blank attribute counts as unset.
func parseGalleryAttrs(attrs map[string]string) (galleryOptions, string) {
	opts := galleryOptions{
		query: strings.TrimSpace(attrs["query"]),
		scope: strings.TrimSpace(attrs["scope"]),
		limit: defaultGalleryLimit,
		size:  "md",
		label: defaultGalleryLabel,
		empty: attrs["default"],
	}
	if raw := strings.TrimSpace(attrs["limit"]); raw != "" {
		n, ok := parseWholeNumber(raw)
		if !ok || n < 1 || n > MaxGalleryLimit {
			return opts, fmt.Sprintf("[gallery] limit must be a whole number from 1 to %d", MaxGalleryLimit)
		}
		opts.limit = n
	}
	if raw := strings.TrimSpace(attrs["size"]); raw != "" {
		if _, ok := similarSizes[raw]; !ok {
			return opts, `[gallery] size must be "sm", "md" or "lg"`
		}
		opts.size = raw
	}
	if label := strings.TrimSpace(attrs["label"]); label != "" {
		opts.label = label
	}
	switch opts.scope {
	case "", "entity", "global", "parent", "root":
	default:
		if _, err := strconv.ParseUint(opts.scope, 10, 64); err != nil {
			return opts, `[gallery] scope must be "entity", "parent", "root", "global" or a group ID`
		}
	}
	if opts.scope != "" && opts.query == "" {
		return opts, "[gallery] scope only works with query="
	}
	return opts, ""
}

// composeGalleryQuery turns the author's query into the one [gallery] runs: the
// same filter, narrowed to image resources, newest first unless it names its
// own order. The filter is wrapped in parentheses, so an OR in it keeps its
// meaning, and the result is a query the "View all" link can carry as is.
func composeGalleryQuery(query string) (string, error) {
	q, err := mrql.Parse(query)
	if err != nil {
		return "", fmt.Errorf("[gallery] %w", err)
	}
	if q.GroupBy != nil {
		return "", errors.New("[gallery] query lists resources, so it cannot use GROUP BY or aggregates")
	}
	if q.Limit >= 0 || q.Offset >= 0 {
		return "", errors.New("[gallery] query cannot use LIMIT or OFFSET; use the limit attribute")
	}
	if len(mrql.ListParams(q)) > 0 {
		return "", errors.New("[gallery] query cannot use $parameters")
	}
	prefix := ""
	switch mrql.ExtractEntityType(q) {
	case mrql.EntityResource:
	case mrql.EntityUnspecified:
		prefix = "type = resource AND "
	default:
		return "", errors.New("[gallery] query must find resources; use type = resource")
	}
	filter, clauses := mrql.SplitFilter(query)
	composed := "type = resource AND "
	if filter != "" {
		composed = prefix + "(" + filter + ") AND "
	}
	composed += galleryImagePredicate
	if clauses != "" {
		composed += " " + clauses
	}
	if len(q.OrderBy) == 0 {
		composed += " ORDER BY created DESC, id DESC"
	}
	return composed, nil
}

// galleryView is what the markup needs from either source of images.
type galleryView struct {
	images  []GalleryImage
	total   int64
	viewAll string // address of the full result, for a query only
}

// RenderGalleryShortcode renders [gallery]: square tiles of the current group
// or note's images, or of the images a query finds, that open in the lightbox
// as a gallery of their own. The markup is final HTML and is never expanded
// again, so a resource name that looks like a shortcode stays text.
func RenderGalleryShortcode(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, executor QueryExecutor) string {
	if sc.IsBlock {
		return shortcodeErrorMarker("gallery", galleryBodyProblem)
	}
	opts, problem := parseGalleryAttrs(sc.Attrs)
	if problem != "" {
		return shortcodeErrorMarker("gallery", problem)
	}
	// A <button> takes phrasing content only; a list of links is not.
	if withinReloadFace(reqCtx) {
		return shortcodeErrorMarker("gallery", galleryReloadProblem)
	}
	if withinLinkBody(reqCtx) {
		return shortcodeErrorMarker("gallery", galleryLinkProblem)
	}

	var view galleryView
	var failure string
	if opts.query != "" {
		view, failure = queryGallery(reqCtx, opts, ctx, executor)
	} else {
		view, failure = ownGallery(reqCtx, opts, ctx)
	}
	if failure != "" {
		return failure
	}
	if !meterFrom(reqCtx).alive() {
		return ""
	}
	if len(view.images) == 0 {
		if strings.TrimSpace(opts.empty) == "" {
			return ""
		}
		return `<p class="gallery-shortcode__empty">` + html.EscapeString(opts.empty) + `</p>`
	}
	return galleryHTML(opts, view, withinTooltip(reqCtx), IsWithinLightbox(reqCtx))
}

// ownGallery reads the current group's or note's own images. failure is the
// markup to render instead, when there is nothing to read them from.
func ownGallery(reqCtx context.Context, opts galleryOptions, ctx MetaShortcodeContext) (view galleryView, failure string) {
	switch ctx.EntityType {
	case "group", "note":
	case "resource":
		return view, shortcodeErrorMarker("gallery", "[gallery] on a resource needs query=; for lookalikes use [similar]")
	default:
		return view, shortcodeErrorMarker("gallery", "[gallery] needs query= here; only a group or a note has images of its own")
	}
	list := galleryListerFrom(reqCtx)
	if list == nil || ctx.EntityID == 0 {
		return view, shortcodeComment(galleryUnavailable)
	}
	images, total, err := list(reqCtx, GalleryRequest{EntityType: ctx.EntityType, EntityID: ctx.EntityID, Limit: opts.limit})
	if err != nil {
		return view, listerErrorHTML("gallery", "images", err)
	}
	return galleryView{images: images[:min(len(images), opts.limit)], total: total}, ""
}

// queryGallery reads the images query= finds, through the executor every other
// query shortcode uses, so confinement, budget, cache and timeout are the same.
func queryGallery(reqCtx context.Context, opts galleryOptions, ctx MetaShortcodeContext, executor QueryExecutor) (view galleryView, failure string) {
	if executor == nil {
		return view, shortcodeComment(galleryUnavailable)
	}
	query, err := composeGalleryQuery(opts.query)
	if err != nil {
		return view, mrqlErrorHTML(err, false)
	}
	result, err := runTemplateQuery(reqCtx, executor, query, QueryOptions{
		Limit:        opts.limit,
		ScopeGroupID: resolveScopeKeyword(opts.scope, ctx),
		WantTotal:    true,
	}, ctx)
	if err != nil {
		return view, queryFailureHTML("gallery", err, false)
	}
	if result == nil {
		return view, ""
	}
	for _, item := range result.Items[:min(len(result.Items), opts.limit)] {
		if item.EntityType != "resource" || item.EntityID == 0 {
			continue
		}
		width, _ := readUintField(item.Entity, "Width")
		height, _ := readUintField(item.Entity, "Height")
		view.images = append(view.images, GalleryImage{
			ID:          item.EntityID,
			Name:        readStringField(item.Entity, "Name"),
			Hash:        readStringField(item.Entity, "Hash"),
			ContentType: readStringField(item.Entity, "ContentType"),
			Width:       width,
			Height:      height,
		})
	}
	view.total = int64(len(view.images))
	if result.Total != nil {
		view.total = max(view.total, *result.Total)
	}
	view.viewAll = viewAllURL(result)
	return view, ""
}

// galleryHTML draws the tiles. On a page each tile carries the attributes a
// resource card's preview link has, and the root bounds the lightbox to these
// tiles; without JavaScript the link opens the file. The root is an Alpine
// component of its own because some slots have none around them.
func galleryHTML(opts galleryOptions, view galleryView, tooltip, lightbox bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<div class="gallery-shortcode gallery-shortcode--%s"`, opts.size)
	if !tooltip && !lightbox {
		b.WriteString(` x-data data-lightbox-scope`)
	}
	fmt.Fprintf(&b, `><ul class="gallery-shortcode__tiles" role="list" aria-label="%s">`, html.EscapeString(opts.label))
	px := similarSizes[opts.size].px
	for _, img := range view.images {
		name := html.EscapeString(resourceDisplayName(img.ID, img.Name))
		picture := fmt.Sprintf(
			`<img class="gallery-shortcode__image" src="%s" alt="%s" width="%d" height="%d" loading="lazy" decoding="async">`,
			html.EscapeString(resourcePreviewURL(img.ID, px, px, img.Hash)), name, px, px)
		switch {
		case tooltip:
			// The keyboard cannot enter a hover card to reach a link.
			b.WriteString(`<li>` + picture + `</li>`)
		case lightbox:
			fmt.Fprintf(&b, `<li><a class="gallery-shortcode__tile" href="/resource?id=%d">%s</a></li>`, img.ID, picture)
		default:
			hash, contentType := html.EscapeString(img.Hash), html.EscapeString(img.ContentType)
			fmt.Fprintf(&b, `<li><a class="gallery-shortcode__tile" href="%s"`+
				` @click.prevent="$store.lightbox.openFromClick($event, %d, $el.dataset.contentType)" data-lightbox-item`+
				` data-resource-id="%d" data-content-type="%s" data-resource-name="%s" data-resource-hash="%s"`+
				` data-resource-width="%d" data-resource-height="%d">%s</a></li>`,
				html.EscapeString(resourceFileURL(img)), img.ID, img.ID, contentType, name, hash, img.Width, img.Height, picture)
		}
	}
	b.WriteString(`</ul>`)
	if shown := len(view.images); view.total > int64(shown) {
		total := strconv.FormatInt(view.total, 10)
		if view.viewAll == "" && view.total > GalleryTotalCap {
			total = fmt.Sprintf("more than %d", GalleryTotalCap)
		}
		fmt.Fprintf(&b, `<p class="gallery-shortcode__more">Showing %d of %s`, shown, total)
		if view.viewAll != "" && !tooltip {
			fmt.Fprintf(&b, ` <a href="%s">View all<span class="sr-only"> in %s</span></a>`,
				html.EscapeString(view.viewAll), html.EscapeString(opts.label))
		}
		b.WriteString(`</p>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

// resourceFileURL is the address a resource card's preview links to. The
// fragment names the file type for lightbox extensions that read it there.
func resourceFileURL(img GalleryImage) string {
	return fmt.Sprintf("/v1/resource/view?id=%d&v=%s#%s", img.ID, url.QueryEscape(img.Hash), img.ContentType)
}

// lintGallery reports the attribute, query-shape and placement errors the
// renderer shows. A query that does not parse is left to the MRQL pass.
func lintGallery(w *schemaWork, tk token, reloadSpans, linkSpans [][2]int, add func(start, end int, severity, msg string)) {
	if tk.matched {
		add(tk.start, tk.end, SeverityError, galleryBodyProblem)
	}
	opts, problem := parseGalleryAttrs(tk.attrs)
	if problem != "" {
		add(tk.start, tk.end, SeverityError, problem)
	}
	if opts.query != "" {
		if _, err := mrql.Parse(opts.query); err == nil {
			if _, err := composeGalleryQuery(opts.query); err != nil {
				start, end := attrOffsetW(w, tk, "query")
				add(start, end, SeverityError, err.Error())
			}
		}
	}
	if insideSpans(tk.start, reloadSpans) {
		add(tk.start, tk.end, SeverityError, galleryReloadProblem)
	}
	if insideSpans(tk.start, linkSpans) {
		add(tk.start, tk.end, SeverityError, galleryLinkProblem)
	}
}

// galleryLintQuery is the query and limit the MRQL pass validates: the one the
// renderer runs, or the authored text when that does not parse, so its error
// names the author's own words. ok is false when no query would run.
func galleryLintQuery(attrs map[string]string) (query string, limit int, ok bool) {
	opts, _ := parseGalleryAttrs(attrs)
	if opts.query == "" {
		return "", 0, false
	}
	if _, err := mrql.Parse(opts.query); err != nil {
		return opts.query, opts.limit, true
	}
	composed, err := composeGalleryQuery(opts.query)
	return composed, opts.limit, err == nil
}
