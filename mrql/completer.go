package mrql

import "strings"

// Suggestion is a single autocompletion candidate returned by Complete.
type Suggestion struct {
	Value string `json:"value"`
	Type  string `json:"type"`            // "field", "operator", "keyword", "entity_type", "value", "function", "rel_date"
	Label string `json:"label,omitempty"` // human-readable label
	// From and To are the range in the query that Value replaces, in UTF-16
	// units. Without them Value replaces the word being typed.
	From *int `json:"from,omitempty"`
	To   *int `json:"to,omitempty"`
}

// operators is the full set of comparison operators.
var operators = []Suggestion{
	{Value: "=", Type: "operator"},
	{Value: "!=", Type: "operator"},
	{Value: ">", Type: "operator"},
	{Value: ">=", Type: "operator"},
	{Value: "<", Type: "operator"},
	{Value: "<=", Type: "operator"},
	{Value: "~", Type: "operator", Label: "contains"},
	{Value: "!~", Type: "operator", Label: "not contains"},
	{Value: "~*", Type: "operator", Label: "regex match (PostgreSQL)"},
	{Value: "!~*", Type: "operator", Label: "regex not match (PostgreSQL)"},
	{Value: "BETWEEN", Type: "operator", Label: "range (inclusive)"},
	{Value: "IN", Type: "operator"},
	{Value: "NOT IN", Type: "operator"},
	{Value: "IS", Type: "operator"},
}

// scopeValueSuggestion follows SCOPE and the operator of a scope condition.
var scopeValueSuggestion = Suggestion{Value: `"group name"`, Type: "value", Label: "group name or ID"}

// scopeOperatorSuggestions are the operators of a scope condition.
var scopeOperatorSuggestions = []Suggestion{
	{Value: "=", Type: "operator"},
	{Value: "!=", Type: "operator"},
	{Value: "IN", Type: "operator"},
	{Value: "NOT IN", Type: "operator"},
}

// postValueKeywords are suggested after a complete field=value expression or ")".
var postValueKeywords = []Suggestion{
	{Value: "AND", Type: "keyword"},
	{Value: "OR", Type: "keyword"},
	{Value: "SCOPE", Type: "keyword"},
	{Value: "GROUP BY", Type: "keyword"},
	{Value: "ORDER BY", Type: "keyword"},
	{Value: "LIMIT", Type: "keyword"},
}

// aggregateSuggestions are the aggregate functions offered wherever an
// aggregate list can start: after GROUP BY field(s), after HAVING, and, once the
// entity type is known, directly after a filter (a summary). Aggregates that
// need an argument show it as a placeholder.
var aggregateSuggestions = []Suggestion{
	{Value: "COUNT()", Type: "function", Label: "count rows"},
	{Value: "SUM(field)", Type: "function", Label: "sum of numeric field"},
	{Value: "AVG(field)", Type: "function", Label: "average of numeric field"},
	{Value: "MIN(field)", Type: "function", Label: "minimum value"},
	{Value: "MAX(field)", Type: "function", Label: "maximum value"},
	{Value: "MEDIAN(field)", Type: "function", Label: "median of numeric field"},
	{Value: "PERCENTILE(field, 90)", Type: "function", Label: "percentile of numeric field (0-100)"},
	{Value: "IQR(field)", Type: "function", Label: "interquartile range"},
	{Value: "STDDEV(field)", Type: "function", Label: "sample standard deviation"},
	{Value: "STDDEV_POP(field)", Type: "function", Label: "population standard deviation"},
	{Value: "VARIANCE(field)", Type: "function", Label: "sample variance"},
	{Value: "VARIANCE_POP(field)", Type: "function", Label: "population variance"},
	{Value: "COUNT(DISTINCT field)", Type: "function", Label: "count distinct values"},
	{Value: "PERCENT()", Type: "function", Label: "share of all rows (%)"},
	{Value: "PERCENT(field)", Type: "function", Label: "share of the field's total (%)"},
	{Value: "COUNT_IF(condition)", Type: "function", Label: "count rows matching a condition"},
	{Value: "PERCENT_IF(condition)", Type: "function", Label: "share of rows matching a condition (%)"},
}

// postAggregateKeywords are suggested after an aggregate function's closing
// parenthesis or its AS alias: more aggregates, AS, HAVING, ORDER BY, LIMIT.
var postAggregateKeywords = append(append([]Suggestion{
	{Value: "AS", Type: "keyword", Label: "name the result column"},
}, aggregateSuggestions...),
	Suggestion{Value: "HAVING", Type: "keyword", Label: "filter aggregated buckets"},
	Suggestion{Value: "ORDER BY", Type: "keyword"},
	Suggestion{Value: "LIMIT", Type: "keyword"},
)

// IsAggregateSuggestion reports whether s adds an aggregate to the query, which
// a bare filter cannot have.
func IsAggregateSuggestion(s Suggestion) bool {
	for _, a := range aggregateSuggestions {
		if a.Value == s.Value {
			return true
		}
	}
	return false
}

// binSuggestion is offered in GROUP BY key position.
var binSuggestion = Suggestion{Value: "BIN(field, width)", Type: "function", Label: "numeric histogram bins"}

// binWidthSuggestions are example widths offered after the comma in BIN(field, .
var binWidthSuggestions = []Suggestion{
	{Value: "10", Type: "value", Label: "bin width"},
	{Value: "5mb", Type: "value", Label: "bin width (size units on fileSize)"},
	{Value: "0.5", Type: "value", Label: "bin width"},
}

