package fts

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// TextWord is one word of a TextSearch.
type TextWord struct {
	Text string
	// Prefix matches every word that starts with Text, not only Text itself.
	Prefix bool
}

// TextSearch is the words of an MRQL TEXT ~ search. An item matches when it
// contains every word, in any order. A search without words matches nothing.
type TextSearch []TextWord

// minPrefixChars is how many letters and digits a word needs before its "*"
// counts: a prefix of one character visits a large part of the index.
const minPrefixChars = 2

// ParseTextSearch splits text into its distinct words. A word is anything
// between spaces that holds a letter or a digit; how punctuation inside it is
// read ("report.pdf", "IMG_001") is left to the database, which reads the
// stored text by the same rules. A trailing "*" makes the word a prefix.
func ParseTextSearch(text string) TextSearch {
	// PostgreSQL accepts neither invalid UTF-8 nor NUL, and NUL ends an FTS5
	// expression early.
	text = strings.ToValidUTF8(text, " ")
	fields := strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	seen := make(map[TextWord]bool, len(fields))
	var words TextSearch
	for _, field := range fields {
		trimmed := strings.TrimRight(field, "*")
		chars := 0
		for _, r := range trimmed {
			if isWordChar(r) {
				chars++
			}
		}
		if chars == 0 {
			continue
		}
		word := TextWord{Text: trimmed, Prefix: len(trimmed) < len(field) && chars >= minPrefixChars}
		if !seen[word] {
			seen[word] = true
			words = append(words, word)
		}
	}
	return words
}

// isWordChar reports whether r can be a word on its own. It is the FTS5
// unicode61 tokenizer's rule: every letter and number of every script, and no
// punctuation, symbol or emoji.
func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

// SQLiteMatch is the FTS5 MATCH expression for the search, which must have at
// least one word. It is not quoted for SQL.
func (s TextSearch) SQLiteMatch() string {
	parts := make([]string, len(s))
	for i, word := range s {
		parts[i] = fts5String(word.Text, word.Prefix)
	}
	return strings.Join(parts, " ")
}

// LikeFilter is the search without a full-text index: every word occurs
// somewhere in one of columns. op is LIKE or ILIKE. The punctuation around a
// word is dropped, as an index drops it.
func (s TextSearch) LikeFilter(op string, columns []string) (string, []interface{}) {
	if len(s) == 0 {
		return "1 = 0", nil
	}
	var all []string
	var args []interface{}
	for _, word := range s {
		text := strings.TrimFunc(word.Text, func(r rune) bool { return !isWordChar(r) && !unicode.IsMark(r) })
		pattern := "%" + escapeLikeWildcards(text) + "%"
		either := make([]string, len(columns))
		for i, column := range columns {
			either[i] = column + " " + op + ` ? ESCAPE '\'`
			args = append(args, pattern)
		}
		all = append(all, "("+strings.Join(either, " OR ")+")")
	}
	return "(" + strings.Join(all, " AND ") + ")", args
}

// postgresTextMatch is one "vector @@ query" of a search. Every "?" of the query
// takes arg.
type postgresTextMatch struct {
	vector string
	// rankVector is the vector a match is scored on.
	rankVector string
	query      string
	arg        string
}

// englishTextMatch matches whole words against the stored, stemmed vector.
func englishTextMatch(tableName, text string) postgresTextMatch {
	vector := tableName + ".search_vector"
	return postgresTextMatch{vector: vector, rankVector: vector, query: "plainto_tsquery('english', ?)", arg: text}
}

// prefixTextMatch matches the start of a word against the unstemmed vector:
// the stem of a word can be shorter than what was typed of it ("runni" for
// "running").
func prefixTextMatch(config EntityFTSConfig, text string) postgresTextMatch {
	return postgresTextMatch{
		vector:     simpleVectorExpr(config, config.TableName+"."),
		rankVector: weightedSimpleVectorExpr(config),
		query:      prefixTSQuery,
		arg:        text,
	}
}

// prefixTSQuery is the tsquery for the words that start with the one bound to
// each "?". The parser splits that word as it splits stored text ("covid-1" is
// "covid" and "-1"), but it keeps a file name with an extension whole, so
// "img_0" is also tried unsplit, for "img_001.jpg".
//
// It holds only immutable functions and no subquery, so the planner folds it to
// a constant and estimates its rows from the statistics of the vector. Behind a
// subquery it guesses, and can walk a created_at index and build the vector of
// every row to find none. The text of a stripped tsvector is its lexemes, quoted
// as a tsquery quotes them and one space apart ('-1' 'covid'); a lexeme holds no
// space of its own.
var prefixTSQuery = `COALESCE('(' || replace(NULLIF(strip(to_tsvector('simple'::regconfig, ?::text))::text, ''), ''' ''', ''':* & ''') || ':*) | ' || ` +
	quotedPrefixLexeme("lower(?::text)") + `, '')::tsquery`

