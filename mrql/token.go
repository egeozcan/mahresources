package mrql

import "fmt"

// TokenType represents the type of a lexical token.
type TokenType int

const (
	// Literals
	TokenString     TokenType = iota // "quoted string"
	TokenNumber                      // 42, 10mb, 3.14
	TokenIdentifier                  // field names: name, contentType, etc.

	// Keywords
	TokenAnd       // AND
	TokenOr        // OR
	TokenNot       // NOT
	TokenIn        // IN
	TokenIs        // IS
	TokenEmpty     // EMPTY
	TokenNull      // NULL
	TokenOrderBy   // ORDER BY (two words, merged by lexer)
	TokenAsc       // ASC
	TokenDesc      // DESC
	TokenLimit     // LIMIT
	TokenOffset    // OFFSET
	TokenGroupBy   // GROUP BY (two words, merged by lexer)
	TokenHaving    // HAVING
	TokenCount     // COUNT (followed by '(')
	TokenSum       // SUM (followed by '(')
	TokenAvg       // AVG (followed by '(')
	TokenMin       // MIN (followed by '(')
	TokenMax       // MAX (followed by '(')
	TokenText      // TEXT (for TEXT ~)
	TokenKwType    // TYPE (also usable as field name via context)
	TokenScope     // SCOPE
	TokenSimilarTo // SIMILAR TO (two words, merged by lexer)

	// Operators
	TokenEq       // =
	TokenNeq      // !=
	TokenGt       // >
	TokenGte      // >=
	TokenLt       // <
	TokenLte      // <=
	TokenLike     // ~
	TokenNotLike  // !~
	TokenRegex    // ~*  (PostgreSQL case-insensitive POSIX regex match)
	TokenNotRegex // !~* (negated)

	// Delimiters
	TokenLParen // (
	TokenRParen // )
	TokenComma  // ,
	TokenDot    // .

	// Special
	TokenRelDate // -7d, -30d, -3m, +1y
	TokenFunc    // NOW(), START_OF_DAY(), TODAY(), etc.
	TokenParam   // $name — a parameter placeholder (value position only)

	TokenEOF
	TokenIllegal

	// Statistics keywords. They are appended after TokenIllegal on purpose:
	// the query shape fingerprint hashes operator token types by value, so
	// inserting them earlier would change the fingerprint of every existing
	// query.
	TokenMedian      // MEDIAN (followed by '(')
	TokenPercentile  // PERCENTILE (followed by '(')
	TokenIQR         // IQR (followed by '(')
	TokenStddev      // STDDEV (followed by '(')
	TokenStddevPop   // STDDEV_POP (followed by '(')
	TokenVariance    // VARIANCE (followed by '(')
	TokenVariancePop // VARIANCE_POP (followed by '(')
	TokenPercent     // PERCENT (followed by '(')
	TokenCountIf     // COUNT_IF (followed by '(')
	TokenPercentIf   // PERCENT_IF (followed by '(')
	TokenBin         // BIN (followed by '('): a GROUP BY key, not an aggregate
)

// Token represents a single lexical token with its position in the source.
type Token struct {
	Type   TokenType
	Value  string
	Pos    int // byte offset in the source string
	Length int // length in bytes
}

func (t Token) String() string {
	return fmt.Sprintf("Token(%v, %q, pos=%d)", t.Type, t.Value, t.Pos)
}
