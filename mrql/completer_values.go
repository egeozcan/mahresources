package mrql

import "strings"

// ValueSource names where the real names for a value position come from. This
// package knows no database: Complete's caller reads the source.
type ValueSource int

const (
	ValueTags         ValueSource = iota + 1 // tag names
	ValueTaxonomy                            // category or note type names of Entity
	ValueGroups                              // group names
	ValueContentTypes                        // content types in use
	ValueMetaKeys                            // paths under meta
	ValueMetaValues                          // values stored at MetaKey
)

// valueSources maps a field, as the leaf of its path, to its source. A field
// that is not listed has no names to offer: resource and note names,
// descriptions, hashes and the share state are left out on purpose.
var valueSources = map[string]ValueSource{
	"tags":        ValueTags,
	"category":    ValueTaxonomy,
	"noteType":    ValueTaxonomy,
	"contentType": ValueContentTypes,
	"owner":       ValueGroups,
	"parent":      ValueGroups,
	"children":    ValueGroups,
	"group":       ValueGroups,
	"groups":      ValueGroups,
	"scope":       ValueGroups,
}

// valueEntities maps a path step to the entity the next name belongs to.
var valueEntities = map[string]EntityType{
	"owner":        EntityGroup,
	"parent":       EntityGroup,
	"children":     EntityGroup,
	"ancestors":    EntityGroup,
	"descendants":  EntityGroup,
	"group":        EntityGroup,
	"groups":       EntityGroup,
	"resources":    EntityResource,
	"ownResources": EntityResource,
	"notes":        EntityNote,
	"ownNotes":     EntityNote,
}

// ValueWanted describes a position where a real name can be completed.
type ValueWanted struct {
	Source ValueSource
	// Entity owns the taxonomy or the meta. EntityUnspecified means any of the
	// three, in a query without a type.
	Entity  EntityType
	MetaKey string // ValueMetaValues: the path after "meta."
	Chain   string // ValueMetaKeys: the typed path up to and with "meta."
	Prefix  string // what is typed so far, unquoted and unescaped
	Written string // the unquoted word typed, as it stands in the query
	// Pattern is set after ~ and !~, where * ? and \ are not literal.
	Pattern bool
	// Also is the type of the static suggestions that fit here besides the
	// names, or empty: the operators of a scope condition, or the functions that
	// may fill a date in meta.
	Also string
	// ScopeClause is set where the name can only belong to a SCOPE clause, which
	// a list filter does not have.
	ScopeClause bool
	// From and To are the range a suggestion replaces, in UTF-16 units: the
	// typed text, its opening quote, and the closing quote when there is one.
	From, To int
}

// Suggest builds a suggestion that replaces the wanted range with value.
func (w ValueWanted) Suggest(value, kind, label string) Suggestion {
	from, to := w.From, w.To
	return Suggestion{Value: value, Type: kind, Label: label, From: &from, To: &to}
}

// Completion is what the cursor position calls for: the static suggestions
// and, where real names fit, a description of them.
type Completion struct {
	Suggestions []Suggestion
	Wanted      *ValueWanted
}

// QuoteString writes s as an MRQL string literal, the inverse of readString.
func QuoteString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// IsMetaPath reports whether path can be written after "meta." in a query.
// Some stored keys cannot: those with other characters than letters, digits
// and underscores, those that start with a digit, and reserved words.
func IsMetaPath(path string) bool {
	tokens, err := tokeniseAll(path)
	if err != nil || len(tokens)%2 == 0 {
		return false
	}
	for i, t := range tokens {
		if i%2 == 1 {
			if t.Type != TokenDot {
				return false
			}
		} else if !isFieldNameToken(t) || !isValidMetaKey(t.Value) {
			return false
		}
	}
	// The path has to come back whole: white space between tokens is not kept.
	return !strings.ContainsAny(path, " \t\r\n")
}

// byteOffset converts a cursor in UTF-16 units, which is what browsers count,
// to a byte offset in query. It clamps to the query.
func byteOffset(query string, units int) int {
	for i, r := range query {
		if units <= 0 {
			return i
		}
		units--
		if r > 0xFFFF {
			units--
		}
	}
	return len(query)
}

// utf16Offset is the inverse of byteOffset.
func utf16Offset(query string, offset int) int {
	units := 0
	for _, r := range query[:offset] {
		units++
		if r > 0xFFFF {
			units++
		}
	}
	return units
}