// dateBucketSuffixSuggestions are suggested after "created." / "updated." in GROUP BY.
var dateBucketSuffixSuggestions = []Suggestion{
	{Value: "day", Type: "field", Label: "bucket by day"},
	{Value: "week", Type: "field", Label: "bucket by week (Monday)"},
	{Value: "month", Type: "field", Label: "bucket by month"},
	{Value: "year", Type: "field", Label: "bucket by year"},
}

// fieldLabels describe the fields whose name alone leaves a question open.
var fieldLabels = map[EntityType]map[string]string{
	EntityResource: {
		"category": "name or ID",
	},
	EntityNote: {
		"noteType": "name or ID",
	},
	EntityGroup: {
		"category":     "name or ID",
		"ownResources": "resources in this group",
		"ownNotes":     "notes in this group",
		"resources":    "related resources",
		"notes":        "related notes",
	},
}

func fieldLabel(entityType EntityType, name string) string {
	return fieldLabels[entityType][name]
}

// countFieldSuggestions returns <relation>.count entries for the countable
// relations of the entity type.
func countFieldSuggestions(entityType EntityType) []Suggestion {
	var suggs []Suggestion
	appendCountable := func(fields []FieldDef) {
		for _, fd := range fields {
			if fd.Type != FieldRelation {
				continue
			}
			if _, ok := countableRelation(entityType, fd.Name); ok {
				label := "relation count"
				if what := fieldLabel(entityType, fd.Name); what != "" {
					label = "number of " + what
				}
				suggs = append(suggs, Suggestion{Value: fd.Name + ".count", Type: "field", Label: label})
			}
		}
	}
	appendCountable(commonFields)
	switch entityType {
	case EntityResource:
		appendCountable(resourceFields)
	case EntityNote:
		appendCountable(noteFields)
	case EntityGroup:
		appendCountable(groupFields)
	}
	return suggs
}

// entityTypeSuggestions are suggested after "type = ".
var entityTypeSuggestions = []Suggestion{
	{Value: "resource", Type: "entity_type"},
	{Value: "note", Type: "entity_type"},
	{Value: "group", Type: "entity_type"},
}

// relDateSuggestions are example relative dates suggested after a date field.
var relDateSuggestions = []Suggestion{
	{Value: "-7d", Type: "rel_date", Label: "7 days ago"},
	{Value: "-30d", Type: "rel_date", Label: "30 days ago"},
	{Value: "-3m", Type: "rel_date", Label: "3 months ago"},
	{Value: "-1y", Type: "rel_date", Label: "1 year ago"},
	{Value: "+7d", Type: "rel_date", Label: "7 days from now"},
	{Value: "+30d", Type: "rel_date", Label: "30 days from now"},
}

// funcSuggestions are date functions suggested after a date field.
var funcSuggestions = []Suggestion{
	{Value: "NOW()", Type: "function", Label: "current timestamp"},
	{Value: "START_OF_DAY()", Type: "function", Label: "start of today"},
	{Value: "START_OF_WEEK()", Type: "function", Label: "start of this week"},
	{Value: "START_OF_MONTH()", Type: "function", Label: "start of this month"},
	{Value: "START_OF_YEAR()", Type: "function", Label: "start of this year"},
}

// metaSubFieldSuggestions are generic sub-field hints after "meta.".
var metaSubFieldSuggestions = []Suggestion{
	{Value: "meta.<key>", Type: "field", Label: "any meta key"},
}

// groupLeafSuggestions are the plain fields and tags of a group, which end
// every path through parent, children, owner, ancestors or descendants.
func groupLeafSuggestions() []Suggestion {
	var suggestions []Suggestion
	for _, fd := range commonFields {
		label := ""
		if fd.Name == "tags" {
			label = "group tag"
		}
		suggestions = append(suggestions, Suggestion{Value: fd.Name, Type: "field", Label: label})
	}
	for _, fd := range groupFields {
		if fd.Type != FieldRelation {
			suggestions = append(suggestions, Suggestion{Value: fd.Name, Type: "field"})
		}
	}
	return suggestions
}

// traversalSubFieldSuggestions returns field suggestions for parent. / children. / owner. context.
func traversalSubFieldSuggestions(entityType EntityType) []Suggestion {
	suggestions := groupLeafSuggestions()
	// Allow chaining further traversals
	suggestions = append(suggestions, Suggestion{Value: "parent", Type: "field", Label: "parent group traversal"})
	suggestions = append(suggestions, Suggestion{Value: "children", Type: "field", Label: "child groups traversal"})
	return suggestions
}

// linkedSubFieldSuggestions returns the fields of the items behind a relation
// (notes.noteType, resources.category), or nil for one without fields (tags).
func linkedSubFieldSuggestions(entityType EntityType, relation string) []Suggestion {
	link, ok := lookupLinkedRoot(entityType, relation)
	if !ok {
		return nil
	}
	what := "field of a linked " + link.entity.String()
	var suggs []Suggestion
	for _, name := range append(FieldNames(EntityUnspecified), FieldNames(link.entity)...) {
		fd, ok := LookupField(link.entity, name)
		if !ok || fd.Type == FieldMeta || fd.Column == shareTokenColumn || (fd.Type == FieldRelation && name != "tags") {
			continue
		}
		label := fieldLabel(link.entity, name)
		if label == "" {
			label = what
		}
		suggs = append(suggs, Suggestion{Value: name, Type: "field", Label: label})
	}
	return append(suggs, Suggestion{Value: "meta.", Type: "field", Label: "meta " + what})
}

