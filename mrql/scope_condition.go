package mrql

import (
	"context"
	"fmt"
	"math"
	"strings"

	"gorm.io/gorm"
)

// ScopeCondition is a scope test inside the filter: `scope = <group>`,
// `scope != <group>`, `scope IN (<groups>)` or `scope NOT IN (<groups>)`. It
// tests what the SCOPE clause restricts to: the group itself, every group below
// it, and the resources and notes any of them owns. Negated is the exact
// complement, so a row with no owner is outside every scope.
type ScopeCondition struct {
	Token    Token
	Operator Token // TokenEq, TokenNeq or TokenIn
	Negated  bool
	Values   []Node // group IDs (NumberLiteral) or names (StringLiteral)
}

func (s *ScopeCondition) nodeType() string { return "ScopeCondition" }
func (s *ScopeCondition) Pos() int         { return s.Token.Pos }

// scopeFieldName is how a condition is written, and its key in COUNT_IF.
const scopeFieldName = "scope"

const scopeOperatorMessage = "scope supports =, != and IN"

// scopeConditionNext reports whether the SCOPE token lex is about to return
// starts a condition: an operator follows it. Otherwise it is the SCOPE clause,
// whose group follows directly. lex is not advanced.
func scopeConditionNext(lex *Lexer) bool {
	probe := *lex
	if probe.Next().Type != TokenScope {
		return false
	}
	next := probe.Next()
	switch next.Type {
	case TokenEq, TokenNeq, TokenGt, TokenGte, TokenLt, TokenLte, TokenLike, TokenNotLike,
		TokenRegex, TokenNotRegex, TokenIn, TokenNot, TokenIs:
		return true
	}
	return next.Type == TokenIdentifier && strings.EqualFold(next.Value, "BETWEEN")
}

// parseScopeCondition = "scope" ( ("=" | "!=") value | ["NOT"] "IN" "(" values ")" )
func (p *parser) parseScopeCondition() (Node, error) {
	cond := &ScopeCondition{Token: p.lexer.Next()}
	op := p.lexer.Peek()
	unsupported := &ParseError{Message: scopeOperatorMessage, Pos: op.Pos, Length: op.Length}
	switch op.Type {
	case TokenEq, TokenNeq:
		cond.Operator = p.lexer.Next()
		cond.Negated = op.Type == TokenNeq
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		cond.Values = []Node{value}
		return cond, nil
	case TokenNot:
		p.lexer.Next()
		cond.Negated = true
	}
	if cond.Operator = p.lexer.Peek(); cond.Operator.Type != TokenIn {
		return nil, unsupported
	}
	list, err := p.parseInExpr(nil, cond.Negated)
	if err != nil {
		return nil, err
	}
	cond.Values = list.(*InExpr).Values
	return cond, nil
}

// validateScopeCondition checks what does not depend on stored groups.
func validateScopeCondition(cond *ScopeCondition) error {
	for _, value := range cond.Values {
		invalid := func(message string, length int) error {
			return &ValidationError{Message: message, Pos: value.Pos(), Length: length}
		}
		switch v := value.(type) {
		case *ParamRef:
			// Checked again once a value is bound.
		case *StringLiteral:
			if strings.TrimSpace(v.Value) == "" {
				return invalid("scope needs the name or ID of a group", v.Token.Length)
			}
		case *NumberLiteral:
			switch {
			case v.Unit != "" || v.Value < 0 || v.Value != math.Trunc(v.Value) || v.Value > 1<<53:
				return invalid(fmt.Sprintf("scope needs the name or ID of a group, got %v", v.Token.Value), v.Token.Length)
			case v.Value == 0:
				return invalid("scope = 0 is not a group; leave the condition out to search everywhere", v.Token.Length)
			}
		default:
			return invalid("scope needs the name or ID of a group", 0)
		}
	}
	return nil
}

// ScopeConditionResolver returns the IDs of the groups a scope condition names.
// The translator never runs a query itself, so the executor supplies this. q is
// the query cond is part of, so that its conditions can be looked up together.
// An error stops the query, whichever branch the condition is in.
type ScopeConditionResolver func(ctx context.Context, q *Query, cond *ScopeCondition) ([]uint, error)

// ResolveScopeCondition resolves the groups of a scope condition as the SCOPE
// clause resolves its group. allowedRoot is as in NewScopeLookup.
func ResolveScopeCondition(cond *ScopeCondition, db *gorm.DB, allowedRoot uint) ([]uint, error) {
	return NewScopeLookup(allowedRoot).Condition(db, nil, cond)
}

// SubtreesCTE is SubtreeCTE for a list of roots.
var SubtreesCTE = strings.Replace(SubtreeCTE, "WHERE id = ?", "WHERE id IN ?", 1)