// quotedPrefixLexeme is SQL for expr as a quoted tsquery prefix, 'expr':*. It is
// quoted, since a word can hold a character that is tsquery syntax (a URL's
// "&"), and cut to 500 characters, since one longer than 2 kB is an error.
// quote_literal would answer a backslash with an E string, which tsquery does
// not read; no stored lexeme holds one, so a space, just as absent, replaces it.
func quotedPrefixLexeme(expr string) string {
	return `quote_literal(replace(left(` + expr + `, 500), E'\\', ' ')) || ':*'`
}

// weightedSimpleVectorExpr is simpleVectorExpr with the weights search_vector
// gives each column, so that a prefix found in a name ranks above one found in
// a description. No index covers it; it only scores rows already found.
func weightedSimpleVectorExpr(config EntityFTSConfig) string {
	parts := make([]string, 0, len(config.Columns))
	for _, col := range config.Columns {
		parts = append(parts, fmt.Sprintf("setweight(to_tsvector('simple', coalesce(%s.%s,'')), '%s')",
			config.TableName, col, config.WeightedCols[col]))
	}
	return "(" + strings.Join(parts, " || ") + ")"
}

// postgresMatches splits the search into the whole words, as one match (nil
// when there are none), and for each prefix word the two matches of which one
// has to hold: the whole word, stemmed, so that a "*" never loses a row, and
// the start of a word.
func (s TextSearch) postgresMatches(tableName string) (whole *postgresTextMatch, prefixes [][2]postgresTextMatch) {
	config := configForTable(tableName)
	var words []string
	for _, word := range s {
		if word.Prefix && config != nil {
			prefixes = append(prefixes, [2]postgresTextMatch{
				englishTextMatch(tableName, word.Text), prefixTextMatch(*config, word.Text),
			})
			continue
		}
		words = append(words, word.Text)
	}
	if len(words) > 0 {
		match := englishTextMatch(tableName, strings.Join(words, " "))
		whole = &match
	}
	return whole, prefixes
}

// HasPrefix reports whether the search holds a word start ("foo*").
func (s TextSearch) HasPrefix() bool {
	return slices.ContainsFunc(s, func(w TextWord) bool { return w.Prefix })
}

// PostgresFilter is the condition that finds the search in tableName, using the
// search_vector column and, for prefix words, the unstemmed index.
func (s TextSearch) PostgresFilter(tableName string) (string, []interface{}) {
	if len(s) == 0 {
		return "1 = 0", nil
	}
	whole, prefixes := s.postgresMatches(tableName)
	var all []string
	var args []interface{}
	add := func(match postgresTextMatch) string {
		for range strings.Count(match.query, "?") {
			args = append(args, match.arg)
		}
		return match.vector + " @@ " + match.query
	}
	if whole != nil {
		condition := add(*whole)
		if len(prefixes) > 0 {
			// English drops words like "the", so a query of only such words
			// matches nothing. Beside a prefix word they ask nothing instead.
			condition = "(" + condition + " OR numnode(" + whole.query + ") = 0)"
			args = append(args, whole.arg)
		}
		all = append(all, condition)
	}
	for _, either := range prefixes {
		all = append(all, "("+add(either[0])+" OR "+add(either[1])+")")
	}
	return "(" + strings.Join(all, " AND ") + ")", args
}

// PostgresRank is the relevance of a row that matches the search, higher for a
// better match: the sum of ts_rank over the matches PostgresFilter tests. A row
// that holds only some of the words can score above 0 too. The words are inlined
// as SQL literals, for an ORDER BY that takes no bind values.
func (s TextSearch) PostgresRank(tableName string) string {
	whole, prefixes := s.postgresMatches(tableName)
	var ranks []string
	add := func(match postgresTextMatch) {
		ranks = append(ranks, fmt.Sprintf("ts_rank(%s, %s)",
			match.rankVector, strings.ReplaceAll(match.query, "?", postgresLiteral(match.arg))))
	}
	if whole != nil {
		add(*whole)
	}
	for _, either := range prefixes {
		add(either[0])
		add(either[1])
	}
	if len(ranks) == 1 {
		return ranks[0]
	}
	return "(" + strings.Join(ranks, " + ") + ")"
}

// PostgresInlineFilter is PostgresFilter with its words inlined as SQL
// literals, like PostgresRank's.
func (s TextSearch) PostgresInlineFilter(tableName string) string {
	filter, args := s.PostgresFilter(tableName)
	var sb strings.Builder
	for i, part := range strings.Split(filter, "?") {
		if i > 0 {
			sb.WriteString(postgresLiteral(args[i-1].(string)))
		}
		sb.WriteString(part)
	}
	return sb.String()
}

// SQLiteLiteral quotes s as an SQLite string literal, in which a quote is the
// only special character.
func SQLiteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// postgresLiteral quotes s as a PostgreSQL string literal. A backslash turns it
// into an escape string (E prefix), which reads the same whatever
// standard_conforming_strings is set to.
func postgresLiteral(s string) string {
	quoted := "'" + strings.ReplaceAll(s, "'", "''") + "'"
	if strings.Contains(s, `\`) {
		return "E" + strings.ReplaceAll(quoted, `\`, `\\`)
	}
	return quoted
}
