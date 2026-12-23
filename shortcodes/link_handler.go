package shortcodes

import (
	"context"
	"fmt"
	"html"
	"reflect"
)

// unresolvedScopeSentinel mirrors mrql.UnresolvedScopeSentinel — the scope ID
// callers stamp when an entity's owning/parent/root group could not be
// resolved. [link] never emits a link to this sentinel. Kept as a local
// constant so the leaf shortcodes package stays free of an mrql import.
const unresolvedScopeSentinel = ^uint(0) >> 1

// RenderLinkShortcode expands a [link] shortcode into a detail-page URL.
// Inline form ([link to="…"]) renders just the HTML-escaped URL, so authors can
// write <a href="[link]" class="…">. Block form ([link]inner[/link]) renders a
// full <a href="URL">processed inner</a>. When the target cannot be resolved
// (unknown to=, unset category, or an unresolved scope sentinel), the inline
// form renders nothing and the block form renders its processed inner without a
// wrapping anchor.
func RenderLinkShortcode(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, renderer PluginRenderer, executor QueryExecutor, depth int) string {
	url, ok := resolveLinkURL(sc.Attrs["to"], ctx)

	if sc.IsBlock {
		inner := processWithDepth(context.WithValue(reqCtx, linkBodyKey{}, true), sc.InnerContent, ctx, renderer, executor, depth+1)
		if !ok {
			return inner
		}
		return fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(url), inner)
	}

	if !ok {
		return ""
	}
	return html.EscapeString(url)
}

// linkBodyKey marks the render of a [link] body. An <a> cannot hold another, so
// a shortcode made of links refuses to expand there.
type linkBodyKey struct{}

func withinLinkBody(reqCtx context.Context) bool {
	return reqCtx.Value(linkBodyKey{}) != nil
}

// resolveLinkURL maps the to= target to a detail-page URL using the entity
// context. Returns ok=false when no valid target exists.
func resolveLinkURL(to string, ctx MetaShortcodeContext) (string, bool) {
	switch to {
	case "", "self":
		switch ctx.EntityType {
		case "group":
			return fmt.Sprintf("/group?id=%d", ctx.EntityID), true
		case "resource":
			return fmt.Sprintf("/resource?id=%d", ctx.EntityID), true
		case "note":
			return fmt.Sprintf("/note?id=%d", ctx.EntityID), true
		}
		return "", false

	case "owner", "root":
		gid, _ := relGroupID(to, ctx)
		return groupURL(gid)

	case "category":
		return resolveCategoryURL(ctx)
	}
	return "", false
}

// relGroupID resolves a relation keyword to a group ID: "owner" is the group
// that owns this entity (a group's own scope ID is itself, so its owner is the
// parent scope) and "root" is the top of the ownership chain. ok is false for an
// unknown keyword and for an entity with no such group (zero or the unresolved
// sentinel). Shared by [link to=] and [using rel=] so the two cannot disagree on
// which group a keyword names.
func relGroupID(rel string, ctx MetaShortcodeContext) (uint, bool) {
	var gid uint
	switch rel {
	case "owner":
		if ctx.EntityType == "group" {
			gid = ctx.ParentGroupID
		} else {
			gid = ctx.ScopeGroupID
		}
	case "root":
		gid = ctx.RootGroupID
	default:
		return 0, false
	}
	if gid == 0 || gid == unresolvedScopeSentinel {
		return 0, false
	}
	return gid, true
}

// groupURL builds a /group?id= URL for a resolved group ID, rejecting the
// zero and unresolved-sentinel values.
func groupURL(gid uint) (string, bool) {
	if gid == 0 || gid == unresolvedScopeSentinel {
		return "", false
	}
	return fmt.Sprintf("/group?id=%d", gid), true
}

// resolveCategoryURL reads the entity's category/type ID via reflection and
// builds the carrier's detail-page URL.
func resolveCategoryURL(ctx MetaShortcodeContext) (string, bool) {
	id, ok := carrierID(ctx)
	if !ok || id == 0 {
		return "", false
	}
	path := map[string]string{"group": "/category?id=%d", "resource": "/resourceCategory?id=%d", "note": "/noteType?id=%d"}[ctx.EntityType]
	return fmt.Sprintf(path, id), true
}

// carrierID is the ID of the entity's category, resource category or note type.
func carrierID(ctx MetaShortcodeContext) (uint, bool) {
	switch ctx.EntityType {
	case "group":
		return readUintField(ctx.Entity, "CategoryId")
	case "resource":
		return readUintField(ctx.Entity, "ResourceCategoryId")
	case "note":
		return readUintField(ctx.Entity, "NoteTypeId")
	}
	return 0, false
}

// readUintField returns the uint value of a named field on entity, following a
// pointer field or a nil-safe pointer entity. Handles both *uint and plain uint
// carrier fields.
func readUintField(entity any, name string) (uint, bool) {
	if entity == nil {
		return 0, false
	}
	v := reflect.ValueOf(entity)
	if v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return 0, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return 0, false
	}
	f := v.FieldByName(name)
	if !f.IsValid() {
		return 0, false
	}
	if f.Kind() == reflect.Ptr {
		if f.IsNil() {
			return 0, false
		}
		f = f.Elem()
	}
	switch f.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return uint(f.Uint()), true
	default:
		return 0, false
	}
}

// readStringField returns the string value of a named field on entity (a
// struct or a pointer to one), or "" when the field is missing, not a string or
// the entity is nil. It is readUintField's string counterpart, for handlers that
// read a name or hash off a result entity without importing its model.
func readStringField(entity any, name string) string {
	if entity == nil {
		return ""
	}
	v := reflect.ValueOf(entity)
	if v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return ""
	}
	f := v.FieldByName(name)
	if !f.IsValid() {
		return ""
	}
	if f.Kind() == reflect.Ptr {
		if f.IsNil() {
			return ""
		}
		f = f.Elem()
	}
	if f.Kind() != reflect.String {
		return ""
	}
	return f.String()
}
