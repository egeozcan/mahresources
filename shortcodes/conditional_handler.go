package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// resolveConditionalValue resolves the tested value for one condition, reading
// its source attributes with the given numbered suffix ("" for the base
// condition, "2"/"3"/… for additional multi-value conditions). Priority mirrors
// the single-condition behavior: mrql, then field, then the loop element el,
// then meta path.
func resolveConditionalValue(reqCtx context.Context, attrs map[string]string, suffix string, ctx MetaShortcodeContext, el *loopElement, executor QueryExecutor, params map[string]string) (any, error) {
	attr := func(base string) string { return attrs[base+suffix] }

	if query := attr("mrql"); query != "" && executor != nil {
		scope := resolveScopeKeyword(attr("scope"), ctx)
		limit := parseIntAttr(attr("limit"), defaultMRQLShortcodeLimit)
		buckets := parseIntAttr(attr("buckets"), defaultMRQLShortcodeBuckets)
		opts := QueryOptions{
			Params:       params,
			Limit:        limit,
			Buckets:      buckets,
			ScopeGroupID: scope,
		}
		agg := attr("aggregate")
		if agg == totalKey {
			opts = totalOptions(opts)
		}
		result, err := runTemplateQuery(reqCtx, executor, query, opts, ctx)
		if err != nil {
			return nil, err
		}
		if result == nil {
			return nil, nil
		}
		if agg == totalKey {
			return totalFromResult(result)
		}
		// Aggregated results need an explicit column to test; other modes fold to
		// a count. extractScalarFromResult is the shared value-extraction helper
		// (also used by inline [mrql value=]), so the two can never drift apart.
		if result.Mode == "aggregated" {
			if agg == "" {
				return nil, fmt.Errorf("mrql aggregated results require aggregate=\"column_name\" attribute")
			}
			return extractScalarFromResult(result, agg), nil
		}
		return extractScalarFromResult(result, "count"), nil
	}
	if statMetric, hasStat := attrs["stat"+suffix]; hasStat {
		// Check loader before entity type so surfaces without a loader (public
		// shares, entity pickers, template-run tools) emit the unavailable
		// comment rather than a wrong-entity error box.
		loader := groupStatsLoaderFrom(reqCtx)
		if loader == nil {
			return nil, ErrStatsUnavailable
		}
		if ctx.EntityType != "group" || ctx.EntityID == 0 {
			return nil, errStatsWrongEntity
		}
		metric := strings.TrimSpace(statMetric)
		if !isValidGroupStatMetric(metric) {
			return nil, &templateMistake{msg: fmt.Sprintf("unknown stat %q", metric)}
		}
		stats, err := loader(reqCtx, ctx.EntityID)
		if err != nil {
			if errors.Is(err, ErrStatsUnavailable) {
				return nil, ErrStatsUnavailable
			}
			return nil, &statsLookupError{err: err}
		}
		val, ok := statsMetricValue(stats, metric)
		if !ok {
			return nil, nil
		}
		return val, nil
	}
	if fieldName := attr("field"); fieldName != "" && ctx.Entity != nil {
		field, ok, err := ctx.property(fieldName)
		if err != nil || !ok {
			return nil, err
		}
		return formatFieldValue(field), nil
	}
	if path := strings.TrimSpace(attr("item")); path != "" && el != nil {
		return conditionItemValue(el.value, path), nil
	}
	return ctx.rawValueAtPath(attr("path")), nil
}

// hasConditionSource reports whether a numbered-suffix condition names any value
// source (mrql/field/path), a tag or a loop element (item). Used to stop the
// multi-value suffix loop. An empty tag= or item= counts: it is a mistake
// conditionProblem reports.
func hasConditionSource(attrs map[string]string, suffix string) bool {
	for _, source := range []string{"tag", "item", "stat"} {
		if _, ok := attrs[source+suffix]; ok {
			return true
		}
	}
	return attrs["mrql"+suffix] != "" || attrs["field"+suffix] != "" || attrs["path"+suffix] != ""
}

// condFold folds booleans incrementally with the combine mode, so no slice of
// every result is kept: AND by default, OR when any. Nothing folded is false.
type condFold struct {
	any  bool
	seen bool
	val  bool
}

func (f *condFold) add(r bool) {
	if !f.seen {
		f.seen, f.val = true, r
		return
	}
	if f.any {
		f.val = f.val || r
	} else {
		f.val = f.val && r
	}
}

func (f *condFold) result() bool { return f.seen && f.val }

// evaluateConditionSet resolves and evaluates every condition on the attribute
// set — the base condition plus any numbered-suffix conditions (path2, eq2, …) —
// folding operators within a condition and the conditions themselves with the
// same combine mode: all (AND, default) or any (OR, combine="any"). Returns an
// error only when a source (e.g. an MRQL query) fails to resolve. Every source
// is still resolved, as before; the context is consulted before each condition,
// operator and result fold, and a stopped render ends the loop.
func evaluateConditionSet(reqCtx context.Context, attrs map[string]string, ctx MetaShortcodeContext, el *loopElement, executor QueryExecutor) (bool, error) {
	m := meterFrom(reqCtx)
	fold := condFold{any: attrs["combine"] == "any"}
	// The param-* attributes are the same for every numbered source of this
	// attribute set, so they are collected once.
	params := collectShortcodeParams(attrs)
	for i := 1; ; i++ {
		suffix := ""
		if i >= 2 {
			suffix = strconv.Itoa(i)
			if !hasConditionSource(attrs, suffix) {
				break
			}
		}
		if !m.alive() {
			return false, m.Err()
		}
		if name := attrs["tag"+suffix]; name != "" {
			tagged, err := entityHasTag(reqCtx, ctx, name)
			if err != nil {
				return false, err
			}
			fold.add(tagged)
			continue
		}
		value, err := resolveConditionalValue(reqCtx, attrs, suffix, ctx, el, executor, params)
		if err != nil {
			return false, err
		}
		observeUnreadableDate(reqCtx, attrs, suffix, value)
		fold.add(evaluateConditionM(m, value, attrs, suffix, fold.any))
	}
	if err := m.Err(); err != nil {
		return false, err
	}
	return fold.result(), nil
}

