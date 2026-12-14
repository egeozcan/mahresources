package mrql

import "fmt"

// statisticsNotExecutable rejects the statistics constructs the language
// accepts but whose SQL is not built yet: the new aggregates (MEDIAN,
// PERCENTILE, IQR, STDDEV, VARIANCE, PERCENT, COUNT_IF, PERCENT_IF),
// COUNT(field) and COUNT(DISTINCT field), `.count` arguments and keys, and
// BIN keys. Without it the translator would emit SQL for a name it does not
// know. A summary over the existing aggregates needs no SQL of its own and is
// not rejected.
//
// TODO(M2): delete this file once translator_statistics execution lands; every
// construct named here gets real SQL on SQLite and PostgreSQL.
func statisticsNotExecutable(q *Query) error {
	if q == nil || q.GroupBy == nil {
		return nil
	}
	for _, f := range q.GroupBy.Fields {
		if f.Bin != nil {
			return statisticsNotExecutableError(f.Bin.Keyword, "BIN")
		}
		if isCountPseudo(f) {
			return statisticsNotExecutableError(f.Parts[0], f.Name()+" as a GROUP BY key")
		}
	}
	for _, agg := range q.GroupBy.Aggregates {
		if err := aggregateNotExecutable(agg); err != nil {
			return err
		}
	}
	return havingNotExecutable(q.GroupBy.Having)
}

func havingNotExecutable(node Node) error {
	switch n := node.(type) {
	case *BinaryExpr:
		if err := havingNotExecutable(n.Left); err != nil {
			return err
		}
		return havingNotExecutable(n.Right)
	case *NotExpr:
		return havingNotExecutable(n.Expr)
	case *HavingComparison:
		return aggregateNotExecutable(n.Agg)
	}
	return nil
}

func aggregateNotExecutable(agg AggregateFunc) error {
	switch agg.Name {
	case "SUM", "AVG", "MIN", "MAX":
	case "COUNT":
		if agg.Field == nil {
			return nil
		}
		return statisticsNotExecutableError(agg.Token, "COUNT(field)")
	default:
		return statisticsNotExecutableError(agg.Token, agg.Name)
	}
	if agg.Field != nil && isCountPseudo(agg.Field) {
		return statisticsNotExecutableError(agg.Token, agg.Name+"(<relation>.count)")
	}
	return nil
}

func statisticsNotExecutableError(tok Token, what string) error {
	return &TranslateError{
		Message: fmt.Sprintf("%s is accepted by the parser but cannot be executed yet", what),
		Pos:     tok.Pos,
	}
}

// isCountPseudo reports whether f is spelled <relation>.count (meta.count is a
// meta key, not a pseudo-field).
func isCountPseudo(f *FieldExpr) bool {
	return len(f.Parts) == 2 && f.Parts[1].Value == "count" && f.Parts[0].Value != "meta"
}
