package mrql

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// AggregatedColumns returns the ordered result-map column names for an
// aggregated GROUP BY query: the (deduplicated) group-by field names followed
// by the aggregate aliases, matching the SELECT aliases used by
// BuildAggregatedGroupBy. Returns nil when the query is not an aggregated
// GROUP BY. Call after Validate (which deduplicates GroupBy.Fields).
func AggregatedColumns(q *Query) []string {
	if q == nil || q.GroupBy == nil || len(q.GroupBy.Aggregates) == 0 {
		return nil
	}
	cols := make([]string, 0, len(q.GroupBy.Fields)+len(q.GroupBy.Aggregates))
	for _, f := range q.GroupBy.Fields {
		cols = append(cols, GroupKeyAlias(f))
	}
	for _, agg := range q.GroupBy.Aggregates {
		cols = append(cols, AggregateAlias(agg))
	}
	return cols
}

// BucketKeyColumns returns the ordered group-by key column names for a bucketed
// GROUP BY query (the field names, matching MRQLBucket.Key entries). Returns
// nil when the query is not a bucketed GROUP BY.
func BucketKeyColumns(q *Query) []string {
	if q == nil || q.GroupBy == nil || len(q.GroupBy.Aggregates) > 0 {
		return nil
	}
	cols := make([]string, 0, len(q.GroupBy.Fields))
	for _, f := range q.GroupBy.Fields {
		cols = append(cols, GroupKeyAlias(f))
	}
	return cols
}

// ListParams returns the distinct parameter placeholder names ($name) used in
// the query, in first-appearance order. Names are returned without the leading
// '$'. Placeholders are only valid in value positions (comparison RHS, IN list
// items, HAVING comparison RHS, and the same positions inside COUNT_IF /
// PERCENT_IF conditions), so those are the only positions walked. PERCENTILE's
// p and BIN's width are structural literals, not parameters. A $this.<name>
// reference is not a parameter anyone can supply, so it is left out (ThisRefs).
func ListParams(q *Query) []string {
	if q == nil {
		return nil
	}
	var names []string
	seen := map[string]bool{}
	walkValueNodes(q, func(np *Node) {
		if pr, ok := (*np).(*ParamRef); ok && !isThisRef(pr.Name) {
			if !seen[pr.Name] {
				seen[pr.Name] = true
				names = append(names, pr.Name)
			}
		}
	})
	return names
}

// BindParams substitutes every ParamRef in the query with a concrete literal
// node derived from the supplied params map, mutating the AST in place. It
// performs strict checking: every placeholder must have a supplied value
// (missing → error) and every supplied key must correspond to a placeholder
// (unknown/extra → error). Param names are case-sensitive.
//
// Substitution happens at the AST value level (never string interpolation), so
// bound values translate to GORM bind placeholders exactly like typed literals.
func BindParams(q *Query, params map[string]any) error {
	return BindParamsContext(context.Background(), q, params)
}

// Bounds on separately supplied parameters. The query's own 32 KiB and
// 2,048-token limits do not cover the values bound into it.
const (
	MaxParamCount = 1000
	MaxParamBytes = 4 << 20
	// MaxParamNameBytes bounds a supplied name, so a diagnostic that lists
	// names stays small. Names in a query are bounded by the query itself.
	MaxParamNameBytes = 128
	maxParamNames     = 10 // names listed in a missing/unknown diagnostic
)