func evaluateConditionM(m *renderMeter, value any, attrs map[string]string, suffix string, combineAny bool) bool {
	fold := condFold{any: combineAny}
	// The value's text is built once per condition, not once per operator.
	var text string
	var haveText bool
	str := func() string {
		if !haveText {
			text, haveText = fmt.Sprint(value), true
		}
		return text
	}
	for _, op := range conditionalOperators {
		operand, ok := attrs[op+suffix]
		if !ok {
			continue
		}
		if !m.alive() {
			return false
		}
		fold.add(evaluateOperatorM(m, value, str, op, operand))
	}
	return fold.result()
}

func evaluateOperatorM(m *renderMeter, value any, str func() string, op, operand string) bool {
	switch op {
	case "eq":
		return str() == operand
	case "neq":
		return str() != operand
	case "gt", "gte", "lt", "lte":
		lhs, lhsOk := toFloat(value)
		rhs, rhsOk := toFloat(operand)
		if !lhsOk || !rhsOk {
			return false
		}
		switch op {
		case "gt":
			return lhs > rhs
		case "gte":
			return lhs >= rhs
		case "lt":
			return lhs < rhs
		default:
			return lhs <= rhs
		}
	case "in":
		target := str()
		// Walk the operand in place rather than splitting it into a slice.
		for rest, more := operand, true; more; {
			var item string
			item, rest, more = strings.Cut(rest, ",")
			if strings.TrimSpace(item) == target {
				return true
			}
			if !m.tick() {
				return false
			}
		}
		return false
	case "contains":
		return strings.Contains(str(), operand)
	case "matches":
		re, ok := m.regexp(operand)
		if !ok || re == nil {
			return false
		}
		return re.MatchString(str())
	case "before", "after", "on":
		return evaluateDateOperator(m.renderNow(), value, op, operand)
	case "empty":
		return value == nil || str() == ""
	case "not-empty":
		return value != nil && str() != ""
	}
	return false
}

func toFloat(v any) (float64, bool) {
	switch val := v.(type) {
	case float64:
		return val, true
	case string:
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		f, err := strconv.ParseFloat(fmt.Sprint(v), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	}
}

func RenderConditionalShortcode(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, renderer PluginRenderer, executor QueryExecutor, depth int) string {
	return renderConditional(reqCtx, sc, ctx, nil, renderer, executor, depth)
}

// renderConditional is RenderConditionalShortcode with the loop element el
// bound, or none when el is nil.
func renderConditional(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, el *loopElement, renderer PluginRenderer, executor QueryExecutor, depth int) string {
	if !sc.IsBlock {
		// A [conditional] with no closing tag can't gate anything — surface it as
		// an author-facing marker instead of leaking the raw opening tag.
		return shortcodeErrorMarker("conditional", "conditional requires a closing [/conditional]")
	}

	m := meterFrom(reqCtx)
	branches := splitBranchesM(m, sc.InnerContent)
	if m.Err() != nil {
		return ""
	}
	for i := range branches {
		if i == 0 {
			// Branch 0 is guarded by the opening tag's attrs; [elseif] arms by
			// their own attrs.
			branches[i].Attrs = sc.Attrs
		}
		if _, problem := conditionProblem(branches[i].Attrs, el != nil); problem != "" {
			return shortcodeErrorMarker("conditional", problem)
		}
	}
	for _, br := range branches {
		if !m.alive() {
			return ""
		}
		matched := true
		if !br.IsElse {
			ok, err := evaluateConditionSet(reqCtx, br.Attrs, ctx, el, executor)
			if err != nil {
				if errors.Is(err, errTagsUnavailable) {
					return shortcodeComment("conditional tag= unavailable in this context")
				}
				if errors.Is(err, ErrStatsUnavailable) {
					return shortcodeComment("conditional stat= unavailable in this context")
				}
				if m.Err() != nil && !errors.Is(err, ErrQueryUnavailable) {
					return ""
				}
				var statsErr *statsLookupError
				if errors.As(err, &statsErr) {
					return statsErrorHTML("conditional", statsErr.err)
				}
				// Not "no match": no [elseif] or [else] arm may be taken, so
				// the failure stands for the whole conditional.
				return queryFailureHTML("conditional", err, false)
			}
			matched = ok
		}
		if matched {
			if br.Content == "" {
				return ""
			}
			if el != nil {
				return renderElementBranch(reqCtx, br.Content, ctx, *el, renderer, executor, depth)
			}
			return processWithDepth(reqCtx, br.Content, ctx, renderer, executor, depth+1)
		}
	}
	return ""
}