// translateScopeCondition tests the row's own group (its owner, or the group
// itself) against the subtrees of the named groups. A row without an owner is
// in no subtree, so both forms are written to be true or false, never NULL, and
// NOT is the exact complement too.
//
// Without a resolver the condition is an error. It is not a TranslateError,
// because a cross-entity query skips an entity whose translation fails.
func (tc *translateContext) translateScopeCondition(db *gorm.DB, cond *ScopeCondition) (*gorm.DB, error) {
	if tc.opts.ResolveScopeCondition == nil {
		return nil, &ScopeError{Message: "the groups of a scope condition were not resolved", Pos: cond.Token.Pos, Length: cond.Token.Length}
	}
	ctx := context.Background()
	if tc.db.Statement != nil && tc.db.Statement.Context != nil {
		ctx = tc.db.Statement.Context
	}
	roots, err := tc.opts.ResolveScopeCondition(ctx, tc.query, cond)
	if err != nil {
		return nil, err
	}

	group := tc.tableName + ".id"
	owned := tc.entityType != EntityGroup
	if owned {
		group = tc.groupFK(tc.tableName + ".owner_id")
	}
	if cond.Negated {
		sql := group + " NOT IN (" + SubtreesCTE + ")"
		switch {
		case owned && tc.visibleRoot != 0:
			// A confined caller's rows all have an owner it can see: its own scope
			// is ANDed to every query and list. The owner reads as NULL only on a
			// row that scope removes, and PostgreSQL may compare each of those
			// with the whole subtree before it does, so they are cut off here.
			sql = "(" + group + " IS NOT NULL AND " + sql + ")"
		case owned:
			sql = "(" + group + " IS NULL OR " + sql + ")"
		}
		return db.Where(sql, roots), nil
	}
	sql := group + " IN (" + SubtreesCTE + ")"
	args := []any{roots}
	if ids, ok := tc.scopeConditionGroups(ctx, roots); ok {
		// The column itself, and not group, so that its index can be used. These
		// groups are in the subtrees tested above, so nothing hidden passes.
		column := "id"
		if owned {
			column = "owner_id"
		}
		sql += " AND " + tc.tableName + "." + column + " IN ?"
		args = append(args, ids)
	}
	if owned {
		sql = group + " IS NOT NULL AND " + sql
	}
	return db.Where("("+sql+")", args...), nil
}

const (
	// maxHintedScopeConditions and maxHintedScopeGroups bound what
	// scopeConditionGroups adds to one statement: a filter can hold hundreds of
	// conditions, each list costs a read, and bind values are limited.
	maxHintedScopeConditions = 8
	maxHintedScopeGroups     = 1000
)

// scopeConditionGroups lists the groups in the roots' subtrees for the planner,
// as applyScope does for the SCOPE clause. A filter with too many conditions or
// groups gets no list, or lists for its first conditions only.
func (tc *translateContext) scopeConditionGroups(ctx context.Context, roots []uint) ([]uint, bool) {
	if tc.opts.ResolveSubtree == nil || tc.query == nil || tc.inAggregate || len(roots) > maxHintedScopeGroups ||
		countScopeConditions(tc.query.Where) > maxHintedScopeConditions {
		return nil, false
	}
	ids, ok := tc.opts.ResolveSubtree(ctx, roots)
	if !ok || len(ids) == 0 || tc.hintedScopeGroups+len(ids) > maxHintedScopeGroups {
		return nil, false
	}
	tc.hintedScopeGroups += len(ids)
	return ids, true
}

func countScopeConditions(node Node) int {
	n := 0
	visitScopeConditionsIn(node, func(*ScopeCondition) { n++ })
	return n
}

// visitScopeConditions visits the scope conditions of a query: those in its
// filter and those in a COUNT_IF or PERCENT_IF.
func visitScopeConditions(q *Query, visit func(*ScopeCondition)) {
	if q == nil {
		return
	}
	visitScopeConditionsIn(q.Where, visit)
	if q.GroupBy != nil {
		for i := range q.GroupBy.Aggregates {
			visitScopeConditionsIn(q.GroupBy.Aggregates[i].Condition, visit)
		}
		visitScopeConditionsIn(q.GroupBy.Having, visit)
	}
}

func visitScopeConditionsIn(node Node, visit func(*ScopeCondition)) {
	switch n := node.(type) {
	case *BinaryExpr:
		visitScopeConditionsIn(n.Left, visit)
		visitScopeConditionsIn(n.Right, visit)
	case *NotExpr:
		visitScopeConditionsIn(n.Expr, visit)
	case *HavingComparison:
		visitScopeConditionsIn(n.Agg.Condition, visit)
	case *ScopeCondition:
		visit(n)
	}
}
