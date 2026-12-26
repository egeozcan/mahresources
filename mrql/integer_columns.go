package mrql

import (
	"math"
	"strconv"
	"strings"
)

// An ID, a size or a width is an integer column. PostgreSQL gives a value the
// type of the column beside it: it cuts 2.5 off to 2, and refuses text and a
// number beyond int64. SQLite compares every value as it is. The clauses below
// hold only values both databases accept, and give SQLite's answer.

// integerPlace places a compared value among the integers. An exact value is n
// itself; any other lies between n and n+1, or beyond the last integer. Text
// that spells no number comes after every number.
func integerPlace(val interface{}) (n int64, exact bool) {
	f := math.Inf(1)
	switch v := val.(type) {
	case int64:
		return v, true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	case float64:
		f = v
	case string:
		text := strings.TrimSpace(v)
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return n, true
		}
		if strings.Trim(text, "0123456789.eE+-") == "" {
			if parsed, err := strconv.ParseFloat(text, 64); err == nil {
				f = parsed
			}
		}
	}
	switch floor := math.Floor(f); {
	case f >= math.MaxInt64: // 2^63 as a float, the first number too large
		return math.MaxInt64, false
	case f < math.MinInt64:
		return math.MinInt64, false
	default:
		return int64(floor), f == floor
	}
}

// integerClause compares col, an integer column, with val. It is NULL for a row
// without a value, whatever val is. ~ and !~ are = and !=: an owner compared
// with a number has no wildcard.
func (tc *translateContext) integerClause(col string, op Token, val interface{}) (string, []interface{}) {
	switch op.Type {
	case TokenLike:
		op.Type = TokenEq
	case TokenNotLike:
		op.Type = TokenNeq
	}
	n, exact := integerPlace(val)
	if !exact {
		switch op.Type {
		case TokenGt, TokenGte:
			op.Type = TokenGt
		case TokenLt, TokenLte:
			op.Type = TokenLte
		case TokenNeq:
			return "(" + col + " IS NOT NULL OR NULL)", nil // true, or NULL
		default:
			return "(" + col + " IS NULL AND NULL)", nil // false, or NULL
		}
	}
	return col + " " + tc.sqlOperator(op) + " ?", []interface{}{n}
}

// integerInClause tests col, an integer column, for membership in values.
func (tc *translateContext) integerInClause(col string, negated bool, values []interface{}) (string, []interface{}) {
	op, in := TokenEq, " IN (?)"
	if negated {
		op, in = TokenNeq, " NOT IN (?)"
	}
	whole := wholeNumbers(values)
	if len(whole) == 0 {
		return tc.integerClause(col, Token{Type: op}, math.Inf(1))
	}
	return col + in, []interface{}{whole}
}

// wholeNumbers returns the values that an integer column can hold.
func wholeNumbers(values []interface{}) []interface{} {
	var whole []interface{}
	for _, v := range values {
		if n, exact := integerPlace(v); exact {
			whole = append(whole, n)
		}
	}
	return whole
}

// likeOperand is the text of col for LIKE. PostgreSQL has no LIKE on a number
// or a date; SQLite reads both as text by itself.
func (tc *translateContext) likeOperand(col string, fd FieldDef) string {
	if tc.isPostgres() && (fd.Type == FieldNumber || fd.Type == FieldDateTime) {
		return "CAST(" + col + " AS text)"
	}
	return col
}
