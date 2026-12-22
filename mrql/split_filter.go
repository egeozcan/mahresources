package mrql

import "strings"

// SplitFilter cuts query in two: the filter expression, and the clauses after
// it (SCOPE, GROUP BY, ORDER BY, LIMIT, OFFSET, HAVING or a summary's
// aggregates). Either part may be empty. Keywords inside string literals are
// not clauses, because the text is lexed. A caller that adds a condition to
// someone else's query wraps the first part in parentheses and puts the second
// part back behind it. The query must already parse; one that cannot be lexed
// comes back whole, as the filter.
func SplitFilter(query string) (filter, clauses string) {
	lex := NewLexer(query)
	for {
		condition := scopeConditionNext(lex)
		tok := lex.Next()
		if condition {
			continue
		}
		if isAggregateToken(tok.Type) {
			return strings.TrimSpace(query[:tok.Pos]), strings.TrimSpace(query[tok.Pos:])
		}
		switch tok.Type {
		case TokenScope, TokenGroupBy, TokenOrderBy, TokenLimit, TokenOffset, TokenHaving:
			return strings.TrimSpace(query[:tok.Pos]), strings.TrimSpace(query[tok.Pos:])
		case TokenEOF, TokenIllegal:
			return strings.TrimSpace(query), ""
		}
	}
}
