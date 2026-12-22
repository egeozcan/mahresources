package mrql

import "strings"

// DropWindow returns query without its LIMIT and OFFSET clauses, for a link to
// every match of a query a shortcode pages or counts itself. Both come last, so
// the text ends where the first of them begins. A query that cannot be lexed is
// returned unchanged.
func DropWindow(query string) string {
	lex := NewLexer(query)
	afterDot := false // meta.limit names a key
	for {
		tok := lex.Next()
		switch tok.Type {
		case TokenLimit, TokenOffset:
			if afterDot {
				break
			}
			return strings.TrimRight(query[:tok.Pos], " \t\r\n")
		case TokenEOF, TokenIllegal:
			return query
		}
		afterDot = tok.Type == TokenDot
	}
}
