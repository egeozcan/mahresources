package shortcodes

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"
)

const (
	minThumbnailHeight = 16
	maxThumbnailHeight = 1024

	thumbnailTypeProblem = "[thumbnail] shows a resource; for a query, add type = resource"
	thumbnailUnavailable = "thumbnail unavailable in this context"
)

// resourcePreviewURL is the address of a resource's preview picture. Zero
// width leaves the width to the picture's own shape. The hash keys the browser
// cache, so a changed file gets a new address. The result is not
// HTML-escaped.
func resourcePreviewURL(id uint, width, height int, hash string) string {
	size := fmt.Sprintf("&height=%d", height)
	if width > 0 {
		size = fmt.Sprintf("&width=%d", width) + size
	}
	return fmt.Sprintf("/v1/resource/preview?id=%d%s&v=%s", id, size, url.QueryEscape(hash))
}

// resourceDisplayName keeps a picture of a blank-named resource from having no
// accessible name.
func resourceDisplayName(id uint, name string) string {
	if strings.TrimSpace(name) == "" {
		return fmt.Sprintf("Resource %d", id)
	}
	return name
}

type thumbnailOptions struct {
	height int
	alt    string
	hasAlt bool // alt= was given; blank then means decorative
}

// parseThumbnailAttrs validates a [thumbnail] opener's attributes. problem is
// the author-facing message for the first invalid one, shared by the renderer
// and the linter.
func parseThumbnailAttrs(attrs map[string]string) (thumbnailOptions, string) {
	opts := thumbnailOptions{height: similarSizes["md"].px}
	size, height := strings.TrimSpace(attrs["size"]), strings.TrimSpace(attrs["height"])
	if size != "" && height != "" {
		return opts, "[thumbnail] takes size or height, not both"
	}
	if size != "" {
		s, ok := similarSizes[size]
		if !ok {
			return opts, `[thumbnail] size must be "sm", "md" or "lg"`
		}
		opts.height = s.px
	}
	if height != "" {
		n, ok := parseWholeNumber(height)
		if !ok || n < minThumbnailHeight || n > maxThumbnailHeight {
			return opts, fmt.Sprintf("[thumbnail] height must be a whole number from %d to %d", minThumbnailHeight, maxThumbnailHeight)
		}
		opts.height = n
	}
	alt, hasAlt := attrs["alt"]
	opts.alt, opts.hasAlt = strings.TrimSpace(alt), hasAlt
	return opts, ""
}

// RenderThumbnailShortcode renders [thumbnail]: the current resource's preview
// picture as one <img>. It is phrasing content with no link of its own, so it
// fits inside [link], a [reload] face and a preview slot. It looks nothing up.
func RenderThumbnailShortcode(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext) string {
	// The share server serves no preview route.
	if onPublicSharePage(reqCtx) {
		return shortcodeComment(thumbnailUnavailable)
	}
	opts, problem := parseThumbnailAttrs(sc.Attrs)
	if problem != "" {
		return shortcodeErrorMarker("thumbnail", problem)
	}
	if ctx.EntityType != "resource" || ctx.EntityID == 0 {
		return shortcodeErrorMarker("thumbnail", thumbnailTypeProblem)
	}
	alt := opts.alt
	if !opts.hasAlt {
		alt = resourceDisplayName(ctx.EntityID, readStringField(ctx.Entity, "Name"))
	}
	// The width attribute only reserves the space before the picture loads.
	width := ""
	w, _ := readUintField(ctx.Entity, "Width")
	h, _ := readUintField(ctx.Entity, "Height")
	if w > 0 && h > 0 {
		px := (uint64(w)*uint64(opts.height) + uint64(h)/2) / uint64(h)
		width = fmt.Sprintf(` width="%d"`, max(px, 1))
	}
	// The inline height is what sizes the picture: the page's reset sets
	// height: auto on every img, which overrides the attribute.
	return fmt.Sprintf(
		`<img class="mr-thumbnail" src="%s" alt="%s" height="%d"%s loading="lazy" decoding="async" style="height:%dpx">`,
		html.EscapeString(resourcePreviewURL(ctx.EntityID, 0, opts.height, readStringField(ctx.Entity, "Hash"))),
		html.EscapeString(alt), opts.height, width, opts.height)
}

// lintThumbnail reports the attribute errors the renderer shows.
func lintThumbnail(tk token, add func(start, end int, severity, msg string)) {
	if _, problem := parseThumbnailAttrs(tk.attrs); problem != "" {
		add(tk.start, tk.end, SeverityError, problem)
	}
}

// lintLinkedThumbnail warns about a [link] (the opener at tokens[i]) whose only
// content is a decorative thumbnail: that link has no accessible name.
func lintLinkedThumbnail(input string, tokens []token, i int, add func(start, end int, severity, msg string)) {
	link := tokens[i]
	if !link.matched || link.closeAt != i+2 || tokens[i+1].name != "thumbnail" || tokens[i+1].closing {
		return
	}
	img, closer := tokens[i+1], tokens[i+2]
	if strings.TrimSpace(input[link.end:img.start]+input[img.end:closer.start]) != "" {
		return
	}
	if alt, set := img.attrs["alt"]; set && strings.TrimSpace(alt) == "" {
		add(img.start, img.end, SeverityWarning,
			`[thumbnail alt=""] is all this [link] contains, so the link has no accessible name; drop alt="" or add text`)
	}
}
