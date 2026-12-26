package mrql

import (
	"slices"
	"strings"
)

// EmptySummaryRow is the row a summary gives when nothing matches: 0 for the
// counts and nil for the rest. ok is false when there is no such row, because
// the query is no summary or its HAVING, LIMIT or OFFSET leaves it out. It is
// for a query that is known to match nothing without running: values must be
// bound, and a $this reference that has a stand-in counts as having no value.
func EmptySummaryRow(q *Query) (row map[string]any, ok bool) {
	if !q.IsSummary() {
		return nil, false
	}
	gb := q.GroupBy
	if gb.SummaryLimit != nil && *gb.SummaryLimit == 0 || gb.SummaryOffset != nil && *gb.SummaryOffset > 0 {
		return nil, false
	}
	if gb.Having != nil {
		if holds, known := havingOnNoRows(gb.Having); !known || !holds {
			return nil, false
		}
	}
	row = make(map[string]any, len(gb.Aggregates))
	for _, agg := range gb.Aggregates {
		row[AggregateAlias(agg)] = nil
		if countsRows(agg) {
			row[AggregateAlias(agg)] = int64(0)
		}
	}
	return row, true
}

func countsRows(agg AggregateFunc) bool {
	return slices.Contains([]string{"COUNT", "COUNT_IF"}, agg.Name)
}

// havingOnNoRows evaluates a HAVING expression over no rows as SQL does: known
// is false for NULL, which every aggregate but a count is there.
func havingOnNoRows(node Node) (holds, known bool) {
	switch n := node.(type) {
	case *NotExpr:
		holds, known = havingOnNoRows(n.Expr)
		return !holds, known
	case *BinaryExpr:
		l, lk := havingOnNoRows(n.Left)
		r, rk := havingOnNoRows(n.Right)
		if n.Operator.Type == TokenOr {
			return lk && l || rk && r, lk && l || rk && r || lk && rk
		}
		return lk && l && rk && r, lk && !l || rk && !r || lk && rk
	case *HavingComparison:
		number, ok := n.Value.(*NumberLiteral)
		if !ok || !countsRows(n.Agg) || number.Token.Type == TokenParam && strings.HasPrefix(number.Token.Value, thisPrefix) {
			return false, false
		}
		switch n.Operator.Type {
		case TokenEq:
			return number.Value == 0, true
		case TokenNeq:
			return number.Value != 0, true
		case TokenGt:
			return 0 > number.Value, true
		case TokenGte:
			return 0 >= number.Value, true
		case TokenLt:
			return 0 < number.Value, true
		case TokenLte:
			return 0 <= number.Value, true
		}
	}
	return false, false
}