// recursiveSubFieldSuggestions returns leaf-field suggestions for
// ancestors. / descendants. context. Recursive roots resolve to a single group
// field (scalar, tags, or meta) and do not chain further.
func recursiveSubFieldSuggestions() []Suggestion {
	return append(groupLeafSuggestions(), Suggestion{Value: "meta.", Type: "field", Label: "group meta field"})
}

// dateFieldNames is the set of field names that hold date/time values.
var dateFieldNames = map[string]bool{
	"created":   true,
	"updated":   true,
	"startdate": true,
	"enddate":   true,
}

// Complete returns the static autocompletion suggestions for the given query
// string at the specified cursor position. See CompleteAt.
func Complete(query string, cursor int) []Suggestion {
	return CompleteAt(query, cursor).Suggestions
}

// CompleteAt returns the autocompletion for the given query string at the
// specified cursor position, counted in UTF-16 units as browsers count it.
// Only the text before the cursor is analysed so that suggestions are relative
// to where the user is currently typing.
func CompleteAt(query string, cursor int) Completion {
	if len(query) > MaxQueryBytes {
		return Completion{Suggestions: []Suggestion{}}
	}
	cursor = byteOffset(query, cursor)
	prefix := query[:cursor]

	// Tokenise the prefix.
	tokens, limitErr := tokeniseAll(prefix)
	if limitErr != nil {
		return Completion{Suggestions: []Suggestion{}}
	}

	if endsInNumberUnit(prefix, tokens) {
		return Completion{Suggestions: []Suggestion{}}
	}

	// Determine the entity type from the prefix so we can narrow field lists.
	entityType := detectEntityType(tokens)

	// Determine context from the last meaningful token(s).
	suggestions, ranged := wordSuggestions(query, tokens, entityType, cursor)
	if !ranged {
		suggestions = suggestionsForContext(prefix, tokens, entityType, cursor)
	}
	return Completion{
		Suggestions: suggestions,
		Wanted:      wantedValue(query, tokens, entityType, cursor),
	}
}

// tokeniseAll runs the lexer over input until EOF and returns all tokens
// (excluding the final EOF token).
func tokeniseAll(input string) ([]Token, *ParseError) {
	l := newBoundedLexer(input)
	tokens := make([]Token, 0, 32)
	for {
		tok := l.Next()
		if l.limitErr != nil {
			return nil, l.limitErr
		}
		if tok.Type == TokenEOF {
			break
		}
		tokens = append(tokens, tok)
	}
	return tokens, nil
}

// detectEntityType scans tokens for a pattern like:
//
//	TYPE = <identifier>   (where <identifier> is resource/note/group)
//	or
//	type = <identifier>
//
// and returns the matching EntityType.
func detectEntityType(tokens []Token) EntityType {
	for i := 0; i+2 < len(tokens); i++ {
		t0 := tokens[i]
		t1 := tokens[i+1]
		t2 := tokens[i+2]
		if (t0.Type == TokenKwType || (t0.Type == TokenIdentifier && strings.ToLower(t0.Value) == "type")) &&
			t1.Type == TokenEq &&
			(t2.Type == TokenIdentifier || t2.Type == TokenString) {
			switch strings.ToLower(t2.Value) {
			case "resource":
				return EntityResource
			case "note":
				return EntityNote
			case "group":
				return EntityGroup
			}
		}
	}
	return EntityUnspecified
}

// fieldSuggestions returns field name suggestions for the given entity type.
// The "type" pseudo-field is always included at the top.
func fieldSuggestions(entityType EntityType) []Suggestion {
	// Start with the "type" pseudo-field which is not in commonFields.
	suggs := []Suggestion{
		{Value: "type", Type: "field", Label: "entity type filter"},
	}

	// Add common fields.
	for _, fd := range commonFields {
		suggs = append(suggs, Suggestion{Value: fd.Name, Type: "field"})
	}

	// Add entity-specific fields.
	var extra []FieldDef
	switch entityType {
	case EntityResource:
		extra = resourceFields
	case EntityNote:
		extra = noteFields
	case EntityGroup:
		extra = groupFields
	}
	seen := make(map[string]bool)
	for _, s := range suggs {
		seen[s.Value] = true
	}
	for _, fd := range extra {
		if !seen[fd.Name] {
			suggs = append(suggs, Suggestion{Value: fd.Name, Type: "field", Label: fieldLabel(entityType, fd.Name)})
			seen[fd.Name] = true
		}
	}

	// Relation count pseudo-fields (tags.count, notes.count, children.count, ...)
	suggs = append(suggs, countFieldSuggestions(entityType)...)

	// Recursive hierarchy traversal roots (valid on every explicit entity type,
	// but rejected in cross-entity mode, so only suggest once a type is known).
	if entityType != EntityUnspecified {
		suggs = append(suggs, Suggestion{Value: "ancestors.name", Type: "field", Label: "any ancestor group"})
		suggs = append(suggs, Suggestion{Value: "descendants.name", Type: "field", Label: "any descendant group"})
	}

	suggs = append(suggs, Suggestion{Value: scopeFieldName, Type: "field", Label: "in a group's tree"})

	// Perceptual similarity predicate — resources only.
	if entityType == EntityResource {
		suggs = append(suggs, Suggestion{Value: "SIMILAR TO resource(", Type: "keyword", Label: "perceptual similarity"})
	}

	// Always add TEXT keyword as a special entry.
	suggs = append(suggs, Suggestion{Value: "TEXT", Type: "keyword", Label: "full-text search, invoi* for the start of a word"})

	return suggs
}