// BindParamsContext is BindParams with the work bounded: the number and total
// bytes of the parameters are admitted before anything is copied, each distinct
// parameter is decoded once and shared by its occurrences, the diagnostics list
// a bounded number of names, and the context is checked while binding.
func BindParamsContext(ctx context.Context, q *Query, params map[string]any) error {
	if q == nil {
		return nil
	}
	if len(params) > MaxParamCount {
		return fmt.Errorf("too many parameters: %d supplied, at most %d are allowed", len(params), MaxParamCount)
	}
	total := 0
	for k, v := range params {
		if len(k) > MaxParamNameBytes {
			return fmt.Errorf("parameter name %q... is longer than %d bytes", k[:32], MaxParamNameBytes)
		}
		total += len(k)
		switch x := v.(type) {
		case string:
			total += len(x)
		case json.Number:
			total += len(x)
		}
		if total > MaxParamBytes {
			return fmt.Errorf("parameter values total more than %d bytes", MaxParamBytes)
		}
	}
	required := ListParams(q)
	reqSet := make(map[string]bool, len(required))
	for _, n := range required {
		reqSet[n] = true
	}

	// Missing placeholders (in first-appearance order).
	var missing []string
	for _, n := range required {
		if _, ok := params[n]; !ok {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s", missingParamMessage(missing))
	}

	// Unknown/extra supplied params (sorted for a stable message).
	var extra []string
	for k := range params {
		if !reqSet[k] {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		return fmt.Errorf("%s", unknownParamMessage(extra))
	}

	var bindErr error
	decoded := make(map[string]Node, len(required))
	steps := 0
	walkValueNodes(q, func(np *Node) {
		if bindErr != nil {
			return
		}
		if pr, ok := (*np).(*ParamRef); ok && !isThisRef(pr.Name) {
			if steps++; steps&0x3f == 0 {
				if cerr := ctx.Err(); cerr != nil {
					bindErr = cerr
					return
				}
			}
			if first, seen := decoded[pr.Name]; seen {
				*np = literalWithToken(first, pr.Token)
				return
			}
			node, err := coerceParamValue(params[pr.Name], pr.Token)
			if err != nil {
				bindErr = err
				return
			}
			decoded[pr.Name] = node
			*np = node
		}
	})
	if bindErr == nil {
		bindErr = ctx.Err()
	}
	return bindErr
}

// literalWithToken copies an already-decoded parameter literal for another
// occurrence: the decoded value (a string, once) is shared, the node is not, so
// each occurrence keeps its own source position.
func literalWithToken(n Node, tok Token) Node {
	switch v := n.(type) {
	case *StringLiteral:
		c := *v
		c.Token = tok
		return &c
	case *NumberLiteral:
		c := *v
		c.Token = tok
		return &c
	case *RelDateLiteral:
		c := *v
		c.Token = tok
		return &c
	case *FuncCall:
		c := *v
		return &c
	}
	return n
}

func missingParamMessage(names []string) string {
	if len(names) == 1 {
		if names[0] == thisName {
			return "missing parameter $this; for the current entity write one of " + thisNamesText
		}
		return "missing parameter $" + names[0]
	}
	return "missing parameters: " + strings.Join(dollarize(names), ", ")
}

func unknownParamMessage(names []string) string {
	if len(names) == 1 {
		return "unknown parameter $" + names[0]
	}
	return "unknown parameters: " + strings.Join(dollarize(names), ", ")
}

func dollarize(names []string) []string {
	more := 0
	if len(names) > maxParamNames {
		more = len(names) - maxParamNames
		names = names[:maxParamNames]
	}
	out := make([]string, len(names), len(names)+1)
	for i, n := range names {
		if len(n) > MaxParamNameBytes {
			n = n[:MaxParamNameBytes] + "..."
		}
		out[i] = "$" + n
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("and %d more", more))
	}
	return out
}

// coerceParamValue converts a supplied param value into an AST literal node,
// mirroring how the MRQL lexer would interpret the value if typed at that
// position. tok carries the placeholder's source position for later errors.
func coerceParamValue(raw any, tok Token) (Node, error) {
	switch v := raw.(type) {
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			// Non-numeric json.Number should not occur, but fall back to string.
			return &StringLiteral{Token: tok, Value: v.String()}, nil
		}
		return numberLiteralFromFloat(f, tok), nil
	case float64:
		return numberLiteralFromFloat(v, tok), nil
	case float32:
		return numberLiteralFromFloat(float64(v), tok), nil
	case int:
		return numberLiteralFromFloat(float64(v), tok), nil
	case int8:
		return numberLiteralFromFloat(float64(v), tok), nil
	case int16:
		return numberLiteralFromFloat(float64(v), tok), nil
	case int32:
		return numberLiteralFromFloat(float64(v), tok), nil
	case int64:
		return numberLiteralFromFloat(float64(v), tok), nil
	case uint, uint8, uint16, uint32, uint64:
		return numberLiteralFromFloat(float64(reflectToUint64(v)), tok), nil
	case string:
		return coerceStringParam(v, tok), nil
	case bool:
		return &StringLiteral{Token: tok, Value: strconv.FormatBool(v)}, nil
	case nil:
		return &StringLiteral{Token: tok, Value: ""}, nil
	default:
		return &StringLiteral{Token: tok, Value: fmt.Sprint(v)}, nil
	}
}

