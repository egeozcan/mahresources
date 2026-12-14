package models

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// sqlxNameRunes is sqlx v1.4.0's allowedBindRunes (named.go:320).
var sqlxNameRunes = []*unicode.RangeTable{unicode.Letter, unicode.Digit}

// ScanQueryParameters lists the named parameters a saved query's text takes,
// in first-seen order, the way the runner reads them: RunReadOnlyQuery doubles
// every "::" and hands the text to sqlx v1.4.0, whose compileNamedQuery
// (named.go:333-400) this walk follows byte for byte:
//   - "::" (after doubling) is a literal colon pair, ":=" a literal;
//   - any other ':' starts a name made of the bytes sqlx accepts, tested one
//     byte at a time as a Latin-1 rune (a letter or digit, '_' or '.'); on the
//     very last byte only a letter or digit counts;
//   - a ':' as the very last byte is dropped.
//
// Where sqlx stops with "unexpected `:`" (a name directly followed by ':', as
// in :id::int), the scan records the name and goes on, so the page still
// labels every input; the runner fails that text as it always has.
//
// An empty name (a ':' followed by a space or symbol, as in 'Re: x') and a
// name sqlx cuts mid-character (":é" reads as "\xc3") are left out: no input
// could fill them, and the runner fails them as it always has.
//
// The result is never nil.
func ScanQueryParameters(text string) []string {
	qs := strings.ReplaceAll(text, "::", "::::")
	names := []string{}
	seen := map[string]bool{}
	add := func(name []byte) {
		n := string(name)
		if n == "" || !utf8.ValidString(n) || seen[n] {
			return
		}
		seen[n] = true
		names = append(names, n)
	}

	inName := false
	last := len(qs) - 1
	var name []byte
	for i := 0; i < len(qs); i++ {
		b := qs[i]
		switch {
		case b == ':':
			if inName && i > 0 && qs[i-1] == ':' {
				inName = false // the second ':' of a "::" pair
				continue
			}
			if inName {
				add(name) // sqlx errors here; keep the name and read on
			}
			inName = true
			name = name[:0]
		case inName && b == '=' && len(name) == 0:
			inName = false // ":="
		case inName && isSqlxNameByte(b) && i != last:
			name = append(name, b)
		case inName:
			inName = false
			if i == last && unicode.IsOneOf(sqlxNameRunes, rune(b)) {
				name = append(name, b)
			}
			add(name)
		}
	}
	return names
}

func isSqlxNameByte(b byte) bool {
	return unicode.IsOneOf(sqlxNameRunes, rune(b)) || b == '_' || b == '.'
}

// HasText reports whether the query has any SQL besides whitespace.
func (q Query) HasText() bool {
	return strings.TrimSpace(q.Text) != ""
}

// Parameters lists the query's named parameters (ScanQueryParameters).
func (q Query) Parameters() []string {
	return ScanQueryParameters(q.Text)
}