// groupByFieldSuggestions returns field suggestions valid for GROUP BY.
// Excludes the "type" pseudo-field and TEXT keyword which are not groupable.
func groupByFieldSuggestions(entityType EntityType) []Suggestion {
	var suggs []Suggestion

	// Common fields (all valid for GROUP BY)
	for _, fd := range commonFields {
		suggs = append(suggs, Suggestion{Value: fd.Name, Type: "field"})
	}

	// Entity-specific fields
	var extra []FieldDef
	switch entityType {
	case EntityResource:
		extra = resourceFields
	case EntityNote:
		extra = noteFields
	case EntityGroup:
		extra = groupFields
	}
	seen := make(map[string]bool)
	for _, s := range suggs {
		seen[s.Value] = true
	}
	for _, fd := range extra {
		if !seen[fd.Name] {
			suggs = append(suggs, Suggestion{Value: fd.Name, Type: "field", Label: fieldLabel(entityType, fd.Name)})
			seen[fd.Name] = true
		}
	}

	// meta.* hint
	suggs = append(suggs, Suggestion{Value: "meta.<key>", Type: "field", Label: "any meta key"})

	// Numeric histogram bins and relation counts
	suggs = append(suggs, binSuggestion)
	suggs = append(suggs, countFieldSuggestions(entityType)...)

	// Date bucket pseudo-fields
	for _, dateField := range []string{"created", "updated"} {
		for _, suffix := range []string{"day", "week", "month", "year"} {
			suggs = append(suggs, Suggestion{Value: dateField + "." + suffix, Type: "field", Label: "bucket by " + suffix})
		}
	}

	// Traversal hints
	if entityType == EntityResource || entityType == EntityNote {
		suggs = append(suggs, Suggestion{Value: "owner.name", Type: "field", Label: "owner group name"})
		suggs = append(suggs, Suggestion{Value: "owner.meta.<key>", Type: "field", Label: "owner meta field"})
	}
	if entityType == EntityGroup {
		suggs = append(suggs, Suggestion{Value: "parent.name", Type: "field", Label: "parent group name"})
	}

	return suggs
}

// isInOrderByClause returns true if the cursor is within the ORDER BY clause
// (between ORDER BY and LIMIT/OFFSET/EOF).
func isInOrderByClause(tokens []Token) bool {
	foundOrderBy := false
	for _, t := range tokens {
		if t.Type == TokenOrderBy {
			foundOrderBy = true
		}
		if foundOrderBy && (t.Type == TokenLimit || t.Type == TokenOffset) {
			return false
		}
	}
	return foundOrderBy
}

// orderByFieldSuggestions returns field suggestions valid for ORDER BY.
// Excludes type pseudo-field, TEXT, and relation fields (not sortable).
func orderByFieldSuggestions(entityType EntityType) []Suggestion {
	var suggs []Suggestion

	// Common scalar/datetime fields
	for _, fd := range commonFields {
		if fd.Type != FieldRelation {
			suggs = append(suggs, Suggestion{Value: fd.Name, Type: "field"})
		}
	}

	// Entity-specific non-relation fields
	var extra []FieldDef
	switch entityType {
	case EntityResource:
		extra = resourceFields
	case EntityNote:
		extra = noteFields
	case EntityGroup:
		extra = groupFields
	}
	seen := make(map[string]bool)
	for _, s := range suggs {
		seen[s.Value] = true
	}
	for _, fd := range extra {
		if !seen[fd.Name] && fd.Type != FieldRelation {
			suggs = append(suggs, Suggestion{Value: fd.Name, Type: "field"})
			seen[fd.Name] = true
		}
	}

	// meta.* hint
	suggs = append(suggs, Suggestion{Value: "meta.<key>", Type: "field", Label: "any meta key"})

	return suggs
}

// containsSimilarTo reports whether the token stream includes a SIMILAR TO
// keyword (the query filters by perceptual similarity).
func containsSimilarTo(tokens []Token) bool {
	for _, t := range tokens {
		if t.Type == TokenSimilarTo {
			return true
		}
	}
	return false
}

// containsTextSearch reports whether the token stream contains a TEXT keyword,
// used to gate the ORDER BY RANK suggestion (the relevance key needs a TEXT ~
// predicate to define what it ranks).
func containsTextSearch(tokens []Token) bool {
	for _, t := range tokens {
		if t.Type == TokenText {
			return true
		}
	}
	return false
}

// endsWithSimilarToClose reports whether the tokens end with the closing paren
// of a SIMILAR TO resource(N) argument, i.e. [..., SIMILAR TO, ident, (, number, )].
func endsWithSimilarToClose(tokens []Token) bool {
	n := len(tokens)
	if n < 5 {
		return false
	}
	return tokens[n-5].Type == TokenSimilarTo &&
		tokens[n-4].Type == TokenIdentifier &&
		tokens[n-3].Type == TokenLParen &&
		tokens[n-2].Type == TokenNumber &&
		tokens[n-1].Type == TokenRParen
}

// orderByDirectionSuggestions are suggested after a sort field in ORDER BY.
var orderByDirectionSuggestions = []Suggestion{
	{Value: "ASC", Type: "keyword", Label: "ascending"},
	{Value: "DESC", Type: "keyword", Label: "descending"},
	{Value: ",", Type: "operator", Label: "add another sort field"},
	{Value: "LIMIT", Type: "keyword"},
}

// postDirectionSuggestions are suggested after ASC/DESC in ORDER BY.
var postDirectionSuggestions = []Suggestion{
	{Value: ",", Type: "operator", Label: "add another sort field"},
	{Value: "LIMIT", Type: "keyword"},
}