// fieldPathEnding returns the parts of the dotted field name whose last token
// is tokens[end], and the index of its first token. SCOPE counts as a field
// only by itself. It returns nil when tokens[end] is not a field name.
func fieldPathEnding(tokens []Token, end int) ([]string, int) {
	if end < 0 {
		return nil, -1
	}
	if tokens[end].Type == TokenScope {
		return []string{"scope"}, end
	}
	if !isFieldNameToken(tokens[end]) {
		return nil, -1
	}
	start := end
	for start >= 2 && tokens[start-1].Type == TokenDot && isFieldNameToken(tokens[start-2]) {
		start -= 2
	}
	parts := make([]string, 0, (end-start)/2+1)
	for i := start; i <= end; i += 2 {
		parts = append(parts, tokens[i].Value)
	}
	return parts, start
}

// fieldEndBefore is the index of the last token of the field an operator at
// opIdx applies to. It steps over the NOT of NOT IN and NOT BETWEEN.
func fieldEndBefore(tokens []Token, opIdx int) int {
	if (tokens[opIdx].Type == TokenIn || isBetweenToken(tokens[opIdx])) && opIdx > 0 && tokens[opIdx-1].Type == TokenNot {
		return opIdx - 2
	}
	return opIdx - 1
}

// valueOperator returns the index of the operator whose value comes next
// (= != ~ !~, or IN with its list open), or -1.
func valueOperator(tokens []Token) int {
	last := len(tokens) - 1
	if last < 0 {
		return -1
	}
	switch tokens[last].Type {
	case TokenEq, TokenNeq, TokenLike, TokenNotLike:
		return last
	case TokenLParen, TokenComma:
		for i := last; i >= 1; i-- {
			switch tokens[i].Type {
			case TokenComma, TokenString, TokenNumber, TokenRelDate, TokenFunc, TokenParam, TokenIdentifier, TokenHaving:
				continue
			case TokenLParen:
				if tokens[i-1].Type == TokenIn {
					return i - 1
				}
			}
			return -1
		}
	}
	return -1
}

func isBetweenToken(tok Token) bool {
	return tok.Type == TokenIdentifier && strings.EqualFold(tok.Value, "BETWEEN")
}

// betweenAt reports whether tokens[i] is the word BETWEEN after a field.
func betweenAt(tokens []Token, i int) bool {
	if i < 1 || !isBetweenToken(tokens[i]) {
		return false
	}
	parts, _ := fieldPathEnding(tokens, fieldEndBefore(tokens, i))
	return parts != nil
}

// valuePosition returns the index of the operator whose value comes next, for
// every operator that takes a value, or -1.
func valuePosition(tokens []Token) int {
	if op := valueOperator(tokens); op >= 0 {
		return op
	}
	last := len(tokens) - 1
	if last < 0 {
		return -1
	}
	switch tokens[last].Type {
	case TokenGt, TokenGte, TokenLt, TokenLte:
		return last
	case TokenAnd: // the AND of BETWEEN low AND high
		last -= 2
	}
	if betweenAt(tokens, last) {
		return last
	}
	return -1
}

// endsUnquotedValue reports whether the last token is a word in the place of a
// value, as in type = resource.
func endsUnquotedValue(tokens []Token) bool {
	n := len(tokens)
	return n > 0 && tokens[n-1].Type == TokenIdentifier && valuePosition(tokens[:n-1]) >= 0
}

// endsCondition reports whether the last token completes a condition.
func endsCondition(tokens []Token) bool {
	if len(tokens) == 0 {
		return false
	}
	switch tokens[len(tokens)-1].Type {
	case TokenString, TokenNumber, TokenRelDate, TokenFunc, TokenRParen, TokenEmpty, TokenNull:
		return true
	}
	return endsUnquotedValue(tokens)
}

// endsInNumberUnit reports whether prefix ends in letters written directly
// behind a number, as in -1m or 5mb. They are a unit, not the start of a word.
func endsInNumberUnit(prefix string, tokens []Token) bool {
	n := len(tokens)
	if n == 0 || !isLetter(prefix[len(prefix)-1]) {
		return false
	}
	last := tokens[n-1]
	if last.Type == TokenNumber || last.Type == TokenRelDate {
		return true
	}
	// Without a valid unit the letters are a token of their own.
	if n == 1 || last.Pos == 0 || !isLetter(prefix[last.Pos]) {
		return false
	}
	before := tokens[n-2]
	if before.Pos+before.Length != last.Pos {
		return false
	}
	return before.Type == TokenNumber || before.Type == TokenRelDate ||
		before.Type == TokenIllegal && isDigit(prefix[last.Pos-1])
}

