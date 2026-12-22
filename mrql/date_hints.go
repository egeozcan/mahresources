package mrql

import (
	"fmt"
	"strings"
)

func init() { hintRules = append(hintRules, afterPeriodHints, quotedFunctionHints) }

// afterPeriodHints points out `created > "2026-01-01"`: the whole day is left
// out, which is easily written by someone who wants it in.
func afterPeriodHints(q *Query) []Hint {
	var hints []Hint
	check := func(f *FieldExpr, entityType EntityType, op Token, value Node) {
		v, ok := value.(*StringLiteral)
		if !ok || f == nil || op.Type != TokenGt {
			return
		}
		fd, ok := comparedField(f, entityType)
		if !ok || fd.Type != FieldDateTime {
			return
		}
		p, ok, _ := parseTypedPeriod(v.Value)
		if !ok {
			return
		}
		included := p.start.Format("2 January")
		starts := p.next.Format("2 January")
		switch len(v.Value) {
		case len("2006-01"):
			included = p.start.Format("January")
		case len("2006"):
			included = v.Value
		}
		if p.next.Year() != p.start.Year() {
			starts = p.next.Format("2 January 2006")
		}
		hints = append(hints, Hint{
			Message: fmt.Sprintf("> %q starts on %s; use >= to include %s", v.Value, starts, included),
			Pos:     op.Pos,
			Length:  v.Token.Pos + v.Token.Length - op.Pos,
		})
	}
	walkComparisons(q, check)
	return hints
}

// quotedFunctionHints points out a date function that was written as text:
// `created = "TODAY()"` or `meta.due < NOW`. On a meta key a quoted word
// without parentheses is left alone, because it can be a value.
func quotedFunctionHints(q *Query) []Hint {
	var hints []Hint
	walkComparisons(q, func(f *FieldExpr, entityType EntityType, op Token, value Node) {
		v, ok := value.(*StringLiteral)
		if !ok || f == nil || isPatternOperator(op) {
			return
		}
		name, called := strings.CutSuffix(strings.ToUpper(strings.TrimSpace(v.Value)), "()")
		if !isFunctionName(name) {
			return
		}
		fd, ok := comparedField(f, entityType)
		quoted := v.Token.Type == TokenString
		switch {
		case !ok:
			return
		case fd.Type == FieldMeta && quoted && !called:
			return
		case fd.Type != FieldMeta && fd.Type != FieldDateTime:
			return
		}
		why := name + " without parentheses is text"
		if quoted {
			why = "in quotes it is text"
		}
		hints = append(hints, Hint{
			Message: fmt.Sprintf("did you mean %s()? %s", name, why),
			Pos:     v.Token.Pos,
			Length:  v.Token.Length,
		})
	})
	return hints
}

// walkComparisons visits every `field op value` of a query: the filter, the
// conditions of COUNT_IF and PERCENT_IF, and HAVING. A list is visited value by
// value. entityType is the type the field is read on, as in visitFields.
func walkComparisons(q *Query, visit func(f *FieldExpr, entityType EntityType, op Token, value Node)) {
	var walk func(Node, EntityType)
	walk = func(node Node, entityType EntityType) {
		switch n := node.(type) {
		case *BinaryExpr:
			walk(n.Left, guardedType(n.Left, entityType))
			walk(n.Right, guardedType(n.Right, entityType))
		case *NotExpr:
			walk(n.Expr, guardedType(n.Expr, entityType))
		case *ComparisonExpr:
			visit(n.Field, entityType, n.Operator, n.Value)
		case *InExpr:
			for _, value := range n.Values {
				visit(n.Field, entityType, n.InToken, value)
			}
		case *HavingComparison:
			walk(n.Agg.Condition, entityType)
			visit(n.Agg.Field, entityType, n.Operator, n.Value)
		}
	}
	walk(q.Where, q.EntityType)
	if q.GroupBy != nil {
		for _, agg := range q.GroupBy.Aggregates {
			walk(agg.Condition, q.EntityType)
		}
		walk(q.GroupBy.Having, q.EntityType)
	}
}