// binFieldSuggestions returns the fields BIN accepts: numeric fields of the
// entity, a numeric meta key, and relation counts.
func binFieldSuggestions(entityType EntityType) []Suggestion {
	var suggs []Suggestion
	add := func(fields []FieldDef) {
		for _, fd := range fields {
			if fd.Type == FieldNumber {
				suggs = append(suggs, Suggestion{Value: fd.Name, Type: "field"})
			}
		}
	}
	add(commonFields)
	switch entityType {
	case EntityResource:
		add(resourceFields)
	case EntityNote:
		add(noteFields)
	case EntityGroup:
		add(groupFields)
	}
	suggs = append(suggs, Suggestion{Value: "meta.<key>", Type: "field", Label: "any meta key"})
	return append(suggs, countFieldSuggestions(entityType)...)
}

// extractAggregatedOrderKeys returns suggestions for the valid ORDER BY keys of
// an aggregated query (group keys plus aggregate output keys), or nil when the
// query before ORDER BY is not aggregated. It parses the text before the first
// ORDER BY with the real parser, so the keys come from GroupKeyAlias and
// AggregateAlias wherever the aggregate list sits: after GROUP BY, or directly
// after the filter in a summary. Aggregates inside HAVING are not select-list
// keys and are not suggested. A prefix that does not parse yields nil, and the
// caller falls back to plain field suggestions.
func extractAggregatedOrderKeys(prefix string, tokens []Token) []Suggestion {
	cut := -1
	for _, t := range tokens {
		if t.Type == TokenOrderBy {
			cut = t.Pos
			break
		}
	}
	if cut < 0 {
		return nil
	}
	q, err := Parse(prefix[:cut])
	if err != nil || q.GroupBy == nil || len(q.GroupBy.Aggregates) == 0 {
		return nil
	}

	var suggs []Suggestion
	for _, f := range q.GroupBy.Fields {
		suggs = append(suggs, Suggestion{Value: GroupKeyAlias(f), Type: "field", Label: "group key"})
	}
	for _, agg := range q.GroupBy.Aggregates {
		suggs = append(suggs, Suggestion{Value: AggregateAlias(agg), Type: "field", Label: aggregateResultLabel(agg)})
	}
	return suggs
}

// aggregateResultLabel describes an aggregate's output column, e.g.
// "SUM(fileSize) result" or "PERCENTILE(fileSize, 90) result".
func aggregateResultLabel(agg AggregateFunc) string {
	switch {
	case agg.Condition != nil:
		return agg.Name + "(" + agg.ConditionText + ") result"
	case agg.Field == nil:
		return agg.Name + "() result"
	case agg.Percentile != nil:
		return agg.Name + "(" + agg.Field.Name() + ", " + agg.Percentile.Token.Value + ") result"
	case agg.Distinct:
		return agg.Name + "(DISTINCT " + agg.Field.Name() + ") result"
	}
	return agg.Name + "(" + agg.Field.Name() + ") result"
}

// unclosedParens returns the token indexes of every '(' still open at the end
// of tokens, outermost first.
func unclosedParens(tokens []Token) []int {
	var open []int
	for i, t := range tokens {
		switch t.Type {
		case TokenLParen:
			open = append(open, i)
		case TokenRParen:
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		}
	}
	return open
}

// openerKind returns the type of the token directly before the '(' at index i
// (an aggregate or BIN keyword, SIMILAR TO's resource, ...), or TokenEOF when
// there is none.
func openerKind(tokens []Token, i int) TokenType {
	if i == 0 {
		return TokenEOF
	}
	return tokens[i-1].Type
}

// insideAggregateCondition reports whether the cursor is inside the parentheses
// of a COUNT_IF / PERCENT_IF condition, where the ordinary filter grammar
// applies.
func insideAggregateCondition(tokens []Token) bool {
	for _, i := range unclosedParens(tokens) {
		if k := openerKind(tokens, i); k == TokenCountIf || k == TokenPercentIf {
			return true
		}
	}
	return false
}

// innermostOpener returns the keyword type that opens the innermost unclosed
// parenthesis (TokenEOF when no parenthesis is open or it has no keyword).
func innermostOpener(tokens []Token) TokenType {
	open := unclosedParens(tokens)
	if len(open) == 0 {
		return TokenEOF
	}
	return openerKind(tokens, open[len(open)-1])
}

// closesKeywordCall reports whether the last token is the ')' that closes a
// call opened by a token for which match returns true (an aggregate, BIN).
func closesKeywordCall(tokens []Token, match func(TokenType) bool) bool {
	n := len(tokens)
	if n == 0 || tokens[n-1].Type != TokenRParen {
		return false
	}
	depth := 0
	for i := n - 1; i >= 0; i-- {
		switch tokens[i].Type {
		case TokenRParen:
			depth++
		case TokenLParen:
			depth--
			if depth == 0 {
				return match(openerKind(tokens, i))
			}
		}
	}
	return false
}

// isAliasPosition reports whether the last token is an AS alias, that is an
// identifier directly after "AS" which directly follows an aggregate's ')'.
func isAliasPosition(tokens []Token) bool {
	n := len(tokens)
	return n >= 3 && tokens[n-1].Type == TokenIdentifier && isASToken(tokens[n-2]) && tokens[n-3].Type == TokenRParen
}

// isASToken reports whether tok is the word AS.
func isASToken(tok Token) bool {
	return tok.Type == TokenIdentifier && strings.EqualFold(tok.Value, "as")
}