// scopeReadings tells what the SCOPE at the end of tokens can be. After a
// connective only a condition is possible, after a finished filter only the
// clause, and at the start of a query both.
func scopeReadings(tokens []Token) (condition, clause bool) {
	if len(tokens) < 2 {
		return true, true
	}
	switch tokens[len(tokens)-2].Type {
	case TokenAnd, TokenOr, TokenNot, TokenLParen:
		return true, false
	}
	return false, true
}

// wordSuggestions completes the word at the cursor where the static list needs
// the words around it: a part of a dotted field, an unquoted value, what
// follows SCOPE, and what follows a finished condition. Its suggestions are
// matched and carry the range they replace. ok is false anywhere else.
func wordSuggestions(query string, tokens []Token, entityType EntityType, cursor int) (list []Suggestion, ok bool) {
	n := len(tokens)
	if n == 0 {
		return nil, false
	}
	last := tokens[n-1]
	if last.Pos+last.Length != cursor {
		return nil, false
	}
	if last.Type == TokenDot {
		return dottedSuggestions(query, tokens, "", entityType, cursor)
	}
	typed := query[last.Pos:cursor]
	if !isLetter(typed[0]) || !isWordChar(typed[len(typed)-1]) || n == 1 {
		return nil, false
	}
	before := tokens[:n-1]
	previous := before[n-2]
	filter := insideAggregateCondition(tokens) || inFilterRegion(tokens)
	switch {
	case previous.Type == TokenDot:
		if !filter {
			return nil, false
		}
		return dottedSuggestions(query, before, typed, entityType, cursor)
	case valuePosition(before) >= 0, previous.Type == TokenScope, filter && endsCondition(before):
	default:
		return nil, false
	}
	return matchWord(query, suggestionsForContext(query[:last.Pos], before, entityType, last.Pos), typed, "", last.Pos, cursor), true
}

// dottedSuggestions completes the part typed after the dot that ends tokens.
// The suggestions are whole paths, as the reader sees and writes them.
func dottedSuggestions(query string, tokens []Token, typed string, entityType EntityType, cursor int) ([]Suggestion, bool) {
	n := len(tokens)
	parts, start := fieldPathEnding(tokens, n-2)
	if parts == nil {
		return nil, false
	}
	for _, part := range parts {
		if part == "meta" {
			return nil, false // keys are stored, see wantedMetaKey
		}
	}
	dot := tokens[n-1].Pos + 1
	path := strings.Join(parts, ".") + "."
	if isInOrderByClause(tokens) {
		if keys := extractAggregatedOrderKeys(query[:dot], tokens); keys != nil {
			return matchWord(query, keys, path+typed, "", tokens[start].Pos, cursor), true
		}
	}
	return matchWord(query, suggestionsForContext(query[:dot], tokens, entityType, dot), typed, path, tokens[start].Pos, cursor), true
}

// matchWord keeps the suggestions that start with typed, writes path before
// them and gives them the range from the byte offset from to the end of the
// word at the cursor. A word that is complete already has none.
func matchWord(query string, all []Suggestion, typed, path string, from, cursor int) []Suggestion {
	w := ValueWanted{From: utf16Offset(query, from), To: utf16Offset(query, wordEnd(query, cursor))}
	var out []Suggestion
	for _, s := range all {
		if len(s.Value) >= len(typed) && strings.EqualFold(s.Value[:len(typed)], typed) {
			out = append(out, w.Suggest(path+s.Value, s.Type, s.Label))
		}
	}
	if len(out) == 1 && out[0].Value == path+typed {
		return nil
	}
	return out
}

