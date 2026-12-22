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
// The translator never runs a query itself, so the executor supplies this. An
// error stops the query, whichever branch the condition is in.
type ScopeConditionResolver func(ctx context.Context, cond *ScopeCondition) ([]uint, error)

// ResolveScopeCondition resolves the groups of a scope condition as the SCOPE
// clause resolves its group. allowedRoot, when non-zero, is a confined caller's
// scope root: a group outside its subtree reads as one that does not exist.
func ResolveScopeCondition(cond *ScopeCondition, db *gorm.DB, allowedRoot uint) ([]uint, error) {
	ids := make([]uint, 0, len(cond.Values))
	for _, value := range cond.Values {
		id, err := resolveScopeValue(value, db, allowedRoot, "scope = <id>")
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// subtreesCTE is SubtreeCTE for a list of roots.
var subtreesCTE = strings.Replace(SubtreeCTE, "WHERE id = ?", "WHERE id IN ?", 1)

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
	roots, err := tc.opts.ResolveScopeCondition(ctx, cond)
	if err != nil {
		return nil, err
	}

	group := tc.tableName + ".id"
	owned := tc.entityType != EntityGroup
	if owned {
		group = tc.groupFK(tc.tableName + ".owner_id")
	}
	if cond.Negated {
		sql := group + " NOT IN (" + subtreesCTE + ")"
		if owned {
			sql = "(" + group + " IS NULL OR " + sql + ")"
		}
		return db.Where(sql, roots), nil
	}
	sql := group + " IN (" + subtreesCTE + ")"
	args := []any{roots}
	if ids, ok := tc.scopeConditionGroups(ctx, roots); ok {
		sql += " AND " + group + " IN ?"
		args = append(args, ids)
	}
	if owned {
		sql = group + " IS NOT NULL AND " + sql
	}
	return db.Where("("+sql+")", args...), nil
}

// scopeConditionGroups lists the groups in the roots' subtrees for the planner,
// as applyScope does for the SCOPE clause. Only a filter with one scope
// condition gets the list: a filter can hold hundreds of conditions, and a
// statement's bind values are limited.
func (tc *translateContext) scopeConditionGroups(ctx context.Context, roots []uint) ([]uint, bool) {
	if tc.opts.ResolveSubtree == nil || tc.query == nil || tc.inAggregate || len(roots) != 1 || countScopeConditions(tc.query.Where) != 1 {
		return nil, false
	}
	ids, ok := tc.opts.ResolveSubtree(ctx, roots[0])
	return ids, ok && len(ids) > 0
}

func countScopeConditions(node Node) int {
	switch n := node.(type) {
	case *BinaryExpr:
		return countScopeConditions(n.Left) + countScopeConditions(n.Right)
	case *NotExpr:
		return countScopeConditions(n.Expr)
	case *ScopeCondition:
		return 1
	}
	return 0
}
