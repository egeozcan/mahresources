package mrql

import (
	"strconv"
	"strings"
)

// AggregateAlias returns the output key of an aggregate: the name of its column
// in an aggregated result, the SQL select alias, and the name ORDER BY uses.
// It is the only place output keys are derived; every consumer (translator,
// validator, completer, column listing, result metadata) calls it.
//
// An AS alias wins. Otherwise the key is derived from the function and its
// field: count, count_{field}, count_distinct_{field}, sum_{field},
// median_{field}, p{p}_{field} (PERCENTILE, p normalised: 90 -> p90,
// 99.9 -> p99_9), percent, percent_{field}, and for COUNT_IF / PERCENT_IF
// count_if_{f} / percent_if_{f} where f is the first field the condition names.
func AggregateAlias(agg AggregateFunc) string {
	if agg.Alias != "" {
		return agg.Alias
	}
	switch agg.Name {
	case "COUNT":
		if agg.Field == nil {
			return "count"
		}
		if agg.Distinct {
			return "count_distinct_" + agg.Field.Name()
		}
		return "count_" + agg.Field.Name()
	case "PERCENT":
		if agg.Field == nil {
			return "percent"
		}
		return "percent_" + agg.Field.Name()
	case "PERCENTILE":
		field := ""
		if agg.Field != nil {
			field = agg.Field.Name()
		}
		return "p" + percentileKeyText(agg.Percentile) + "_" + field
	case "COUNT_IF", "PERCENT_IF":
		key := strings.ToLower(agg.Name)
		if field := firstConditionField(agg.Condition); field != "" {
			return key + "_" + field
		}
		return key
	}
	if agg.Field == nil {
		return strings.ToLower(agg.Name)
	}
	return strings.ToLower(agg.Name) + "_" + agg.Field.Name()
}

// GroupKeyAlias returns the output key of a GROUP BY key: bin_{field} for
// BIN(field, width), the field name otherwise.
func GroupKeyAlias(f *FieldExpr) string {
	if f.Bin != nil {
		return "bin_" + f.Name()
	}
	return f.Name()
}

// percentileKeyText renders a PERCENTILE's p for an output key: the shortest
// decimal form with '.' replaced by '_' (90 -> "90", 90.0 -> "90", 99.9 ->
// "99_9").
func percentileKeyText(p *NumberLiteral) string {
	if p == nil {
		return ""
	}
	return strings.ReplaceAll(strconv.FormatFloat(p.Value, 'f', -1, 64), ".", "_")
}

// firstConditionField returns the first field a COUNT_IF / PERCENT_IF
// condition names, in source order, or "" when it names none (for example only
// SIMILAR TO resource(5)).
func firstConditionField(node Node) string {
	switch n := node.(type) {
	case *BinaryExpr:
		if f := firstConditionField(n.Left); f != "" {
			return f
		}
		return firstConditionField(n.Right)
	case *NotExpr:
		return firstConditionField(n.Expr)
	case *ComparisonExpr:
		return n.Field.Name()
	case *InExpr:
		return n.Field.Name()
	case *IsExpr:
		return n.Field.Name()
	case *ScopeCondition:
		return scopeFieldName
	}
	return ""
}