// inFilterRegion reports whether the tokens so far are still the filter (and
// optional SCOPE): no GROUP BY, aggregate, HAVING, ORDER BY, LIMIT or OFFSET
// has started.
func inFilterRegion(tokens []Token) bool {
	for _, t := range tokens {
		switch t.Type {
		case TokenGroupBy, TokenHaving, TokenOrderBy, TokenLimit, TokenOffset:
			return false
		}
		if isAggregateToken(t.Type) {
			return false
		}
	}
	return true
}

// isInSummaryClause reports whether the cursor is in the aggregate list (or
// HAVING) of a summary: aggregates directly after the filter, no GROUP BY.
func isInSummaryClause(tokens []Token) bool {
	seenAggregate := false
	for _, t := range tokens {
		switch {
		case t.Type == TokenGroupBy:
			return false
		case isAggregateToken(t.Type):
			seenAggregate = true
		case t.Type == TokenOrderBy || t.Type == TokenLimit || t.Type == TokenOffset:
			return false
		}
	}
	return seenAggregate
}

// aggregateListContext reports whether an aggregate list can start or continue
// at the cursor: the cursor follows a complete top-level filter expression (a
// value, ')', EMPTY/NULL or a SCOPE value, with balanced parentheses and a known
// entity type, because a summary needs one), or an aggregate's closing
// parenthesis or AS alias, with or without GROUP BY.
func aggregateListContext(tokens []Token, entityType EntityType) bool {
	if len(tokens) == 0 {
		return false
	}
	if isInSummaryClause(tokens) || isInGroupByClause(tokens) {
		return closesKeywordCall(tokens, isAggregateToken) || isAliasPosition(tokens)
	}
	if entityType == EntityUnspecified || !inFilterRegion(tokens) || len(unclosedParens(tokens)) > 0 {
		return false
	}
	switch tokens[len(tokens)-1].Type {
	case TokenString, TokenNumber, TokenRelDate, TokenFunc, TokenRParen, TokenEmpty, TokenNull:
		return true
	}
	return endsUnquotedValue(tokens)
}

// isInGroupByClause returns true if the cursor is within the GROUP BY clause
// (between GROUP BY and ORDER BY/LIMIT/OFFSET/EOF). Returns false if we've
// moved past into ORDER BY or LIMIT territory.
func isInGroupByClause(tokens []Token) bool {
	foundGroupBy := false
	for _, t := range tokens {
		if t.Type == TokenGroupBy {
			foundGroupBy = true
		}
		// Once we see ORDER BY, LIMIT, or OFFSET after GROUP BY, we've left the clause
		if foundGroupBy && (t.Type == TokenOrderBy || t.Type == TokenLimit || t.Type == TokenOffset) {
			return false
		}
	}
	return foundGroupBy
}

