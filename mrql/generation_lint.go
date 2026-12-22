package mrql

import "unicode"

const (
	MaxGeneratedLimit  = 500
	MaxGeneratedOffset = 10000
)

func LintGeneratedQuery(q *Query) []map[string]any {
	var errs []map[string]any
	add := func(pos int, msg string) {
		err := map[string]any{"message": msg}
		if pos >= 0 {
			err["pos"] = pos
			err["length"] = 1
		}
		errs = append(errs, err)
	}

	if q.Limit > MaxGeneratedLimit || q.Limit == 0 {
		add(-1, "LIMIT must be between 1 and 500 for generated MRQL")
	}
	if q.Offset > MaxGeneratedOffset {
		add(-1, "OFFSET must be between 0 and 10000 for generated MRQL")
	}
	// Generated queries must be directly runnable; parameter placeholders
	// ($name) would leave the query unbound and unexecutable.
	if len(ListParams(q)) > 0 {
		add(-1, "generated MRQL must not contain parameter placeholders ($name)")
	}

	walkGeneratedNode(q.Where, func(n Node) {
		if expr, ok := n.(*TextSearchExpr); ok && !containsAlphaNum(expr.Value.Value) {
			add(expr.Pos(), "TEXT search must contain at least one alphanumeric term")
		}
	})

	return errs
}

func walkGeneratedNode(n Node, visit func(Node)) {
	if n == nil {
		return
	}
	visit(n)
	switch x := n.(type) {
	case *BinaryExpr:
		walkGeneratedNode(x.Left, visit)
		walkGeneratedNode(x.Right, visit)
	case *NotExpr:
		walkGeneratedNode(x.Expr, visit)
	}
}

func containsAlphaNum(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}