// wantedValue describes the real names that fit at the cursor, or returns nil.
// tokens are those of query[:cursor]; cursor is a byte offset.
func wantedValue(query string, tokens []Token, entityType EntityType, cursor int) *ValueWanted {
	n := len(tokens)
	if n == 0 {
		return nil
	}
	last := tokens[n-1]
	atEnd := last.Pos+last.Length == cursor

	if w := wantedMetaKey(query, tokens, entityType, cursor, atEnd); w != nil {
		return w
	}

	before, typed, written := tokens, "", ""
	from, to := cursor, cursor
	switch {
	case last.Type == TokenIllegal && query[last.Pos] == '"':
		before, typed = tokens[:n-1], last.Value
		from, to = last.Pos, literalEnd(query, last.Pos, cursor)
	case last.Type == TokenIdentifier && atEnd:
		before, typed = tokens[:n-1], last.Value
		from, to = last.Pos, wordEnd(query, cursor)
		written = query[from:to]
	case last.Type == TokenScope && atEnd:
		return nil // still typing the word
	}
	if len(before) == 0 {
		return nil
	}

	w := &ValueWanted{Prefix: typed, Written: written, From: utf16Offset(query, from), To: utf16Offset(query, to)}
	if before[len(before)-1].Type == TokenScope {
		condition, clause := scopeReadings(before)
		if !clause {
			return nil // its operator comes first
		}
		w.Source, w.ScopeClause = ValueGroups, !condition
		if condition && (last.Type == TokenScope || written != "") {
			w.Also = "operator"
		}
		return w
	}
	op := valueOperator(before)
	if op < 0 {
		return nil
	}
	w.Pattern = before[op].Type == TokenLike || before[op].Type == TokenNotLike
	parts, _ := fieldPathEnding(before, fieldEndBefore(before, op))
	if !w.resolveField(parts, entityType) {
		return nil
	}
	if w.Source == ValueMetaValues && written != "" {
		w.Also = "function"
	}
	return w
}

// resolveField sets the source, entity and meta path for a field path, and
// reports whether it has a source.
func (w *ValueWanted) resolveField(parts []string, entityType EntityType) bool {
	if len(parts) == 0 {
		return false
	}
	for i, part := range parts[:len(parts)-1] {
		if part == "meta" {
			w.Source, w.Entity, w.MetaKey = ValueMetaValues, entityType, strings.Join(parts[i+1:], ".")
			return true
		}
		next, ok := valueEntities[part]
		if !ok {
			return false
		}
		entityType = next
	}
	leaf := parts[len(parts)-1]
	if leaf == "name" && entityType == EntityGroup {
		w.Source = ValueGroups
		return true
	}
	w.Source, w.Entity = valueSources[leaf], entityType
	switch {
	case w.Source == 0:
		return false
	case leaf == "noteType":
		return entityType == EntityNote
	case leaf == "category":
		return entityType == EntityResource || entityType == EntityGroup
	}
	return true
}

// wantedMetaKey recognises "meta." and a key being typed after it, also behind
// owner., ancestors. and the like, wherever a field can stand.
func wantedMetaKey(query string, tokens []Token, entityType EntityType, cursor int, atEnd bool) *ValueWanted {
	end := len(tokens) - 1
	if tokens[end].Type == TokenDot {
		end--
	} else if !atEnd || end < 2 || tokens[end-1].Type != TokenDot {
		return nil
	}
	parts, start := fieldPathEnding(tokens, end)
	meta := -1
	for i, part := range parts {
		if part == "meta" {
			meta = i
			break
		}
		next, ok := valueEntities[part]
		if !ok {
			return nil
		}
		entityType = next
	}
	// "meta" itself is the token at start+2*meta; its dot follows it.
	if meta < 0 || start+2*meta+1 >= len(tokens) {
		return nil
	}
	keyStart := tokens[start+2*meta+1].Pos + 1
	from := tokens[start].Pos
	return &ValueWanted{
		Source: ValueMetaKeys,
		Entity: entityType,
		Chain:  strings.Join(parts[:meta+1], ".") + ".",
		Prefix: strings.TrimSpace(query[keyStart:cursor]),
		From:   utf16Offset(query, from),
		To:     utf16Offset(query, wordEnd(query, cursor)),
	}
}

// wordEnd extends cursor over the rest of the word it stands in.
func wordEnd(query string, cursor int) int {
	for cursor < len(query) && isWordChar(query[cursor]) {
		cursor++
	}
	return cursor
}

// literalEnd is where the string literal that opens at start and holds the
// cursor ends. When every quote in the query pairs up, that is the literal's
// own end. When one is missing, this literal is the likely unfinished one, and
// only a closing quote directly after the cursor belongs to it.
func literalEnd(query string, start, cursor int) int {
	end := cursor
	if cursor < len(query) && query[cursor] == '"' {
		end++
	}
	tokens, err := tokeniseAll(query)
	if err != nil {
		return end
	}
	literal := -1
	for _, t := range tokens {
		if t.Type == TokenIllegal && query[t.Pos] == '"' {
			return end
		}
		if t.Pos == start {
			literal = start + t.Length
		}
	}
	return max(end, literal)
}