// suggestionsForContext analyses the token stream and returns the appropriate
// suggestions for the cursor position.
func suggestionsForContext(prefix string, tokens []Token, entityType EntityType, cursor int) []Suggestion {
	// Empty prefix — suggest fields.
	if len(tokens) == 0 {
		return fieldSuggestions(entityType)
	}

	last := tokens[len(tokens)-1]

	// Check if cursor is immediately after the last token (no trailing space).
	// If so, the user is still typing that token — suggest completions for it,
	// not what comes after it.
	cursorAtTokenEnd := (last.Pos + last.Length) == cursor

	// After GROUP BY — suggest groupable fields (no type pseudo-field, no TEXT).
	if last.Type == TokenGroupBy {
		return groupByFieldSuggestions(entityType)
	}

	// Inside a COUNT_IF / PERCENT_IF condition the ordinary filter grammar
	// applies; the aggregate-list and GROUP BY branches below must not fire.
	inCondition := insideAggregateCondition(tokens)

	// Right after "COUNT(": DISTINCT, or a field.
	if last.Type == TokenLParen && len(tokens) >= 2 && tokens[len(tokens)-2].Type == TokenCount {
		suggs := []Suggestion{{Value: "DISTINCT", Type: "keyword", Label: "count distinct values"}}
		for _, s := range fieldSuggestions(entityType) {
			if s.Value != scopeFieldName { // a condition, not a value to count
				suggs = append(suggs, s)
			}
		}
		return suggs
	}

	// Inside BIN(field, width): numeric fields, then example widths.
	if !inCondition && innermostOpener(tokens) == TokenBin {
		if last.Type == TokenComma {
			return binWidthSuggestions
		}
		if last.Type == TokenLParen {
			return binFieldSuggestions(entityType)
		}
	}

	// Inside "IN (" and in both places of a BETWEEN — suggest values.
	if op := valuePosition(tokens); op >= 0 && !isOperatorToken(last) {
		return valuesuggestions(tokens, op)
	}

	// After AND / OR / NOT / "(" — suggest fields.
	switch last.Type {
	case TokenAnd, TokenOr, TokenNot, TokenLParen:
		return fieldSuggestions(entityType)
	}

	// After a dot — context depends on what's before the dot.
	if last.Type == TokenDot && len(tokens) >= 2 {
		prev := tokens[len(tokens)-2]

		// Date field dot in GROUP BY context → bucket suffixes.
		if !inCondition && isInGroupByClause(tokens) && dateFieldNames[strings.ToLower(prev.Value)] {
			return dateBucketSuffixSuggestions
		}

		// Only the relation the path starts with can be counted.
		parts, _ := fieldPathEnding(tokens, len(tokens)-2)
		_, countable := countableRelation(entityType, prev.Value)
		countable = countable && len(parts) == 1
		if !inCondition && isInOrderByClause(tokens) {
			if countable { // nothing else behind a relation has an order
				return []Suggestion{{Value: "count", Type: "field", Label: "relation count"}}
			}
			return nil
		}

		switch prev.Value {
		case "parent", "children", "owner":
			suggs := traversalSubFieldSuggestions(entityType)
			if countable {
				suggs = append(suggs, Suggestion{Value: "count", Type: "field", Label: "relation count"})
			}
			return suggs
		case "ancestors", "descendants":
			return recursiveSubFieldSuggestions()
		case "meta":
			return metaSubFieldSuggestions
		default:
			// Countable relation dot → count pseudo-field, and in a filter the
			// fields of the linked items.
			if countable {
				suggs := []Suggestion{{Value: "count", Type: "field", Label: "relation count"}}
				if inCondition || inFilterRegion(tokens) {
					suggs = append(suggs, linkedSubFieldSuggestions(entityType, prev.Value)...)
				}
				return suggs
			}
			return nil
		}
	}

	// Aggregate list context: after an aggregate's closing parenthesis or its AS
	// alias (GROUP BY or summary), offer more aggregates, AS, HAVING, ORDER BY
	// and LIMIT.
	if !inCondition && (isInGroupByClause(tokens) || isInSummaryClause(tokens)) {
		if isASToken(last) && len(tokens) >= 2 && tokens[len(tokens)-2].Type == TokenRParen {
			return nil // the alias name is free text
		}
		if cursorAtTokenEnd && isAliasPosition(tokens) {
			return nil // still typing the alias
		}
		// A completed BIN(...) key: another key, an aggregate, ORDER BY, LIMIT.
		// (BIN keys cannot take AS or HAVING directly.)
		if closesKeywordCall(tokens, func(k TokenType) bool { return k == TokenBin }) {
			suggs := []Suggestion{{Value: ",", Type: "operator", Label: "add another group key"}}
			suggs = append(suggs, aggregateSuggestions...)
			return append(suggs, Suggestion{Value: "ORDER BY", Type: "keyword"}, Suggestion{Value: "LIMIT", Type: "keyword"})
		}
		if aggregateListContext(tokens, entityType) && (last.Type == TokenRParen || isAliasPosition(tokens)) {
			return postAggregateKeywords
		}
	}

	// Check for GROUP BY clause context: between GROUP BY and ORDER BY/LIMIT.
	if !inCondition && isInGroupByClause(tokens) {
		// After a comma — suggest next grouping field.
		if last.Type == TokenComma {
			return groupByFieldSuggestions(entityType)
		}
		// After a field name in GROUP BY clause (with space after it),
		// suggest aggregates, comma (for more fields), ORDER BY, LIMIT.
		if last.Type == TokenIdentifier || last.Type == TokenKwType {
			if !cursorAtTokenEnd {
				var suggs []Suggestion
				suggs = append(suggs, Suggestion{Value: ",", Type: "operator", Label: "add another group field"})
				suggs = append(suggs, aggregateSuggestions...)
				suggs = append(suggs, Suggestion{Value: "ORDER BY", Type: "keyword"})
				suggs = append(suggs, Suggestion{Value: "LIMIT", Type: "keyword"})
				return suggs
			}
			// Still typing the field name — suggest groupable fields only.
			return groupByFieldSuggestions(entityType)
		}
		// After HAVING — suggest aggregate functions again.
		if last.Type == TokenHaving {
			return aggregateSuggestions
		}
		// After closing paren in GROUP BY clause — suggest more aggregates or ORDER BY/LIMIT.
		if last.Type == TokenRParen {
			return postAggregateKeywords
		}
	}

	// Summary clause: after HAVING, aggregates again.
	if !inCondition && isInSummaryClause(tokens) && last.Type == TokenHaving {
		return aggregateSuggestions
	}

	// ORDER BY context: suggest sortable fields, directions, and next-clause keywords.
	if isInOrderByClause(tokens) {
		// In aggregated GROUP BY mode, ORDER BY can only reference group fields
		// and aggregate output keys. In all other cases, suggest entity fields.
		aggKeys := extractAggregatedOrderKeys(prefix, tokens)
		fieldSuggestFn := func() []Suggestion {
			if aggKeys != nil {
				return aggKeys
			}
			suggs := orderByFieldSuggestions(entityType)
			// "distance" sorts by the SIMILAR TO target's perceptual distance.
			if entityType == EntityResource && containsSimilarTo(tokens) {
				suggs = append(suggs, Suggestion{Value: "distance", Type: "field", Label: "similarity distance"})
			}
			// RANDOM() is always a valid sort key.
			suggs = append(suggs, Suggestion{Value: "RANDOM()", Type: "function", Label: "random order"})
			// "rank" sorts by full-text relevance when a TEXT ~ predicate is present.
			if containsTextSearch(tokens) {
				suggs = append(suggs, Suggestion{Value: "RANK", Type: "field", Label: "relevance"})
			}
			return suggs
		}

		switch last.Type {
		case TokenOrderBy, TokenComma:
			return fieldSuggestFn()
		case TokenAsc, TokenDesc:
			return postDirectionSuggestions
		case TokenIdentifier, TokenKwType:
			if cursorAtTokenEnd {
				return fieldSuggestFn()
			}
			return orderByDirectionSuggestions
		}
	}

	// After an identifier or keyword: if cursor is right at the token end
	// (no space), the user is still typing the field name → suggest fields.
	// If there's a space after, the field name is complete → suggest operators.
	if last.Type == TokenIdentifier || last.Type == TokenKwType {
		if endsUnquotedValue(tokens) {
			return postValueSuggestions(tokens, entityType, inCondition)
		}
		if cursorAtTokenEnd {
			return fieldSuggestions(entityType)
		}
		if entityType == EntityNote && last.Type == TokenIdentifier && last.Value == sharedFieldName &&
			(len(tokens) < 2 || tokens[len(tokens)-2].Type != TokenDot) {
			return sharedOperatorSuggestions(operators)
		}
		return operatorSuggestionsFor(fieldNameEndingAt(tokens, len(tokens)-1))
	}

	// After SCOPE: the clause's group, or the condition's operator. Directly after
	// a connective or an opening parenthesis only a condition is possible.
	if last.Type == TokenScope {
		condition, clause := scopeReadings(tokens)
		if condition && !clause && cursorAtTokenEnd {
			return fieldSuggestions(entityType)
		}
		var suggs []Suggestion
		if condition {
			suggs = append(suggs, scopeOperatorSuggestions...)
		}
		if clause {
			suggs = append(suggs, scopeValueSuggestion)
		}
		return suggs
	}

	// After an operator — decide what value to suggest.
	if isOperatorToken(last) {
		return valuesuggestions(tokens, len(tokens)-1)
	}

	// After "NOT IN" — the last two tokens would be TokenNot, TokenIn.
	// But our lexer emits NOT and IN as separate tokens.
	if last.Type == TokenIn {
		// Could be part of "NOT IN" or standalone "IN" — in either case we want value suggestions.
		return valuesuggestions(tokens, len(tokens)-1)
	}

	// After a string literal, number, rel-date, function, or closing paren
	// — suggest logical connectives / ORDER BY / LIMIT.
	switch last.Type {
	case TokenString, TokenNumber, TokenRelDate, TokenFunc, TokenRParen, TokenEmpty, TokenNull:
		return postValueSuggestions(tokens, entityType, inCondition)
	}

	// After ORDER BY, ASC, DESC, LIMIT, OFFSET — no further field completions needed here.
	// Return empty for now (the API layer may add numeric hints).
	return nil
}

