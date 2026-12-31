package shortcodes

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
)

// [conditional tag="..."]: whether the entity has a tag of exactly this name.
// It is a complete test, so it takes no operator, and it ignores case as MRQL's
// tags = "..." does. (SQLite's LOWER folds only A to Z, so on SQLite the query
// tells "Über" from "über" where this does not.)

// errTagsUnavailable is a surface that does not know the entity's tags: a
// public share page, or an entity loaded without them. The whole conditional
// becomes a comment, never "not tagged".
var errTagsUnavailable = errors.New("the entity's tags are not available in this context")

// errNoTags is an entity that cannot have tags, such as the category of a list
// header.
var errNoTags = errors.New("[conditional tag=] tests the tags of a group, a note or a resource")

// entityHasTag reports whether the context's entity has the tag name. On a row
// of a query result it loads the tags of every row.
func entityHasTag(reqCtx context.Context, ctx MetaShortcodeContext, name string) (bool, error) {
	if onPublicSharePage(reqCtx) || ctx.Entity == nil {
		return false, errTagsUnavailable
	}
	if _, ok := traversePropertyPath(ctx.Entity, "Tags", false); !ok {
		return false, errNoTags
	}
	tags, ok, err := ctx.property("Tags")
	if err != nil {
		return false, err
	}
	if !ok || tags.Kind() != reflect.Slice || tags.IsNil() {
		return false, errTagsUnavailable
	}
	want := strings.ToLower(name)
	for i := 0; i < tags.Len(); i++ {
		if strings.ToLower(readStringField(tags.Index(i).Interface(), "Name")) == want {
			return true, nil
		}
	}
	return false, nil
}

// tagConditionProblem is the first mistake in the tag condition with the given
// suffix, with the attribute that holds it. next is the number a further
// condition would take.
func tagConditionProblem(attrs map[string]string, suffix string, next int) (attr, problem string) {
	if strings.TrimSpace(attrs["tag"+suffix]) == "" {
		return "tag" + suffix, "tag" + suffix + "= needs the name of a tag"
	}
	for _, other := range append([]string{"path", "field", "mrql", "item", "stat"}, conditionalOperators...) {
		if _, set := attrs[other+suffix]; set {
			n := strconv.Itoa(next)
			return other + suffix, "tag" + suffix + "= is a complete test; use path" + n + "=, eq" + n + "= for a second one"
		}
	}
	return "", ""
}

// tagAttr is the first attribute that tests a tag, "" when none does.
func tagAttr(attrs map[string]string) string {
	for _, suffix := range conditionSuffixes(attrs) {
		if attrs["tag"+suffix] != "" {
			return "tag" + suffix
		}
	}
	return ""
}

// lintTagCondition adds the hints for a set without a conditionProblem.
func lintTagCondition(w *schemaWork, guard token, attrs map[string]string, tagExists func(string) bool, add func(start, end int, severity, msg string)) {
	report := func(attr, severity, msg string) {
		start, end := attrOffsetW(w, guard, attr)
		add(start, end, severity, "[conditional] "+msg)
	}
	for i, suffix := range conditionSuffixes(attrs) {
		if !w.step() {
			return
		}
		name := attrs["tag"+suffix]
		switch {
		case name == "":
			_, eq := attrs["eq"+suffix]
			_, contains := attrs["contains"+suffix]
			if attrs["field"+suffix] == "Tags" && (eq || contains) {
				report("field"+suffix, SeverityWarning, `field="Tags" is the tags as JSON, so a test of it also matches parts of other names and descriptions: use tag="name"`)
			}
		case tagExists != nil && !tagExists(name):
			msg := "no tag is named \"" + name + "\""
			if strings.Contains(name, ",") {
				msg += "; tag= takes one name, so write a second one as tag" + strconv.Itoa(i+2) + "="
			}
			report("tag"+suffix, SeverityWarning, msg)
		case tagExists == nil && strings.Contains(name, ","):
			report("tag"+suffix, SeverityWarning, "a comma is part of the tag's name; write a second name as tag"+strconv.Itoa(i+2)+"=")
		}
	}
}
