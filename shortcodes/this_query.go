package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"mahresources/mrql"
)

// templateMistake is something in a query shortcode only the author can fix. It
// renders as the error marker, not as a failed query.
type templateMistake struct{ msg string }

func (e *templateMistake) Error() string { return e.msg }

func mistakef(format string, args ...any) error {
	return &templateMistake{msg: fmt.Sprintf(format, args...)}
}

// queryFailureHTML renders what runTemplateQuery returned: the author's own
// mistake as shortcode name's marker, a surface that runs no queries as the
// inert comment, and anything else as the MRQL error element.
func queryFailureHTML(name string, err error, inline bool) string {
	var mistake *templateMistake
	switch {
	case errors.As(err, &mistake):
		return shortcodeErrorMarker(name, mistake.msg)
	case errors.Is(err, ErrQueryUnavailable):
		return unavailableComment(err)
	}
	return mrqlErrorHTML(err, inline)
}

// runTemplateQuery is the executor call of a shortcode whose query may read the
// entity it is rendered for ($this.id, $this.meta.camera). The values travel
// beside the query (QueryOptions.This), never inside its text. When the entity
// has no value for one of them the query does not run and the result is empty,
// for != as for =: "not this owner" of an entity without one is no question.
func runTemplateQuery(reqCtx context.Context, executor QueryExecutor, query string, opts QueryOptions, ctx MetaShortcodeContext) (*QueryResult, error) {
	values, missing, err := resolveThis(query, ctx)
	if err != nil {
		return nil, err
	}
	if missing {
		return emptyTemplateResult(query, opts)
	}
	opts.This = values
	return executor(reqCtx, query, opts)
}

// resolveThis reads the values of the query's $this references off ctx. missing
// is true when one has no value: no such key, null, empty text, no owner. The
// error is an author's mistake. A query that does not parse resolves to
// nothing, and the executor reports it.
func resolveThis(query string, ctx MetaShortcodeContext) (values map[string]any, missing bool, err error) {
	if !strings.Contains(query, "$this.") {
		return nil, false, nil
	}
	parsed, parseErr := mrql.Parse(query)
	if parseErr != nil {
		return nil, false, nil
	}
	names := mrql.ThisRefs(parsed)
	for _, name := range names {
		if err := mrql.CheckThisName(name); err != nil {
			return nil, false, &templateMistake{msg: err.Error()}
		}
	}
	if len(names) > 0 && !isDeferrableEntity(ctx) {
		// A list header has a category, not a group, resource or note.
		return nil, false, &templateMistake{msg: noEntityProblem(names[0])}
	}
	values = make(map[string]any, len(names))
	for _, name := range names {
		value, err := thisValue(name, ctx)
		if err != nil {
			return nil, false, err
		}
		if value == nil || value == "" {
			missing = true
			continue
		}
		values[name] = value
	}
	return values, missing, nil
}

// thisValue is one $this value: uint for an ID, else the decoded Meta scalar;
// nil when the entity has none.
func thisValue(name string, ctx MetaShortcodeContext) (any, error) {
	if path, ok := mrql.ThisMetaPath(name); ok {
		switch v := ctx.rawValueAtPath(path).(type) {
		case []any:
			return nil, mistakef("$this.%s is a list; use one value", name)
		case map[string]any:
			return nil, mistakef("$this.%s is an object; use one value", name)
		default:
			return v, nil
		}
	}
	id, ok := uint(0), false
	switch name {
	case "id":
		return ctx.EntityID, nil
	case "name":
		return readStringField(ctx.Entity, "Name"), nil
	case "owner":
		id, ok = relGroupID("owner", ctx)
	case "category":
		id, ok = carrierID(ctx)
	}
	if !ok || id == 0 {
		return nil, nil
	}
	return id, nil
}

// emptyTemplateResult is the result of a query that matches nothing, in the
// mode the query has: a summary still has its row, with 0 for a count. The
// query is checked, with stand-in values, so an invalid one fails for every
// entity and not only for those with the value.
func emptyTemplateResult(query string, opts QueryOptions) (*QueryResult, error) {
	q, err := mrql.Parse(query)
	if err != nil {
		return nil, err
	}
	if err := mrql.BindThisPlaceholders(q); err != nil {
		return nil, err
	}
	params := make(map[string]any, len(opts.Params))
	for k, v := range opts.Params {
		params[k] = v
	}
	if err := mrql.BindParams(q, params); err != nil {
		return nil, err
	}
	if err := mrql.Validate(q); err != nil {
		return nil, err
	}
	if opts.Paged {
		if err := CheckPagedQuery(q); err != nil {
			return nil, err
		}
	}
	result := &QueryResult{Mode: "flat"}
	if q.GroupBy != nil {
		result.Mode = "bucketed"
		if result.Columns = mrql.AggregatedColumns(q); result.Columns != nil {
			result.Mode = "aggregated"
			if row, ok := mrql.EmptySummaryRow(q); ok {
				result.Rows = []map[string]any{row}
			}
		}
	} else if opts.WantTotal {
		result.Total = new(int64)
	}
	return result, nil
}

// refuseThis is the message of a query shortcode that has no $this, for its
// query attribute; "" when the query uses none.
func refuseThis(name string, q *mrql.Query) string {
	if len(mrql.ThisRefs(q)) == 0 {
		return ""
	}
	return "$this does not work in [" + name + "]"
}

// IsCarrierSlot reports whether a template field renders for the category or
// type itself instead of one of its entities.
func IsCarrierSlot(field string) bool {
	switch strings.TrimSuffix(field, "CSS") {
	case "CustomListHeader", "CustomListFooter", "CustomListEmpty", "CustomFormGuide", "CustomCellHeader":
		return true
	}
	return false
}

// lintThis reports a $this reference with nothing to read: noEntity says that
// no entity is rendered where the query runs, and props are the entity's
// declared Meta keys, nil when they are not known.
func lintThis(query string, noEntity bool, props []string, add func(severity, msg string)) {
	if !noEntity && len(props) == 0 {
		return
	}
	q, err := mrql.Parse(query)
	if err != nil {
		return
	}
	for _, name := range mrql.ThisRefs(q) {
		if noEntity {
			add(SeverityError, noEntityProblem(name))
			return
		}
		if path, ok := mrql.ThisMetaPath(name); ok {
			if issue := metaPathIssueFor("$this.meta", "the query finds nothing", path, props); issue != "" {
				add(SeverityWarning, issue)
			}
		}
	}
}

func noEntityProblem(name string) string {
	return "$this." + name + ": there is no current entity here"
}