// postValueSuggestions are what can follow a complete condition, whose last
// token is the last of tokens.
func postValueSuggestions(tokens []Token, entityType EntityType, inCondition bool) []Suggestion {
	if betweenAt(tokens, len(tokens)-2) { // its upper bound is missing
		return []Suggestion{{Value: "AND", Type: "keyword"}}
	}
	// Inside a COUNT_IF / PERCENT_IF condition only the boolean connectives
	// and the closing parenthesis can follow.
	if inCondition {
		return []Suggestion{
			{Value: "AND", Type: "keyword"},
			{Value: "OR", Type: "keyword"},
			{Value: ")", Type: "operator", Label: "close the condition"},
		}
	}
	// After a SCOPE value the filter is over: aggregates, GROUP BY, ORDER BY, LIMIT.
	if len(tokens) >= 2 && tokens[len(tokens)-2].Type == TokenScope {
		suggs := []Suggestion{{Value: "GROUP BY", Type: "keyword"}}
		if entityType != EntityUnspecified {
			suggs = append(suggs, aggregateSuggestions...)
		}
		return append(suggs, Suggestion{Value: "ORDER BY", Type: "keyword"}, Suggestion{Value: "LIMIT", Type: "keyword"})
	}
	suggs := postValueKeywords
	// After the ")" of SIMILAR TO resource(N), WITHIN is also available.
	if endsWithSimilarToClose(tokens) {
		suggs = append([]Suggestion{{Value: "WITHIN", Type: "keyword", Label: "max perceptual distance"}}, postValueKeywords...)
	}
	// A complete top-level filter can be followed directly by aggregates (a
	// summary) once the entity type is known.
	if aggregateListContext(tokens, entityType) {
		suggs = append(append([]Suggestion(nil), suggs...), aggregateSuggestions...)
	}
	return suggs
}

// isOperatorToken returns true when tok is a comparison/equality operator.
func isOperatorToken(tok Token) bool {
	switch tok.Type {
	case TokenEq, TokenNeq, TokenGt, TokenGte, TokenLt, TokenLte, TokenLike, TokenNotLike, TokenIs:
		return true
	}
	return false
}

// valuesuggestions returns value-level suggestions based on the field that
// precedes the operator at op.
func valuesuggestions(tokens []Token, op int) []Suggestion {
	fieldName := fieldNameEndingAt(tokens, fieldEndBefore(tokens, op))

	// "type" field → suggest entity types.
	if strings.ToLower(fieldName) == "type" {
		return entityTypeSuggestions
	}

	if strings.EqualFold(fieldName, scopeFieldName) {
		return []Suggestion{scopeValueSuggestion}
	}

	// Generic hint.
	value := []Suggestion{{Value: `"value"`, Type: "value", Label: "enter a value"}}

	// Date fields, and meta keys that may hold a date → suggest dates.
	switch {
	case isDateFieldName(fieldName):
		return dateValueSuggestions(tokens[op])
	case isMetaFieldName(fieldName):
		return append(value, dateValueSuggestions(tokens[op])...)
	}
	return value
}

// fieldNameEndingAt returns the simple or dotted field name (meta.key,
// owner.created) whose last part is tokens[i], or "" if there is none.
func fieldNameEndingAt(tokens []Token, i int) string {
	parts, _ := fieldPathEnding(tokens, i)
	return strings.Join(parts, ".")
}
