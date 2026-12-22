package mrql

import (
	"fmt"
)

func init() { hintRules = append(hintRules, afterPeriodHints) }

// afterPeriodHints points out `created > "2026-01-01"`: the whole day is left
// out, which is easily written by someone who wants it in.
func afterPeriodHints(q *Query) []Hint {
	var hints []Hint
	check := func(f *FieldExpr, op Token, value Node) {
		v, ok := value.(*StringLiteral)
		if !ok || f == nil || op.Type != TokenGt {
			return
		}
		fd, ok := comparedField(f, q.EntityType)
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

// walkComparisons visits every `field op value` of a query: the filter, the
// conditions of COUNT_IF and PERCENT_IF, and HAVING.
func walkComparisons(q *Query, visit func(f *FieldExpr, op Token, value Node)) {
	var walk func(Node)
	walk = func(node Node) {
		switch n := node.(type) {
		case *BinaryExpr:
			walk(n.Left)
			walk(n.Right)
		case *NotExpr:
			walk(n.Expr)
		case *ComparisonExpr:
			visit(n.Field, n.Operator, n.Value)
		case *HavingComparison:
			walk(n.Agg.Condition)
			visit(n.Agg.Field, n.Operator, n.Value)
		}
	}
	walk(q.Where)
	if q.GroupBy != nil {
		for _, agg := range q.GroupBy.Aggregates {
			walk(agg.Condition)
		}
		walk(q.GroupBy.Having)
	}
}