func reflectToUint64(v any) uint64 {
	switch n := v.(type) {
	case uint:
		return uint64(n)
	case uint8:
		return uint64(n)
	case uint16:
		return uint64(n)
	case uint32:
		return uint64(n)
	case uint64:
		return n
	}
	return 0
}

// numberLiteralFromFloat builds a unit-less NumberLiteral from a float value.
func numberLiteralFromFloat(f float64, tok Token) *NumberLiteral {
	raw := int64(math.Round(f))
	if f == float64(int64(f)) {
		raw = int64(f)
	}
	return &NumberLiteral{Token: tok, Value: f, Unit: "", Raw: raw}
}

// coerceStringParam interprets a supplied string value. If the string lexes to
// exactly one value token followed by EOF — a number (optionally unit-suffixed),
// a relative date (-7d), a date function (NOW()), or a "quoted string" (which
// unwraps) — that literal is used. Anything else (spaces, operators, bare
// identifiers, multiple tokens) becomes a plain StringLiteral of the raw input,
// which keeps injection-shaped strings inert.
func coerceStringParam(s string, tok Token) Node {
	lex := NewLexer(s)
	first := lex.Next()
	second := lex.Next()
	// An error about the value belongs at the placeholder.
	first.Pos, first.Length = tok.Pos, tok.Length
	if second.Type == TokenEOF {
		switch first.Type {
		case TokenString:
			// "quoted string" — unwrap to its literal content (force-string hatch).
			return &StringLiteral{Token: tok, Value: first.Value}
		case TokenNumber:
			if nl, err := parseNumberLiteral(first); err == nil {
				nl.Text = s
				return nl
			}
		case TokenRelDate:
			if rd, err := parseRelDateLiteral(first); err == nil {
				rd.Text = s
				return rd
			}
		case TokenFunc:
			return &FuncCall{Token: first, Name: first.Value, Text: s}
		}
	}
	return &StringLiteral{Token: tok, Value: s}
}

// walkValueNodes visits a pointer to every value-position Node in the query
// (comparison RHS, IN list items, HAVING comparison RHS), so callers can read
// or replace ParamRef placeholders in place.
func walkValueNodes(q *Query, visit func(*Node)) {
	walkExprValues(q.Where, visit)
	if q.GroupBy != nil {
		for i := range q.GroupBy.Aggregates {
			walkExprValues(q.GroupBy.Aggregates[i].Condition, visit)
		}
		walkHavingValues(q.GroupBy.Having, visit)
	}
}

func walkExprValues(node Node, visit func(*Node)) {
	switch n := node.(type) {
	case *BinaryExpr:
		walkExprValues(n.Left, visit)
		walkExprValues(n.Right, visit)
	case *NotExpr:
		walkExprValues(n.Expr, visit)
	case *ComparisonExpr:
		visit(&n.Value)
	case *InExpr:
		for i := range n.Values {
			visit(&n.Values[i])
		}
	case *ScopeCondition:
		for i := range n.Values {
			visit(&n.Values[i])
		}
	}
	// IsExpr, TextSearchExpr, SimilarToExpr carry no value-position placeholders.
}

func walkHavingValues(node Node, visit func(*Node)) {
	switch n := node.(type) {
	case *BinaryExpr:
		walkHavingValues(n.Left, visit)
		walkHavingValues(n.Right, visit)
	case *NotExpr:
		walkHavingValues(n.Expr, visit)
	case *HavingComparison:
		// A COUNT_IF / PERCENT_IF condition inside HAVING can carry $params too.
		walkExprValues(n.Agg.Condition, visit)
		visit(&n.Value)
	}
}
